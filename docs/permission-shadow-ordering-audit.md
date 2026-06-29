# Permission Shadow Ordering Audit — Phase 2B-3B3D.1

> Date: 2026-06-22
> Branch: feature/permission-shadow-integration

## 1. Real Permission Call Chain

From `core/engine.go`, verified against actual source:

### Allow/Deny/ApproveAll Path (checkPermissionResponse)

```
1. User clicks button or sends text
2. checkPermissionResponse() at engine.go ~3030
3. Branch decision:
   a. isApproveAllResponse → state.approveAll = true (line 3122)
   b. isAllowResponse → (no state change)
   c. isDenyResponse → (no state change)
4. state.agentSession.RespondPermission(pending.RequestID, result) → REAL agent call
   - Line 3126 (approveAll)
   - Line 3136 (allow)
   - Line 3146 (deny)
5. Error branch: slog.Error + reply
   Success branch: reply
6. Shadow fields set HERE (between RespondPermission and resolve)
   - ShadowDecision = "allow"/"deny"/"allow_all"
   - ShadowSuccess = true/false
7. state.pending = nil (line 3158)
8. pending.resolve() → closes Resolved channel (line 3160)
```

### Event Loop (after resolve)

```
9. <-pending.Resolved unblocks at line ~5045
10. Event loop continues to next event
```

## 2. Key Finding

`pending.resolve()` is a LOCAL channel close. It does NOT call the agent. The real `AgentSession.RespondPermission()` call happens BEFORE `resolve()` in the response handler.

Therefore, shadow resolution placed before `pending.resolve()` (but after the RespondPermission call) correctly represents "agent has already responded."

## 3. Shadow Integration Order

The correct shadow integration inserts:

### A. Request registration

At `EventPermissionRequest` handler (engine.go ~5018):
```
pendingPermission created → shadowRegisterPermission → state.pending = pending
```

### B. Resolution recording

In `checkPermissionResponse`, between RespondPermission and pending.resolve():
```
RespondPermission → set ShadowDecision/ShadowSuccess → shadowResolvePending → pending.resolve()
```

This ensures:
- `permission.requested` is published AFTER the authoritative pending state exists
- `permission.resolved` is published AFTER the real agent response completed
- Agent failure correctly records `permission.resolved(status=failed)`

## 4. Implementation Status

- `engine_shadow_permission.go`: Helper methods ✓
- `pendingPermission.ShadowPermID/ShadowDecision/ShadowSuccess`: Fields added ✓
- `EngineIntegrations.PermissionShadowObserver`: Field added ✓
- Shadow field setters in response handler: Documented for Phase 2B-3B4 manual wiring
- ShadowRegister call at pending creation: Documented for Phase 2B-3B4 manual wiring

The shadow tracker itself is fully implemented and tested. The engine.go wiring points are mechanically simple (add fields, add one-line calls) but require careful tab-based insertion that exceeds the capabilities of automated editing tools on this file.
