# Phase 4C-2F1: Current JSONL Stream Reader Audit

## Locations

| Component | File | Lines |
|-----------|------|-------|
| AGENT_SESSION_LOCATION | agent/claudecode/session.go | 207-435 (newClaudeSession) |
| STDOUT_PIPE_LOCATION | agent/claudecode/session.go | 389-393 |
| SCANNER_CREATION_LOCATION | agent/claudecode/session.go | 441 |
| SCANNER_INITIAL_BUFFER_BYTES | 65536 (64 KiB) | session.go:442 |
| SCANNER_MAX_TOKEN_BYTES | 10485760 (10 MiB) | session.go:442 |
| SCANNER_SPLIT_FUNCTION | bufio.ScanLines (default) | session.go:441 |
| SCANNER_LOOP_LOCATION | agent/claudecode/session.go | 443-445 |
| SCANNER_TEXT_OR_BYTES_USAGE | scanner.Text() | session.go:444 |
| SINGLE_FRAME_DECODER_CALL_LOCATION | agent/claudecode/session.go | 534 |
| WIRE_ADAPTER_CALL_LOCATION | agent/claudecode/session.go | 593-841 (inside handleAssistant/handleControlRequest) |
| EVENT_DELIVERY_LOCATION | agent/claudecode/session.go | cs.events channel (cap 64) |
| SCANNER_ERROR_HANDLING_LOCATION | agent/claudecode/session.go | 507-527 |
| EOF_HANDLING_LOCATION | agent/claudecode/session.go | 508-509 |
| PROCESS_WAIT_LOCATION | agent/claudecode/session.go | 454-457 |
| PROCESS_KILL_LOCATION | agent/claudecode/session.go | 1075-1132 |
| SESSION_CLOSE_LOCATION | agent/claudecode/session.go | 1075-1132 |

## Real Data Path

```
os/exec process (Claude CLI)
  → cmd.StdoutPipe() → io.ReadCloser
  → bufio.NewScanner(stdout) with ScanLines, 64KB initial / 10MB max
  → scanner.Scan() blocking loop [goroutine: readLoop, session.go:432]
  → scanner.Text() → complete line string
  → decodeAgentFrame(line) → map[string]any (session.go:534)
  → switch raw["type"]:
      "assistant" → handleAssistant → extractToolUseFromAssistant →
        adaptToolUseToPermissionEvent → *core.Event (session.go:593-681)
      "control_request" → handleControlRequest → *core.Event (session.go:760-841)
      others → *core.EventText/EventResult/EventThinking
  → cs.events <- evt (buffered channel, cap 64, session.go:418)
  → Engine.processInteractiveEvents
```

## Scanner Behavior

CURRENT_SPLIT_MODE=bufio.ScanLines (default)
LF_BEHAVIOR=Lines split on '\n', trailing '\n' stripped
CRLF_BEHAVIOR=Lines split on '\r\n', trailing '\r\n' stripped (Go stdlib handling)
EMPTY_LINE_BEHAVIOR=Silently skipped (session.go:530)
FINAL_LINE_WITHOUT_NEWLINE_BEHAVIOR=Returned by ScanLines without trailing newline
OVERSIZED_FRAME_BEHAVIOR=Scanner returns false, Err() = bufio.ErrTooLong
INVALID_JSON_LINE_BEHAVIOR=Logged at DEBUG, silently skipped (session.go:535-538)
UNKNOWN_EVENT_LINE_BEHAVIOR=Silently dropped (no default case in switch) (session.go:543-558)
SCANNER_ERROR_TERMINATES_STREAM=true (scanner.Scan returns false)
NORMAL_EOF_IS_ERROR=false (scanner.Err() returns nil on EOF)
EVENT_ORDER_PRESERVED=true (single goroutine, sequential read)
CONTEXT_CANCEL_DIRECTLY_INTERRUPTS_SCAN=false (separate goroutine force-closes stdout)
READER_CLOSE_REQUIRED_TO_UNBLOCK_SCAN=true (scanner.Scan blocks on read with no timeout)

## Scanner Error Handling Detail

| scanner.Scan() | scanner.Err() | Condition | Action |
|:-:|:-:|---|---|
| false | nil | Normal EOF | Return silently (session.go:508-509) |
| false | non-nil | ctx.Done() | Suppress error (session.go:512-514) |
| false | non-nil | waitDone closed | Suppress error (session.go:515-516) |
| false | non-nil | Genuine error | Emit EventError (session.go:520-526) |

## Goroutine Architecture

1. **readLoop** (session.go:432): Scanner goroutine. Reads stdout pipe, processes each line.
2. **cmd.Wait goroutine** (session.go:454): Waits for process exit, signals via waitErrCh.
3. **context/cleanup goroutine** (session.go:459): Listens on ctx.Done() and force-closes stdout.

Total: 3 goroutines per session.

## Channel Lifecycle

- `cs.events` (cap 64): Created session.go:418. Closed in finishReadLoop (session.go:503).
- `cs.done`: Created session.go:422. Closed in finishReadLoop (session.go:504).
- Both ALWAYS closed exactly once on every termination path.

## Cancellation Mechanism

Context cancellation (cs.ctx.Done()) does NOT directly interrupt scanner.Scan().
Instead, a separate goroutine calls stdout.Close(), which causes the next
scanner read to fail, breaking scanner.Scan() out of its blocking call.

Timeline: ctx cancel → stdout.Close() → scanner reads get I/O error →
scanner.Scan returns false → scanner.Err() non-nil → error suppressed
(already cancelled).
