package readonlygateway

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/internal/sessiongateway"
)

// hubSubscriber adapts core.SessionEventHub to the sessiongateway.EventSubscriber
// interface.  Every subscription creates a forwarding goroutine that converts
// core.SessionEvent → sessiongateway.GatewayEvent.
type hubSubscriber struct {
	hub *core.SessionEventHub
}

func newHubSubscriber(hub *core.SessionEventHub) *hubSubscriber {
	return &hubSubscriber{hub: hub}
}

func (s *hubSubscriber) Subscribe(projectID, sessionID string, opts *sessiongateway.SubscribeOptions) (*sessiongateway.Subscription, error) {
	coreOpts := &core.SubscribeOptions{}
	if opts != nil {
		coreOpts.BufferSize = opts.BufferSize
	}

	cs := s.hub.Subscribe(projectID, sessionID, coreOpts)
	if cs == nil {
		return nil, fmt.Errorf("readonlygateway: hub subscribe returned nil for %s/%s", projectID, sessionID)
	}

	ch := make(chan sessiongateway.GatewayEvent, 256)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(ch)
		for e := range cs.C {
			p := map[string]interface{}{}
			if e.Payload != nil {
				d, err := json.Marshal(e.Payload)
				if err == nil {
					_ = json.Unmarshal(d, &p)
				}
			}
			g := sessiongateway.GatewayEvent{
				Version:   e.Version,
				ProjectID: e.ProjectID,
				SessionID: e.SessionID,
				Seq:       e.Seq,
				Type:      string(e.Type),
				Payload:   p,
			}
			select {
			case ch <- g:
			default:
			}
		}
	}()

	// Return a subscription whose inner unsubscribe target stops the
	// forwarding goroutine by unsubscribing from the hub.
	unsub := &hubUnsubscriber{hub: s.hub, sub: cs}
	return sessiongateway.NewSubscription(ch, unsub), nil
}

// hubUnsubscriber implements the unsubscribeTarget interface expected by
// sessiongateway.NewSubscription.
type hubUnsubscriber struct {
	hub *core.SessionEventHub
	sub *core.Subscription
}

func (u *hubUnsubscriber) Unsubscribe() {
	if u.hub != nil && u.sub != nil {
		u.hub.Unsubscribe(u.sub)
	}
}
