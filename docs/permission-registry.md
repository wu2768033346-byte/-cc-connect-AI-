# Permission Registry — Implementation Reference

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/permission-registry
> Package: `github.com/chenhg5/cc-connect/core/permission`

## 1. Package Structure

```
core/permission/
├── types.go       # Status, Decision, ResolutionClaim, CoreRecord, DisplayDetails
├── errors.go      # 12 sentinel errors
├── registry.go    # PermissionRegistry with two-phase resolution
├── details.go     # DetailsStore (separate from registry)
├── registry_test.go  # 45 tests
└── details_test.go   # 6 tests
```

## 2. Status State Machine

```
Register() → Pending
              │
              ├─ BeginResolve() → Resolving
              │                    │
              │                    ├─ CommitResolveWithDecision() → Allowed / Denied / AllowAll
              │                    └─ FailResolve() → Failed
              │
              ├─ CancelByTurn/Session() → Cancelled
              └─ ExpireDue() → Expired
```

## 3. Two-Phase Resolution

```
1. BeginResolve(id, session) → ResolutionClaim{PermissionID, ClaimToken}
   Atomically: Pending → Resolving
   Returns ErrAlreadyResolving on concurrent calls

2a. CommitResolveWithDecision(claim, decision, source) → Allowed/Denied/AllowAll
    Validates: Status==Resolving, correct session

2b. FailResolve(claim, failureClass) → Failed
    Validates: Status==Resolving, correct session
```

## 4. Why Not sync.Once

`sync.Once` prevents double function invocation but cannot express:
- Pending → Resolving → Commit vs Fail (3 states)
- Expiry at the Pending stage
- Cancellation at the Pending stage
- Inspection of current status after resolution
- Differentiation between "resolved via allow" and "resolved via deny"

Therefore: `sync.Mutex` + explicit state machine.

## 5. Process-Scoped Design

A single PermissionRegistry instance can serve multiple Engine instances:
- Each record carries `SessionIdentity{Project, Session}` for isolation
- `BeginResolve` validates `expectedSession` against record
- `CancelBySession`/`CancelByTurn` enforce session scope
- `ListPending` filters by session
- Different projects' records coexist safely

## 6. DisplayDetails Separation

- `PermissionRegistry.CoreRecord`: safe for Hub events (no command text)
- `DetailsStore.PermissionDisplayDetails`: on-demand, session-scoped access
- `ListPending` does NOT return details
- Details deleted after terminal resolution
