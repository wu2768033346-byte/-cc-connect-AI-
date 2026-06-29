package core

import (
	"context"
	"errors"

	"github.com/chenhg5/cc-connect/core/permission"
)

// agentPermissionSession is a narrow interface for AgentSession's
// RespondPermission capability. This avoids importing Agent directly.
type agentPermissionSession interface {
	RespondPermission(requestID string, result PermissionResult) error
}

// AgentSessionPermissionResponder adapts an AgentSession to the
// permission.PermissionResponder interface.
//
// It maps permission decisions to the Agent API:
//   - DecisionAllow  → Behavior "allow"
//   - DecisionDeny   → Behavior "deny"
//   - DecisionAllowAll → Behavior "allow" (mapped at Coordinator level)
//
// Unknown decisions are rejected without calling the Agent.
type AgentSessionPermissionResponder struct {
	session agentPermissionSession
}

// NewAgentSessionPermissionResponder creates a new adapter.
// Returns an error if session is nil.
func NewAgentSessionPermissionResponder(session agentPermissionSession) (*AgentSessionPermissionResponder, error) {
	if session == nil {
		return nil, errors.New("agent_permission_responder: session must not be nil")
	}
	return &AgentSessionPermissionResponder{session: session}, nil
}

// RespondPermission implements permission.PermissionResponder.
func (a *AgentSessionPermissionResponder) RespondPermission(ctx context.Context, agentRequestID string, decision permission.Decision) error {
	if agentRequestID == "" {
		return errors.New("agent_permission_responder: agentRequestID must not be empty")
	}

	// Validate decision
	var behavior string
	switch decision {
	case permission.DecisionAllow, permission.DecisionAllowAll:
		behavior = "allow"
	case permission.DecisionDeny:
		behavior = "deny"
	default:
		return errors.New("agent_permission_responder: unknown decision")
	}

	// Check context before calling
	if err := ctx.Err(); err != nil {
		return err
	}

	return a.session.RespondPermission(agentRequestID, PermissionResult{Behavior: behavior})
}
