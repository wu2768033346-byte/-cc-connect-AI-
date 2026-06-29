# SessionManager Catalog Adapter

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/session-catalog-adapter
> Package: `github.com/chenhg5/cc-connect/core`

## 1. Purpose

`SessionManagerCatalogAdapter` implements `identity.SessionCatalog` using a real `SessionManager`. It provides project-scoped, thread-safe read-only access to session existence without copying, caching, or modifying session state.

## 2. Dependency Direction

```
core ──→ core/identity   ✓ (core imports identity types)
core/identity ⊅ core     ✓ (identity does NOT import core or SessionManager)
```

No circular dependency. The adapter lives in `core/` because it bridges two core-layer components (`SessionManager` and `identity.SessionCatalog`).

## 3. API

```go
func NewSessionManagerCatalogAdapter(project identity.ProjectKey, sessions *SessionManager) (*SessionManagerCatalogAdapter, error)

func (a *SessionManagerCatalogAdapter) ProjectExists(project identity.ProjectKey) bool

func (a *SessionManagerCatalogAdapter) SessionExists(identity identity.SessionIdentity) bool
```

## 4. Implementation Details

### ProjectExists
- Returns `true` iff `project == adapter.project` (case-sensitive).
- Empty ProjectKey always returns `false`.
- No work_dir comparison.

### SessionExists
- Returns `true` iff ALL of: (1) `identity.Project == adapter.project`, (2) `identity.Session` is non-empty, (3) `SessionManager.FindByID(string(identity.Session))` returns non-nil.
- Uses `SessionManager.FindByID` — an existing public method protected by `sm.mu.RLock()`.
- No AgentSessionID lookup.
- No userKey required.
- No session name matching.
- No caching — every call queries SessionManager live.

### Thread Safety
- `SessionManager.FindByID` uses `sync.RWMutex.RLock()` — safe for concurrent read access.
- Adapter methods are stateless reads; no internal mutation.

## 5. What Was NOT Modified

- `core/session.go` — **no new methods added.** `FindByID` already exists and is sufficient.
- `core/engine.go` — not touched.
- `core/identity/` — not touched.
- `cmd/` — not touched.

## 6. Limitations (by design)

- No session creation/deletion — adapter is read-only.
- No active session resolution — that's Engine/SessionManager's job.
- No AgentSessionID-based lookup — canonical SessionID only.
- No cross-project lookup — scoped to adapter's configured project.
- No caching — every call re-queries SessionManager.
- Attachments not persisted — daemon restart requires frontend re-attach (Phase 3).
