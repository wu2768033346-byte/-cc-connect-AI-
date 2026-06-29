# SessionEventHub — Source Code Discovery

> Date: 2026-06-22
> Baseline: v1.3.4 (commit `27c1de8f`)

## 1. Key File Locations

| Concern | Path | Notes |
|---------|------|-------|
| Engine struct | `core/engine.go:187` | Central orchestrator |
| Platform interface | `core/interfaces.go:10` | Start/Reply/Send/Stop |
| Agent interface | `core/interfaces.go:381` | StartSession/ListSessions/Stop |
| AgentSession interface | `core/interfaces.go:393` | Send/RespondPermission/Events/Close |
| Event struct | `core/message.go:233` | Agent output event (text, tool_use, tool_result, etc.) |
| EventType enum | `core/message.go:208` | text, tool_use, tool_result, result, error, permission_request, thinking |
| Session struct | `core/session.go:20` | One conversation between user and agent |
| SessionManager | `core/session.go:282` | Multi-user session persistence |
| Message struct | `core/message.go:169` | Unified incoming message |
| MessageHandler | `core/interfaces.go:379` | `func(p Platform, msg *Message)` |
| Observer/observer.go | `core/observer.go` | File-based JSONL tailing (not an event hub) |
| CLAUDE.md | root | Architecture rules, dependency direction |

## 2. Event Flow (Agent → Platform)

```
Platform.ReceiveMessage()
  → Engine.handleMessage(msg)
    → SessionManager.GetOrCreateActive()
    → Agent.StartSession() or reuse
    → AgentSession.Send(prompt)         // sends to agent process
    → drainEvents(AgentSession.Events()) // drain stale events
    → AgentSession.Send()
    → processAgentEvents()              // main event loop
      → for event := range AgentSession.Events()
        → switch event.Type:
          EventText              → build text buffer, streaming
          EventToolUse           → log tool start
          EventToolResult        → log tool result
          EventResult            → final reply to Platform.Reply()
          EventError             → error reply
          EventPermissionRequest → inline buttons via Platform
          EventThinking          → suppress/discard
    → Platform.Reply(ctx, replyCtx, content)
```

## 3. Platform Output Abstraction

Platforms implement `Platform` interface with:
- `Reply(ctx, replyCtx, content)` — send final text reply
- `Send(ctx, replyCtx, content)` — send without history recording

Optional capability interfaces:
- `CardSender` — rich cards
- `InlineButtonSender` — inline keyboard buttons
- `TypingIndicator` — typing start/stop

All platform output goes through these interface methods. No event broadcasting to other components.

## 4. Session / Project Identification

- **Project**: identified by `Engine.name` (from config `[[projects]].name`)
- **Session**: `Session.ID` is internal (e.g. "s1", "s2")
- **SessionKey**: `{platform}:{chatID}:{userID}` format, parsed by `ParseSessionKey()`
- **AgentSessionID**: external agent-managed session ID (e.g. Claude Code's session ID)
- **userKey**: the `SessionKey` used as map key in SessionManager

## 5. Concurrency Patterns

- `sync.Mutex`/`sync.RWMutex` for shared state
- `context.Context` for cancellation propagation
- Channels with clear ownership (agent-side Events channel)
- `sync.Once` for one-time teardown (permission resolution)
- `drainEvents()` helper to safely drain channel before send

## 6. Recommended Placement

**Package**: `core/` — as `core/session_event_hub.go`

**Rationale**:
- `core/` is the nucleus where all interfaces live
- Hub is a cross-cutting concern, like `SessionManager`
- Both platforms and agents will eventually use it
- Follows the same pattern as `observer.go` (which is in core/)
- No imports from `agent/` or `platform/` needed

## 7. Future Integration Points (Phase 2+)

These are identified for future work — NOT modified in Phase 1:

1. **Engine.processAgentEvents()** — where agent events are emitted; could `Publish()` each event
2. **Engine.handlePermissionRequest()** — permission events are critical; could publish `permission.requested`
3. **Engine.handleMessage()** — turn boundary; could publish `turn.started`
4. **Platform.Start()** — platform lifecycle events

## 8. Scope Exclusion (Phase 1)

These call chains will NOT be modified:
- Agent process lifecycle (agent/*)
- Platform message receiving (platform/*)
- Engine event processing (engine.go:processAgentEvents)
- Session persistence (session.go)
- Bridge/WebSocket (bridge.go)
- Management API (management.go)
- Production config loading
- Any cmd/ or daemon/ code
