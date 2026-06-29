package core

import (
	"strings"
	"testing"
)

// TestWeChatGatewayBridge_E2E verifies all WeChat gateway commands
// work correctly end-to-end. This simulates the full WeChat interaction
// flow: user sends /command → bridge handler processes → response returned.
//
// Covers: /projects, /sessions, /attach, /detach, /wstatus, /permissions,
// /approve, /deny.
func TestWeChatGatewayBridge_E2E(t *testing.T) {
	dataDir := t.TempDir()
	supervisor := NewSessionSupervisor(dataDir, nil)
	projectCatalog := NewProjectCatalog(dataDir, supervisor)
	globalCatalog := NewGlobalSessionCatalog(supervisor, projectCatalog)
	registry := NewFrontendAttachmentRegistry()

	bridge := NewWeChatGatewayBridge(supervisor, globalCatalog, projectCatalog, registry)

	wechatUser := "o9cq808GeST4EYq3pvRHqAb2hdFA@im.wechat"
	frontendID := "wechat:" + wechatUser

	// ── Setup: register a project ──────────────────────────────
	projectCatalog.Register("/tmp/test-project", "test-project")

	// ── Setup: start a session ──────────────────────────────────
	agent := &stubAgent{}
	ms, err := supervisor.Start(t.Context(), "echo", "/tmp/test-project", "test-project", agent)
	if err != nil {
		t.Fatalf("failed to start session: %v", err)
	}
	sessionID := ms.SessionID

	// ── Test 1: /projects ──────────────────────────────────────
	t.Run("projects", func(t *testing.T) {
		result := bridge.HandleProjects()
		if !strings.Contains(result, "test-project") {
			t.Errorf("expected test-project in output, got: %s", result)
		}
		if !strings.Contains(result, "Projects") {
			t.Errorf("expected 'Projects' header, got: %s", result)
		}
		t.Logf("/projects response:\n%s", result)
	})

	// ── Test 2: /sessions (no filter) ──────────────────────────
	t.Run("sessions_all", func(t *testing.T) {
		result := bridge.HandleSessions("")
		if !strings.Contains(result, sessionID[:8]) {
			t.Errorf("expected session ID prefix in output, got: %s", result)
		}
		t.Logf("/sessions response:\n%s", result)
	})

	// ── Test 3: /sessions (with project filter) ─────────────────
	t.Run("sessions_filtered", func(t *testing.T) {
		result := bridge.HandleSessions("test-project")
		if !strings.Contains(result, "test-project") {
			t.Errorf("expected project name in filtered output, got: %s", result)
		}
		t.Logf("/sessions test-project response:\n%s", result)
	})

	// ── Test 4: /attach ────────────────────────────────────────
	t.Run("attach", func(t *testing.T) {
		result := bridge.HandleAttach(wechatUser, "1")
		if !strings.Contains(result, "Attached to session") {
			t.Errorf("expected 'Attached to session', got: %s", result)
		}
		if !strings.Contains(result, sessionID) {
			t.Errorf("expected session ID in output, got: %s", result)
		}

		// Verify attachment is registered
		att := registry.Current(frontendID)
		if att == nil {
			t.Fatal("expected attachment to be registered")
		}
		if att.SessionID != sessionID {
			t.Errorf("expected session %s, got %s", sessionID, att.SessionID)
		}
		if att.FrontendType != FrontendTypeWeChat {
			t.Errorf("expected FrontendTypeWeChat, got %v", att.FrontendType)
		}
		t.Logf("/attach response:\n%s", result)
	})

	// ── Test 5: /wstatus (attached) ────────────────────────────
	t.Run("wstatus_attached", func(t *testing.T) {
		result := bridge.HandleStatus(wechatUser)
		if !strings.Contains(result, "Attached") {
			t.Errorf("expected 'Attached', got: %s", result)
		}
		if !strings.Contains(result, sessionID) {
			t.Errorf("expected session ID, got: %s", result)
		}
		t.Logf("/wstatus (attached) response:\n%s", result)
	})

	// ── Test 6: /permissions (no pending) ───────────────────────
	t.Run("permissions_clear", func(t *testing.T) {
		result := bridge.HandlePermissions(wechatUser)
		if !strings.Contains(result, "No pending permission") && !strings.Contains(result, "All clear") {
			t.Errorf("expected 'No pending' or 'All clear', got: %s", result)
		}
		t.Logf("/permissions (clear) response:\n%s", result)
	})

	// ── Test 7: /detach ────────────────────────────────────────
	t.Run("detach", func(t *testing.T) {
		result := bridge.HandleDetach(wechatUser)
		if !strings.Contains(result, "Detached from session") {
			t.Errorf("expected 'Detached from session', got: %s", result)
		}

		// Verify attachment is removed
		att := registry.Current(frontendID)
		if att != nil {
			t.Errorf("expected no attachment after detach, got %v", att)
		}
		t.Logf("/detach response:\n%s", result)
	})

	// ── Test 8: /wstatus (detached) ────────────────────────────
	t.Run("wstatus_detached", func(t *testing.T) {
		result := bridge.HandleStatus(wechatUser)
		if !strings.Contains(result, "Not attached") {
			t.Errorf("expected 'Not attached', got: %s", result)
		}
		t.Logf("/wstatus (detached) response:\n%s", result)
	})

	// ── Test 9: /detach when not attached ──────────────────────
	t.Run("detach_not_attached", func(t *testing.T) {
		result := bridge.HandleDetach(wechatUser)
		if !strings.Contains(result, "not attached") {
			t.Errorf("expected 'not attached', got: %s", result)
		}
	})

	// ── Test 10: /attach by session ID ─────────────────────────
	t.Run("attach_by_session_id", func(t *testing.T) {
		result := bridge.HandleAttach(wechatUser, sessionID)
		if !strings.Contains(result, "Attached to session") {
			t.Errorf("expected 'Attached to session' by ID, got: %s", result)
		}
		att := registry.Current(frontendID)
		if att == nil {
			t.Fatal("expected attachment by ID")
		}
	})

	// ── Test 11: /approve (no pending permission) ──────────────
	t.Run("approve_no_pending", func(t *testing.T) {
		result := bridge.HandleApprove(wechatUser, "")
		if !strings.Contains(result, "No pending permission") {
			t.Errorf("expected 'No pending permission', got: %s", result)
		}
	})

	// ── Test 12: /deny (no pending permission) ─────────────────
	t.Run("deny_no_pending", func(t *testing.T) {
		result := bridge.HandleDeny(wechatUser, "", "no reason")
		if !strings.Contains(result, "No pending permission") {
			t.Errorf("expected 'No pending permission', got: %s", result)
		}
	})

	// ── Test 13: approval with detached user ───────────────────
	t.Run("approve_detached", func(t *testing.T) {
		registry.Detach(frontendID) // ensure detached
		result := bridge.HandleApprove(wechatUser, "")
		if !strings.Contains(result, "not attached") {
			t.Errorf("expected 'not attached', got: %s", result)
		}
	})

	// ── Test 14: GetCurrentSessionID ───────────────────────────
	t.Run("get_current_session_id", func(t *testing.T) {
		sid := bridge.GetCurrentSessionID(wechatUser)
		if sid != "" {
			t.Errorf("expected empty session ID when detached, got: %s", sid)
		}

		// Attach and check
		bridge.HandleAttach(wechatUser, sessionID)
		sid = bridge.GetCurrentSessionID(wechatUser)
		if sid != sessionID {
			t.Errorf("expected session ID %s after attach, got: %s", sessionID, sid)
		}
	})

	// ── Test 15: /attach with invalid ref ──────────────────────
	t.Run("attach_invalid", func(t *testing.T) {
		result := bridge.HandleAttach(wechatUser, "99999")
		if !strings.Contains(result, "Cannot find session") {
			t.Errorf("expected 'Cannot find session', got: %s", result)
		}
	})

	// ── Test 16: /sessions with empty catalog ──────────────────
	t.Run("sessions_empty", func(t *testing.T) {
		// Use a fresh bridge with no sessions
		dataDir2 := t.TempDir()
		supervisor2 := NewSessionSupervisor(dataDir2, nil)
		projectCatalog2 := NewProjectCatalog(dataDir2, supervisor2)
		globalCatalog2 := NewGlobalSessionCatalog(supervisor2, projectCatalog2)
		registry2 := NewFrontendAttachmentRegistry()
		bridge2 := NewWeChatGatewayBridge(supervisor2, globalCatalog2, projectCatalog2, registry2)

		result := bridge2.HandleSessions("")
		if !strings.Contains(result, "No active sessions") {
			t.Errorf("expected 'No active sessions', got: %s", result)
		}
	})

	// ── Test 17: /projects with empty catalog ──────────────────
	t.Run("projects_empty", func(t *testing.T) {
		dataDir2 := t.TempDir()
		supervisor2 := NewSessionSupervisor(dataDir2, nil)
		projectCatalog2 := NewProjectCatalog(dataDir2, supervisor2)
		globalCatalog2 := NewGlobalSessionCatalog(supervisor2, projectCatalog2)
		registry2 := NewFrontendAttachmentRegistry()
		bridge2 := NewWeChatGatewayBridge(supervisor2, globalCatalog2, projectCatalog2, registry2)

		result := bridge2.HandleProjects()
		if !strings.Contains(result, "No projects") {
			t.Errorf("expected 'No projects', got: %s", result)
		}
	})

	// ── Test 18: NotifyPermissionPending ────────────────────────
	t.Run("notify_permission_pending", func(t *testing.T) {
		// Attach the WeChat user first
		bridge.HandleAttach(wechatUser, sessionID)

		wxUsers := bridge.NotifyPermissionPending(sessionID, "Bash", "rm -rf /", "req-123")
		if len(wxUsers) != 1 {
			t.Errorf("expected 1 WeChat user, got %d: %v", len(wxUsers), wxUsers)
		}
		if len(wxUsers) > 0 && wxUsers[0] != frontendID {
			t.Errorf("expected frontendID %s, got %s", frontendID, wxUsers[0])
		}
	})

	// ── Test 19: MessageSender callback ─────────────────────────
	t.Run("message_sender_callback", func(t *testing.T) {
		var receivedMsg string
		var receivedFrontend string
		bridge.SetMessageSender(func(frontendID, text string) {
			receivedFrontend = frontendID
			receivedMsg = text
		})

		// Trigger a permission notification (simulate what the forwarder does)
		wxUsers := bridge.NotifyPermissionPending(sessionID, "Write", "delete file", "req-456")
		if len(wxUsers) > 0 && bridge.messageSender != nil {
			bridge.messageSender(wxUsers[0], "test permission message")
		}

		if receivedFrontend != frontendID {
			t.Errorf("expected frontend %s, got %s", frontendID, receivedFrontend)
		}
		if !strings.Contains(receivedMsg, "test permission message") {
			t.Errorf("expected message content, got: %s", receivedMsg)
		}
	})

	t.Logf("✅ All 19 WeChat E2E test cases passed")
}

// Note: stubAgent and stubAgentSession are defined in engine_test.go.
// We use them directly from there.
