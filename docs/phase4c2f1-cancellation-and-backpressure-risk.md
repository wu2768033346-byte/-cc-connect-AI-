# Phase 4C-2F1: Cancellation and Backpressure Risk Analysis

## Current Behavior

CURRENT_SCAN_BLOCKING_RISK=scanner.Scan() blocks indefinitely on read — no timeout, no context check inside the loop body.

scanner.Scan() calls r.Read() internally. When the underlying reader is an os/exec stdout pipe:
- Blocked when child process hasn't written a newline-terminated line
- Unblocked by: child writes newline, child exits (write-end closes), or Go code calls stdout.Close()

CURRENT_EMIT_BACKPRESSURE_BEHAVIOR=Blocking send on cs.events (cap 64). If the channel consumer (Engine) is slow, the scanner goroutine blocks on cs.events <- evt, which prevents further stdout reading. This is intentional backpressure.

CURRENT_GOROUTINE_OWNER=claudeSession.readLoop (session.go:432). Exactly one goroutine reads stdout per session. Two additional goroutines for cmd.Wait() and context/cleanup monitoring.

## Extraction Impact

EXTRACTION_ADDS_GOROUTINE=false
  (consumeAgentEventStream runs synchronously in the caller's goroutine.
   The same readLoop goroutine calls it — no additional goroutine.)

GOROUTINE_LEAK_RISK=low
  (consumeAgentEventStream returns on EOF, error, or ctx cancellation.
   No internal goroutines, no channels it creates.)

DOUBLE_CLOSE_RISK=low
  (consumeAgentEventStream does not close the reader — caller retains ownership.
   Production still manages stdout.Close() via context goroutine at session.go:459-477.)

CANCELLATION_BEHAVIOR_CHANGE_RISK=low
  (The emit callback checks ctx.Done() on each event send. If ctx is cancelled,
   emit returns ctx.Err(), consumeAgentEventStream returns, readLoop proceeds
   to handleStreamError. The context goroutine still calls stdout.Close() to
   unblock any in-flight scanner.Scan() call.)

## Specific Risks

### Risk 1: Emit blocks on channel while ctx is cancelled

**Current:** cs.events <- evt blocks. Separate goroutine on ctx.Done() calls stdout.Close() → scanner.Scan unblocks → loop exits → channel closed.
**After extraction:** emit checks ctx.Done() before sending → returns ctx.Err() immediately on cancel → stream exits cleanly.

**Mitigation:** The emit callback must check ctx.Done() in a non-blocking select before attempting the channel send. If ctx is cancelled, return immediately without sending.

### Risk 2: Scanner.Scan blocking during test with in-memory reader

**Current:** Not applicable (only production stdout pipes).
**After extraction:** Tests use bytes.Reader or strings.Reader which never block. Scanner.Scan with in-memory reader always returns promptly.

**Impact:** None — tests are deterministic.

### Risk 3: Emit error stops stream processing

**Current:** Not applicable (readLoop never stops on event send failure).
**After extraction:** If emit returns error, consumeAgentEventStream stops processing and returns the error. Production emit never returns error (except ctx cancellation).

**Mitigation:** Production emit only returns error on ctx cancellation. Tests can inject emit-error behavior.

### Risk 4: Goroutine ownership confusion

**Current:** readLoop owns the scanner goroutine lifecycle.
**After extraction:** readLoop still owns the goroutine — consumeAgentEventStream is a synchronous call within it.

**Mitigation:** Document that consumeAgentEventStream is a synchronous, blocking call. It must be called from a dedicated goroutine if concurrent processing is needed (which it already is).

## Test-Specific Behavior

For tests using in-memory readers:
- scanner.Scan() never blocks (always has data or EOF)
- Context cancellation is only relevant for emit callback
- No process to kill, no pipe to close
- Reader errors injected via custom io.Reader implementations (e.g., errorReader)
