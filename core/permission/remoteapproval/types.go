// Package remoteapproval provides security primitives for remote permission
// approval (e.g., via WeChat).  This package is AUTHORITY-NEUTRAL: it does NOT
// call AgentSession.RespondPermission or modify the Engine's pendingPermission
// path.  It only validates commands, sanitises display data, and manages
// one-time action tokens.
package remoteapproval

import (
	"errors"
	"time"
)

// RemoteAction is the atomic action a remote controller can take.
type RemoteAction string

const (
	ActionAllowOnce RemoteAction = "allow_once"
	ActionDeny      RemoteAction = "deny"
)

// ValidateAction returns an error if the action is not allowed in MVP.
func ValidateAction(a RemoteAction) error {
	switch a {
	case ActionAllowOnce, ActionDeny:
		return nil
	default:
		return errors.New("remoteapproval: unsupported action (MVP: allow_once, deny only)")
	}
}

// DisplayCode is a short human-readable code shown to the user so they can
// associate an approval command with a specific permission request.  It is
// NOT a security credential.
type DisplayCode string

// ApprovalCommand represents a parsed remote approval command.
type ApprovalCommand struct {
	Action      RemoteAction
	DisplayCode DisplayCode
}

// OpaqueActionToken is a high-entropy random token that serves as the
// security credential for a remote approval action.  It is stored only as
// a SHA-256 hash; the plaintext is returned once at issue time.
type OpaqueActionToken string

// RiskLevel classifies how dangerous a tool invocation appears.
type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
	RiskUnknown RiskLevel = "unknown"
)

// ActionTokenStatus is the lifecycle state of an action token.
type ActionTokenStatus string

const (
	StatusPending     ActionTokenStatus = "pending"
	StatusReserved    ActionTokenStatus = "reserved"
	StatusConsumed    ActionTokenStatus = "consumed"
	StatusInvalidated ActionTokenStatus = "invalidated"
	StatusExpired     ActionTokenStatus = "expired"
	StatusRevoked     ActionTokenStatus = "revoked"
)

// ActionTokenRecord is the server-side record for an issued token.
// The Token field stores the SHA-256 hash of the plaintext token, never
// the plaintext itself.
type ActionTokenRecord struct {
	TokenHash         string
	PermissionRequestID string
	ProjectKey        string
	SessionID         string
	TurnID            string
	ControllerKey     string // placeholder for Phase 4A-3
	Action            RemoteAction
	CreatedAt         time.Time
	ExpiresAt         time.Time
	ConsumedAt        time.Time
	Status            ActionTokenStatus
}

// SafePermissionDisplay holds sanitised data that is safe to send to a
// remote frontend (WeChat).  It must never contain raw ToolInput, tokens,
// user paths, or secrets.
type SafePermissionDisplay struct {
	ToolName           string
	ProjectDisplayName string
	SessionDisplayName string
	Summary            string
	RiskLevel          RiskLevel
	DisplayCode        DisplayCode
	ExpiresAt          time.Time
	SafeToDisplay      bool
}
