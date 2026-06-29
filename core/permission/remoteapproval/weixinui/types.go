// Package weixinui provides WeChat-specific approval UI components (notification
// rendering, text command routing, presentation lifecycle).  It does NOT register
// production handlers, does NOT import the weixin platform adapter, and does NOT
// call AgentSession.RespondPermission.
package weixinui

import (
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// ApprovalPresentation ties a permission request to its remote approval tokens
// and display state.  Raw ToolInput, token secrets, and controller raw IDs are
// never stored.
type ApprovalPresentation struct {
	PresentationID      string
	DisplayCode         remoteapproval.DisplayCode
	SessionIdentity     string
	PermissionRequestID string
	ControllerLease     *remoteapproval.ControllerLease
	Display             remoteapproval.SafePermissionDisplay
	AllowToken          remoteapproval.OpaqueActionToken
	DenyToken           remoteapproval.OpaqueActionToken
	CreatedAt           time.Time
	ExpiresAt           time.Time
	Status              PresentationStatus
}

// PresentationStatus tracks the lifecycle of a presentation.
type PresentationStatus string

const (
	PresPending        PresentationStatus = "pending"
	PresResolved       PresentationStatus = "resolved"
	PresExpired        PresentationStatus = "expired"
	PresCancelled      PresentationStatus = "cancelled"
	PresDeliveryFailed PresentationStatus = "delivery_failed"
)

const displayCodeChars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// DefaultPresentationTTL is the default expiry for a presentation.
const DefaultPresentationTTL = 120 * time.Second
