// Package enforcecanary provides synthetic enforcement primitives for
// remote permission approval (allow-once, deny).  It uses the shared
// authoritative resolver but NEVER calls RespondPermission directly.
// All enforcement is gated behind an Arm lease and kill switch.
package enforcecanary

import (
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// EnforceAction is the atomic enforcement action.
type EnforceAction string

const (
	ActionDeny      EnforceAction = "deny"
	ActionAllowOnce EnforceAction = "allow_once"
)

func ValidEnforceActions() []EnforceAction { return []EnforceAction{ActionDeny, ActionAllowOnce} }

type ArmStatus string

const (
	ArmCreated  ArmStatus = "created"
	ArmActive   ArmStatus = "active"
	ArmConsumed ArmStatus = "consumed"
	ArmExpired  ArmStatus = "expired"
	ArmRevoked  ArmStatus = "revoked"
	ArmKilled   ArmStatus = "killed"
)

// ArmLease is a local-only, in-memory lease that gates remote enforcement.
// NOT persisted — daemon restart clears all arms.
type ArmLease struct {
	ArmID               string
	ProjectKey          string
	CanonicalSessionID  string
	ControllerBindingID string
	AllowedActions      []EnforceAction
	AllowedTools        []string
	MaxRequests         int
	RemainingRequests   int
	CreatedAt           time.Time
	ExpiresAt           time.Time
	Status              ArmStatus
	Version             int
}

// EnforceCandidate is a server-side validated remote enforcement request.
// It NEVER contains ToolInput from the remote source.
type EnforceCandidate struct {
	ProjectKey          string
	CanonicalSessionID  string
	PermissionRequestID string
	ControllerBindingID string
	ArmID               string
	ActionToken         remoteapproval.OpaqueActionToken
	Action              EnforceAction
}

// EnforceResult is a safe, enumerable outcome.
type EnforceResult string

const (
	ResultAllowed        EnforceResult = "allowed"
	ResultDenied         EnforceResult = "denied"
	ResultAlreadyResolved EnforceResult = "already_resolved"
	ResultStaleRequest   EnforceResult = "stale_request"
	ResultArmExpired     EnforceResult = "arm_expired"
	ResultArmConsumed    EnforceResult = "arm_consumed"
	ResultArmRevoked     EnforceResult = "arm_revoked"
	ResultKilled         EnforceResult = "killed"
	ResultPolicyDenied   EnforceResult = "policy_denied"
	ResultResponderFailed EnforceResult = "responder_failed"
	ResultInternalError  EnforceResult = "internal_error"
)

const DefaultArmTTL = 600 * time.Second
