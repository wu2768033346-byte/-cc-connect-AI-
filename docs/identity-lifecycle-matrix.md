# Identity Lifecycle Matrix — cc-connect v1.3.4

> Date: 2026-06-22
> Purpose: Map every scenario to expected identity behavior, based on actual source code.

## Scenario Matrix

| # | Scenario | ProjectKey | SessionID | AgentSessionID | TurnID | PermissionRequestID | Notes |
|---|----------|-----------|-----------|---------------|--------|---------------------|-------|
| 1 | 微信创建新 session | `e.name` | New `sN` from `nextID()` | Empty → backfilled on first agent event | Implicit (no ID) | Agent-provided RequestID | `engine.go:3326`, `session.go:338` |
| 2 | Warp 附加现有 session | `e.name` | Existing `sN` (provided by user) | Already set (if agent has run) | New TurnID on next message | Generated on permission request | Future: Warp sends `AttachFrontend(sessionID)` |
| 3 | Warp 创建 session | `e.name` | New `sN` | Empty → backfilled | New TurnID on first message | Same as #1 | Warp acts as message source (like Weixin) |
| 4 | AgentSessionID 延迟返回 | Unchanged | Unchanged | Initially empty, set when agent emits Event.SessionID | N/A (no turn active yet) | N/A | `engine.go:3779,4876` — backfill is async-safe |
| 5 | `/switch s2` | Unchanged | Changes to `s2` | Restored from `s2.AgentSessionID` | New TurnID on next message | Per-turn | `engine.go:6416`, `session.go:381` |
| 6 | `/new work` | Unchanged | Old `sN` preserved, new `sM` created | Old cleared, new empty | Old turn cancelled | Old: stale, New: N/A | `engine.go:6272` |
| 7 | idle rotation (30min) | Unchanged | New `sN` created, old `sM` preserved | Old preserved on `sM`, new empty on `sN` | Old turn completed | Old: resolved, New: N/A | `engine.go:2760` |
| 8 | `/model switch` | Unchanged | SessionID preserved | **Cleared** | Current turn cancelled | Stale | `engine.go:11162` — clears AgentSessionID, creates new turn |
| 9 | `/provider switch` | Unchanged | SessionID preserved | **Cleared** | Current turn cancelled | Stale | `engine.go:10058` |
| 10 | `/stop` | Unchanged | Old `sN` preserved, new `sM` created | Old cleared, new empty | Current turn cancelled | Stale | `engine.go:9439` |
| 11 | daemon 重启 | Restored from config.toml | Restored from sessions JSON | Restored from JSON (if was set) | N/A (no turn) | N/A | `session.go:692 load()` |
| 12 | Warp 断线 | Unchanged | Unchanged | Unchanged | Turn continues | Active if pending | Phase 2: Attachment removed, subscription closes, agent unaffected |
| 13 | Warp 重连 | Unchanged | Same SessionID re-attached | Unchanged | New TurnID for new messages | New for new turns | Phase 2: `AttachFrontend()` with same SessionID |
| 14 | 微信同时发消息 | Unchanged | Same SessionID | Same AgentSessionID | **Queued** (pendingMessages) | N/A (turn serialized) | `engine.go:2820 queueMessageForBusySession` |
| 15 | 两个微信用户 | Unchanged (same project) | **Different** SessionIDs (different `userKey`) | Different AgentSessionIDs | Independent | Independent | Each userKey gets own active session |
| 16 | 两个 project | **Different** ProjectKeys | Separate SessionID namespaces | Separate AgentSessionIDs | Separate | Separate | Engine-per-project |
| 17 | session 删除 (`/delete s2`) | Unchanged | `s2` removed from map | Cleared | N/A | N/A | `session.go:565 deleteByIDLocked()` |
| 18 | provider clear | Unchanged | SessionID preserved | **Cleared** | Current turn cancelled | Stale | `engine.go:9888` |
| 19 | reasoning change | Unchanged | SessionID preserved | **Cleared** | Current turn cancelled | Stale | `engine.go:9229` |
| 20 | mode change (`/mode yolo`) | Unchanged | SessionID preserved | **Cleared** | Current turn cancelled | Stale | `engine.go:11186` |

## Key Observations

1. **SessionID is the only stable identity across all scenarios.** It is created once, preserved across all operations, and restored from disk.

2. **AgentSessionID is frequently cleared.** 7 operations clear it: /new, /stop, /model, /mode, /provider, /reasoning, /dir. This makes it unsuitable as a primary key.

3. **TurnID does not exist yet.** All turn boundaries are implicit. The Engine already has the concept (one turn = one `processInteractiveMessageWith` invocation) but no identifier.

4. **Session serialization is guaranteed.** `Session.TryLock()` ensures only one turn per session at a time. Concurrent messages from different frontends targeting the same session are queued via `pendingMessages`.

5. **Project isolation is per-Engine.** Each `[[projects]]` entry gets its own `Engine` instance with its own `SessionManager`, `interactiveStates`, and `Agent`. No cross-project leakage.

6. **daemon restart preserves Sessions but not interactiveState.** All in-flight turns, pending permissions, and frontend attachments are lost. Sessions themselves (ID, name, AgentSessionID, history) are restored from JSON.

## Phase 2B-1 Corrections Applied

The following Phase 2A statements have been revised:
1. **Session creation ≠ turn start**: Removed `turn.started` from `createLocked()`. Turn events only at `processInteractiveMessageWith` boundary.
2. **Session state**: `/new`, `/stop`, idle rotation → session becomes **inactive** (not "closed"). Old sessions are preserved in `/list`.
3. **Input controller**: Removed. Input arbitration deferred entirely to Phase 3. All Phase 2 attachments are read-only.
4. **PermissionRequestID**: Changed from string `"ProjectKey:SessionID:TurnID:RequestID"` to structured `PermissionIdentity` with opaque `PermissionRequestID`.
5. **RouteIdentity.ReplyCtx**: Removed `any` field. Core identity types carry no platform secrets.

## Unresolved Items

| # | Item | Why Unresolved | Resolution Phase |
|---|------|---------------|-----------------|
| 1 | Dual-input conflict resolution | No controller lease mechanism exists | Phase 3+ |
| 2 | Stale attachment cleanup | No health check / heartbeat for frontends | Phase 3+ |
| 3 | External claude session discovery | Out of scope for Phase 2 | Phase 4+ |
| 4 | PermissionRequestID cross-frontend routing | Currently only one frontend receives permission buttons | Phase 2B |
| 5 | Attachment persistence across restart | IdentityResolver is in-memory only | Phase 3+ |
