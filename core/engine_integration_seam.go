//go:build integrationtest

package core

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// PendingSnapshot is a read-only view of a pendingPermission for test assertions.
// It exposes only the fields relevant to verifying the adapter→Engine chain,
// and never exposes mutation methods or internal state.
type PendingSnapshot struct {
	RequestID    string
	ToolName     string
	ToolInput    map[string]any
	InputPreview string
	Status       string
}

// integrationTestAgentSession is a minimal, controllable AgentSession
// whose Events channel is writable by the test harness. It records
// RespondPermission calls without executing real enforcement.
type integrationTestAgentSession struct {
	eventsCh chan Event
	mu       sync.Mutex
	// RespondPermission recording
	respondCalls    int
	lastRequestID   string
	lastBehavior    string
	lastUpdatedInput map[string]any
	respondErr      error // if set, RespondPermission returns this error
}

func (s *integrationTestAgentSession) Send(_ string, _ []ImageAttachment, _ []FileAttachment) error {
	return nil
}

func (s *integrationTestAgentSession) RespondPermission(id string, res PermissionResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.respondCalls++
	s.lastRequestID = id
	s.lastBehavior = res.Behavior
	s.lastUpdatedInput = res.UpdatedInput
	if s.respondErr != nil {
		return s.respondErr
	}
	return nil
}

func (s *integrationTestAgentSession) Events() <-chan Event { return s.eventsCh }
func (s *integrationTestAgentSession) CurrentSessionID() string {
	return "integration-test-session"
}
func (s *integrationTestAgentSession) Alive() bool { return true }
func (s *integrationTestAgentSession) Close() error { return nil }

// integrationTestStubAgent is a minimal Agent that never starts real processes.
type integrationTestStubAgent struct{}

func (a *integrationTestStubAgent) Name() string { return "integration-test-agent" }
func (a *integrationTestStubAgent) StartSession(_ context.Context, _ string) (AgentSession, error) {
	return &integrationTestAgentSession{eventsCh: make(chan Event, 10)}, nil
}
func (a *integrationTestStubAgent) ListSessions(_ context.Context) ([]AgentSessionInfo, error) {
	return nil, nil
}
func (a *integrationTestStubAgent) Stop() error { return nil }

// integrationTestStubPlatform is a minimal Platform that accepts all calls silently.
type integrationTestStubPlatform struct {
	name string
}

func (p *integrationTestStubPlatform) Name() string {
	if p.name == "" {
		return "integration-test-platform"
	}
	return p.name
}
func (p *integrationTestStubPlatform) Start(_ MessageHandler) error { return nil }
func (p *integrationTestStubPlatform) Reply(_ context.Context, _ any, _ string) error {
	return nil
}
func (p *integrationTestStubPlatform) Send(_ context.Context, _ any, _ string) error {
	return nil
}
func (p *integrationTestStubPlatform) Stop() error { return nil }

// IntegrationTestEngineHarness provides a test-only bridge to feed core.Event
// values into the production Engine.processInteractiveEvents and observe the
// resulting pendingPermission as a read-only PendingSnapshot.
//
// It never starts a real agent, never executes real tools, and never calls
// EnforceDecisionService, RemotePermissionBridge, or real RespondPermission.
//
// This type is ONLY compiled with -tags=integrationtest and is invisible in
// normal builds and production binaries.
type IntegrationTestEngineHarness struct {
	engine     *Engine
	eventsCh   chan Event
	agentSess  *integrationTestAgentSession
	state      *interactiveState
	session    *Session
	sessions   *SessionManager
	sessionKey string
	done       chan struct{}

	mu     sync.Mutex
	closed bool
}

// NewIntegrationTestEngineHarness creates a harness backed by a minimal Engine
// with stub Agent and Platform. The caller must call Start() to begin the
// event processing goroutine, and Close() to shut it down.
func NewIntegrationTestEngineHarness() *IntegrationTestEngineHarness {
	engine := NewEngine("integration-test",
		&integrationTestStubAgent{},
		[]Platform{&integrationTestStubPlatform{}},
		"",          // no session persistence
		LangEnglish, // English i18n
	)

	// Disable idle timeout so the event loop doesn't exit unexpectedly
	// during the test window.
	engine.eventIdleTimeout = 0

	sessionKey := "integration-test:session:harness"
	session := engine.sessions.GetOrCreateActive(sessionKey)

	eventsCh := make(chan Event, 10)
	agentSess := &integrationTestAgentSession{
		eventsCh: eventsCh,
	}

	platform := &integrationTestStubPlatform{name: "it-platform"}

	state := &interactiveState{
		agentSession: agentSess,
		platform:     platform,
		replyCtx:     "it-reply-ctx",
		stopCh:       make(chan struct{}),
	}

	engine.interactiveMu.Lock()
	engine.interactiveStates[sessionKey] = state
	engine.interactiveMu.Unlock()

	return &IntegrationTestEngineHarness{
		engine:     engine,
		eventsCh:   eventsCh,
		agentSess:  agentSess,
		state:      state,
		session:    session,
		sessions:   engine.sessions,
		sessionKey: sessionKey,
	}
}

// Start launches processInteractiveEvents in a background goroutine.
// The harness must be started before InjectEvent is called.
// Safe to call exactly once per harness.
func (h *IntegrationTestEngineHarness) Start() {
	h.done = make(chan struct{})
	go func() {
		defer close(h.done)
		h.engine.processInteractiveEvents(
			h.state,
			h.session,
			h.sessions,
			h.sessionKey,
			"it-msg-id",
			time.Now(),
			nil, // stopTypingFn — nil is safe (checked before call)
			nil, // sendDone — nil channel blocks forever in select (safe)
			"it-reply-ctx",
			nil, // ti — nil disables turn instrumentation
		)
	}()
}

// InjectEvent feeds a core.Event into the running event loop. It blocks until
// the event is accepted by the channel or the timeout expires.
func (h *IntegrationTestEngineHarness) InjectEvent(evt *Event) error {
	if evt == nil {
		return fmt.Errorf("cannot inject nil event")
	}

	select {
	case h.eventsCh <- *evt:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("timed out waiting to inject event into engine")
	}
}

// WaitPending polls the interactiveState for a non-nil pendingPermission and
// returns a read-only PendingSnapshot. Returns an error if the timeout expires
// before a pending is created.
//
// The returned snapshot captures the pending fields at the moment of
// observation. The caller must call ResolvePending() to allow the event loop
// to continue, and Close() to shut down the harness.
func (h *IntegrationTestEngineHarness) WaitPending(timeout time.Duration) (*PendingSnapshot, error) {
	deadline := time.After(timeout)
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-deadline:
			return nil, fmt.Errorf("timed out after %v waiting for pending permission", timeout)
		case <-ticker.C:
			h.state.mu.Lock()
			p := h.state.pending
			h.state.mu.Unlock()
			if p != nil {
				return &PendingSnapshot{
					RequestID:    p.RequestID,
					ToolName:     p.ToolName,
					ToolInput:    p.ToolInput,
					InputPreview: p.InputPreview,
					Status:       p.currentStatus(),
				}, nil
			}
		}
	}
}

// ResolvePending closes the pending.Resolved channel, unblocking the event
// loop which is waiting at <-pending.Resolved. Safe to call when there is
// no pending (no-op). Must be called before Close() if a pending was created
// to avoid goroutine leak.
func (h *IntegrationTestEngineHarness) ResolvePending() {
	h.state.mu.Lock()
	p := h.state.pending
	h.state.mu.Unlock()
	if p != nil {
		p.resolve()
	}
}

// ResponderCallCount returns the number of times RespondPermission was called
// on the fake agent session.
func (h *IntegrationTestEngineHarness) ResponderCallCount() int {
	h.agentSess.mu.Lock()
	defer h.agentSess.mu.Unlock()
	return h.agentSess.respondCalls
}

// Close resolves any pending (so the event loop can exit), stops the event
// loop, waits for the goroutine to finish, and cleans up engine state.
// Safe to call multiple times.
func (h *IntegrationTestEngineHarness) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	h.mu.Unlock()

	// Resolve pending first — the event loop is blocked on <-pending.Resolved.
	// If there's no pending, this is a no-op.
	h.ResolvePending()

	// Stop the event loop goroutine.
	h.state.markStopped()

	// Wait for processInteractiveEvents goroutine to exit.
	if h.done != nil {
		<-h.done
	}

	// Clean up engine interactive state.
	h.engine.interactiveMu.Lock()
	delete(h.engine.interactiveStates, h.sessionKey)
	h.engine.interactiveMu.Unlock()
}
