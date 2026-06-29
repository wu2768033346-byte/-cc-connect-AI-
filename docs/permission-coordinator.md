# Permission Coordinator — Implementation Reference

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/permission-coordinator

## 1. Architecture

```
PermissionCoordinator
├── PermissionRegistry (shared, not owned)
├── DetailsStore (shared, not owned)
├── targetStore (private, in-memory)
└── PermissionEventPublisher (narrow interface)
```

## 2. Responder Abstraction

```go
type PermissionResponder interface {
    RespondPermission(ctx, agentRequestID, decision) error
}
```

- Narrowest possible interface
- Coordinator owns mapping from PermissionRequestID → responder
- Stored in private targetStore, not in CoreRecord or DetailsStore
- Responder is NEVER called from within Coordinator or Registry locks

## 3. Resolve Execution Order

```
1. BeginResolve(id, session) → claim         (atomically Pending→Resolving)
2. targetStore.get(id) → responder            (outside lock)
3. responder.RespondPermission(ctx, reqID, dec) (OUTSIDE ALL LOCKS)
4a. [success] CommitResolveWithDecision()     → Allowed/Denied/AllowAll
4b. [failure] FailResolve()                   → Failed
5. targetStore.delete(id)                     (cleanup)
6. details.Delete(id)                         (cleanup)
7. PublishPermissionResolved()                (event)
```

## 4. Register Registration Order

```
1. Registry.Register()        → rollback on failure: none (nothing created yet)
2. targetStore.put()          → rollback: targetStore.delete()
3. DetailsStore.Put()         → rollback: targetStore.delete()
4. PublishPermissionRequested → non-fatal: record stays valid
```

## 5. Ownership

| Component | Created By | Owned By | Closed By |
|-----------|-----------|----------|-----------|
| PermissionRegistry | Composition root | Composition root | Composition root |
| DetailsStore | Composition root | Composition root | Composition root |
| PermissionCoordinator | Composition root | Composition root | Composition root |
| targetStore | Coordinator | Coordinator | Coordinator.Close() |

Coordinator.Close() clears target references. Does NOT close Registry or DetailsStore.

## 6. Concurrency

- `targetStore`: sync.RWMutex
- `PermissionCoordinator`: sync.Mutex (closed flag only)
- Registry handles its own concurrency
- Responder called outside all coordinator/registry locks
- 100 concurrent Resolve → exactly 1 responder call
