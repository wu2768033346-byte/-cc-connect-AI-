package weixinui

import (
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// ApprovalRouter classifies inbound messages and routes approval commands.
// Presentation lookup requires BOTH ControllerIdentity AND DisplayCode.
type ApprovalRouter struct{}

// NewApprovalRouter creates a new router.
func NewApprovalRouter() *ApprovalRouter { return &ApprovalRouter{} }

// RouteMessage classifies an inbound message.
//   - Exact approval command → RouteHandled
//   - Malformed approval-like text → RouteRejected
//   - Ordinary chat → RouteNotHandled
func (r *ApprovalRouter) RouteMessage(meta InboundMeta) InboundRouteResult {
	// Try to parse as approval command
	cmd, err := remoteapproval.ParseApprovalCommand(meta.MessageBody)
	if err == nil {
		// Valid command format — claim as handled
		_ = cmd
		return RouteHandled
	}

	// Check if it looks like a malformed approval attempt
	if remoteapproval.RejectAmbiguousTerms(meta.MessageBody) {
		return RouteRejected
	}

	// Ordinary chat — let existing routing handle it
	return RouteNotHandled
}

// ExtractCommand parses the approval command from a handled message.
func (r *ApprovalRouter) ExtractCommand(meta InboundMeta) (remoteapproval.ApprovalCommand, error) {
	return remoteapproval.ParseApprovalCommand(meta.MessageBody)
}
