# Phase 4C-2F1: Stream Behavior Equivalence Plan

## Equivalence Contract

After extraction, the following must be preserved exactly:

SCANNER_ERROR_CATEGORY_PRESERVED=true
SCANNER_ERROR_WRAPPING_PRESERVED=true
NORMAL_EOF_SEMANTICS_PRESERVED=true
INVALID_FRAME_CONTINUATION_BEHAVIOR_PRESERVED=true
EVENT_ORDER_PRESERVED=true
PROCESS_EXIT_SEMANTICS_PRESERVED=true
SESSION_CLOSE_SEMANTICS_PRESERVED=true

## Old-New Comparison Strategy

OLD_PATH_CHARACTERIZATION_FEASIBLE=true
  (Current handleReadLoopLine is pure logic — callable from tests)
OLD_NEW_STREAM_COMPARISON_FEASIBLE=true
  (Both paths accept io.Reader; can run same input through both, compare outputs)
MINIMAL_TEST_SEAM_REQUIRED=true
  (Need a test-only wrapper that calls consumeAgentEventStream with capture)
TEST_SEAM_CAN_USE_INTEGRATIONTEST_TAG=true
  (Build-tagged test can import claudecode package internals)

## Comparison Method

1. Capture reference output from current session.go readLoop path:
   - Feed synthetic io.Reader with known JSONL
   - Capture all emitted *core.Event
   - Record events, order, timing

2. Run same input through extracted consumeAgentEventStream:
   - Same io.Reader, same JSONL
   - Capture all emitted *core.Event via emit callback

3. Compare:
   - Event count
   - Event types in order
   - RequestID, ToolName, ToolInput per event
   - Error types and wrapping
   - Skipped frame count
   - EOF handling

## Test Dimensions

For each fixture:
- Result (pass/fail/error type)
- Emitted event count
- Event type sequence
- Per-event: Type, RequestID, ToolName, ToolInput, Done
- Error category (nil, EOF, scanner error, context cancelled)
- Whether subsequent frames are processed after error

## Equivalence Test Matrix

| Old path scenario | Expected equivalence |
|---|---|
| Single valid permission frame + LF | Event identical |
| CRLF line ending | Event identical (Go stdlib handles CRLF) |
| Final line without newline | Event identical (ScanLines returns it) |
| Multiple valid frames | All events, same order |
| Mixed permission + non-permission | Permission events only, non-perm skipped both paths |
| Blank line | Skipped both paths |
| Invalid JSON then valid frame | Invalid skipped, valid processed both paths |
| Unknown event then valid frame | Unknown skipped, valid processed both paths |
| Oversized frame | Scanner error both paths |
| Truncated JSON + EOF | Scanner error or nil event both paths |
| Reader error mid-stream | Scanner error both paths |
| Context cancellation | Stream terminates, error = ctx.Err() |

## Implementation Sequence (Phase 4C-2F2A)

1. Create consumeAgentEventStream in agent/claudecode/ (production file, no build tag)
2. Modify readLoop to call consumeAgentEventStream
3. Verify: `go test ./agent/claudecode -count=20`
4. Add integrationtest characterization test that feeds known JSONL through both old and new paths
5. Verify equivalence: same events, same order, same errors
6. Remove old inline code, keep consumeAgentEventStream as single implementation
