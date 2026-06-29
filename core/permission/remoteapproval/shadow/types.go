// Package shadow provides read-only shadow approval components: remote
// proposals are recorded but NEVER call RespondPermission, RemotePermissionBridge,
// or modify pending state.  Local authority remains the only enforcement path.
package shadow

import (
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// Mode controls the remote approval lifecycle.
type Mode string

const (
	ModeDisabled Mode = "disabled"
	ModeShadow   Mode = "shadow"
)

// ShadowRecord captures one remote proposal and its comparison with the
// local authoritative result.
type ShadowRecord struct {
	ProjectKey          string
	CanonicalSessionID  string
	PermissionRequestID string
	TurnID              string
	ControllerLease     *remoteapproval.ControllerLease
	RemoteAction        remoteapproval.RemoteAction
	RemoteTransport     string
	ProposedAt          time.Time
	LocalAction         string
	LocalSource         string
	LocalResolvedAt     time.Time
	ComparisonResult    string
	FinalStatus         string
	CreatedAt           time.Time
	ExpiresAt           time.Time
}

// ShadowComparisonResult enumerates the possible comparison outcomes.
const (
	ComparisonMatch      = "match"
	ComparisonMismatch   = "mismatch"
	ComparisonRemoteOnly = "remote_only"
	ComparisonLocalOnly  = "local_only"
	ComparisonNoDecision = "no_decision"
	ComparisonCancelled  = "cancelled"
	ComparisonExpired    = "expired"
)

// ShadowFinalStatus enumerates lifecycle states.
const (
	StatusAwaitingRemote = "awaiting_remote"
	StatusRemoteRecorded = "remote_recorded"
	StatusLocalResolved  = "local_resolved"
	StatusCompared       = "compared"
	StatusCancelled      = "cancelled"
	StatusExpired        = "expired"
	StatusClosed         = "closed"
)

// DefaultShadowTTL is the default expiry for a shadow record.
const DefaultShadowTTL = 300 * time.Second
