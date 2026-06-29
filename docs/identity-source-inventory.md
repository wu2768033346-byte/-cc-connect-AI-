# Identity Source Inventory — cc-connect v1.3.4

> Date: 2026-06-22
> Branch: feature/session-event-hub
> Purpose: Exhaustive catalog of all identity-bearing types, their creation, mutation, and persistence.

---

## 1. Project Identity

### 1.1 Config Definition

| Aspect | Value |
|--------|-------|
| Type | `config.ProjectConfig` |
| File | `config/config.go:463` |
| Key field | `Name string` (TOML `name = "qlib-etf"`) |
| Source | `[[projects]]` array in `config.toml` |
| Uniqueness | **Not enforced by type system** — array index distinguishes entries; `Name` is user-chosen |
| Rename support | **None** — `Name` is a free-text label; renaming in config.toml creates a new logical project from the daemon's perspective |

### 1.2 Engine Reference

| Aspect | Value |
|--------|-------|
| Type | `Engine.name string` |
| File | `core/engine.go:188` |
| Set at | `core.NewEngine(name, ...)` called from `cmd/cc-connect/main.go:347` |
| Usage | Logging prefix, CC_PROJECT env var, session file naming |
| Session file path | `core/projectstate.go` — derived from `e.name` |

### 1.3 Project Identity for Gateway

**Recommendation**: `ProjectKey = Engine.name` (the config `name` field).

Rationale:
- It is the only project-scoped identifier in the codebase
- No separate project UUID exists
- Session files are already keyed by it
- Renaming is a rare administrative action that effectively creates a new project scope

Risk: If a user renames a project in config.toml, all existing subscriptions would need re-resolution. Mitigated by the fact that daemon restart is required for config changes.

---

## 2. Session Identity (cc-connect Local Session)

### 2.1 Type

| Aspect | Value |
|--------|-------|
| Type | `core.Session` |
| File | `core/session.go:20` |
| ID type | `string` — `"s1"`, `"s2"`, ... |
| ID generation | `SessionManager.nextID()` → `sm.counter++` → `fmt.Sprintf("s%d", sm.counter)` |
| Counter | `int64`, persisted in `sessionSnapshot.Counter` |
| Created at | `NewSession(userKey, name)` → `SessionManager.createLocked()` |
| Active tracking | `SessionManager.activeSession[userKey] = sessionID` |

### 2.2 Fields

```go
type Session struct {
    ID                  string         // "s1", "s2", ... (internal, stable)
    Name                string         // "default", "work", user-chosen
    AgentSessionID      string         // Claude Code's session ID (may be empty)
    AgentType           string         // "claudecode", "codex", etc.
    PastAgentSessionIDs []string       // historical AgentSessionIDs
    ActiveProvider      string         // last chosen provider
    History             []HistoryEntry // user/assistant turns
    CreatedAt           time.Time
    UpdatedAt           time.Time
    LastUserActivity    time.Time
    mu                  sync.Mutex
    busy                bool           // locked during active turn
}
```

### 2.3 SessionManager

| Aspect | Value |
|--------|-------|
| Type | `core.SessionManager` |
| File | `core/session.go:282` |
| Persistence | JSON file at `sessionStorePath` (e.g., `~/.cc-connect/sessions/qlib-etf_ws_xxxxxxxx.json`) |
| Load | `NewSessionManager(storePath)` → `sm.load()` on construction |
| Save | `sm.saveLocked()` — called after every mutation |
| User key | `sessionKey` string (platform-specific, e.g., `"weixin:dm:user123"`) |

### 2.4 Session Lifecycle Commands

| Command | Code Location | Behavior |
|---------|--------------|----------|
| `/new` | `core/engine.go:6272` `cmdNew()` | Clears AgentSessionID+History on old session, creates new named session, sets as active |
| `/list` | `core/engine.go:6347` `cmdList()` | Lists `sessions.ListSessions(userKey)` |
| `/switch` | `core/engine.go:6416` `cmdSwitch()` | `sessions.SwitchSession(userKey, target)` changes active |
| `/stop` | `core/engine.go:9439` | Stops agent process, clears AgentSessionID+History, creates new session |
| `/delete` | `core/engine.go:6472` | `sessions.DeleteByID(id)` |

### 2.5 Idle Rotation

| Aspect | Value |
|--------|-------|
| Config | `reset_on_idle_mins` (default 30) |
| Code | `core/engine.go:2760` `checkAndResetIdleSession()` |
| Behavior | Creates new session via `sessions.NewSession()`, old session preserved in `/list` |
| Trigger | Next message after `LastUserActivity + resetOnIdle` |

### 2.6 Session.ID as Canonical SessionID

**Recommendation**: **Yes** — `Session.ID` (`"s1"`, `"s2"`) is the correct canonical SessionID for the Gateway.

Rationale:
- Stable: generated once, never changes
- Persisted: survives daemon restart
- Independent of AgentSessionID: exists before agent starts
- Independent of platform routing: not tied to sessionKey format
- One-to-one with cc-connect's internal session concept

Risk: `Session.ID` is scoped to a SessionManager (per-project). Must pair with ProjectKey for global uniqueness.

---

## 3. AgentSessionID

### 3.1 Type

| Aspect | Value |
|--------|-------|
| Type | `string` on `Session.AgentSessionID` |
| File | `core/session.go:23` |
| Source | Claude Code's `--session-id` (stderr parsing from agent process) |
| First set | Agent process emits Event with non-empty `SessionID` field → backfilled |

### 3.2 Backfill Locations

| Location | File:Line | Context |
|----------|-----------|---------|
| After `agent.StartSession()` | `core/engine.go:3779-3792` | On first agent response with new session ID |
| During event processing | `core/engine.go:4876-4890` | Event.SessionID != "" && session.AgentSessionID != event.SessionID |
| After turn completes | `core/engine.go:4975-4990` | `agentSession.CurrentSessionID()` |
| On resume failure | `core/engine.go:3723` | Clear stale AgentSessionID, try fresh |
| Relay path | `core/engine.go:12640+` | Similar fallback logic |

### 3.3 Clear Locations

| Trigger | Location |
|---------|----------|
| `/new` | `engine.go:6285` |
| `/dir` | `engine.go:7611,7681` |
| `/stop` | `engine.go:9477` |
| `/model` | `engine.go:11162` |
| `/mode` | `engine.go:11186` |
| `/provider` switch | `engine.go:10058` |
| `/provider` clear | `engine.go:9893` |
| `/reasoning` | `engine.go:9234` |
| Provider change (admin) | `engine.go:10044` |
| Session ID validation fail | `engine.go:3723` |

### 3.4 Key Properties

- **Can be empty**: valid state before first agent turn
- **Asynchronous**: set after agent process starts, not at session creation
- **Mutable**: cleared on many operations
- **Historical**: `PastAgentSessionIDs` preserves old values for `/list` filtering
- **Not a Gateway primary key**: too volatile, too Agent-specific

**Recommendation**: `AgentSessionID` must NOT be the canonical SessionID for Gateway. It is an Agent-provider-level implementation detail.

---

## 4. Platform Routing Identity

### 4.1 Session Key (sessionKey)

| Platform | Format | Example |
|----------|--------|---------|
| Weixin | `"weixin:dm:{peerUserID}"` | `"weixin:dm:user123"` |
| Feishu | `"feishu:{chatID}:{userID}"` | `"feishu:oc_xxx:ou_yyy"` |
| Telegram | `"telegram:{chatID}:{userID}"` | `"telegram:123:456"` |
| General format | `"{platform}:{chatID}:{userID}"` or `"{platform}:{chatID}:root:{rootID}"` |

### 4.2 Reply Context

| Platform | Type | Contents |
|----------|------|----------|
| Weixin | `*replyContext` | `peerUserID`, `contextToken` |
| Others | platform-specific opaque type | Varies |

Used exclusively to route replies — tells the platform WHERE to send the message. Does NOT identify WHICH session the message belongs to (that's `Session.ID`).

### 4.3 Message Struct

`core/message.go:169` — `SessionKey`, `Platform`, `UserID`, `UserName`, `ChannelKey`, `ReplyCtx`

### 4.4 InteractiveState Key

In single-workspace mode: `interactiveKey = sessionKey` (the platform routing key).
In multi-workspace mode: `workspaceDir + ":" + sessionKey`.

---

## 5. Turn Identity

### 5.1 Current Status

**No formal TurnID exists in cc-connect v1.3.4.**

The concept of a "turn" exists implicitly:
- Bounded by `processInteractiveMessageWith()` (`engine.go:3334`)
- Session locked via `Session.TryLock()` → `Session.Unlock()`
- Events from `AgentSession.Events()` processed until `Event.Done == true`
- Only ONE turn per session at a time (serialized by Session.busy flag)
- `interactiveState.lastCompletedUserMessageTimeMs` tracks when last turn completed
- `interactiveState.currentTurnUserMessageTimeMs` tracks current in-flight turn

### 5.2 Turn Boundaries

| Event | Turn state |
|-------|-----------|
| User message accepted | Turn implicitly starts |
| First agent event received | Turn is "running" |
| `EventPermissionRequest` | Turn is "waiting_permission" |
| `EventResult` (Done=true) | Turn "completed" |
| `/stop` | Turn "cancelled" |
| Agent process error/dies | Turn "failed" |

### 5.3 TurnID Generation Recommendation

Generate a TurnID at the point where `processInteractiveMessageWith` begins processing (after `drainEvents` and before `Send`). Use a UUID or a counter. The SessionEventHub would use this TurnID to bind all events within a turn.

---

## 6. PermissionRequest Identity

### 6.1 Current State

- `Event.RequestID` — set by the agent (Claude Code stdio protocol), unique per request
- `pendingPermission` struct in `interactiveState` — at most one per session
- Resolved via `AgentSession.RespondPermission(requestID, result)`
- Inline buttons carry `"perm:req-123:allow"` / `"perm:req-123:deny"` format

### 6.2 Future Gateway Need

A `PermissionRequestID` must be:
- Bound to `ProjectKey + SessionID + TurnID`
- Resolvable from any frontend (Weixin button, Warp command)
- Resolvable exactly once (idempotent resolution)

---

## 7. Configuration and Lifecycle Summary

| Identity | Created By | Persisted | Survives Restart |
|----------|-----------|-----------|-----------------|
| ProjectKey (`Engine.name`) | `config.toml` → `NewEngine()` | config.toml | Yes |
| Session.ID (`"s1"`) | `SessionManager.nextID()` | sessions JSON | Yes |
| Session.Name | User `/new <name>` | sessions JSON | Yes |
| AgentSessionID | Agent process → Event.SessionID | sessions JSON | Yes |
| PastAgentSessionIDs | On AgentSessionID change | sessions JSON | Yes |
| ActiveProvider | `/provider switch` | sessions JSON | Yes |
| sessionKey | Platform message parsing | Not persisted (derived) | No (re-derived) |
| replyCtx | Platform message handling | Not persisted (in-memory) | No |
| interactiveState | `ensureInteractiveStateForQueueing()` | Not persisted | No |
| pendingPermission | Permission request event | Not persisted | No |
| TurnID | **N/A (does not exist)** | — | — |
| Frontend Attachment | **N/A (does not exist)** | — | — |
