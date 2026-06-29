# Identity Mapping Design — Session Gateway

> Version: 1.1 (revised Phase 2B-1)
> Date: 2026-06-22
> Branch: feature/identity-core
> Status: Phase 2B-1 implementation — identity types implemented, design contradictions resolved

## 1. Canonical Identity Model

### 1.1 Type Definitions

```go
// ProjectKey is a stable project identifier.
// Currently equivalent to config [[projects]].name.
// Opaque to prevent accidental use as a path or display string.
type ProjectKey string

// SessionID is the canonical session identifier.
// Maps 1:1 to core.Session.ID ("s1", "s2", ...).
// Scoped to a ProjectKey for global uniqueness.
type SessionID string

// AgentSessionID is the provider/agent-level session identifier.
// Mutable, asynchronous, may be empty. NOT a Gateway primary key.
type AgentSessionID string

// TurnID identifies a single user→agent→response lifecycle.
// Generated at turn start. All Hub events within the turn share this ID.
type TurnID string

// AttachmentID identifies a frontend attached to a session.
type AttachmentID string

// PermissionRequestID is an opaque identifier for a single permission request.
// Generated via crypto/rand. NOT a parsed string.
type PermissionRequestID string

// PermissionIdentity uniquely identifies a permission request using a struct,
// not string parsing. AgentRequestID preserves the agent-provided request ID.
type PermissionIdentity struct {
    ID             PermissionRequestID
    Session        SessionIdentity
    Turn           TurnID
    AgentRequestID string
}
```

### 1.2 Identity Hierarchy

```
ProjectKey (e.g., "qlib-etf")
└── SessionID (e.g., "s3")
    ├── AgentSessionID (e.g., "abc123-def456", may be empty)
    ├── TurnID (e.g., "turn-001", sequential per session)
    │   ├── PermissionRequestID (agent-provided RequestID, scoped to turn)
    │   └── ... events ...
    ├── Attachment[] (frontends: weixin, warp, web-admin)
    │   ├── AttachmentID = "att-1", Kind = "weixin"
    │   └── AttachmentID = "att-2", Kind = "warp"
    └── SessionEventHub.Subscription[] (one per attachment)
```

---

## 2. Component Architecture

### 2.1 Separation of Concerns

```
┌────────────────────┐     ┌─────────────────────┐
│  IdentityResolver  │────→│  SessionEventHub    │
│                    │     │                     │
│  ResolveProject()  │     │  Publish(project,    │
│  ResolveSession()  │     │          session,    │
│  AttachFrontend()  │     │          event)      │
│  DetachFrontend()  │     │                     │
└────────┬───────────┘     └──────────┬──────────┘
         │                            │
         │ canonical identity         │ events by ProjectKey+SessionID
         │                            │
┌────────┴───────────────────────────┴──────────┐
│                  Engine                        │
│  - Owns IdentityResolver                      │
│  - Owns SessionEventHub                       │
│  - Pushes events at turn boundaries           │
│  - Routes platform messages to resolver       │
└───────────────────────────────────────────────┘
```

**Rule**: `SessionEventHub` only distributes events by already-resolved `ProjectKey + SessionID`.  
**Rule**: `IdentityResolver` maps external routing identities to canonical identities.  
**Rule**: Neither component knows about Weixin, Warp, WebSocket, or any specific frontend.

### 2.2 Core Interface

```go
// IdentityResolver maps platform routing identities to canonical identities
// and manages frontend attachments to sessions.
type IdentityResolver interface {
    // ResolveProject returns the ProjectKey for a configured project name.
    ResolveProject(projectName string) (ProjectKey, error)

    // ResolveSession returns the SessionIdentity for a specific local session ID.
    ResolveSession(project ProjectKey, localID string) (SessionIdentity, error)

    // ResolveActiveSession returns the currently active session for a route.
    ResolveActiveSession(project ProjectKey, route RouteIdentity) (SessionIdentity, error)

    // AttachFrontend registers a frontend as attached to a session.
    // Returns an Attachment with a unique ID.
    AttachFrontend(session SessionIdentity, frontend FrontendIdentity) (Attachment, error)

    // DetachFrontend removes a frontend attachment.
    DetachFrontend(attachmentID AttachmentID) error

    // ListAttachments returns all frontends attached to a session.
    ListAttachments(session SessionIdentity) []Attachment
}

// RouteIdentity carries the minimum platform-level routing information
// needed to identify where to send replies. It MUST NOT contain platform
// secrets (tokens, context tokens, API keys, user IDs).
// The actual reply context (e.g., Weixin context_token) is held by the
// platform layer, not by identity types.
type RouteIdentity struct {
    Platform  string // "weixin", "warp", "bridge"
    ChannelID string // platform-internal channel identifier
}

// FrontendRef identifies a frontend without carrying platform secrets.
// RouteKey is an opaque platform-level routing reference.
type FrontendRef struct {
    Kind       FrontendKind // "weixin", "warp", "web-admin", "bridge"
    InstanceID string       // unique instance identifier within the Kind
    RouteKey   string       // opaque platform routing reference (no secrets)
    Label      string       // human-readable label (optional)
}

// SessionIdentity is the resolved canonical identity for a session.
type SessionIdentity struct {
    Project   ProjectKey
    SessionID SessionID
}

// Attachment represents a frontend bound to a session.
type Attachment struct {
    ID        AttachmentID
    Project   ProjectKey
    SessionID SessionID
    Frontend  FrontendIdentity
    CreatedAt time.Time
}
```

### 2.3 Why Not Combine IdentityResolver with SessionEventHub?

- **Single responsibility**: Hub = event distribution; Resolver = identity mapping
- **Testability**: Each can be tested with simple stubs
- **Replaceability**: Resolver can be swapped (e.g., for testing) without touching Hub
- **Scope**: Hub operates on resolved identities only; Resolver handles the messy platform specifics

---

## 3. State Machines

### 3.1 Session State Machine

```
                    ┌─────────┐
                    │ created │  ← sessions.NewSession()
                    └────┬────┘
                         │ first message received
                         ▼
                    ┌─────────┐
              ┌────→│  idle   │←──────────────────┐
              │     └────┬────┘                    │
              │          │ user message            │
              │          ▼                         │
              │     ┌─────────┐                   │
              │     │ running │  turn active       │
              │     └────┬────┘                    │
              │          │                         │
              │     ┌────┴────┐                   │
              │     ▼         ▼                   │
              │ ┌────────┐ ┌────────┐             │
              │ │completed│ │ error  │─────────────┤
              │ └────┬───┘ └────┬───┘  (back to   │
              │      │          │        idle)     │
              │      └────┬─────┘                 │
              │           │ turn done → idle       │
              │           ▼                        │
              │      ┌────────┐                   │
              └──────│  idle  │  (loop)           │
                     └────┬───┘                   │
                          │                       │
                          │ /new, /stop,          │
                          │ idle rotation         │
                          ▼                       │
                     ┌──────────┐                │
                     │ inactive │  preserved in   │
                     └──────────┘  /list, not     │
                                   deleted        │
```

**Sources**: `engine.go:processInteractiveMessageWith`, `cmdNew`, `cmdStop`, `checkAndResetIdleSession`

**Key properties**:
- Only ONE turn per session at a time. Engine serializes via `Session.TryLock()`.
- After `/new`, `/stop`, or idle rotation: old session becomes **inactive** but is preserved in `/list` with its history intact. It is NOT permanently closed or deleted.
- A new session is created and set as active. The old session can be re-activated via `/switch`.

### 3.2 Turn State Machine

```
     user message
          │
          ▼
     ┌─────────┐
     │ created │  TurnID generated
     └────┬────┘
          │ agent.Send(prompt)
          ▼
     ┌─────────┐
     │ running │  agent events streaming
     └────┬────┘
          │
     ┌────┼────────────┐
     │    │            │
     ▼    ▼            ▼
┌────────┐ ┌────────────────────┐ ┌────────┐
│completed│ │waiting_permission  │ │ error  │
└────────┘ │                    │ └────────┘
           │ permission allowed  │
           │        │           │
           │        ▼           │
           │   ┌─────────┐     │
           │   │ running │─────┘
           │   └─────────┘  (back to event loop)
           │
           │ permission denied
           │        │
           │        ▼
           │   ┌──────────┐
           │   │cancelled │
           │   └──────────┘
           │
           │ /stop
           │   │
           │   ▼
           │ ┌──────────┐
           │ │cancelled │
           │ └──────────┘
           ▼
      turn.completed event → Hub
```

### 3.3 /stop Semantics

`/stop` affects the current TURN (stops agent process), then creates a NEW session.
- Old session: AgentSessionID cleared, History cleared, session preserved in /list but inactive
- New session: Created automatically, becomes active
- Turn: Cancelled immediately

---

## 4. Canonical Answers to Architecture Questions

### Q1: How should Warp enter the same session?

**Answer: A — Attach by SessionID.**

| Option | Feasibility | Reason |
|--------|-----------|--------|
| A. Attach by SessionID | **✓ RECOMMENDED** | SessionID is stable, persists across restarts, exists before AgentSessionID |
| B. Attach by AgentSessionID | ✗ | AgentSessionID is empty at session start, async, and cleared on many operations |
| C. Attach by platform session key | ✗ | Ties to Weixin's routing format; Warp has no Weixin user ID |
| D. Attach by work_dir | ✗ | Multiple projects can share a work_dir; `work_dir` != project identity |

**Flow**:
1. Warp connects via Bridge/Gateway → provides `ProjectKey` + optionally `SessionID`
2. If `SessionID` provided → Resolver attaches to that session
3. If `SessionID` not provided → Resolver creates new session, returns `SessionID`
4. Weixin's existing session can be discovered and Warp attached to it

### Q2: Where do Weixin and Warp converge on the same canonical SessionID?

**Minimal convergence point**: `Engine.processInteractiveMessageWith()` → `session` parameter is already a `*Session`. The Engine always resolves the active session from `SessionManager` before processing. Both Weixin (via `handleMessage` → `commandContext` → `sessions.GetOrCreateActive(sessionKey)`) and a future Bridge/Warp handler must resolve to the SAME `*Session`.

**What's needed**: The `IdentityResolver.AttachFrontend()` call must map a Warp connection to an existing session. The simplest approach:
- Warp requests `GET /gateway/sessions?project=qlib-etf` → lists SessionIDs
- Warp requests `POST /gateway/sessions/{id}/attach` → registers attachment, starts Hub subscription
- Weixin is auto-attached when its platform starts (existing behavior, just formalized)

### Q3: Can one Weixin user have multiple Warp clients?

**Design decision**: Yes — multiple read-only attachments allowed. Input arbitration is deferred to Phase 3.

- **Multiple read-only attachments**: Allowed. Each gets a Hub subscription. No input capability distinction in Phase 2.
- **Input arbitration**: NOT in Phase 2. All frontends are treated uniformly as read-only subscribers. The existing production Weixin input path is unchanged.
- **Phase 3 scope**: Controller lease, input priority, concurrent input conflict resolution.

Current Phase 2B-1: all attachments are equal read-only references. No input controller bits.

### Q4: What happens when AgentSessionID hasn't returned yet?

Gateway works with SessionID alone:
1. Session is created → `SessionID = "s3"` immediately
2. Hub subscription established on `(ProjectKey, SessionID)` immediately
3. Agent starts → AgentSessionID backfilled later
4. Hub events carry both `SessionID` and `AgentSessionID` (when available)

**No waiting required.** SessionID is assigned at session creation, before agent start.

### Q5: How does daemon restart recovery work?

| Mapping | Source | Recovery |
|---------|--------|----------|
| ProjectKey → config | `config.toml` | Reloaded on restart |
| SessionID → Session | `sessions/*.json` | `SessionManager.load()` |
| SessionID → AgentSessionID | sessions JSON | Restored from `Session.AgentSessionID` |
| SessionID → Attachments | **NOT persisted (Phase 2)** | Frontends must re-attach after restart |
| Hub subscriptions | **NOT persisted (Phase 2)** | Re-created on re-attach |
| interactiveState | **NOT persisted** | Re-created on next message |

**Phase 2 limitation**: Attachments and subscriptions are in-memory only. After daemon restart, all frontends must re-attach. Phase 3+ could persist attachment state.

### Q6: Does Phase 2 support native `claude` CLI sessions?

**Answer: No.** Phase 2 explicitly does NOT support externally-launched `claude` sessions.

The target workflow is:
```
ccw                           ← custom CLI (future)
  → Gateway                    ← Phase 2+
    → SessionEventHub          ← Phase 1 (done)
      → IdentityResolver       ← Phase 2A (design)
        → Engine               ← production (existing)
```

Externally launched `claude` would create agent sessions unknown to cc-connect's SessionManager. Discovery and adoption of these sessions requires significant additional work (file monitoring, session ID extraction, conflict resolution) and is out of scope for Phase 2.

---

## 5. Minimal Engine Integration Points (for Phase 2B)

These are identified but NOT modified in Phase 2A.

### 5.1 Engine Constructor

| Aspect | Detail |
|--------|--------|
| File | `core/engine.go:543` `NewEngine()` |
| Current | Creates Engine with name, agent, platforms, session store |
| Future | Accept optional `*SessionEventHub` and `IdentityResolver` |
| Why minimal | Add two fields to Engine struct, set in constructor |
| Risk | Low — new fields default to nil, no behavior change |

### 5.2 Session Creation

| Aspect | Detail |
|--------|--------|
| File | `core/session.go:338` `SessionManager.createLocked()` |
| Current | Creates Session, assigns `s1`/`s2`/... ID |
| Future | Optionally publish `session.created` event for audit/logging (NOT `turn.started`) |
| Risk | Low — Hub.Publish is non-blocking |

**Correction**: Session creation does NOT start a turn. `turn.started` must only be published when a user message is accepted and about to enter the agent event loop (in `processInteractiveMessageWith`).

### 5.3 AgentSessionID Backfill

| Aspect | Detail |
|--------|--------|
| File | `core/engine.go:4876` event processing |
| Current | `session.SetAgentSessionID(event.SessionID, ...)` |
| Future | Publish event with updated AgentSessionID |
| Risk | Low — just an additional publish |

### 5.4 Process Interactive Message (Turn start/end)

| Aspect | Detail |
|--------|--------|
| File | `core/engine.go:3334` `processInteractiveMessageWith()` |
| Current | Locks session, drains events, sends prompt, processes events until Done |
| Future | Generate TurnID at start → Publish `turn.started`. On EventResult → Publish `turn.completed` |
| Why minimal | Add <10 lines at two well-defined points |
| Risk | Medium — turn completion must publish even on error paths |

### 5.5 Event Processing Loop

| Aspect | Detail |
|--------|--------|
| File | `core/engine.go:4348` event loop in `processInteractiveMessageWith` |
| Current | `for { select { case event := <-events ... } }` |
| Future | After each event type switch: publish to Hub (text.delta, tool.*, permission.*) |
| Risk | Medium — must not block the event loop; Hub.Publish is non-blocking by design |

### 5.6 Permission Request

| Aspect | Detail |
|--------|--------|
| File | `core/engine.go:4850` EventPermissionRequest handling |
| Current | Creates `pendingPermission`, sends buttons to platform |
| Future | Publish `permission.requested` with PermissionRequestID |
| Risk | Low — Hub.Publish is fire-and-forget |

### 5.7 Turn Completion

| Aspect | Detail |
|--------|--------|
| File | `core/engine.go:4960` EventResult handling |
| Current | `session.Unlock()`, `session.AddHistory()`, reply to platform |
| Future | Publish `turn.completed` before platform reply |
| Risk | Low — Hub event emitted before I/O |

### 5.8 Daemon Startup Recovery

| Aspect | Detail |
|--------|--------|
| File | `cmd/cc-connect/main.go:347` Engine creation |
| Current | Creates Engine, starts platforms |
| Future | After sessions loaded: create Hub, create Resolver, inject into Engine |
| Risk | Low — new components, no existing code changed |

---

## 6. SessionEventHub Event Mapping

| Engine Event | HubEventType | Priority |
|-------------|-------------|----------|
| `processInteractiveMessageWith` begins | `turn.started` | Normal |
| `EventText` (streaming) | `text.delta` | Normal |
| `EventText` final (after Done) | `text.completed` | Normal |
| `EventToolUse` | `tool.started` | Normal |
| `EventToolResult` (streaming) | `tool.progress` | Normal |
| `EventToolResult` (final) | `tool.finished` | Normal |
| `EventPermissionRequest` | `permission.requested` | **Critical** |
| Permission allow/deny | `permission.resolved` | **Critical** |
| `EventResult` (Done=true) | `turn.completed` | **Critical** |
| `EventError` | `error` | **Critical** |

---

## 7. Rejected Approaches

### 7.1 AgentSessionID as Canonical SessionID
**Rejected**: Too volatile — empty at start, cleared on /new, /stop, /model, /mode, /provider, /reasoning, /dir. Not available when subscription is needed most.

### 7.2 Work Directory as ProjectKey
**Rejected**: `work_dir` can be shared across projects. Config allows multiple `[[projects]]` entries with different names but same `work_dir`.

### 7.3 Platform Session Key as Canonical SessionID
**Rejected**: Platform-specific format. Weixin uses `"weixin:dm:user"`, Feishu uses `"feishu:chat:user"`. Warp has no Weixin user ID. Tying canonical identity to platform routing breaks cross-platform session sharing.

### 7.4 Combining IdentityResolver with SessionEventHub
**Rejected**: Violates single responsibility. Hub = event fan-out. Resolver = identity translation. Combined component would be harder to test, harder to evolve, and would couple event distribution to platform routing.
