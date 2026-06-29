# Engine Permission Adapters

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/engine-permission-adapters

## 1. AgentSession → PermissionResponder

File: `core/agent_permission_responder.go`

```go
NewAgentSessionPermissionResponder(session) → *AgentSessionPermissionResponder
```

Maps:
- DecisionAllow → Behavior "allow"
- DecisionDeny → Behavior "deny"
- DecisionAllowAll → Behavior "allow" (Agent only accepts allow/deny)
- Unknown decisions → error (no Agent call)

## 2. SessionEventHub → PermissionEventPublisher

File: `core/permission_event_publisher.go`

```go
NewHubPermissionPublisher(hub) → *HubPermissionPublisher
```

Published events: `permission.requested` + `permission.resolved`
Payloads: metadata only — no command text, tool args, file paths, tokens.

## 3. Agent API Findings

| Property | Value |
|----------|-------|
| Method | `AgentSession.RespondPermission(requestID string, result PermissionResult) error` |
| Behavior values | "allow" or "deny" only |
| Native allow_all | **No** — not supported by Agent API |
| Context | Not in signature (wrapped with context check in adapter) |
| File | `core/interfaces.go:397` |

## 4. allow_all Mapping

```
User DecisionAllowAll → Coordinator maps to DecisionAllow → Adapter sends Behavior "allow"
Registry records DecisionAllowAll / StatusAllowAll
```

## 5. Publisher Failure Contract

Structured outcomes:
- `RegisterOutcome{Registered, EventPublished, PublishErr}`
- `ResolveOutcome{ResponderCalled, Resolved, EventPublished, PublishErr}`
- `OperationCommitted()` returns true when core operation succeeded
- `errors.As(err, &ErrPublisherFailed)` for observation failures
