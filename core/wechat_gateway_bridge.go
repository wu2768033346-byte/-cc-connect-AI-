package core

import (
	"fmt"
	"strings"
	"time"
)

// WeChatGatewayBridge connects WeChat commands to the Gateway write API.
// It provides handlers for /projects, /sessions (upgraded), /attach,
// /detach, /switch, /status, /approve, /deny, /permissions commands.
//
// The bridge is designed to be registered as custom commands in the Engine,
// so WeChat users can control daemon-owned sessions directly from chat.
type WeChatGatewayBridge struct {
	supervisor     *SessionSupervisor
	catalog        *GlobalSessionCatalog
	projectCatalog *ProjectCatalog
	registry       *FrontendAttachmentRegistry

	// messageSender is called to deliver a message to a WeChat user.
	// frontendID is the WeChat frontend identifier, text is the message.
	messageSender func(frontendID, text string)
}

// NewWeChatGatewayBridge creates a new bridge.
func NewWeChatGatewayBridge(supervisor *SessionSupervisor, catalog *GlobalSessionCatalog, projectCatalog *ProjectCatalog, registry *FrontendAttachmentRegistry) *WeChatGatewayBridge {
	return &WeChatGatewayBridge{
		supervisor:     supervisor,
		catalog:        catalog,
		projectCatalog: projectCatalog,
		registry:       registry,
	}
}

// SetMessageSender sets the callback for sending messages to WeChat users.
func (b *WeChatGatewayBridge) SetMessageSender(sender func(frontendID, text string)) {
	b.messageSender = sender
}

// ── Command handlers ────────────────────────────────────────────────

// HandleProjects returns a formatted project list.
func (b *WeChatGatewayBridge) HandleProjects() string {
	projects := b.projectCatalog.List()
	if len(projects) == 0 {
		return "No projects registered.\n\nStart a session with ccw start to register a project."
	}

	var sb strings.Builder
	sb.WriteString("**Projects**\n")
	for i, p := range projects {
		sb.WriteString(fmt.Sprintf("%d. **%s** — %d active session(s)\n", i+1, p.DisplayName, p.ActiveSessionCount))
	}
	sb.WriteString("\nUse /sessions <project> to see sessions in a project.")
	return sb.String()
}

// HandleSessions returns a formatted global session list.
func (b *WeChatGatewayBridge) HandleSessions(projectFilter string) string {
	sessions := b.catalog.List(projectFilter, "", "")
	if len(sessions) == 0 {
		if projectFilter != "" {
			return fmt.Sprintf("No active sessions in project %q.\n\nUse /projects to see available projects.", projectFilter)
		}
		return "No active sessions.\n\nUse ccw start in a terminal to create a session."
	}

	var sb strings.Builder
	if projectFilter != "" {
		sb.WriteString(fmt.Sprintf("**Sessions in %s**\n", projectFilter))
	} else {
		sb.WriteString("**All Active Sessions**\n")
	}

	for _, s := range sessions {
		statusIcon := statusIcon(s.Status)
		shortID := s.SessionID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		displayName := s.DisplayName
		if displayName == "" {
			displayName = s.ProjectID
		}
		sb.WriteString(fmt.Sprintf("%s **%d.** %s · %s · %s · %s\n",
			statusIcon, s.Index, displayName, s.AgentType, s.Status, shortID))
	}
	sb.WriteString("\nUse /attach <number> or /attach <id> to attach to a session.")
	return sb.String()
}

// HandleAttach attaches a WeChat user to a session.
func (b *WeChatGatewayBridge) HandleAttach(wechatUserID, ref string) string {
	entry, err := b.catalog.ResolveSession(ref)
	if err != nil {
		return fmt.Sprintf("❌ Cannot find session: %v\n\nUse /sessions to see available sessions.", err)
	}

	frontendID := "wechat:" + wechatUserID
	b.registry.Attach(frontendID, FrontendTypeWeChat, entry.ProjectID, entry.SessionID, false)

	return fmt.Sprintf("✅ Attached to session **%d** (%s, %s)\n\n"+
		"Session ID: %s\n"+
		"Project: %s\n"+
		"Status: %s\n"+
		"Agent: %s\n\n"+
		"Your messages will now be sent to this session.\n"+
		"Use /detach to disconnect.",
		entry.Index, entry.DisplayName, shortAgentType(entry.AgentType),
		entry.SessionID, entry.ProjectID, entry.Status, entry.AgentType)
}

// HandleDetach detaches a WeChat user from their current session.
func (b *WeChatGatewayBridge) HandleDetach(wechatUserID string) string {
	frontendID := "wechat:" + wechatUserID
	att := b.registry.Current(frontendID)
	if att == nil {
		return "You are not attached to any session.\n\nUse /sessions to see available sessions, then /attach <number>."
	}

	b.registry.Detach(frontendID)
	return fmt.Sprintf("✅ Detached from session %s. The session is still running.", att.SessionID)
}

// HandleStatus shows the current attachment status for a WeChat user.
func (b *WeChatGatewayBridge) HandleStatus(wechatUserID string) string {
	frontendID := "wechat:" + wechatUserID
	att := b.registry.Current(frontendID)
	if att == nil {
		// Show all sessions overview
		sessions := b.catalog.List("", "", "")
		projects := b.projectCatalog.List()
		return fmt.Sprintf("Not attached to any session.\n\n"+
			"Projects: %d | Active sessions: %d\n\n"+
			"Use /projects to see projects.\n"+
			"Use /sessions to see sessions.\n"+
			"Use /attach <number> to attach.",
			len(projects), len(sessions))
	}

	// Get session details
	ms, err := b.supervisor.Get(att.SessionID)
	if err != nil {
		return fmt.Sprintf("Attached to session %s (no longer active). Use /detach.", att.SessionID)
	}

	return fmt.Sprintf("**Attached**\n"+
		"Session: %s\n"+
		"Project: %s (%s)\n"+
		"Status: %s\n"+
		"Agent: %s\n"+
		"Attached at: %s\n"+
		"Other frontends: %d",
		att.SessionID, att.ProjectID, ms.WorkDir, ms.Status, ms.AgentType,
		att.AttachedAt.Format("15:04:05"),
		ms.AttachedFrontendCount-1)
}

// GetCurrentSessionID returns the session ID a WeChat user is attached to, or "".
func (b *WeChatGatewayBridge) GetCurrentSessionID(wechatUserID string) string {
	frontendID := "wechat:" + wechatUserID
	att := b.registry.Current(frontendID)
	if att == nil {
		return ""
	}
	return att.SessionID
}

// ── Helpers ─────────────────────────────────────────────────────────

func statusIcon(status ManagedSessionState) string {
	switch status {
	case SessionStateWaitingPermission:
		return "⏳"
	case SessionStateRunning:
		return "🔄"
	case SessionStateIdle:
		return "✅"
	case SessionStateExited, SessionStateFailed:
		return "⏹️"
	default:
		return "◻"
	}
}

func shortAgentType(agentType string) string {
	switch agentType {
	case "claudecode":
		return "Claude"
	case "codex":
		return "Codex"
	default:
		return agentType
	}
}

// ── Event forwarding ────────────────────────────────────────────────

// EventSubscriber is a callback for forwarding events to WeChat.
type EventSubscriber func(projectID, sessionID, frontendID string)

// HandleApprove approves a pending permission request.
// If requestID is empty, approves the most recent pending for the attached session.
func (b *WeChatGatewayBridge) HandleApprove(wechatUserID, requestID string) string {
	frontendID := "wechat:" + wechatUserID
	att := b.registry.Current(frontendID)
	if att == nil {
		return "You are not attached to any session.\n\nUse /sessions to see available sessions, then /attach <number>."
	}

	ms, err := b.supervisor.Get(att.SessionID)
	if err != nil {
		return fmt.Sprintf("Session not found: %s", att.SessionID)
	}

	pp := ms.GetPendingPermission()
	if pp == nil {
		return "No pending permission request for this session."
	}

	if requestID == "" {
		requestID = pp.RequestID
	}

	result := PermissionResult{Behavior: "allow"}
	if err := ms.RespondPermission(requestID, result); err != nil {
		return fmt.Sprintf("❌ Failed to approve: %v", err)
	}

	return fmt.Sprintf("✅ Approved **%s** for session %s", pp.ToolName, shortSID(att.SessionID))
}

// HandleDeny denies a pending permission request.
func (b *WeChatGatewayBridge) HandleDeny(wechatUserID, requestID, reason string) string {
	frontendID := "wechat:" + wechatUserID
	att := b.registry.Current(frontendID)
	if att == nil {
		return "You are not attached to any session.\n\nUse /sessions to see available sessions, then /attach <number>."
	}

	ms, err := b.supervisor.Get(att.SessionID)
	if err != nil {
		return fmt.Sprintf("Session not found: %s", att.SessionID)
	}

	pp := ms.GetPendingPermission()
	if pp == nil {
		return "No pending permission request for this session."
	}

	if requestID == "" {
		requestID = pp.RequestID
	}
	if reason == "" {
		reason = "Denied by user"
	}

	result := PermissionResult{Behavior: "deny", Message: reason}
	if err := ms.RespondPermission(requestID, result); err != nil {
		return fmt.Sprintf("❌ Failed to deny: %v", err)
	}

	return fmt.Sprintf("❌ Denied **%s** — %s", pp.ToolName, reason)
}

// HandlePermissions shows current pending permissions for the attached session.
func (b *WeChatGatewayBridge) HandlePermissions(wechatUserID string) string {
	frontendID := "wechat:" + wechatUserID
	att := b.registry.Current(frontendID)
	if att == nil {
		return "You are not attached to any session."
	}

	ms, err := b.supervisor.Get(att.SessionID)
	if err != nil {
		return "Session not found."
	}

	pp := ms.GetPendingPermission()
	if pp == nil {
		return "No pending permission requests.\n\nAll clear! ✅"
	}

	return fmt.Sprintf("⏳ **Pending Permission**\n"+
		"Session: %s\n"+
		"Tool: %s\n"+
		"Input: %s\n"+
		"Request ID: %s\n"+
		"Time: %s\n\n"+
		"/approve — allow this request\n"+
		"/deny — deny this request",
		shortSID(att.SessionID), pp.ToolName, pp.InputPreview,
		shortSID(pp.RequestID), pp.CreatedAt.Format("15:04:05"))
}

// NotifyPermissionPending is called when a permission.pending event fires.
// It should forward the event to all attached WeChat frontends.
// The caller (event loop subscriber) provides the sessionID and the event payload.
func (b *WeChatGatewayBridge) NotifyPermissionPending(sessionID, toolName, inputPreview, requestID string) []string {
	attachments := b.registry.ListBySession(sessionID)
	var wechatUsers []string
	for _, att := range attachments {
		if att.FrontendType == FrontendTypeWeChat {
			wechatUsers = append(wechatUsers, att.FrontendID)
		}
	}
	return wechatUsers
}

// pendingSubscription tracks a lazy subscription request.
type pendingSubscription struct {
	sessionID  string
	frontendID string
	timestamp  time.Time
}

func shortSID(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return s
}

// StartPermissionForwarder subscribes to the hub and forwards
// permission.pending events to attached WeChat users.
// Runs in a background goroutine. Call during daemon startup.
func (b *WeChatGatewayBridge) StartPermissionForwarder() {
	// Subscribe to hub with a catch-all subscription.
	// The hub supports per-project+session subscriptions, but we want
	// all permission events. We use a wildcard approach: subscribe
	// with a dedicated goroutine that re-subscribes as needed.
	go func() {
		// Since the hub doesn't support wildcard subscriptions,
		// we poll the supervisor periodically for sessions with
		// pending permissions and notify attached WeChat users.
		// This is a lightweight polling approach.
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		notified := make(map[string]bool) // requestID -> notified

		for range ticker.C {
			sessions := b.supervisor.List("", "")
			for _, s := range sessions {
				if s.PendingPermission == nil {
					continue
				}
				reqID := s.PendingPermission.RequestID
				if notified[reqID] {
					continue
				}
				notified[reqID] = true

				// Find attached WeChat users for this session
				wxUsers := b.NotifyPermissionPending(s.SessionID,
					s.PendingPermission.ToolName,
					s.PendingPermission.InputPreview,
					reqID)

				for _, frontendID := range wxUsers {
					if b.messageSender != nil {
						msg := fmt.Sprintf("⏳ **Permission Required**\n"+
							"Session: %s\n"+
							"Tool: **%s**\n"+
							"Input: %s\n\n"+
							"/approve — allow\n"+
							"/deny — deny",
							shortSID(s.SessionID), s.PendingPermission.ToolName,
							s.PendingPermission.InputPreview)
						b.messageSender(frontendID, msg)
					}
				}

				// Periodically clear old entries (keep last 5 min)
				if len(notified) > 100 {
					notified = make(map[string]bool)
				}
			}
		}
	}()
}
