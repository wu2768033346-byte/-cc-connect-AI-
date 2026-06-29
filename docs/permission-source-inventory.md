# Permission Source Inventory — cc-connect v1.3.4

> Date: 2026-06-22
> Branch: feature/permission-event-design

## 1. Permission Types

### 1.1 pendingPermission

| Aspect | Value |
|--------|-------|
| Type | `core.pendingPermission` |
| File | `core/engine.go:522` |
| Scope | Per `interactiveState` (per sessionKey) |
| Max per session | 1 |
| Persisted | **No** — in-memory only |

```go
type pendingPermission struct {
    RequestID       string           // Agent-provided, unique per request
    ToolName        string           // e.g. "Bash", "Write", "Read"
    ToolInput       map[string]any   // raw tool input (for allow echo-back)
    InputPreview    string           // human-readable input summary
    Questions       []UserQuestion   // non-nil for AskUserQuestion
    Answers         map[int]string
    CurrentQuestion int
    Resolved        chan struct{}    // closed when user responds
    resolveOnce     sync.Once
}
```

### 1.2 PermissionResult

| Aspect | Value |
|--------|-------|
| Type | `core.PermissionResult` |
| File | `core/interfaces.go:409` |

```go
type PermissionResult struct {
    Behavior     string         // "allow" or "deny"
    UpdatedInput map[string]any // echoed for allow
    Message      string         // reason for deny
}
```

### 1.3 PermissionIdentity (our Phase 2B-1)

| Aspect | Value |
|--------|-------|
| Type | `identity.PermissionIdentity` |
| File | `core/identity/types.go` |

```go
type PermissionIdentity struct {
    ID             PermissionRequestID
    Session        SessionIdentity
    Turn           TurnID
    AgentRequestID string
}
```

---

## 2. Permission Event Flow

### 2.1 Request Flow (foreground turn)

```
Claude Code requests tool permission
  → Agent emits Event{Type: EventPermissionRequest, RequestID: "...", ToolName: "Bash", ToolInputRaw: {...}}
  → engine.go:4961 case EventPermissionRequest
  → if approveAll: auto-allow, continue
  → else: create pendingPermission, set state.pending = &pp
  → sendPermissionPrompt() → buttons or text to platform
  → event loop blocks on <-pending.Resolved
  → user responds
  → state.pending = nil, pending.resolve()
  → AgentSession.RespondPermission(requestID, result)
  → loop continues
```

### 2.2 Unsolicited (background) Permission

```
Agent emits permission during background task
  → runUnsolicitedReader receives EventPermissionRequest (engine.go:4225)
  → if approveAll: auto-allow
  → else: auto-deny with notification "no active user turn"
  → respondPermission in goroutine
```

---

## 3. Response Handling

### 3.1 Button/Card Action

```
Platform button click / card_action
  → callback carries "perm:{requestID}:allow" or "perm:{requestID}:deny"
  → engine.go handleCardNav or platform-specific handler
  → resolves pending by requestID match
```

### 3.2 Text "allow"/"deny"

```
handleMessage (engine.go:2494)
  → checkPermissionResponse() at engine.go:3030
  → if msg.IsPermissionResponse (set by inline-button paths)
  → checks state.pending != nil
  → if pending exists: call resolvePermissionResponse()
  → if no pending: drop silently (stale callback)
  → plain text "allow"/"deny" without IsPermissionResponse flag
    goes through normal message flow (NOT permission)
```

### 3.3 approve_all

```
User sends "/mode yolo" or types "allow all"
  → state.approveAll = true
  → subsequent permission requests auto-approved
  → scope: per interactiveState (per sessionKey)
  → cleared on /stop, /new, session reset
```

---

## 4. Lifecycle

| Event | Effect on pendingPermission |
|-------|---------------------------|
| `/stop` | `cleanupInteractiveState` → `pending.resolve()` → `state.pending = nil` |
| `/new` | Old session cleared, new session created; old pending lost |
| `/switch` | Active session changes; pending state not shared |
| Agent process death | `cleanupInteractiveState` on error → pending cleared |
| Daemon restart | All pending lost (in-memory only) |
| Turn completes normally | Pending already resolved before EventResult |
| Idle timeout | `cleanupInteractiveState` → pending cleared |
| Max turn time | Force-kill → pending cleared |

---

## 5. Key Facts for Design

1. **pendingPermission is per-interactiveState (per sessionKey), NOT per SessionID.**
2. **Exactly one pending per session** — second permission request blocks until first is resolved.
3. **RequestID is Agent-provided** — Claude Code stdio protocol guarantees uniqueness.
4. **Permission is NOT persisted** — daemon restart loses all pending requests.
5. **`resolveOnce sync.Once`** ensures `Resolved` channel is closed exactly once.
6. **Text "allow"/"deny" only works when `msg.IsPermissionResponse = true`** (set by inline button handlers). Plain text "allow" typed by a user goes to the agent as regular input.
7. **approveAll is per-session, in-memory only.**
8. **No cross-session protection** — matching is by `state.pending`, which is per-interactiveState.
9. **No cross-project protection** — each Engine instance is independent.
10. **Button data format**: `"perm:{requestID}:allow"` or `"perm:{requestID}:deny"`.

---

## 6. Implementation Points for Phase 2B-3B3

| # | Location | Current | Future |
|---|----------|---------|--------|
| 1 | `engine.go:4961` EventPermissionRequest | Creates `pendingPermission` | + Create `PermissionIdentity`, publish `permission.requested` to Hub |
| 2 | `engine.go:5032` `<−pending.Resolved` | Blocks until resolved | + Publish `permission.resolved` to Hub |
| 3 | `engine.go:566` pending.resolve() | Closes Resolved channel | + Mark resolved in PermissionRegistry |
| 4 | `engine.go:10636` sendPermissionPrompt | Sends buttons/text to platform | + Record DisplayDetails in registry |
| 5 | Button/card_action handlers | Platform-specific | + Route through PermissionCoordinator |
| 6 | `engine.go:3030` checkPermissionResponse | Match text to pending | + Validate through PermissionRegistry |
| 7 | `engine.go:3830` cleanupInteractiveState | Clear pending on stop/error | + Cancel by TurnID in PermissionRegistry |
| 8 | `engine.go:3897` pending.resolve() in cleanup | Close Resolved channel | + Publish permission.expired |
| 9 | `engine.go:4968` approveAll check | Auto-allow | + Publish permission.resolved(allowed, source=system) |
