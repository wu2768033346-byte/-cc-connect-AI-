package shadow

import (
	"crypto/rand"
	"encoding/base64"
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// Resolver records remote approval proposals without calling
// RemotePermissionBridge, RespondPermission, or modifying pending state.
// Local authority remains the only enforcement path.
type Resolver struct {
	store    *RecordStore
	bindings *remoteapproval.ControllerBindingStore
}

// NewResolver creates a shadow resolver.
func NewResolver(store *RecordStore, bindings *remoteapproval.ControllerBindingStore) *Resolver {
	return &Resolver{store: store, bindings: bindings}
}

// Resolve records a remote proposal (shadow only — never enforces).
// It validates the candidate, checks the controller lease, and records
// the remote action atomically.
func (r *Resolver) Resolve(project, session, requestID string, action remoteapproval.RemoteAction, controller remoteapproval.ControllerIdentity) (string, error) {
	// Validate action
	if err := remoteapproval.ValidateAction(action); err != nil {
		return "invalid_action", err
	}
	if action != remoteapproval.ActionAllowOnce && action != remoteapproval.ActionDeny {
		return "unsupported_action", nil
	}

	// Validate controller
	if err := controller.Validate(); err != nil {
		return "invalid_controller", err
	}

	// Validate controller lease
	if r.bindings != nil {
		lease := r.bindings.CaptureLease(session)
		if lease == nil {
			return "no_binding", nil
		}
		if err := r.bindings.ValidateLease(lease, controller, time.Now()); err != nil {
			return "binding_invalid", err
		}
	}

	// Record proposal
	_, ok := r.store.RecordProposal(project, session, requestID, action, "text", nil)
	if !ok {
		return "already_recorded", nil
	}

	return "shadow_recorded", nil
}

func _genID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
