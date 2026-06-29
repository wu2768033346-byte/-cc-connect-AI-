# Engine Optional Integrations

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/engine-optional-integrations
> Package: `github.com/chenhg5/cc-connect/core`

## 1. Purpose

Add nil-safe, optional dependency injection to `Engine` for process-scoped shared components (`IdentityResolver` and `SessionEventHub`) without changing existing behavior, signatures, or call sites.

## 2. Design

### 2.1 Container Type

```go
type EngineIntegrations struct {
    IdentityResolver *identity.IdentityResolver // may be nil
    EventHub         *SessionEventHub           // may be nil
}
```

The zero value is fully valid: both fields nil, Engine operates identically to before this change.

### 2.2 Constructors

```go
// Original — preserved exactly for backwards compatibility
func NewEngine(name string, ag Agent, platforms []Platform, sessionStorePath string, lang Language) *Engine

// New — accepts optional integrations
func NewEngineWithIntegrations(name string, ag Agent, platforms []Platform, sessionStorePath string, lang Language, integrations EngineIntegrations) *Engine
```

`NewEngine` delegates to `NewEngineWithIntegrations` with `EngineIntegrations{}` (zero value).

### 2.3 Ownership Rules

| Component | Created By | Owned By | Closed By |
|-----------|-----------|----------|-----------|
| `SessionEventHub` | Composition root | Composition root | Composition root |
| `IdentityResolver` | Composition root | Composition root | Composition root |
| `Engine` | Composition root | Composition root | Composition root |

**Engine consumes integrations. Engine does not construct them. Engine does not close them.**

### 2.4 Multi-Engine Sharing

Multiple Engine instances can share the same Hub and Resolver:

```
Composition Root
├── SessionEventHub (shared)
├── IdentityResolver (shared)
├── Engine "proj-a" → integrations: {hub, resolver}
└── Engine "proj-b" → integrations: {hub, resolver}
```

ProjectKey isolation is enforced by the Resolver's SessionCatalog, not by Engine separation.

## 3. What Was NOT Done

- `cmd/cc-connect/main.go` — not modified
- No events published to Hub
- No Resolver methods called
- No TurnID generated
- No goroutines started by integrations
- Engine.Stop() does not close Hub or Resolver
- No new public getters

## 4. File Changes

| File | Change |
|------|--------|
| `core/engine.go` | Added `EngineIntegrations` type, `integrations` field, `NewEngineWithIntegrations` constructor, `identity` import |
| `core/engine_integrations_test.go` | 17 tests: compatibility, injection, lifecycle, sharing, nil-safety |
| `cmd/cc-connect/main.go` | **Unchanged** |
