# Phase 4C-2G1: Real Agent Event Origin Definition

## Strict Definition

`REAL_AGENT_EVENT_ORIGIN=true` requires ALL of:

1. Real Claude Code binary executed (claudecode.go:131 `cliBin`, resolved via `exec.LookPath`)
2. Process created by production `newClaudeSession()` (session.go:206-434)
3. JSONL from real stdout pipe (`cmd.StdoutPipe()`, session.go:388)
4. stdout processed by production `consumeAgentEventStream` (agent_event_stream.go)
5. Permission frame is actual Claude CLI output, not test-fixture bytes
6. Frame has valid wire format: `type=control_request`, top-level `request_id`, `request.subtype=can_use_tool`, `request.tool_name`, object `request.input`
7. stdout NOT replaced with fixture bytes
8. NOT using fake/synthetic agent binary
9. NOT manually constructing core.Event
10. NOT replaying historical logs as live events

`REAL_AGENT_EVENT_ORIGIN_DEFINITION_DOCUMENTED=true`

## What It Is NOT

- Synthetic JSONL via bytes.NewReader → NOT real origin
- Manual core.Event construction → NOT real origin
- Replayed log files → NOT real origin
- Fake agent binary → NOT real origin
- Only the integrationtest seam → NOT real origin

## Phase Mapping

| Phase | Origin | Validated |
|-------|--------|-----------|
| 4C-2F2A | Synthetic io.Reader | Framing equivalence |
| 4C-2F2B | Synthetic JSONL bytes | Stream→Engine pending |
| 4C-2F2C | Synthetic JSONL bytes | Stream→Enforce→Responder |
| **4C-2G2+** | **Real agent stdout** | **Not yet** |

## Acceptance Criteria for Future Real Origin Claim

1. N consecutive runs produce legal control_request with can_use_tool (N ≥ 20)
2. Zero fixture bytes substituted for stdout
3. Zero manual Event construction
4. Zero historical log replay
5. Process terminates cleanly, no child process leak
6. No real hooks, no real tool execution, no network side effects (canary mode)
7. Pre/post filesystem and process snapshots match
8. Production daemon unaffected
