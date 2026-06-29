package remoteapproval

import (
	"time"
)

// ControllerLease is an immutable snapshot of the controller binding at the
// moment a permission request is created.  It is NOT affected by subsequent
// active_session changes, controller rebinding, or Replace operations on
// the original binding.
type ControllerLease struct {
	SessionIdentity  string
	Controller       ControllerIdentity
	BindingID        string
	BindingVersion   int
	CapturedAt       time.Time
	BindingExpiresAt time.Time
}

// CaptureLease creates an immutable lease from the current active binding.
// Returns nil if no active binding exists for the session.
func (s *ControllerBindingStore) CaptureLease(sessionIdentity string) *ControllerLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[sessionIdentity]
	if !ok || b.Status != BindingActive {
		return nil
	}
	if time.Now().After(b.ExpiresAt) {
		b.Status = BindingExpired
		return nil
	}
	return &ControllerLease{
		SessionIdentity:  b.SessionIdentity,
		Controller:       b.Controller,
		BindingID:        b.BindingID,
		BindingVersion:   b.Version,
		CapturedAt:       time.Now(),
		BindingExpiresAt: b.ExpiresAt,
	}
}

// ValidateLease checks that the lease is still valid against the current
// binding store state and the incoming controller identity.
// Returns nil if valid, or an error describing why it's invalid.
func (s *ControllerBindingStore) ValidateLease(lease *ControllerLease, incomingController ControllerIdentity, now time.Time) error {
	if lease == nil {
		return ErrTokenNotFound // lease is nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}

	// Check incoming controller matches lease
	if !lease.Controller.Equal(incomingController) {
		return ErrTokenControllerMismatch
	}

	// Check the binding still exists and is active
	b, ok := s.bindings[lease.SessionIdentity]
	if !ok {
		return ErrTokenRevoked // binding gone
	}

	// If the binding was replaced, the new BindingID won't match
	if b.BindingID != lease.BindingID {
		return ErrTokenRevoked // replaced
	}
	if b.Version != lease.BindingVersion {
		return ErrTokenRevoked // version changed
	}
	if b.Status != BindingActive {
		switch b.Status {
		case BindingRevoked:
			return ErrTokenRevoked
		case BindingExpired:
			return ErrTokenExpired
		case BindingReplaced:
			return ErrTokenRevoked
		default:
			return ErrTokenRevoked
		}
	}

	// Check expiry
	if now.After(lease.BindingExpiresAt) {
		return ErrTokenExpired
	}
	if now.After(b.ExpiresAt) {
		b.Status = BindingExpired
		return ErrTokenExpired
	}

	return nil
}
