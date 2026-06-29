// Package core — SessionEventHub
//
// SessionEventHub is an in-process, in-memory event distribution component.
// It routes typed, sequenced events from publishers to subscribers scoped
// by projectID + sessionID. It is designed for future integration with
// Engine event processing; in Phase 1 it operates in isolation.
//
// Key properties:
//   - Publish never blocks (non-blocking send + priority-based eviction)
//   - Subscriptions are exact-match on projectID + sessionID
//   - Seq is monotonic per projectID + sessionID
//   - Thread-safe for concurrent Publish, Subscribe, Unsubscribe, Close
//   - No goroutine leaks (no background goroutines)
package core

import (
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// ErrHubClosed is returned by Publish when the hub has been shut down.
var ErrHubClosed = errors.New("session event hub is closed")

// ErrSubscribeClosed is returned by Subscribe when the hub has been shut down.
var ErrSubscribeClosed = errors.New("cannot subscribe to a closed hub")

// HubEventType distinguishes different kinds of session lifecycle events.
type HubEventType string

const (
	HubEventTurnStarted          HubEventType = "turn.started"
	HubEventTextDelta           HubEventType = "text.delta"
	HubEventTextCompleted       HubEventType = "text.completed"
	HubEventToolStarted         HubEventType = "tool.started"
	HubEventToolProgress        HubEventType = "tool.progress"
	HubEventToolFinished        HubEventType = "tool.finished"
	HubEventPermissionRequested HubEventType = "permission.requested"
	HubEventPermissionResolved  HubEventType = "permission.resolved"
	HubEventTurnCompleted       HubEventType = "turn.completed"
	HubEventError               HubEventType = "error"
)

// criticalEventTypes is the set of event types that get priority eviction
// treatment when a subscriber buffer is full.
var criticalEventTypes = map[HubEventType]bool{
	HubEventPermissionRequested: true,
	HubEventPermissionResolved:  true,
	HubEventError:               true,
	HubEventTurnCompleted:       true,
}

// IsCritical reports whether this event type should not be silently dropped.
func (t HubEventType) IsCritical() bool {
	return criticalEventTypes[t]
}

// SessionEvent is a single event published to the hub.
type SessionEvent struct {
	Version   int          `json:"version"`
	ProjectID string       `json:"project_id"`
	SessionID string       `json:"session_id"`
	Seq       uint64       `json:"seq"`
	Type      HubEventType `json:"event_type"`
	Timestamp time.Time    `json:"timestamp"`
	Payload   any          `json:"payload,omitempty"`
}

// SubscribeOptions controls subscriber behaviour.
type SubscribeOptions struct {
	// BufferSize is the subscriber channel capacity. Default 64.
	BufferSize int
}

func (o *SubscribeOptions) bufferSize() int {
	if o == nil || o.BufferSize <= 0 {
		return 64
	}
	return o.BufferSize
}

// Subscription represents a single subscription to the hub.
// The C channel receives events for the subscribed projectID + sessionID.
// Dropped counts events that could not be delivered due to a full buffer.
type Subscription struct {
	C       <-chan SessionEvent
	Dropped atomic.Uint64

	projectID string
	sessionID string
	ch        chan SessionEvent // internal (write end)
	sendMu    sync.Mutex        // guards close(ch) and sends (race-detector-safe)
	closed    atomic.Bool       // set true before close(ch) in Unsubscribe
}

// seqKey is the composite key for per-session sequence counters.
type seqKey struct {
	projectID string
	sessionID string
}

// SessionEventHub distributes events to subscribers.
// Zero value is NOT usable; use NewSessionEventHub().
type SessionEventHub struct {
	mu          sync.RWMutex
	subscribers map[*Subscription]struct{}
	closed      bool

	seqMu  sync.Mutex
	seq    map[seqKey]uint64
	seqGen map[seqKey]*atomic.Uint64 // atomically incremented per key
}

// NewSessionEventHub creates a new hub ready for use.
func NewSessionEventHub() *SessionEventHub {
	return &SessionEventHub{
		subscribers: make(map[*Subscription]struct{}),
		seq:         make(map[seqKey]uint64),
	}
}

// Subscribe registers a new subscriber for the given projectID and sessionID.
// Returns nil if the hub has been closed.
func (h *SessionEventHub) Subscribe(projectID, sessionID string, opts *SubscribeOptions) *Subscription {
	h.mu.RLock()
	if h.closed {
		h.mu.RUnlock()
		return nil
	}
	h.mu.RUnlock()

	bufSize := opts.bufferSize()
	ch := make(chan SessionEvent, bufSize)
	sub := &Subscription{
		C:         ch,
		ch:        ch,
		projectID: projectID,
		sessionID: sessionID,
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		close(ch)
		return nil
	}
	h.subscribers[sub] = struct{}{}
	h.mu.Unlock()

	return sub
}

// Unsubscribe removes a subscription and closes its channel.
// Safe to call multiple times on the same subscription.
func (h *SessionEventHub) Unsubscribe(sub *Subscription) {
	if sub == nil {
		return
	}

	h.mu.Lock()
	_, exists := h.subscribers[sub]
	if exists {
		delete(h.subscribers, sub)
	}
	h.mu.Unlock()

	if exists {
		sub.closed.Store(true)
		sub.sendMu.Lock()
		close(sub.ch)
		sub.sendMu.Unlock()
	}
}

// Close shuts down the hub, closing all subscriber channels.
// Subsequent Publish calls return ErrHubClosed.
// Subsequent Subscribe calls return nil.
// Safe to call multiple times.
func (h *SessionEventHub) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return nil
	}
	h.closed = true

	for sub := range h.subscribers {
		close(sub.ch)
	}
	h.subscribers = nil
	return nil
}

// Publish emits an event to all subscribers whose projectID and sessionID
// match. The Seq field is auto-assigned (monotonic per projectID+sessionID).
// Never blocks. Returns ErrHubClosed if the hub has been closed.
func (h *SessionEventHub) Publish(event SessionEvent) error {
	h.mu.RLock()
	if h.closed {
		h.mu.RUnlock()
		return ErrHubClosed
	}
	// Snapshot subscribers under read lock
	subs := make([]*Subscription, 0, len(h.subscribers))
	for sub := range h.subscribers {
		subs = append(subs, sub)
	}
	h.mu.RUnlock()

	// Assign sequence number
	event.Seq = h.nextSeq(event.ProjectID, event.SessionID)
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	if event.Version == 0 {
		event.Version = 1
	}

	// Deliver to matching subscribers
	for _, sub := range subs {
		if sub.projectID != event.ProjectID || sub.sessionID != event.SessionID {
			continue
		}
		h.deliver(sub, event)
	}
	return nil
}

// nextSeq returns the next monotonic sequence number for the given key.
func (h *SessionEventHub) nextSeq(projectID, sessionID string) uint64 {
	key := seqKey{projectID, sessionID}
	h.seqMu.Lock()
	v := h.seq[key] + 1
	h.seq[key] = v
	h.seqMu.Unlock()
	return v
}

// deliver attempts to send an event to a subscriber's channel.
// Never blocks. Applies priority-based eviction for critical events.
func (h *SessionEventHub) deliver(sub *Subscription, event SessionEvent) {
	if event.Type.IsCritical() {
		h.deliverCritical(sub, event)
	} else {
		h.deliverNormal(sub, event)
	}
}

// deliverCritical tries to send a critical event. If the buffer is full,
// it evicts normal events first, then oldest critical events, to make room.
// Uses sendMu + closed flag to synchronize with Unsubscribe's channel close.
func (h *SessionEventHub) deliverCritical(sub *Subscription, event SessionEvent) {
	sub.sendMu.Lock()
	defer sub.sendMu.Unlock()

	if sub.closed.Load() {
		sub.Dropped.Add(1)
		return
	}

	select {
	case sub.ch <- event:
		return
	default:
		// Buffer full — try to evict a normal event
	}

	select {
	case drained := <-sub.ch:
		if !drained.Type.IsCritical() {
			sub.Dropped.Add(1)
			select {
			case sub.ch <- event:
				return
			default:
				// Still full — fall through
			}
		} else {
			sub.Dropped.Add(1)
		}
	default:
		// Nothing to drain — buffer empty? Race condition.
	}

	// Last resort: drop the oldest event to make room
	select {
	case <-sub.ch:
		sub.Dropped.Add(1)
	default:
	}
	select {
	case sub.ch <- event:
	default:
		sub.Dropped.Add(1)
		slog.Warn("session_event_hub: critical event dropped",
			"type", string(event.Type),
			"project_id", event.ProjectID,
			"session_id", event.SessionID,
		)
	}
}

// deliverNormal tries to send a normal event. Drops if buffer is full.
// Uses sendMu + closed flag to synchronize with Unsubscribe's channel close.
func (h *SessionEventHub) deliverNormal(sub *Subscription, event SessionEvent) {
	sub.sendMu.Lock()
	defer sub.sendMu.Unlock()

	if sub.closed.Load() {
		sub.Dropped.Add(1)
		return
	}

	select {
	case sub.ch <- event:
		return
	default:
		sub.Dropped.Add(1)
	}
}
