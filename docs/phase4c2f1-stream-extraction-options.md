# Phase 4C-2F1: Stream Extraction Options

## Option A: Scanner Factory Only

```go
func newAgentOutputScanner(r io.Reader) *bufio.Scanner {
    scanner := bufio.NewScanner(r)
    scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
    return scanner
}
```

**Scope:** Scanner creation + buffer config only.
**Production:** readLoop still owns the scan loop, line processing, and event dispatch.
**Testing:** Can verify scanner config but cannot test full stream semantics (LF, CRLF, EOF, oversized, multi-frame, error handling).

**Verdict:** Too narrow. Doesn't enable meaningful integration testing of the stream path.

## Option B: Stream Consumer with Emit Callback

```go
// consumeAgentEventStream reads JSONL frames from r until EOF or error.
// Each complete frame is decoded, extracted, and passed to emit as *core.Event.
// Returns nil on clean EOF; returns error on scanner error or emit failure.
// This is the SINGLE production implementation; tests provide synthetic readers.
func consumeAgentEventStream(
    ctx context.Context,
    r io.Reader,
    emit func(*core.Event) error,
) error
```

**Scope:** Scanner creation + buffer + scan loop + decode + extract + adapter + emit.
**Production:** readLoop calls consumeAgentEventStream(stdout, cs.handleEvent).
**Testing:** Tests provide bytes.NewReader, strings.NewReader, fragmented readers, etc.

**Advantages:**
- Single implementation for production and test
- Tests can verify LF, CRLF, EOF, oversized frames, multi-frame sequences
- No duplicate scanner config or parsing logic
- Process lifecycle unchanged (production still manages stdout pipe)
- Event delivery unchanged (emit callback is the cs.events send)

**Risks:**
- Must preserve exact error wrapping and EOF semantics
- Must preserve scanner.Buffer parameters exactly
- Must handle nil emit (tests only)
- Changes the function boundary but not the behavior

## Option C: Stateful Decoder

```go
type AgentEventStreamReader struct { ... }
func NewAgentEventStreamReader(r io.Reader) *AgentEventStreamReader
func (r *AgentEventStreamReader) Next() (*core.Event, error)
```

**Scope:** Full state machine with Next() pull interface.
**Production:** readLoop calls Next() in a loop instead of scanner.Scan().
**Testing:** Can iterate with Next().

**Disadvantages:**
- Object lifecycle management burden on caller
- Next() adds allocation overhead per event
- Changes the natural for-loop idiom to for { evt, err := r.Next() ... }
- Over-engineered for a linear scan pattern

## Recommendation

**RECOMMENDED_STREAM_EXTRACTION_OPTION=B**

**Rationale:**
1. Single production implementation that both production and tests use
2. io.Reader interface enables synthetic testing without process management
3. Emit callback preserves existing event dispatch pattern
4. Scanner configuration stays in one place
5. Process lifecycle (Start, Wait, Kill, Close) remains in session.go unchanged
6. No new goroutines, no new channels, no new types exported

**Scope:**
```
RECOMMENDED_EXTRACTION_SCOPE=
  Scanner creation + buffer config +
  scan loop + decodeAgentFrame +
  extractToolUseFromAssistant +
  adaptToolUseToPermissionEvent +
  existing switch dispatch +
  emit callback
```

**Risk Assessment:**
```
STREAM_EXTRACTION_RISK=low
  - No process lifecycle changes
  - No event delivery changes (emit callback)
  - No Scanner parameter changes
  - Behavior equivalence can be verified
```

```
PROCESS_LIFECYCLE_REFACTOR_REQUIRED=false
EVENT_DELIVERY_REFACTOR_REQUIRED=false
PRODUCTION_BEHAVIOR_CHANGE_REQUIRED=false
```

## Option B Detailed Signature

```go
// consumeAgentEventStream reads and processes JSONL frames from r.
//
// Scanner configuration: bufio.ScanLines, 64KB initial / 10MB max buffer.
// Each non-empty line is decoded via decodeAgentFrame, dispatched through
// the existing switch on raw["type"], and the resulting *core.Event is
// passed to emit. Nil events (empty lines, non-JSON, unknown types) are
// silently skipped — emit is not called for them.
//
// Returns nil on clean EOF (scanner.Scan returns false with Err() == nil).
// Returns ctx.Err() if ctx is cancelled during processing.
// Returns scanner error (wrapped) on I/O failures.
// Returns emit error if the callback returns an error (stops processing).
func consumeAgentEventStream(
    ctx context.Context,
    r io.Reader,
    emit func(*core.Event) error,
) error
```

## Integration with Production

Before (session.go:437-448):
```go
func (cs *claudeSession) readLoop(stdout io.ReadCloser, stderrBuf *bytes.Buffer) {
    // ... wait/cleanup goroutines unchanged ...
    scanner := bufio.NewScanner(stdout)
    scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
    for scanner.Scan() {
        cs.handleReadLoopLine(scanner.Text())
    }
    cs.handleReadLoopScanErr(scanner.Err(), waitDone)
}
```

After:
```go
func (cs *claudeSession) readLoop(stdout io.ReadCloser, stderrBuf *bytes.Buffer) {
    // ... wait/cleanup goroutines unchanged ...
    err := consumeAgentEventStream(cs.ctx, stdout, cs.emitEvent)
    cs.handleStreamError(err, waitDone)
}
```

`cs.emitEvent` wraps `cs.handleReadLoopLine` but returns error on context cancellation:
```go
func (cs *claudeSession) emitEvent(evt *core.Event) error {
    if evt == nil { return nil }
    select {
    case cs.events <- *evt:
        return nil
    case <-cs.ctx.Done():
        return cs.ctx.Err()
    }
}
```

## Integration with Tests

```go
func TestConsumeAgentEventStream_ValidFrame(t *testing.T) {
    r := strings.NewReader(`{"type":"assistant","message":{"content":[{"type":"tool_use",...}]}}` + "\n")
    var events []*core.Event
    emit := func(evt *core.Event) error {
        events = append(events, evt)
        return nil
    }
    err := consumeAgentEventStream(context.Background(), r, emit)
    // assert: err == nil, len(events) == 1, events[0].Type == EventPermissionRequest
}
```
