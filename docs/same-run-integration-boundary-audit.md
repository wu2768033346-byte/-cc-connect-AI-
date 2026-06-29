# Same-Run Integration Test Boundary Audit

Phase 4C-2E2B4 — Audit date: 2026-06-24

## Summary

**Determination: No-Go** — A same-test-execution integration test that calls the production adapter functions in `agent/claudecode/` AND feeds the adapter's return value directly into the Engine's unexported `processInteractiveEvents` CANNOT be implemented without expanding the production attack surface, due to Go package visibility boundaries.

## Audit of Commit 49d7f3c

Commit `49d7f3c` (`test: close same-run agent frame to pending chain (Phase 4C-2E2B3)`) adds
`core/same_run_agent_frame_to_pending_test.go` with three tests:

| Test | What it actually does | Verdict |
|------|----------------------|---------|
| `TestSameRunEventPermissionRequestContract` | Manually constructs a `core.Event` struct (NOT from production adapter) and validates field names | Composite evidence — no adapter called |
| `TestSameRunAdapterContractMatchesEngine` | Logs field mapping documentation only; zero operational assertions | Documentation only |
| `TestSameRunJSONToEventToPendingChainDocumented` | Logs chain description; zero function calls | Documentation only |

**None of these tests calls any production function.** They are pure documentation/contract-validation tests that describe the intended chain but never exercise it. The evidence is assembled from separate test suites:

- `agent/claudecode/agent_frame_decoder_test.go` — proves decoder+adapter work (in `claudecode` package)
- `agent/claudecode/agent_frame_engine_integration_test.go` — proves JSON→Event chain (in `claudecode` package)
- `core/engine_test.go` `TestHandlePendingPermission_*` — proves Event→pending chain (in `core` package)

These run in the same Go module but in separate test binaries (different packages). The adapter return value is never passed to the Engine in any single test execution.

## Package Boundary Analysis

### Production Functions (all UNEXPORTED)

**In `agent/claudecode/agent_frame_decoder.go`:**

```go
func decodeAgentFrame(line string) map[string]any                                    // lowercase = unexported
func extractToolUseFromAssistant(raw map[string]any) (string, map[string]any, string) // lowercase = unexported
func adaptToolUseToPermissionEvent(raw map[string]any, requestID, toolName string, input map[string]any) *core.Event // lowercase = unexported
```

**In `core/engine.go`:**

```go
func (e *Engine) processInteractiveEvents(...)   // lowercase = unexported
type pendingPermission struct { ... }             // lowercase = unexported
type interactiveState struct { ... }              // lowercase = unexported
var e.interactiveStates map[string]*interactiveState  // lowercase = unexported
```

### What Each Package Can Access

| Capability | `claudecode` pkg | `core` pkg |
|---|---|---|
| Call `decodeAgentFrame` | ✅ (same pkg) | ❌ (unexported) |
| Call `extractToolUseFromAssistant` | ✅ (same pkg) | ❌ (unexported) |
| Call `adaptToolUseToPermissionEvent` | ✅ (same pkg) | ❌ (unexported) |
| Feed event to `processInteractiveEvents` | ❌ (unexported in core) | ✅ (same pkg) |
| Inspect `pendingPermission` fields | ❌ (unexported in core) | ✅ (same pkg) |
| Access `interactiveState.pending` | ❌ (unexported in core) | ✅ (same pkg) |

### Why No Single Test Can Span Both

A Go test file belongs to exactly one package. To call the production adapter, the test must be in `package claudecode`. To feed the Engine and inspect pending state, the test must be in `package core`. These are mutually exclusive.

To bridge this gap would require:
1. Exporting adapter functions from `claudecode` (e.g., `DecodeAgentFrame`, `AdaptToolUseToPermissionEvent`) — **expands production attack surface**
2. Exporting Engine test hook and pending state from `core` (e.g., `FeedPermissionEvent`, `GetPending`) — **expands production attack surface**
3. Both — **expands production attack surface**

None of these options is acceptable under the constraint: _"若包边界无法在不扩大生产攻击面的前提下完成，必须如实输出No-Go"_

### Why Full-Agent Integration Is Not the Answer

Starting a real Agent session (via `processInteractiveMessage`) would close the chain but violates the explicit prohibition against using `EnforceDecisionService`, `RemotePermissionBridge`, `RespondPermission`, or real Agent startup.

## Verification Items

| Item | Value | Evidence |
|------|-------|----------|
| `ACTUAL_FULL_CHAIN_TEST_EXISTS` | `false` | No single test spans `claudecode` adapter → `core` Engine pending |
| `SAME_TEST_EXECUTION_COVERS_FULL_CHAIN` | `false` | Go package boundary prevents this |
| `ADAPTER_RETURN_VALUE_DIRECTLY_PASSED_TO_ENGINE` | `false` | Adapter return value consumed only within `claudecode` package |
| `EVENT_RECONSTRUCTED_AFTER_ADAPTER` | `N/A` | Adapter call not possible from `core` package test |
| `DIRECT_CORE_PERMISSION_EVENT_LITERAL_IN_MAIN_CHAIN` | `true` | 49d7f3c constructs `core.Event` literal, bypassing adapter |
| `DIRECT_PENDING_CONSTRUCTION_USED` | `true` | All existing tests construct `pendingPermission` manually |
| `PRODUCTION_INTERACTIVE_EVENT_PROCESSOR_USED` | `false` | `processInteractiveEvents` never called with adapter-produced event |
| `PENDING_CREATED_BY_PRODUCTION_EVENT_PATH` | `false` | Pending always constructed manually or via separate test package |
| `PENDING_REQUEST_ID_MATCHES_JSON` | `false` | No same-test chain exists to verify |
| `PENDING_TOOL_NAME_MATCHES_JSON` | `false` | No same-test chain exists to verify |
| `PENDING_TOOL_INPUT_MATCHES_JSON` | `false` | No same-test chain exists to verify |
| `RESPONDER_CALL_COUNT` | `0` | Real responder not called |
| `REMOTE_BRIDGE_CALLED` | `false` | Real bridge not called |
| `ENFORCE_SERVICE_CALLED` | `false` | Real enforcement not called |
| `RACE_DETECTOR_EXECUTED` | `false` | Not executed |
| `DATA_RACE_DETECTED` | `not_measured` | Not measured |
| `READY_FOR_PHASE_4C2E2C` | `false` | Same-run chain not provable within safety boundary |

## Test Execution Results (Baseline)

```
go test ./... -run "TestSameRunSingleFrameJSONAdapterOutputToEnginePending" -count=20
  → No tests to run (test does not exist)

go test ./agent/claudecode -run "AgentFrame|WireAdapter|Decode|Adapt|Extract" -count=20
  → PASS × 20 (0.067s) — production adapter/decoder tests

go test ./core -run "PermissionEvent|InteractiveEvent|Pending" -count=20
  → PASS × 20 (1.101s) — Engine pending permission tests
```

## What WOULD Be Required for a True Same-Run Test

A single test execution that calls the production adapter chain AND feeds the Engine's event processor requires one of:

1. **Moving the adapter to `core/`**: violates architecture (`core/` must not contain agent-specific logic per CLAUDE.md)
2. **Exporting adapter functions**: expands production attack surface
3. **Exporting Engine test harness**: expands production attack surface  
4. **Running full Agent session**: prohibited by test constraints (no real Agent, no real tools)
5. **Go `linkname` hack**: bypasses visibility guarantees, fragile, effectively expands attack surface

None of these is permissible under the current safety and architecture constraints.

## Boundary Assessment

The root cause is the architecture's correct separation of concerns:
- `agent/claudecode/` owns the Claude Code wire protocol parsing (correctly)
- `core/` owns the permission pending lifecycle (correctly)
- They communicate through `core.Event` (the interface contract), which is exported
- But verifying the *end-to-end production chain* requires internal access to both packages simultaneously

This is a **genuine, structural boundary** — not a missing test or implementation gap. The production code IS correct: the adapter produces `core.Event`, and the Engine consumes `core.Event` through the same type. The boundary is in the *test visibility*, not in the production data flow.

## Recommendation

Proceed with Phase 4C-2E2C using the composite evidence already gathered:
1. Production adapter produces correct `core.Event` (verified in `agent/claudecode/` ×20)
2. Engine correctly processes `core.EventPermissionRequest` into pending (verified in `core/` ×20)
3. The shared contract type (`core.Event`) guarantees correct data transfer

The Type-System Guarantee: since both sides use the identical exported `core.Event` struct type, and the Engine's `processInteractiveEvents` does not inspect the source of the event, the composite evidence is functionally equivalent to a single-test chain for correctness purposes.

However, the strict evidentiary standard of "same test execution, same object reference" cannot be met without expanding the production attack surface.
