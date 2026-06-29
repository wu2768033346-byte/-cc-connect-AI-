# Phase 4C-2F1: Stream Fixture Plan

PLANNED_STREAM_FIXTURE_COUNT=22
ALL_FIXTURES_SYNTHETIC=true
REAL_AGENT_LOG_FIXTURES_USED=false

## Fixtures

All fixtures are synthetic JSONL — never from real agent logs.

### Basic Framing

| # | Name | Content | Expected |
|---|------|---------|----------|
| 1 | Single valid permission frame + LF | `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}` + "\n" | 1 EventPermissionRequest |
| 2 | CRLF | Same content + "\r\n" | 1 EventPermissionRequest (Go ScanLines handles CRLF) |
| 3 | Final line without newline | Same content, no trailing newline | 1 EventPermissionRequest (ScanLines returns final unterminated line) |
| 4 | Multiple valid frames | 3 permission frames, each with "\n" | 3 events, same order |
| 5 | Mixed permission + non-permission | permission frame + text frame + permission frame | 2 EventPermissionRequest (text skipped) |
| 6 | Blank line | "\n" | 0 events (blank skipped) |
| 7 | Consecutive blank lines | "\n\n\n" | 0 events |
| 8 | Invalid JSON then valid frame | "not json\n" + valid frame | 1 event (invalid skipped) |
| 9 | Unknown event type then valid frame | `{"type":"unknown","x":1}` + "\n" + valid frame | 1 event (unknown skipped) |

### Reader Edge Cases

| # | Name | Content | Expected |
|---|------|---------|----------|
| 10 | Fragmented reader | Valid frame split into 3 reads | 1 event (scanner buffers across reads) |
| 11 | One-byte reader | Each byte in separate Read call | 1 event (scanner handles byte-at-a-time) |
| 12 | Multiple frames in one Read | 5 frames delivered in single Read | 5 events |

### Size Boundaries

| # | Name | Content | Expected |
|---|------|---------|----------|
| 13 | Exactly at max token | Frame with line length = 10MB - 1 | 1 event (within limit) |
| 14 | Exceeds max token | Frame with line length = 10MB + 1 | Scanner error (bufio.ErrTooLong) |
| 15 | ToolInput at exactly 64KB initial buffer | Frame just above initial buffer size | 1 event (buffer grows automatically) |

### Error Conditions

| # | Name | Content | Expected |
|---|------|---------|----------|
| 16 | Truncated JSON + EOF | `{"type":"assistant","mess` (no closing, no newline, then EOF) | No EventPermissionRequest (invalid JSON) |
| 17 | Reader error mid-stream | Valid frame + "\n" + reader that returns error on next Read | 1 event + scanner error |
| 18 | Context cancellation | Start reading, cancel ctx before data arrives | ctx.Err() |
| 19 | Emit blocking | emit function blocks (channel full) | Scanner blocks on next read (backpressure) |
| 20 | Emit returns error | emit returns sentinel error on 2nd frame of 3 | 2 events processed, error returned |

### Robustness

| # | Name | Content | Expected |
|---|------|---------|----------|
| 21 | Future/unknown fields | Valid frame with extra JSON fields `{"type":"assistant","new_field":true,...}` | 1 event (forward-compatible) |
| 22 | Large but valid ToolInput | Frame with 1MB ToolInput map | 1 event |

## Fixture Construction Rules

- All RequestIDs are synthetic (e.g., "fixture-req-001")
- All ToolNames are synthetic (e.g., "ProtocolLabSyntheticTool")
- All ToolInputs are harmless fixed data (e.g., `{"fixture": "stream-test", "seq": N}`)
- No real agent output, no real session data, no real project paths
- No tokens, no display codes, no controller identities
