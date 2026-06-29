# Minimal Turn Event Instrumentation

> Version: 1.0
> Date: 2026-06-22
> Branch: feature/minimal-turn-events

## 1. Purpose

Publish `turn.started`, `error`, and `turn.completed` events to the SessionEventHub at the minimal correct positions in the Engine's event processing loop. Zero impact when integrations are not provided.

## 2. Files

| File | Change |
|------|--------|
| `core/turn_instrumentation.go` | New: `turnInstrumentation` helper, payload types |
| `core/engine.go` | Modified: `EngineIntegrations.TurnIDGenerator` field, `beginTurnInstrumentation`, wired into `processInteractiveMessageWith` and `processInteractiveEvents` |
| `core/engine_test.go` | Modified: 25 call sites updated with `nil` turnInstrumentation arg |
| `core/turn_instrumentation_test.go` | New: 13 tests |
| `cmd/cc-connect/main.go` | **Unchanged** |

## 3. Event Positions

### turn.started
In `processInteractiveMessageWith`, after:
- Session lock held
- History saved
- Agent session confirmed non-nil
- Right before `processInteractiveEvents` call

### error
At each failure return in `processInteractiveEvents`:
- `stopCh` — silent (no error, just cancelled)
- `pendingSend` error → `agent_send_failed`
- `idleCh` → `agent_event_failed`
- `turnDeadlineCh` → `agent_terminated`
- `e.ctx.Done()` → `context_cancelled`

### turn.completed
Via deferred function in `processInteractiveEvents`. Exactly once per turn via `sync.Once`. Outcome set to completed/failed/cancelled.

## 4. Exactly-Once Guarantee

`turnInstrumentation.once sync.Once` ensures `turn.completed` is published at most once. The deferred function at the top of `processInteractiveEvents` ensures it fires on every exit path.

## 5. Error vs Cancel

- **cancelled** (stopCh, turnDeadlineCh graceful, ctx.Done): `turn.completed(outcome=cancelled)`. No error event.
- **failed** (send error, idle timeout): `error` + `turn.completed(outcome=failed)`.

## 6. Instrumentation Failure Is Non-Fatal

- Resolver failure → log warning, agent continues, no events
- TurnID generation failure → log warning, agent continues, no events
- Hub Publish failure → log warning, agent continues, events skipped
- started publish failure → instrumentation disabled for rest of turn

## 7. Payload Contents

- `TurnStartedPayload`: `StartedAt time.Time` only
- `TurnErrorPayload`: `Class` + `Stage` strings only — no raw error text
- `TurnCompletedPayload`: `Outcome` + `DurationMS` only
- No user messages, commands, file paths, tokens, or reply contexts

## 8. Identity Resolution

Uses `identity.IdentityResolver.ResolveSession()` with `SessionIdentity{Project: e.name, Session: session.ID}`. Canonical identity is used for all Hub events.
