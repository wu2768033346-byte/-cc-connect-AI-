# SessionEventHub — Design Document

> Version: 1.0-draft
> Date: 2026-06-22
> Baseline: cc-connect v1.3.4

## 1. Overview

`SessionEventHub` is an in-process, in-memory event distribution component. It allows subscribers to receive typed, sequenced events scoped by `projectID + sessionID`, without coupling publishers to subscribers.

It is NOT:
- A network service (no HTTP/WS)
- A persistent event store (no disk I/O)
- A global singleton (injectable per Engine instance)
- Connected to production Engine paths (Phase 1 only)

## 2. Event Model

### Core Type

```go
type SessionEvent struct {
    Version   int       // protocol version (currently 1)
    ProjectID string    // project scope (e.g. "qlib-etf")
    SessionID string    // session scope (e.g. "weixin:chat123:user456")
    Seq       uint64    // monotonic per projectID+sessionID
    Type      EventType // see EventType constants below
    Timestamp time.Time // when the event was published
    Payload   any       // event-specific data (nil for now)
}
```

### Event Types (Phase 1)

```go
const (
    HubEventTurnStarted        HubEventType = "turn.started"
    HubEventTextDelta          HubEventType = "text.delta"
    HubEventTextCompleted      HubEventType = "text.completed"
    HubEventToolStarted        HubEventType = "tool.started"
    HubEventToolProgress       HubEventType = "tool.progress"
    HubEventToolFinished       HubEventType = "tool.finished"
    HubEventPermissionRequested HubEventType = "permission.requested"
    HubEventPermissionResolved  HubEventType = "permission.resolved"
    HubEventTurnCompleted      HubEventType = "turn.completed"
    HubEventError              HubEventType = "error"
)
```

## 3. Core Interface

```go
type SessionEventHub struct { ... }

func NewSessionEventHub() *SessionEventHub

// Publish emits an event to all matching subscribers. Never blocks.
// Returns ErrHubClosed if the hub has been closed.
func (h *SessionEventHub) Publish(event SessionEvent) error

// Subscribe returns a channel that receives events for the given
// projectID and sessionID. opts can be nil for defaults.
func (h *SessionEventHub) Subscribe(projectID, sessionID string, opts *SubscribeOptions) *Subscription

// Unsubscribe removes a subscription and closes its channel.
// Idempotent — safe to call multiple times.
func (h *SessionEventHub) Unsubscribe(sub *Subscription)

// Close shuts down the hub. All subscriber channels are closed.
// Subsequent Publish calls return ErrHubClosed.
// Idempotent — safe to call multiple times.
func (h *SessionEventHub) Close() error
```

### Subscription

```go
type Subscription struct {
    C      <-chan SessionEvent // read-only event channel
    Dropped atomic.Uint64      // count of dropped normal-priority events
}
```

### SubscribeOptions

```go
type SubscribeOptions struct {
    // BufferSize is the subscriber channel buffer capacity (default 64).
    BufferSize int
}
```

## 4. Backpressure Strategy (v1)

### Event Priority

| Priority | Event Types | Behavior on Full |
|----------|-------------|-----------------|
| **Critical** | `permission.requested`, `permission.resolved`, `error`, `turn.completed` | Drop the **oldest** event in buffer to make room, increment `Dropped`. If buffer is full of only critical events, the `Publish` call for a new critical event will non-blockingly fail and log a warning (the event is lost). |
| **Normal** | `text.delta`, `tool.started`, `tool.progress`, `tool.finished`, `turn.started` | Drop (discard) the event, increment `Dropped`. |

### Rationale

- A fixed buffer per subscriber is simple, bounded, and testable.
- Dropping oldest critical event (rather than newest) preserves the most recent state (e.g., latest permission request).
- Critical events get priority over normal events — the buffer makes room by evicting normal events first, then oldest critical events.
- Publisher (Publish) NEVER blocks — this is essential because publishers run on the main Engine goroutine.
- No goroutine-per-subscriber: events are delivered synchronously during Publish() to each subscriber's buffered channel.

### Dropped Count

- `Subscription.Dropped` is an `atomic.Uint64`.
- Incremented atomically on every dropped event.
- Subscribers can poll or reset this counter.

## 5. Seq Rules

- `Seq` is per `projectID + sessionID`.
- Starting value: `1` (not 0 — so a zero-value Seq means "unset").
- Incremented atomically via `sync/atomic` on each `Publish`.
- No cross-session ordering guarantees needed.
- Not persisted across daemon restarts.

## 6. Channel Lifecycle

| Action | Owner | Behavior |
|--------|-------|----------|
| Create channel | `Subscribe()` | Buffered channel of configurable size |
| Send to channel | `Publish()` | Non-blocking send with priority-based eviction |
| Close channel | `Unsubscribe()` or `Close()` | Only closed once, protected by internal mutex |
| Close hub | `Close()` | Sets `closed` flag, closes all subscriber channels, prevents new subscriptions |

### Ownership Rules

- `Subscribe()` creates the channel → Hub owns it.
- `Unsubscribe()` closes the channel exactly once → Hub is responsible.
- `Close()` closes all remaining subscriber channels → Hub is responsible.
- Subscribers MUST NOT close the channel.
- Subscribers MUST stop reading after channel is closed (range loop handles this).

## 7. Concurrency Design

```
sync.RWMutex (hub.mu)
  - protects: subscribers map, closed flag
  - RLock for Publish, Subscribe
  - Lock for Unsubscribe, Close (though Close also sets closed flag)

sync.Mutex (per-session seqMu)
  - protects: seq counter per projectID+sessionID

atomic.Uint64
  - Subscription.Dropped counter

chan (buffered, non-blocking send)
  - subscriber event delivery
```

### Key Invariants

1. `Publish` never blocks (non-blocking send + drop semantics).
2. `Close` after `Publish` — Publish checks `closed` flag under RLock, returns error if closed.
3. `Subscribe` after `Close` — returns error immediately.
4. `Unsubscribe` can be called from any goroutine concurrently.
5. No goroutine leaks — no background goroutines in Hub.

## 8. Non-Goals (Phase 1)

- No wildcard/project-level subscriptions
- No event history/replay
- No persistence
- No network transport
- No integration with Engine, Agent, or Platform
- No JSON serialization of events
- No cross-process support
- No event filtering by type (all subscribers receive all events for their scope)
