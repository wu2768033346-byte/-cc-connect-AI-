// Package sessiongateway implements a read-only WebSocket gateway that
// allows clients to subscribe to session events for a specific
// ProjectKey + SessionID pair.
package sessiongateway

import "github.com/chenhg5/cc-connect/core/identity"

// EventSubscriber is the narrow interface needed to subscribe to session events.
type EventSubscriber interface {
	Subscribe(projectID, sessionID string, opts *SubscribeOptions) (*Subscription, error)
}

// Subscription wraps a core.Subscription for the gateway.
type Subscription struct {
	C       <-chan GatewayEvent
	Dropped uint64
	inner   unsubscribeTarget
}

type unsubscribeTarget interface {
	Unsubscribe()
}

// SubscribeOptions mirrors core SubscribeOptions.
type SubscribeOptions struct {
	BufferSize int
}

// SessionValidator checks whether a session exists.
type SessionValidator interface {
	SessionExists(identity.SessionIdentity) bool
}

// GatewayEvent is a sanitised event safe for external clients.
type GatewayEvent struct {
	Version   int                    `json:"version"`
	ProjectID string                 `json:"project_id"`
	SessionID string                 `json:"session_id"`
	Seq       uint64                 `json:"seq"`
	Type      string                 `json:"event_type"`
	Payload   map[string]interface{} `json:"payload,omitempty"`
}

// NewSubscription creates a Subscription from a ready-made channel and
// an optional unsubscribe target.
func NewSubscription(ch <-chan GatewayEvent, unsub unsubscribeTarget) *Subscription {
	return &Subscription{C: ch, inner: unsub}
}
