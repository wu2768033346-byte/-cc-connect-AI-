// Package core — SessionSupervisor
//
// SessionSupervisor is the daemon-level session registry that owns all
// ManagedSessions. It is the single source of truth for session lifecycle:
// creation, query, send, subscribe, and shutdown. Only the supervisor
// creates and destroys AgentSession processes; terminals and WeChat are
// frontends that interact through the supervisor's API.
//
// Key properties:
//   - Daemon owns all child processes (AgentSession)
//   - Sessions survive individual requests (not request-scoped)
//   - One AgentSession per ManagedSession
//   - Multiple frontends can subscribe to the same session
//   - Event fan-out: single goroutine reads AgentSession.Events(),
//     broadcasts to all subscribers via SessionEventHub
//   - Thread-safe for concurrent access
//   - Shutdown stops all managed sessions and cleans up child processes

package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// ErrSessionNotFound is returned when a session ID is not found in the supervisor.
var ErrSessionNotFound = errors.New("session not found")

// ErrSessionNotRunning is returned when an operation requires a running session.
var ErrSessionNotRunning = errors.New("session is not running")

// ErrSupervisorClosed is returned when operating on a closed supervisor.
var ErrSupervisorClosed = errors.New("session supervisor is closed")

// ManagedSessionState represents the lifecycle state of a managed session.
type ManagedSessionState string

const (
	SessionStateStarting          ManagedSessionState = "starting"
	SessionStateIdle              ManagedSessionState = "idle"
	SessionStateRunning           ManagedSessionState = "running"
	SessionStateWaitingPermission ManagedSessionState = "waiting_permission"
	SessionStateStopping          ManagedSessionState = "stopping"
	SessionStateExited            ManagedSessionState = "exited"
	SessionStateFailed            ManagedSessionState = "failed"
)

// PendingPermission holds information about a pending permission request.
type PendingPermission struct {
	RequestID   string    `json:"request_id"`
	ToolName    string    `json:"tool_name"`
	InputPreview string   `json:"input_preview"`
	CreatedAt   time.Time `json:"created_at"`
}

// ManagedSessionInfo is a lightweight snapshot of a managed session for listing.
type ManagedSessionInfo struct {
	ProjectID            string               `json:"project_id"`
	SessionID            string               `json:"session_id"`
	AgentType            string               `json:"agent_type"`
	WorkDir              string               `json:"work_dir"`
	Status               ManagedSessionState  `json:"status"`
	StartedAt            time.Time            `json:"started_at"`
	LastActivityAt       time.Time            `json:"last_activity_at"`
	AttachedFrontendCount int                 `json:"attached_frontend_count"`
	PendingPermission    *PendingPermission   `json:"pending_permission,omitempty"`
}

// ManagedSession wraps an AgentSession with metadata and event fan-out.
// It is owned by SessionSupervisor and must not be created directly.
type ManagedSession struct {
	ProjectID            string
	SessionID            string
	AgentType            string
	WorkDir              string
	Status               ManagedSessionState
	StartedAt            time.Time
	LastActivityAt       time.Time
	AttachedFrontendCount int
	PendingPermission    *PendingPermission

	agent        Agent
	agentSession AgentSession
	hub          *SessionEventHub

	mu          sync.RWMutex
	subscribers map[string]*Subscription // frontendKey -> hub Subscription
	ctx         context.Context
	cancel      context.CancelFunc
	exitInfo    *ExitInfo
}

// ExitInfo records how a session exited.
type ExitInfo struct {
	ExitCode int
	Category string
	ExitedAt time.Time
}

// SessionSupervisor is the daemon-level owner of all managed sessions.
// It creates, tracks, and stops ManagedSessions. Thread-safe.
type SessionSupervisor struct {
	mu       sync.RWMutex
	sessions map[string]*ManagedSession // sessionID -> *ManagedSession
	hub      *SessionEventHub
	dataDir  string
	closed   bool
}

// NewSessionSupervisor creates a new supervisor with a shared event hub.
// dataDir is the cc-connect data directory for persistence (reserved for future use).
func NewSessionSupervisor(dataDir string, hub *SessionEventHub) *SessionSupervisor {
	if hub == nil {
		hub = NewSessionEventHub()
	}
	return &SessionSupervisor{
		sessions: make(map[string]*ManagedSession),
		hub:      hub,
		dataDir:  dataDir,
	}
}

// Hub returns the supervisor's shared event hub.
func (ss *SessionSupervisor) Hub() *SessionEventHub {
	return ss.hub
}

// Start creates a new managed session by starting an agent process.
// agentType: "claudecode" or "codex"
// workDir: absolute path to the project working directory
// projectID: project identifier for scoping
// Returns the managed session or an error.
func (ss *SessionSupervisor) Start(ctx context.Context, agentType, workDir, projectID string, agent Agent) (*ManagedSession, error) {
	ss.mu.Lock()
	if ss.closed {
		ss.mu.Unlock()
		return nil, ErrSupervisorClosed
	}
	ss.mu.Unlock()

	if agent == nil {
		return nil, fmt.Errorf("agent must not be nil")
	}

	// Generate a unique session ID
	sessionID := generateSessionID()

	ms := &ManagedSession{
		ProjectID:     projectID,
		SessionID:     sessionID,
		AgentType:     agentType,
		WorkDir:       workDir,
		Status:        SessionStateStarting,
		StartedAt:     time.Now(),
		LastActivityAt: time.Now(),
		agent:         agent,
		hub:           ss.hub,
		subscribers:   make(map[string]*Subscription),
	}

	msCtx, cancel := context.WithCancel(context.Background())
	ms.ctx = msCtx
	ms.cancel = cancel

	// Register in supervisor before starting the agent
	ss.mu.Lock()
	ss.sessions[sessionID] = ms
	ss.mu.Unlock()

	// Start the agent session
	agentSession, err := agent.StartSession(msCtx, "")
	if err != nil {
		ms.Status = SessionStateFailed
		ms.exitInfo = &ExitInfo{
			Category: "start_failed",
			ExitedAt: time.Now(),
		}
		ss.publishSessionStatus(ms)
		slog.Error("session_supervisor: failed to start agent session",
			"session_id", sessionID,
			"agent_type", agentType,
			"error", err,
		)
		return ms, fmt.Errorf("start agent session: %w", err)
	}

	ms.agentSession = agentSession
	ms.Status = SessionStateIdle
	ms.LastActivityAt = time.Now()

	// Start the event loop goroutine
	go ms.runEventLoop()

	ss.publishSessionStatus(ms)
	slog.Info("session_supervisor: session started",
		"session_id", sessionID,
		"agent_type", agentType,
		"work_dir", workDir,
		"project_id", projectID,
	)

	return ms, nil
}

// Get returns a managed session by ID, or ErrSessionNotFound.
func (ss *SessionSupervisor) Get(sessionID string) (*ManagedSession, error) {
	ss.mu.RLock()
	defer ss.mu.RUnlock()

	if ss.closed {
		return nil, ErrSupervisorClosed
	}

	ms, ok := ss.sessions[sessionID]
	if !ok {
		return nil, ErrSessionNotFound
	}
	return ms, nil
}

// List returns all managed sessions, optionally filtered by project or status.
func (ss *SessionSupervisor) List(projectID, statusFilter string) []ManagedSessionInfo {
	ss.mu.RLock()
	defer ss.mu.RUnlock()

	result := make([]ManagedSessionInfo, 0, len(ss.sessions))
	for _, ms := range ss.sessions {
		if projectID != "" && ms.ProjectID != projectID {
			continue
		}
		ms.mu.RLock()
		status := ms.Status
		ms.mu.RUnlock()
		if statusFilter != "" && string(status) != statusFilter {
			continue
		}
		result = append(result, ms.Info())
	}
	return result
}

// Stop stops a managed session gracefully. Returns nil on success.
func (ss *SessionSupervisor) Stop(sessionID string) error {
	ms, err := ss.Get(sessionID)
	if err != nil {
		return err
	}
	return ms.Stop()
}

// Send sends a text message to a managed session's agent.
func (ss *SessionSupervisor) Send(sessionID, text string) error {
	ms, err := ss.Get(sessionID)
	if err != nil {
		return err
	}
	return ms.Send(text)
}

// Subscribe subscribes a frontend to a session's event stream.
// The returned channel receives SessionEvent values.
// frontendKey is an opaque identifier for the subscribing frontend.
func (ss *SessionSupervisor) Subscribe(sessionID, frontendKey string) (*Subscription, error) {
	ms, err := ss.Get(sessionID)
	if err != nil {
		return nil, err
	}
	return ms.Subscribe(frontendKey), nil
}

// Unsubscribe removes a frontend subscription from a session.
func (ss *SessionSupervisor) Unsubscribe(sessionID, frontendKey string) error {
	ms, err := ss.Get(sessionID)
	if err != nil {
		return err
	}
	ms.Unsubscribe(frontendKey)
	return nil
}

// Shutdown stops all managed sessions and marks the supervisor as closed.
// Must be called during daemon shutdown.
func (ss *SessionSupervisor) Shutdown() error {
	ss.mu.Lock()
	if ss.closed {
		ss.mu.Unlock()
		return nil
	}
	ss.closed = true

	// Copy sessions for shutdown
	sessions := make([]*ManagedSession, 0, len(ss.sessions))
	for _, ms := range ss.sessions {
		sessions = append(sessions, ms)
	}
	ss.mu.Unlock()

	// Stop all sessions
	var lastErr error
	for _, ms := range sessions {
		if err := ms.Stop(); err != nil {
			slog.Error("session_supervisor: error stopping session during shutdown",
				"session_id", ms.SessionID,
				"error", err,
			)
			lastErr = err
		}
	}

	// Clean up the sessions map
	ss.mu.Lock()
	ss.sessions = make(map[string]*ManagedSession)
	ss.mu.Unlock()

	slog.Info("session_supervisor: shutdown complete", "sessions_stopped", len(sessions))
	return lastErr
}

// ActiveCount returns the number of active (non-exited, non-failed) sessions.
func (ss *SessionSupervisor) ActiveCount() int {
	ss.mu.RLock()
	defer ss.mu.RUnlock()
	count := 0
	for _, ms := range ss.sessions {
		ms.mu.RLock()
		status := ms.Status
		ms.mu.RUnlock()
		if status != SessionStateExited && status != SessionStateFailed {
			count++
		}
	}
	return count
}

// ── ManagedSession methods ──────────────────────────────────────────

// Info returns a lightweight snapshot of the session.
func (ms *ManagedSession) Info() ManagedSessionInfo {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	info := ManagedSessionInfo{
		ProjectID:            ms.ProjectID,
		SessionID:            ms.SessionID,
		AgentType:            ms.AgentType,
		WorkDir:              ms.WorkDir,
		Status:               ms.Status,
		StartedAt:            ms.StartedAt,
		LastActivityAt:       ms.LastActivityAt,
		AttachedFrontendCount: len(ms.subscribers),
	}
	if ms.PendingPermission != nil {
		pp := *ms.PendingPermission
		info.PendingPermission = &pp
	}
	return info
}

// IsActive returns true if the session is in a state where it can accept messages.
func (ms *ManagedSession) IsActive() bool {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	switch ms.Status {
	case SessionStateStarting, SessionStateIdle, SessionStateRunning, SessionStateWaitingPermission:
		return true
	default:
		return false
	}
}

// Send sends a text message to the agent process.
func (ms *ManagedSession) Send(text string) error {
	ms.mu.RLock()
	as := ms.agentSession
	status := ms.Status
	ms.mu.RUnlock()

	if as == nil {
		return ErrSessionNotRunning
	}
	if status == SessionStateExited || status == SessionStateFailed {
		return ErrSessionNotRunning
	}

	ms.mu.Lock()
	ms.Status = SessionStateRunning
	ms.LastActivityAt = time.Now()
	ms.mu.Unlock()

	ms.publishSessionStatus()

	// Publish the user message so all frontends can see it
	ms.hub.Publish(SessionEvent{
		ProjectID: ms.ProjectID,
		SessionID: ms.SessionID,
		Type:      HubEventType("user.message"),
		Timestamp: time.Now(),
		Payload:   map[string]any{"content": text},
	})

	if err := as.Send(text, nil, nil); err != nil {
		return fmt.Errorf("send to agent: %w", err)
	}
	return nil
}

// RespondPermission sends a permission decision to the agent.
func (ms *ManagedSession) RespondPermission(requestID string, result PermissionResult) error {
	ms.mu.RLock()
	as := ms.agentSession
	ms.mu.RUnlock()

	if as == nil {
		return ErrSessionNotRunning
	}

	if err := as.RespondPermission(requestID, result); err != nil {
		return fmt.Errorf("respond permission: %w", err)
	}

	ms.mu.Lock()
	ms.PendingPermission = nil
	if result.Behavior == "allow" {
		ms.Status = SessionStateRunning
	} else {
		ms.Status = SessionStateIdle
	}
	ms.mu.Unlock()

	ms.publishSessionStatus()
	ms.publishPermissionResolved(requestID, result)
	return nil
}

// Stop gracefully stops the managed session.
func (ms *ManagedSession) Stop() error {
	ms.mu.Lock()
	if ms.Status == SessionStateExited || ms.Status == SessionStateFailed {
		ms.mu.Unlock()
		return nil // already stopped
	}
	ms.Status = SessionStateStopping
	ms.mu.Unlock()

	ms.publishSessionStatus()

	// Cancel the event loop context
	if ms.cancel != nil {
		ms.cancel()
	}

	// Close the agent session
	ms.mu.RLock()
	as := ms.agentSession
	ms.mu.RUnlock()

	if as != nil {
		if err := as.Close(); err != nil {
			slog.Warn("session_supervisor: error closing agent session",
				"session_id", ms.SessionID,
				"error", err,
			)
		}
	}

	ms.mu.Lock()
	ms.Status = SessionStateExited
	ms.exitInfo = &ExitInfo{
		Category: "stopped",
		ExitedAt: time.Now(),
	}
	// Close all subscriber hub subscriptions
	for key, sub := range ms.subscribers {
		ms.hub.Unsubscribe(sub)
		delete(ms.subscribers, key)
	}
	ms.mu.Unlock()

	ms.publishSessionStatus()
	ms.publishProcessExit()

	slog.Info("session_supervisor: session stopped",
		"session_id", ms.SessionID,
	)

	return nil
}

// Subscribe adds a frontend subscriber to this session's event stream.
func (ms *ManagedSession) Subscribe(frontendKey string) *Subscription {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	// If already subscribed, return existing
	if sub, ok := ms.subscribers[frontendKey]; ok {
		return sub
	}

	sub := ms.hub.Subscribe(ms.ProjectID, ms.SessionID, nil)
	if sub == nil {
		return nil
	}
	ms.subscribers[frontendKey] = sub
	ms.AttachedFrontendCount = len(ms.subscribers)
	return sub
}

// Unsubscribe removes a frontend subscription.
func (ms *ManagedSession) Unsubscribe(frontendKey string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()

	if sub, ok := ms.subscribers[frontendKey]; ok {
		ms.hub.Unsubscribe(sub)
		delete(ms.subscribers, frontendKey)
		ms.AttachedFrontendCount = len(ms.subscribers)
	}
}

// SetPendingPermission sets the pending permission for this session.
func (ms *ManagedSession) SetPendingPermission(pp *PendingPermission) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.PendingPermission = pp
	ms.Status = SessionStateWaitingPermission
}

// GetPendingPermission returns a copy of the pending permission, or nil.
func (ms *ManagedSession) GetPendingPermission() *PendingPermission {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	if ms.PendingPermission == nil {
		return nil
	}
	pp := *ms.PendingPermission
	return &pp
}

// ── Event loop ──────────────────────────────────────────────────────

// runEventLoop reads events from the AgentSession and publishes them to the hub.
// It runs in a dedicated goroutine owned by the ManagedSession.
func (ms *ManagedSession) runEventLoop() {
	ms.mu.RLock()
	events := ms.agentSession.Events()
	ms.mu.RUnlock()

	if events == nil {
		slog.Warn("session_supervisor: agent session returned nil event channel",
			"session_id", ms.SessionID,
		)
		return
	}

	for {
		select {
		case <-ms.ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				// Event channel closed — agent process exited
				ms.handleAgentExit()
				return
			}
			ms.handleAgentEvent(event)
		}
	}
}

// handleAgentEvent processes a single event from the agent and publishes to the hub.
func (ms *ManagedSession) handleAgentEvent(event Event) {
	hubEventType := mapAgentEventToHubType(event)
	payload := mapAgentEventToPayload(event)

	sessionEvent := SessionEvent{
		ProjectID: ms.ProjectID,
		SessionID: ms.SessionID,
		Type:      hubEventType,
		Timestamp: time.Now(),
		Payload:   payload,
	}

	// Update state based on event
	ms.mu.Lock()
	if event.Type == EventPermissionRequest {
		ms.PendingPermission = &PendingPermission{
			RequestID:    event.RequestID,
			ToolName:     event.ToolName,
			InputPreview: truncateString(event.ToolInput, 200),
			CreatedAt:    time.Now(),
		}
		ms.Status = SessionStateWaitingPermission
	} else if event.Done {
		if ms.Status == SessionStateRunning {
			ms.Status = SessionStateIdle
		}
	}
	ms.LastActivityAt = time.Now()
	ms.mu.Unlock()

	if err := ms.hub.Publish(sessionEvent); err != nil {
		slog.Warn("session_supervisor: failed to publish event",
			"session_id", ms.SessionID,
			"event_type", hubEventType,
			"error", err,
		)
	}
}

// handleAgentExit is called when the agent event channel closes.
func (ms *ManagedSession) handleAgentExit() {
	ms.mu.Lock()
	if ms.Status != SessionStateExited && ms.Status != SessionStateStopping {
		ms.Status = SessionStateExited
		ms.exitInfo = &ExitInfo{
			Category: "process_exit",
			ExitedAt: time.Now(),
		}
	}
	ms.mu.Unlock()

	ms.publishSessionStatus()
	ms.publishProcessExit()

	slog.Info("session_supervisor: agent process exited",
		"session_id", ms.SessionID,
	)
}

// ── Publish helpers ─────────────────────────────────────────────────

func (ms *ManagedSession) publishSessionStatus() {
	ms.mu.RLock()
	status := ms.Status
	ms.mu.RUnlock()

	ms.hub.Publish(SessionEvent{
		ProjectID: ms.ProjectID,
		SessionID: ms.SessionID,
		Type:      HubEventType("session.status"),
		Timestamp: time.Now(),
		Payload: map[string]any{
			"status": string(status),
		},
	})
}

func (ms *ManagedSession) publishProcessExit() {
	ms.mu.RLock()
	ei := ms.exitInfo
	ms.mu.RUnlock()

	if ei == nil {
		return
	}

	ms.hub.Publish(SessionEvent{
		ProjectID: ms.ProjectID,
		SessionID: ms.SessionID,
		Type:      HubEventType("process.exit"),
		Timestamp: time.Now(),
		Payload: map[string]any{
			"category": ei.Category,
			"exited_at": ei.ExitedAt,
		},
	})
}

func (ms *ManagedSession) publishPermissionResolved(requestID string, result PermissionResult) {
	ms.hub.Publish(SessionEvent{
		ProjectID: ms.ProjectID,
		SessionID: ms.SessionID,
		Type:      HubEventPermissionResolved,
		Timestamp: time.Now(),
		Payload: map[string]any{
			"request_id": requestID,
			"behavior":   result.Behavior,
			"message":    result.Message,
		},
	})
}

// ── Event mapping helpers ───────────────────────────────────────────

func mapAgentEventToHubType(event Event) HubEventType {
	switch event.Type {
	case EventText:
		if event.Done {
			return HubEventTextCompleted
		}
		return HubEventTextDelta
	case EventToolUse:
		return HubEventToolStarted
	case EventToolResult:
		return HubEventToolFinished
	case EventPermissionRequest:
		return HubEventPermissionRequested
	case EventResult:
		return HubEventTurnCompleted
	default:
		return HubEventType("agent.event")
	}
}

func mapAgentEventToPayload(event Event) map[string]any {
	payload := make(map[string]any)
	if event.Content != "" {
		payload["content"] = event.Content
	}
	if event.ToolName != "" {
		payload["tool_name"] = event.ToolName
	}
	if event.ToolInput != "" {
		payload["tool_input"] = event.ToolInput
	}
	if event.ToolResult != "" {
		payload["tool_result"] = event.ToolResult
	}
	if event.RequestID != "" {
		payload["request_id"] = event.RequestID
	}
	if event.Done {
		payload["done"] = true
	}
	if event.Error != nil {
		payload["error"] = event.Error.Error()
	}
	if event.SessionID != "" {
		payload["agent_session_id"] = event.SessionID
	}
	return payload
}

// ── Identity helpers ────────────────────────────────────────────────

// SessionIdentity returns the identity.SessionIdentity for this session.
func (ms *ManagedSession) SessionIdentity() identity.SessionIdentity {
	return identity.SessionIdentity{
		Project: identity.ProjectKey(ms.ProjectID),
		Session: identity.SessionID(ms.SessionID),
	}
}

// ── Helpers ─────────────────────────────────────────────────────────

// generateSessionID creates a unique session identifier.
// Uses nanosecond timestamp + counter to avoid collisions
// even under rapid concurrent calls.
var (
	sessionIDCounter uint64
	sessionIDCounterMu sync.Mutex
)

func generateSessionID() string {
	sessionIDCounterMu.Lock()
	sessionIDCounter++
	n := sessionIDCounter
	sessionIDCounterMu.Unlock()
	return fmt.Sprintf("ms-%d-%d", time.Now().UnixNano(), n)
}

// truncateString truncates a string to maxLen characters.
func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// publishSessionStatus is a supervisor-level helper for publishing session status events.
func (ss *SessionSupervisor) publishSessionStatus(ms *ManagedSession) {
	ss.hub.Publish(SessionEvent{
		ProjectID: ms.ProjectID,
		SessionID: ms.SessionID,
		Type:      HubEventType("session.status"),
		Timestamp: time.Now(),
		Payload: map[string]any{
			"status": string(ms.Status),
		},
	})
}
