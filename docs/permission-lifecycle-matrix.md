# Permission Lifecycle Matrix — cc-connect v1.3.4

> Date: 2026-06-22
> Branch: feature/permission-event-design
> Based on actual source code, not assumptions.

## 1. Scope Questions Answered

| # | Question | Answer | Source |
|---|----------|--------|--------|
| 1 | Scope of pendingPermission? | Per `interactiveState` (per sessionKey) | `engine.go:295 interactiveStates map[string]*interactiveState` |
| 2 | Max one pending per session? | **Yes.** The event loop blocks on `<-pending.Resolved` at `engine.go:5032` before processing the next event |
| 3 | Different sessions can wait simultaneously? | **Yes.** Each interactiveState has its own `pending` field. Multiple sessions proceed independently |
| 4 | RequestID uniqueness? | **Yes.** Claude Code stdio protocol generates unique request IDs per message |
| 5 | Persisted? | **No.** Entirely in-memory. Daemon restart loses all pending |
| 6 | `/stop` effect? | `cleanupInteractiveState` at `engine.go:3897` clears `state.pending = nil` and calls `pending.resolve()` to unblock the event loop |
| 7 | `/new` effect? | Clears old session's AgentSessionID and creates new session. Old pending is effectively abandoned (old interactiveState cleaned up) |
| 8 | Provider/model/mode/dir switch? | All clear AgentSessionID → new session → old pending abandoned |
| 9 | Agent death? | `cleanupInteractiveState` → pending cleared |
| 10 | Duplicate allow/deny? | `pending.resolveOnce sync.Once` prevents double-resolve at `engine.go:567` |
| 11 | Stale button click? | `checkPermissionResponse` at `engine.go:3057` drops when `state.pending == nil` |
| 12 | Text "allow"/"deny" matching? | Only works when `msg.IsPermissionResponse == true` (set by button/card-action handlers). Plain text passes through to agent |
| 13 | `allow_all` scope? | Per `interactiveState` (per sessionKey). Set via `/mode yolo`. Cleared on session reset |

## 2. Lifecycle Scenarios

| Scenario | PermissionIdentity Created? | Registry State | Hub Events | Notes |
|----------|---------------------------|---------------|------------|-------|
| Agent requests permission | Yes (new) | Registered → Pending | permission.requested | `engine.go:4961` |
| User clicks Allow | No (existing) | Pending → Allowed | permission.resolved(allow) | via button handler |
| User clicks Deny | No (existing) | Pending → Denied | permission.resolved(deny) | via button handler |
| approveAll active | Yes (new) | Registered → AllowAll | permission.resolved(allow_all) | `engine.go:4968` |
| `/stop` during pending | Exists → cancelled | Pending → Cancelled | permission.resolved(cancelled) | `engine.go:3897` |
| Agent dies during pending | Exists → cancelled | Pending → Cancelled | permission.resolved(cancelled) | `cleanupInteractiveState` |
| Idle timeout | Exists → cancelled | Pending → Cancelled | permission.resolved(cancelled) | `engine.go:4426` |
| Max turn time | Exists → cancelled | Pending → Cancelled | permission.resolved(cancelled) | `engine.go:4430` |
| Daemon restart | Lost | All → Expired | None | In-memory only |
| Background task permission | No user turn | Auto-deny or auto-allow | None currently | `engine.go:4225` |
| Double allow (race) | Second rejected | Already resolved | Only 1 resolved event | `ErrAlreadyResolved` |
| Wrong session allow | Rejected | Unchanged | None | Registry validates SessionIdentity |
| Wrong project allow | Rejected | Unchanged | None | Different Engine/Registry instance |
| Text "允许" with 2 pending | Rejected | Unchanged | None | Safety rule: reject ambiguous |

## 3. Unresolved Items

| # | Item | Why | Resolution Phase |
|---|------|-----|-----------------|
| 1 | Background task permission events | Currently no Hub events for unsolicited permissions | Phase 2B-3B3 (optional) |
| 2 | Permission timeout/expiry | No timeout mechanism in current code | Phase 3+ |
| 3 | DisplayDetails access from Bridge client | Bridge protocol doesn't expose details endpoint | Phase 3+ |
| 4 | Controller lease for dual-input resolve | Input arbitration deferred | Phase 3+ |
