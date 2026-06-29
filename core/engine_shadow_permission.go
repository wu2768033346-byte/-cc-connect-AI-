package core

import (
	"log/slog"

	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/core/permission"
)

// classifyRisk maps a tool name to a risk classification.
func classifyRisk(toolName string) string {
	switch toolName {
	case "Read", "Grep", "Glob":
		return "read_only"
	case "Write", "Edit":
		return "file_write"
	case "Bash":
		return "shell_execute"
	case "WebFetch", "WebSearch":
		return "network_access"
	default:
		return "unknown"
	}
}

// shadowRegisterPermission creates a shadow record when the engine
// starts a real permission request. Non-fatal.
func (e *Engine) shadowRegisterPermission(ti *turnInstrumentation, session *Session, event Event, pending *pendingPermission) {
	if e.integrations.PermissionShadowObserver == nil {
		return
	}
	turnID := ti.TurnID()
	if turnID == "" {
		return
	}
	permID, err := identity.NewPermissionIdentity(
		identity.SessionIdentity{Project: identity.ProjectKey(e.name), Session: identity.SessionID(session.ID)},
		identity.TurnID(turnID),
		event.RequestID,
	)
	if err != nil {
		return
	}
	pending.ShadowPermID = permID.ID
	pending.ShadowSessionID = identity.SessionID(session.ID)
	slog.Debug("shadow: registered", "perm_id", string(permID.ID), "session_id", session.ID, "turn_id", string(turnID))
	e.integrations.PermissionShadowObserver.RegisterObserved(permission.ObservedPermissionRequest{
		Identity:  permID,
		ToolName:  event.ToolName,
		RiskClass: classifyRisk(event.ToolName),
	})
}

// shadowResolvePending records the outcome after a real
// RespondPermission has completed. It reads ShadowDecision and
// ShadowSuccess from the pending struct, which are set by the
// response handler branches BEFORE this function is called.
// This ensures the recording happens AFTER the real agent response.
func (e *Engine) shadowResolvePending(pending *pendingPermission) {
	if e.integrations.PermissionShadowObserver == nil {
		slog.Warn("shadow: resolve skipped - no observer")
		return
	}
	if pending.ShadowPermID == "" {
		slog.Warn("shadow: resolve skipped - no shadow perm ID on pending",
			"request_id", pending.RequestID, "decision", pending.ShadowDecision)
		return
	}
	decision := permission.Decision(pending.ShadowDecision)
	if decision == "" {
		decision = permission.DecisionAllow
	}
	slog.Debug("shadow: resolving", "perm_id", string(pending.ShadowPermID),
		"decision", string(decision), "success", pending.ShadowSuccess)
	outcome, err := e.integrations.PermissionShadowObserver.RecordObservedResolution(permission.ObservedResolution{
		PermissionID:           pending.ShadowPermID,
		ExpectedSession:        identity.SessionIdentity{Project: identity.ProjectKey(e.name), Session: pending.ShadowSessionID},
		Decision:               decision,
		Source:                 permission.SourceNativePlatform,
		AgentResponseSucceeded: pending.ShadowSuccess,
	})
	if err != nil {
		slog.Warn("shadow: resolve failed", "perm_id", string(pending.ShadowPermID), "error", err.Error())
	} else {
		slog.Debug("shadow: resolved", "perm_id", string(pending.ShadowPermID), "resolved", outcome.Resolved, "published", outcome.EventPublished)
	}
}
