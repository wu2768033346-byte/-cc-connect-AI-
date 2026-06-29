# Identity Core Design — Package Reference

> Version: 1.0
> Date: 2026-06-22
> Package: `github.com/chenhg5/cc-connect/core/identity`
> Branch: feature/identity-core

## 1. Package Structure

```
core/identity/
├── types.go          # Canonical identity types
├── project.go        # ProjectKey validation
├── turn.go           # TurnID generator (crypto + deterministic)
├── permission.go     # PermissionIdentity constructor
├── attachment.go     # AttachmentRegistry + SessionCatalog interface
├── resolver.go       # IdentityResolver
└── identity_test.go  # 48 tests
```

## 2. Type Reference

### 2.1 Identity Types

| Type | Underlying | Description | Empty Allowed |
|------|-----------|-------------|---------------|
| `ProjectKey` | `string` | Stable project identifier | No |
| `SessionID` | `string` | Local session ID ("s1", "s2") | No |
| `SessionIdentity` | `struct{Project, Session}` | Unique session reference | No |
| `AgentSessionID` | `string` | Provider-level session ID | Yes |
| `TurnID` | `string` | Crypto-random turn identifier | No |
| `AttachmentID` | `string` | Crypto-random attachment identifier | No |
| `PermissionRequestID` | `string` | Opaque permission request ID | No |

### 2.2 Frontend Types

| Type | Fields | Notes |
|------|--------|-------|
| `FrontendKind` | `string` enum | weixin, warp, web-admin, bridge |
| `FrontendRef` | Kind, InstanceID, RouteKey, Label | No secrets; RouteKey is opaque |
| `Attachment` | ID, Session, Frontend, CreatedAt | Immutable after creation |

### 2.3 Permission Types

| Type | Fields | Notes |
|------|--------|-------|
| `PermissionIdentity` | ID, Session, Turn, AgentRequestID | Struct, not string |
| `NewPermissionIdentity()` | returns `(PermissionIdentity, error)` | Crypto-random ID |
| `NewPermissionIdentityDeterministic()` | + seq parameter | For testing |

## 3. Interfaces

### 3.1 TurnIDGenerator

```go
type TurnIDGenerator interface {
    NewTurnID() (TurnID, error)
}
```

Implementations:
- `NewCryptoGenerator()` — crypto/rand 128-bit
- `NewDeterministicGenerator()` — sequential, for testing

### 3.2 SessionCatalog

```go
type SessionCatalog interface {
    ProjectExists(project ProjectKey) bool
    SessionExists(identity SessionIdentity) bool
}
```

Implemented by `fakeCatalog` in tests. Production adapter (SessionManager wrapper) will be built in Phase 2B-2.

### 3.3 IdentityResolver

```go
type IdentityResolver struct { ... }

func NewIdentityResolver(catalog SessionCatalog) *IdentityResolver
func (r *IdentityResolver) ValidateProject(project ProjectKey) error
func (r *IdentityResolver) ResolveSession(identity SessionIdentity) (SessionIdentity, error)
func (r *IdentityResolver) AttachFrontend(identity SessionIdentity, frontend FrontendRef) (Attachment, error)
func (r *IdentityResolver) DetachFrontend(attachmentID AttachmentID) error
func (r *IdentityResolver) ListAttachments(identity SessionIdentity) []Attachment
func (r *IdentityResolver) Close() error
```

### 3.4 AttachmentRegistry

```go
type AttachmentRegistry struct { ... }

func NewAttachmentRegistry(catalog SessionCatalog) *AttachmentRegistry
func (r *AttachmentRegistry) Attach(identity SessionIdentity, frontend FrontendRef) (Attachment, error)
func (r *AttachmentRegistry) Detach(id AttachmentID) error
func (r *AttachmentRegistry) ListAttachments(identity SessionIdentity) []Attachment
func (r *AttachmentRegistry) GetAttachment(id AttachmentID) *Attachment
func (r *AttachmentRegistry) Count() int
func (r *AttachmentRegistry) CountForSession(identity SessionIdentity) int
func (r *AttachmentRegistry) Close() error
```

## 4. Concurrency

All public methods on `AttachmentRegistry` and `IdentityResolver` are thread-safe. Protected by `sync.RWMutex`:
- `Attach`, `Detach`, `Close`: write lock
- `ListAttachments`, `GetAttachment`, `Count`, `CountForSession`: read lock

`TurnIDGenerator.NewTurnID()` is safe for concurrent use (crypto/rand is thread-safe).

## 5. Process-Scoped Architecture

- `IdentityResolver` is designed to be process-scoped: one instance can serve multiple Engine instances.
- `ProjectKey` isolation is enforced by the `SessionCatalog`.
- `SessionEventHub` (Phase 1) is also process-scoped; each Engine gets its own ProjectKey scope.
- Different Engine instances sharing the same Resolver will not see each other's sessions if the catalog enforces project isolation.

## 6. What Was Deliberately Excluded

| Feature | Reason |
|---------|--------|
| `ResolveActiveSession(route)` | Active session management belongs to Engine/SessionManager |
| `CreateSession()` | Session creation is SessionManager's responsibility |
| `SwitchSession()` | Session switching is SessionManager's responsibility |
| `DeleteSession()` | Session deletion is SessionManager's responsibility |
| `SendMessage()` | Message sending belongs to Platform |
| `ResolvePermission()` | Permission resolution belongs to AgentSession |
| `ReplyCtx any` in identity types | Reply context contains platform secrets |
| Input controller bits | Deferred to Phase 3 |
| Attachment persistence | In-memory only; re-attach after restart |
