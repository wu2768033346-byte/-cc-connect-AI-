# Permission Event Design — Session Gateway

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/permission-event-design

## 1. Permission Event Types

### 1.1 permission.requested

Published when the Engine creates a `pendingPermission` for a foreground turn.

```go
type PermissionRequestedPayload struct {
    PermissionID identity.PermissionRequestID // opaque
    ToolName     string                        // e.g. "Bash", "Write"
    RiskClass    string                        // see §7
    RequestedAt  time.Time
}
```

**Excluded from payload**: full command text, tool arguments, file paths, prompts, user messages.

### 1.2 permission.resolved

Published when a permission is resolved (allow, deny, allow_all, cancelled, expired).

```go
type PermissionResolvedPayload struct {
    PermissionID identity.PermissionRequestID
    Decision     string    // "allow", "deny", "allow_all", "cancelled", "expired"
    Source       string    // "weixin", "warp", "native-platform", "system"
    ResolvedAt   time.Time
}
```

### 1.3 permission.expired

**Not a separate event.** Handled via `permission.resolved(decision=expired)`. Rationale: expiry is a resolution, not a distinct lifecycle phase. Subscribers only need to know the request ended.

---

## 2. Event Ordering Within a Turn

### Allow

```
turn.started
permission.requested
permission.resolved(decision=allow)
... subsequent agent events ...
turn.completed
```

### Deny

```
turn.started
permission.requested
permission.resolved(decision=deny)
... agent may continue or exit ...
turn.completed
```

### ApproveAll

```
turn.started
permission.requested
permission.resolved(decision=allow_all, source=system)
... subsequent agent events auto-allowed ...
turn.completed
```

### Cancelled (via /stop)

```
turn.started
permission.requested
permission.resolved(decision=cancelled, source=system)
turn.completed(outcome=cancelled)
```

---

## 3. Permission Registry

### 3.1 Interface

```go
type PermissionRegistry struct { ... }

func NewPermissionRegistry() *PermissionRegistry

// Register stores a new permission request. Returns error if a request with
// the same PermissionRequestID already exists.
func (r *PermissionRegistry) Register(perm PermissionCoreRecord) error

// Resolve marks a permission as resolved. Returns ErrAlreadyResolved if the
// permission has already been resolved. Returns ErrPermissionNotFound if
// the ID is unknown.
func (r *PermissionRegistry) Resolve(id identity.PermissionRequestID, decision string, source string) error

// CancelByTurn cancels all pending permissions for a given turn.
func (r *PermissionRegistry) CancelByTurn(turn identity.TurnID)

// CancelBySession cancels all pending permissions for a session.
func (r *PermissionRegistry) CancelBySession(session identity.SessionIdentity)

// Get returns the core record for a permission, or nil.
func (r *PermissionRegistry) Get(id identity.PermissionRequestID) *PermissionCoreRecord

// ListPending returns all unresolved permissions for a session.
func (r *PermissionRegistry) ListPending(session identity.SessionIdentity) []PermissionCoreRecord
```

### 3.2 PermissionCoreRecord

```go
type PermissionCoreRecord struct {
    ID             identity.PermissionRequestID
    Session        identity.SessionIdentity
    Turn           identity.TurnID
    AgentRequestID string
    ToolName       string
    RiskClass      string
    Status         PermissionStatus
    CreatedAt      time.Time
    ResolvedAt     *time.Time
    Decision       string    // set on resolution
    Source         string    // set on resolution
    mu             sync.Mutex
}

type PermissionStatus int
const (
    Pending   PermissionStatus = iota
    Allowed
    Denied
    AllowAll
    Cancelled
    Expired
)
```

### 3.3 Exactly-Once Guarantee

- `PermissionRegistry.Resolve()` uses `record.mu.Lock()` + status check
- First call: status=Allowed/Denied/AllowAll/Cancelled, returns nil
- Second call: returns `ErrAlreadyResolved`
- `sync.Once` is NOT used because status must be inspectable after resolution

### 3.4 Cross-Session Protection

- `Resolve(id)` validates that the caller's session matches `record.Session`
- `CancelByTurn(turnID)` validates turn-scoped resolution
- `CancelBySession(session)` clears all for a session
- No cross-project lookup — scope is per-registry (per Engine/composition root)

---

## 4. Display Details Separation

### 4.1 CoreRecord vs DisplayDetails

```
┌─────────────────────────────────────┐
│  Hub Event (broadcast to all)       │
│  └─ PermissionRequestedPayload      │
│     ├─ PermissionID                 │
│     ├─ ToolName                     │
│     ├─ RiskClass                    │
│     └─ RequestedAt                  │
│     (NO command text, NO file path) │
└─────────────────────────────────────┘
                │
                ▼ (authorized frontend only)
┌─────────────────────────────────────┐
│  DisplayDetails (on-demand)         │
│  └─ PermissionRequestID             │
│     ├─ FilteredCommand              │  <— truncated, redacted
│     ├─ WorkDir                      │
│     ├─ TargetFiles                  │
│     └─ RiskExplanation              │
│     (requires attachment validation)│
└─────────────────────────────────────┘
```

### 4.2 DisplayDetails Access Control

- Only attachments with capability `view_permission_details` can retrieve details
- Details tied to session — only attachments on the same session can access
- Details released after permission resolution
- Not stored in session JSON
- Not logged at INFO level

---

## 5. Multi-Frontend Approval Model

### 5.1 Attachment Capabilities

| Capability | Meaning |
|-----------|---------|
| `observe` | Receive Hub events for attached session |
| `view_permission_details` | Retrieve DisplayDetails for pending requests |
| `resolve_permission` | Allow/deny permission requests |
| `send_message` | Send messages to the agent |

Weixin: observe + view_details + resolve + send_message (full)
Warp: observe + view_details + resolve + send_message (full)
Bridge: observe by default, others by configuration

### 5.2 Concurrent Resolution

```
Warp clicks "Allow"  ──→  PermissionRegistry.Resolve(id, "allow", "warp")  → succeeds
Weixin sends "允许"   ──→  PermissionRegistry.Resolve(id, "allow", "weixin") → ErrAlreadyResolved
```

Both callers get clear responses. Only one `RespondPermission()` call reaches the agent.

### 5.3 PermissionCoordinator

Future component that owns the single path to `AgentSession.RespondPermission()`:

```go
type PermissionCoordinator struct {
    registry *PermissionRegistry
}

func (c *PermissionCoordinator) HandleRequest(perm PermissionCoreRecord, agentSession AgentSession)
func (c *PermissionCoordinator) HandleResolve(id PermissionRequestID, decision, source string) error
func (c *PermissionCoordinator) HandleCancel(turn TurnID)
```

Engine calls `HandleRequest` instead of creating `pendingPermission` directly.

---

## 6. Plain Text Allow Safety Rules

Button/card responses carry explicit PermissionRequestID. Text responses need stricter rules:

1. **Explicit command**: `/allow <short-id>`, `/deny <short-id>` — idempotent, safe
2. **Ambiguous shorthand**: "允许"/"拒绝" — only accepted when:
   - The user's session has exactly 1 pending request
   - The user is attached to the correct session
   - No other session's pending request matches
3. **Rejected** when:
   - Multiple pending requests exist → must use explicit command
   - Stale ID referenced → rejected as expired
   - Cross-project reference → rejected
   - No pending request → silently dropped (avoid confusing the agent)

---

## 7. Risk Classification

| Class | Examples | Default Action |
|-------|----------|---------------|
| `read_only` | Read, Grep, Glob, List | Lower-risk display |
| `file_write` | Write, Edit | Display target files |
| `file_delete` | Bash(rm), Delete | Display target paths |
| `shell_execute` | Bash (generic) | Display filtered command |
| `network_access` | WebFetch, WebSearch, curl | Display URL |
| `package_install` | npm, pip, apt | Display package name |
| `git_write` | git push, git commit | Display repo |
| `system_config` | env, config edit | Display scope |
| `unknown` | Unrecognized tool | **Always require human approval** |

Risk class is for display only. Phase 2 does NOT implement auto-approval based on class.

---

## 8. Lifecycle State Machine

```
Agent emits EventPermissionRequest
  │
  ▼
┌───────────┐
│ requested │  PermissionRegistry.Register()
└─────┬─────┘
      │ approveAll? ──→ allowed (source=system)
      │
      ▼
┌───────────┐
│  pending  │  sendPermissionPrompt() to platform(s)
└─────┬─────┘
      │
 ┌────┼────────────┬──────────────┐
 │    │            │              │
 ▼    ▼            ▼              ▼
allow deny      cancelled      expired
      │            │              │
      ▼            ▼              ▼
┌──────────┐ ┌──────────┐ ┌──────────┐
│ allowed  │ │ denied   │ │cancelled │
└──────────┘ └──────────┘ └──────────┘

All resolutions → PermissionRegistry.Resolve() → publish permission.resolved
```

---

## 9. Scope Matrix

| 场景 | 预期 |
|------|------|
| 单 Session 单请求允许 | 只执行一次 |
| 单 Session 拒绝 | 不执行命令 |
| 重复允许 | 第二次 already-resolved |
| 允许和拒绝并发 | 仅一个成功 |
| 两个 Session 同时请求 | 不串线 |
| 两个 Project 同时请求 | 不串线 |
| 微信回复旧按钮 | expired |
| 文字 "允许" 有多个请求 | 拒绝，要求明确选择 |
| `/stop` | pending → cancelled |
| `/new` | 旧 Turn pending → cancelled |
| daemon 重启 | 所有 pending → expired |
| Agent 进程死亡 | pending → cancelled |
| display details 已过期 | 不再返回 |
| 非授权 attachment 请求详情 | 拒绝 |
| allow_all | 当前 Session 自动审批 |

---

## 10. Minimal Implementation Points (Phase 2B-3B3)

1. `PermissionRegistry` — new `core/permission_registry.go`
2. `PermissionCoordinator` — new `core/permission_coordinator.go`
3. `engine.go:4961` — publish `permission.requested`, register in registry
4. `engine.go:5032` — publish `permission.resolved`
5. `engine.go:4968` — publish `permission.resolved(allow_all)`
6. `engine.go:3830` — cancel by turn on cleanup
7. `turn_instrumentation.go` — new methods: `PermissionRequested()`, `PermissionResolved()`
