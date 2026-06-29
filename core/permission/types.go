// Package permission provides a process-scoped PermissionRegistry that
// manages the lifecycle of permission requests (register, resolve, cancel,
// expire) with exactly-once two-phase resolution semantics.
//
// The registry is independent of Engine, AgentSession, and platform code.
// It stores CoreRecord metadata only — no command text, file content, or
// platform secrets.
package permission

import (
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// Status represents the current state of a permission request.
type Status string

const (
	StatusPending   Status = "pending"
	StatusResolving Status = "resolving"
	StatusAllowed   Status = "allowed"
	StatusDenied    Status = "denied"
	StatusAllowAll  Status = "allow_all"
	StatusCancelled Status = "cancelled"
	StatusExpired   Status = "expired"
	StatusFailed    Status = "failed"
)

// IsTerminal reports whether the status is a final state (no further transitions).
func (s Status) IsTerminal() bool {
	switch s {
	case StatusAllowed, StatusDenied, StatusAllowAll, StatusCancelled, StatusExpired, StatusFailed:
		return true
	}
	return false
}

// Decision represents a user or system decision on a permission request.
type Decision string

const (
	DecisionAllow    Decision = "allow"
	DecisionDeny     Decision = "deny"
	DecisionAllowAll Decision = "allow_all"
)

// ResolutionSource identifies where a resolution decision came from.
// For audit only — never used for authorization.
type ResolutionSource string

const (
	SourceWeixin        ResolutionSource = "weixin"
	SourceWarp          ResolutionSource = "warp"
	SourceNativePlatform ResolutionSource = "native-platform"
	SourceSystem        ResolutionSource = "system"
)

// RegisterRequest carries the fields needed to create a new permission record.
type RegisterRequest struct {
	Identity identity.PermissionIdentity
	ToolName string
	RiskClass string
}

// CoreRecord is the registry's view of a permission request.
// It carries metadata only. No command text, file paths, tool arguments,
// tokens, user IDs, or platform secrets.
type CoreRecord struct {
	Identity      identity.PermissionIdentity
	ToolName      string
	RiskClass     string
	Status        Status
	RequestedAt   time.Time
	ExpiresAt     time.Time // zero = never
	ResolvingAt   time.Time
	ResolvedAt    time.Time
	Decision      Decision
	Source        ResolutionSource
	FailureClass  string // set on StatusFailed
}

// copy returns a shallow copy of the record. The caller cannot mutate the
// registry's internal state through the copy.
func (r CoreRecord) copy() CoreRecord {
	return r
}

// ResolutionClaim is returned by BeginResolve. It must be presented to
// CommitResolve or FailResolve. The ClaimToken is an opaque random value
// that prevents unauthorized commits.
type ResolutionClaim struct {
	PermissionID identity.PermissionRequestID
	ClaimToken   string
}

// PermissionDisplayDetails carries the filtered, display-ready information
// for a permission request. It is stored separately from CoreRecord and
// only accessible via authenticated, session-scoped access.
type PermissionDisplayDetails struct {
	PermissionID     identity.PermissionRequestID
	Session          identity.SessionIdentity
	TurnID           identity.TurnID
	ApprovalSummary  string // filtered, truncated command summary
	WorkingDirectory string
	TargetSummary    string
	RiskExplanation  string
	CreatedAt        time.Time
	ExpiresAt        time.Time // zero = never
}
