package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// GatewayWriteHandler exposes the session control API over HTTP.
// It wraps a SessionSupervisor and provides JSON request/response handling
// for: session.start, session.list, session.status, session.send,
// session.stop, session.subscribe, session.attach, session.detach,
// project.list, permission.approve, permission.deny.
//
// The handler is designed to be mounted on an HTTP mux or run as a
// standalone localhost TCP server. All methods require explicit
// session_id parameters - no implicit "current session" guessing.
type GatewayWriteHandler struct {
	supervisor         *SessionSupervisor
	projectCatalog     *ProjectCatalog
	catalog            *GlobalSessionCatalog
	attachmentRegistry *FrontendAttachmentRegistry
	dataDir            string

	// wechatNotifier is called to send a message to WeChat users.
	// nil means WeChat notification is not configured.
	wechatNotifier func(projectID, text string)

	// agentOpts is a set of default options merged into every agent created
	// via session.start (e.g. provider config, model, mode).
	agentOpts map[string]any

	mu       sync.Mutex
	listener net.Listener
	server   *http.Server
}

// GatewayRequest is the JSON-RPC-style request envelope.
type GatewayRequest struct {
	ID     string         `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

// GatewayResponse is the JSON-RPC-style response envelope.
type GatewayResponse struct {
	ID        string `json:"id"`
	OK        bool   `json:"ok"`
	Data      any    `json:"data,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Message   string `json:"message,omitempty"`
}

// NewGatewayWriteHandler creates a new handler wrapping the given supervisor.
func NewGatewayWriteHandler(supervisor *SessionSupervisor, dataDir string) *GatewayWriteHandler {
	return &GatewayWriteHandler{
		supervisor:         supervisor,
		dataDir:            dataDir,
		attachmentRegistry: NewFrontendAttachmentRegistry(),
	}
}

// SetCatalogs sets the project and session catalogs for cross-project operations.
func (h *GatewayWriteHandler) SetCatalogs(projectCatalog *ProjectCatalog, catalog *GlobalSessionCatalog) {
	h.projectCatalog = projectCatalog
	h.catalog = catalog
}

// SetWeChatNotifier sets a callback that sends messages to WeChat users.
// The callback receives a projectID and text message.
func (h *GatewayWriteHandler) SetWeChatNotifier(notifier func(projectID, text string)) {
	h.wechatNotifier = notifier
}

// SetDefaultAgentOptions sets options (providers, model, mode, etc.) that are
// merged into every agent created via session.start. This bridges the gap
// between the Engine's provider config and the Gateway's agent creation.
func (h *GatewayWriteHandler) SetDefaultAgentOptions(opts map[string]any) {
	h.agentOpts = opts
}

// AttachmentRegistry returns the frontend attachment registry.
func (h *GatewayWriteHandler) AttachmentRegistry() *FrontendAttachmentRegistry {
	return h.attachmentRegistry
}

// ListenAndServe starts the write gateway on the given address.
// Use "127.0.0.1:0" for a random port. Returns the actual listening address.
// The listener stays alive for the lifetime of the daemon. A background
// liveness checker verifies the port periodically and logs if it dies.
func (h *GatewayWriteHandler) ListenAndServe(addr string) (string, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return "", fmt.Errorf("gateway_write: listen: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api", h.handleAPI)
	mux.HandleFunc("/health", h.handleHealth)
	mux.HandleFunc("/subscribe", h.handleSubscribe)

	server := &http.Server{Handler: mux, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}

	h.mu.Lock()
	h.listener = listener
	h.server = server
	h.mu.Unlock()

	actualAddr := listener.Addr().String()

	// Serve in background goroutine. The liveness checker below
	// detects if this goroutine exits prematurely.
	go func() {
		slog.Info("gateway_write: serve starting", "addr", actualAddr)
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			slog.Error("gateway_write: serve exited with error", "error", err, "addr", actualAddr)
		}
		slog.Info("gateway_write: serve returned", "addr", actualAddr)
	}()

	slog.Info("gateway_write: listening", "addr", actualAddr)

	// Liveness checker: periodically verify the port is still alive.
	go h.runLivenessCheck(actualAddr)

	return actualAddr, nil
}

// runLivenessCheck periodically dials the port to verify it is still
// accepting connections. Emits ERROR logs on failure.
func (h *GatewayWriteHandler) runLivenessCheck(addr string) {
	time.Sleep(3 * time.Second) // initial settle

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	failures := 0
	for range ticker.C {
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			failures++
			slog.Error("gateway_write: liveness check FAILED",
				"addr", addr, "consecutive_failures", failures, "error", err)
		} else {
			conn.Close()
			if failures > 0 {
				slog.Info("gateway_write: listener recovered", "addr", addr)
			}
			failures = 0
		}
	}
}

// Addr returns the listening address or empty string if not started.
func (h *GatewayWriteHandler) Addr() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listener != nil {
		return h.listener.Addr().String()
	}
	return ""
}

// Shutdown gracefully stops the server.
func (h *GatewayWriteHandler) Shutdown() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return h.server.Shutdown(ctx)
	}
	return nil
}

// HandleHTTP mounts all gateway routes on the given mux at prefix.
// Use this to integrate with an existing HTTP server.
func (h *GatewayWriteHandler) HandleHTTP(mux *http.ServeMux, prefix string) {
	mux.HandleFunc(prefix+"/api", h.handleAPI)
	mux.HandleFunc(prefix+"/health", h.handleHealth)
	mux.HandleFunc(prefix+"/subscribe", h.handleSubscribe)
}

// ── HTTP handlers ───────────────────────────────────────────────────

func (h *GatewayWriteHandler) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeHTTPJSON(w, http.StatusOK, GatewayResponse{
		OK:   true,
		Data: map[string]any{"status": "ok", "active_sessions": h.supervisor.ActiveCount()},
	})
}

func (h *GatewayWriteHandler) handleAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeHTTPJSON(w, http.StatusMethodNotAllowed, GatewayResponse{
			OK:        false,
			ErrorCode: "method_not_allowed",
			Message:   "use POST",
		})
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeHTTPJSON(w, http.StatusBadRequest, GatewayResponse{
			OK:        false,
			ErrorCode: "bad_request",
			Message:   "cannot read body",
		})
		return
	}

	var req GatewayRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeHTTPJSON(w, http.StatusBadRequest, GatewayResponse{
			OK:        false,
			ErrorCode: "bad_request",
			Message:   "invalid JSON: " + err.Error(),
		})
		return
	}

	resp := h.dispatch(r.Context(), req)
	writeHTTPJSON(w, http.StatusOK, resp)
}

func (h *GatewayWriteHandler) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeHTTPJSON(w, http.StatusMethodNotAllowed, GatewayResponse{
			OK:        false,
			ErrorCode: "method_not_allowed",
			Message:   "use GET for SSE subscription",
		})
		return
	}

	sessionID := r.URL.Query().Get("session_id")
	frontendID := r.URL.Query().Get("frontend_id")
	if sessionID == "" {
		writeHTTPJSON(w, http.StatusBadRequest, GatewayResponse{
			OK:        false,
			ErrorCode: "bad_request",
			Message:   "session_id is required",
		})
		return
	}
	if frontendID == "" {
		frontendID = fmt.Sprintf("http-%d", time.Now().UnixNano())
	}

	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	flusher, ok := w.(http.Flusher)
	if !ok {
		slog.Error("gateway_write: streaming not supported")
		return
	}

	sub, err := h.supervisor.Subscribe(sessionID, frontendID)
	if err != nil {
		fmt.Fprintf(w, "event: error\ndata: {\"error\": \"%s\"}\n\n", err.Error())
		flusher.Flush()
		return
	}
	defer h.supervisor.Unsubscribe(sessionID, frontendID)

	// Send initial connected event
	fmt.Fprintf(w, "event: connected\ndata: {\"session_id\": \"%s\"}\n\n", sessionID)
	flusher.Flush()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-sub.C:
			if !ok {
				return
			}
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Type, data)
			flusher.Flush()
		}
	}
}

// ── Dispatch ────────────────────────────────────────────────────────

func (h *GatewayWriteHandler) dispatch(ctx context.Context, req GatewayRequest) GatewayResponse {
	switch req.Method {
	case "session.start":
		return h.handleSessionStart(ctx, req)
	case "session.list":
		return h.handleSessionList(ctx, req)
	case "session.status":
		return h.handleSessionStatus(ctx, req)
	case "session.send":
		return h.handleSessionSend(ctx, req)
	case "session.stop":
		return h.handleSessionStop(ctx, req)
	case "session.subscribe":
		return h.handleSessionSubscribeInfo(ctx, req)
	case "session.attach":
		return h.handleSessionAttach(ctx, req)
	case "session.detach":
		return h.handleSessionDetach(ctx, req)
	case "session.current":
		return h.handleSessionCurrent(ctx, req)
	case "project.list":
		return h.handleProjectList(ctx, req)
	case "project.register":
		return h.handleProjectRegister(ctx, req)
	case "notify.wechat":
		return h.handleNotifyWeChat(ctx, req)
	case "permission.approve":
		return h.handlePermissionApprove(ctx, req)
	case "permission.deny":
		return h.handlePermissionDeny(ctx, req)
	case "ping":
		return GatewayResponse{ID: req.ID, OK: true, Data: map[string]string{"pong": "ok"}}
	default:
		return GatewayResponse{
			ID:        req.ID,
			OK:        false,
			ErrorCode: "unknown_method",
			Message:   fmt.Sprintf("unknown method: %s", req.Method),
		}
	}
}

// ── Method handlers ─────────────────────────────────────────────────

func (h *GatewayWriteHandler) handleSessionStart(ctx context.Context, req GatewayRequest) GatewayResponse {
	agentType, _ := req.Params["agent_type"].(string)
	workDir, _ := req.Params["work_dir"].(string)
	projectID, _ := req.Params["project_id"].(string)

	if agentType == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "agent_type is required"}
	}
	if workDir == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "work_dir is required"}
	}
	if projectID == "" {
		projectID = "default"
	}

	// Merge default agent options (providers, model, etc.) with request params
	opts := map[string]any{
		"work_dir":    workDir,
		"cc_data_dir": h.dataDir,
		"cc_project":  projectID,
	}
	if h.agentOpts != nil {
		for k, v := range h.agentOpts {
			if _, exists := opts[k]; !exists {
				opts[k] = v
			}
		}
	}

	// Create agent via the factory
	agent, err := CreateAgent(agentType, opts)
	if err != nil {
		return GatewayResponse{
			ID:        req.ID,
			OK:        false,
			ErrorCode: "agent_create_failed",
			Message:   fmt.Sprintf("cannot create agent: %v", err),
		}
	}

	// Apply provider configuration if agent supports it
	if ps, ok := agent.(ProviderSwitcher); ok && h.agentOpts != nil {
		if providers, ok := h.agentOpts["providers"]; ok {
			if providerList, ok := providers.([]ProviderConfig); ok && len(providerList) > 0 {
				ps.SetProviders(providerList)
				if activeProvider, ok := h.agentOpts["provider"].(string); ok {
					ps.SetActiveProvider(activeProvider)
				}
			}
		}
	}

	ms, err := h.supervisor.Start(ctx, agentType, workDir, projectID, agent)
	if err != nil {
		return GatewayResponse{
			ID:        req.ID,
			OK:        false,
			ErrorCode: "session_start_failed",
			Message:   err.Error(),
		}
	}

	return GatewayResponse{
		ID:  req.ID,
		OK:  true,
		Data: ms.Info(),
	}
}

func (h *GatewayWriteHandler) handleSessionList(ctx context.Context, req GatewayRequest) GatewayResponse {
	projectID, _ := req.Params["project_id"].(string)
	statusFilter, _ := req.Params["status"].(string)

	sessions := h.supervisor.List(projectID, statusFilter)
	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]any{"sessions": sessions},
	}
}

func (h *GatewayWriteHandler) handleSessionStatus(ctx context.Context, req GatewayRequest) GatewayResponse {
	sessionID, _ := req.Params["session_id"].(string)
	if sessionID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "session_id is required"}
	}

	ms, err := h.supervisor.Get(sessionID)
	if err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "session_not_found", Message: err.Error()}
	}

	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: ms.Info(),
	}
}

func (h *GatewayWriteHandler) handleSessionSend(ctx context.Context, req GatewayRequest) GatewayResponse {
	sessionID, _ := req.Params["session_id"].(string)
	text, _ := req.Params["text"].(string)

	if sessionID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "session_id is required"}
	}
	if text == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "text is required"}
	}

	if err := h.supervisor.Send(sessionID, text); err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "send_failed", Message: err.Error()}
	}

	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]string{"status": "accepted"},
	}
}

func (h *GatewayWriteHandler) handleSessionStop(ctx context.Context, req GatewayRequest) GatewayResponse {
	sessionID, _ := req.Params["session_id"].(string)
	if sessionID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "session_id is required"}
	}

	if err := h.supervisor.Stop(sessionID); err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "stop_failed", Message: err.Error()}
	}

	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]string{"status": "stopped"},
	}
}

func (h *GatewayWriteHandler) handleSessionSubscribeInfo(ctx context.Context, req GatewayRequest) GatewayResponse {
	sessionID, _ := req.Params["session_id"].(string)
	if sessionID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "session_id is required"}
	}

	// Verify session exists
	_, err := h.supervisor.Get(sessionID)
	if err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "session_not_found", Message: err.Error()}
	}

	// Return subscription info
	return GatewayResponse{
		ID:  req.ID,
		OK:  true,
		Data: map[string]any{
			"session_id":    sessionID,
			"subscribe_url": "/subscribe?session_id=" + sessionID,
			"transport":     "sse",
		},
	}
}

// ── Project methods ─────────────────────────────────────────────────

func (h *GatewayWriteHandler) handleProjectList(ctx context.Context, req GatewayRequest) GatewayResponse {
	if h.projectCatalog == nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "not_available", Message: "project catalog not configured"}
	}
	projects := h.projectCatalog.List()
	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]any{"projects": projects},
	}
}

func (h *GatewayWriteHandler) handleProjectRegister(ctx context.Context, req GatewayRequest) GatewayResponse {
	workDir, _ := req.Params["work_dir"].(string)
	displayName, _ := req.Params["display_name"].(string)
	if workDir == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "work_dir is required"}
	}
	if h.projectCatalog == nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "not_available", Message: "project catalog not configured"}
	}
	projectID, err := h.projectCatalog.Register(workDir, displayName)
	if err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "register_failed", Message: err.Error()}
	}
	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]any{"project_id": projectID},
	}
}

func (h *GatewayWriteHandler) handleNotifyWeChat(ctx context.Context, req GatewayRequest) GatewayResponse {
	projectID, _ := req.Params["project_id"].(string)
	text, _ := req.Params["text"].(string)
	if text == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "text is required"}
	}
	if h.wechatNotifier == nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "not_available", Message: "WeChat notifier not configured"}
	}
	h.wechatNotifier(projectID, text)
	return GatewayResponse{ID: req.ID, OK: true, Data: map[string]string{"status": "sent"}}
}

// ── Attachment methods ──────────────────────────────────────────────

func (h *GatewayWriteHandler) handleSessionAttach(ctx context.Context, req GatewayRequest) GatewayResponse {
	frontendID, _ := req.Params["frontend_id"].(string)
	sessionID, _ := req.Params["session_id"].(string)
	frontendType, _ := req.Params["frontend_type"].(string)

	if frontendID == "" || sessionID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "frontend_id and session_id are required"}
	}

	ms, err := h.supervisor.Get(sessionID)
	if err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "session_not_found", Message: err.Error()}
	}

	ft := FrontendTypeTerminal
	if frontendType == "wechat" {
		ft = FrontendTypeWeChat
	}

	att := h.attachmentRegistry.Attach(frontendID, ft, ms.ProjectID, sessionID, false)
	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]any{
			"frontend_id": att.FrontendID,
			"session_id":  att.SessionID,
			"attached_at": att.AttachedAt,
		},
	}
}

func (h *GatewayWriteHandler) handleSessionDetach(ctx context.Context, req GatewayRequest) GatewayResponse {
	frontendID, _ := req.Params["frontend_id"].(string)
	if frontendID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "frontend_id is required"}
	}

	att := h.attachmentRegistry.Detach(frontendID)
	if att == nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "not_attached", Message: "frontend is not attached to any session"}
	}
	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]string{"status": "detached"},
	}
}

func (h *GatewayWriteHandler) handleSessionCurrent(ctx context.Context, req GatewayRequest) GatewayResponse {
	frontendID, _ := req.Params["frontend_id"].(string)
	if frontendID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "frontend_id is required"}
	}

	att := h.attachmentRegistry.Current(frontendID)
	if att == nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "not_attached", Message: "frontend is not attached to any session"}
	}
	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: att,
	}
}

// ── Permission methods ──────────────────────────────────────────────

func (h *GatewayWriteHandler) handlePermissionApprove(ctx context.Context, req GatewayRequest) GatewayResponse {
	sessionID, _ := req.Params["session_id"].(string)
	requestID, _ := req.Params["request_id"].(string)

	if sessionID == "" || requestID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "session_id and request_id are required"}
	}

	ms, err := h.supervisor.Get(sessionID)
	if err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "session_not_found", Message: err.Error()}
	}

	result := PermissionResult{Behavior: "allow"}
	if err := ms.RespondPermission(requestID, result); err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "approve_failed", Message: err.Error()}
	}

	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]string{"status": "approved"},
	}
}

func (h *GatewayWriteHandler) handlePermissionDeny(ctx context.Context, req GatewayRequest) GatewayResponse {
	sessionID, _ := req.Params["session_id"].(string)
	requestID, _ := req.Params["request_id"].(string)
	reason, _ := req.Params["reason"].(string)

	if sessionID == "" || requestID == "" {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "bad_request", Message: "session_id and request_id are required"}
	}

	ms, err := h.supervisor.Get(sessionID)
	if err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "session_not_found", Message: err.Error()}
	}

	result := PermissionResult{Behavior: "deny", Message: reason}
	if err := ms.RespondPermission(requestID, result); err != nil {
		return GatewayResponse{ID: req.ID, OK: false, ErrorCode: "deny_failed", Message: err.Error()}
	}

	return GatewayResponse{
		ID:   req.ID,
		OK:   true,
		Data: map[string]string{"status": "denied"},
	}
}

// ── Helpers ─────────────────────────────────────────────────────────

func writeHTTPJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
