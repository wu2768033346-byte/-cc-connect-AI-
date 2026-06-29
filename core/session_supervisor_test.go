package core

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAgent implements Agent for testing.
type fakeAgent struct {
	name        string
	startCalled bool
	startCtx    context.Context
	mu          sync.Mutex
}

func (a *fakeAgent) Name() string { return a.name }

func (a *fakeAgent) StartSession(ctx context.Context, sessionID string) (AgentSession, error) {
	a.mu.Lock()
	a.startCalled = true
	a.startCtx = ctx
	a.mu.Unlock()
	return newFakeAgentSession(), nil
}

func (a *fakeAgent) ListSessions(ctx context.Context) ([]AgentSessionInfo, error) {
	return nil, nil
}

func (a *fakeAgent) Stop() error { return nil }

// fakeAgentSession implements AgentSession for testing.
type fakeAgentSession struct {
	events chan Event
	closed bool
	mu     sync.Mutex
	text   []string // captured Send text
}

func newFakeAgentSession() *fakeAgentSession {
	return &fakeAgentSession{
		events: make(chan Event, 100),
	}
}

func (s *fakeAgentSession) Send(prompt string, images []ImageAttachment, files []FileAttachment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text = append(s.text, prompt)
	// Emit a text event
	s.events <- Event{
		Type:    EventText,
		Content: "echo: " + prompt,
		Done:    true,
	}
	return nil
}

func (s *fakeAgentSession) RespondPermission(requestID string, result PermissionResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events <- Event{
		Type:      EventResult,
		Content:   "permission resolved",
		RequestID: requestID,
		Done:      true,
	}
	return nil
}

func (s *fakeAgentSession) Events() <-chan Event { return s.events }

func (s *fakeAgentSession) CurrentSessionID() string { return "fake-sid-1" }

func (s *fakeAgentSession) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed
}

func (s *fakeAgentSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.events)
	}
	return nil
}

func (s *fakeAgentSession) getText() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.text...)
}

// ── Tests ───────────────────────────────────────────────────────────

func TestSessionSupervisor_Start(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	agent := &fakeAgent{name: "fake"}
	ms, err := supervisor.Start(context.Background(), "fake", "/tmp/test", "test-project", agent)
	require.NoError(t, err)
	require.NotNil(t, ms)

	assert.Equal(t, "fake", ms.AgentType)
	assert.Equal(t, "/tmp/test", ms.WorkDir)
	assert.Equal(t, "test-project", ms.ProjectID)
	assert.NotEmpty(t, ms.SessionID)
	assert.True(t, agent.startCalled)

	// Wait for event loop to start
	time.Sleep(50 * time.Millisecond)

	// Should be idle after startup
	ms.mu.RLock()
	assert.Equal(t, SessionStateIdle, ms.Status)
	ms.mu.RUnlock()
}

func TestSessionSupervisor_StartUsesDaemonOwnedContext(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	requestCtx, cancelRequest := context.WithCancel(context.Background())
	agent := &fakeAgent{name: "fake"}
	_, err := supervisor.Start(requestCtx, "fake", "/tmp/test", "test-project", agent)
	require.NoError(t, err)

	agent.mu.Lock()
	startCtx := agent.startCtx
	agent.mu.Unlock()
	require.NotNil(t, startCtx)

	cancelRequest()

	select {
	case <-startCtx.Done():
		t.Fatal("agent session context must outlive the gateway request context")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSessionSupervisor_List(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	agent := &fakeAgent{name: "fake"}
	ms1, err := supervisor.Start(context.Background(), "fake", "/tmp/proj1", "proj1", agent)
	require.NoError(t, err)

	agent2 := &fakeAgent{name: "fake"}
	ms2, err := supervisor.Start(context.Background(), "fake", "/tmp/proj2", "proj2", agent2)
	require.NoError(t, err)

	// List all
	all := supervisor.List("", "")
	assert.Len(t, all, 2)

	// Filter by project
	p1 := supervisor.List("proj1", "")
	require.Len(t, p1, 1)
	assert.Equal(t, ms1.SessionID, p1[0].SessionID)

	// Filter by status
	idle := supervisor.List("", "idle")
	assert.Len(t, idle, 2)

	_ = ms2
}

func TestSessionSupervisor_Send(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	agent := &fakeAgent{name: "fake"}
	ms, err := supervisor.Start(context.Background(), "fake", "/tmp/test", "test-project", agent)
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)

	err = supervisor.Send(ms.SessionID, "hello world")
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	// Verify the fake session received the text
	fas := ms.agentSession.(*fakeAgentSession)
	texts := fas.getText()
	assert.Contains(t, texts, "hello world")
}

func TestSessionSupervisor_Subscribe(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	agent := &fakeAgent{name: "fake"}
	ms, err := supervisor.Start(context.Background(), "fake", "/tmp/test", "test-project", agent)
	require.NoError(t, err)

	// Subscribe a frontend
	sub, err := supervisor.Subscribe(ms.SessionID, "frontend-1")
	require.NoError(t, err)
	require.NotNil(t, sub)

	// Send a message
	time.Sleep(50 * time.Millisecond)
	err = supervisor.Send(ms.SessionID, "test message")
	require.NoError(t, err)

	// Wait for event
	select {
	case event := <-sub.C:
		t.Logf("Received event: type=%s payload=%v", event.Type, event.Payload)
		// Should get the text completed event
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for event")
	}

	// Unsubscribe
	supervisor.Unsubscribe(ms.SessionID, "frontend-1")
	ms.mu.RLock()
	assert.Equal(t, 0, len(ms.subscribers))
	ms.mu.RUnlock()
}

func TestSessionSupervisor_Isolation(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	agent1 := &fakeAgent{name: "fake"}
	ms1, err := supervisor.Start(context.Background(), "fake", "/tmp/proj1", "proj1", agent1)
	require.NoError(t, err)

	agent2 := &fakeAgent{name: "fake"}
	ms2, err := supervisor.Start(context.Background(), "fake", "/tmp/proj2", "proj2", agent2)
	require.NoError(t, err)

	// Subscribe to session 1 only
	sub1, err := supervisor.Subscribe(ms1.SessionID, "frontend-1")
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)

	// Send to session 2
	err = supervisor.Send(ms2.SessionID, "message for session 2")
	require.NoError(t, err)

	// Verify session 1 does NOT receive session 2's message
	time.Sleep(50 * time.Millisecond)
	select {
	case event := <-sub1.C:
		// The only event from session1's sub should be related to session1
		assert.Equal(t, ms1.SessionID, event.SessionID)
		t.Logf("Session 1 event (expected own): %v", event)
	default:
		// No event is fine too - sub1 shouldn't get session2's events
	}

	// Verify session 2 got the message
	fas2 := ms2.agentSession.(*fakeAgentSession)
	assert.Contains(t, fas2.getText(), "message for session 2")

	_ = ms1
}

func TestSessionSupervisor_Stop(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	agent := &fakeAgent{name: "fake"}
	ms, err := supervisor.Start(context.Background(), "fake", "/tmp/test", "test-project", agent)
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)

	// Stop the session
	err = supervisor.Stop(ms.SessionID)
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)

	ms.mu.RLock()
	assert.Equal(t, SessionStateExited, ms.Status)
	ms.mu.RUnlock()

	// Sending to stopped session should fail
	err = supervisor.Send(ms.SessionID, "should fail")
	assert.Error(t, err)
}

func TestSessionSupervisor_Get_NotFound(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	_, err := supervisor.Get("nonexistent")
	assert.ErrorIs(t, err, ErrSessionNotFound)
}

func TestSessionSupervisor_Shutdown(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())

	agent := &fakeAgent{name: "fake"}
	_, err := supervisor.Start(context.Background(), "fake", "/tmp/test", "test-project", agent)
	require.NoError(t, err)

	// Shutdown should stop all sessions
	err = supervisor.Shutdown()
	require.NoError(t, err)

	// After shutdown, no active sessions
	assert.Equal(t, 0, supervisor.ActiveCount())

	// Operations should fail after shutdown
	_, err = supervisor.Start(context.Background(), "fake", "/tmp/test2", "test-project", agent)
	assert.ErrorIs(t, err, ErrSupervisorClosed)
}

func TestManagedSession_MultipleSubscribers(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	agent := &fakeAgent{name: "fake"}
	ms, err := supervisor.Start(context.Background(), "fake", "/tmp/test", "test-project", agent)
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)

	// Two subscribers
	sub1, err := supervisor.Subscribe(ms.SessionID, "frontend-1")
	require.NoError(t, err)
	sub2, err := supervisor.Subscribe(ms.SessionID, "frontend-2")
	require.NoError(t, err)

	// Both should receive events when a message is sent
	err = supervisor.Send(ms.SessionID, "broadcast test")
	require.NoError(t, err)

	received1 := false
	received2 := false
	timeout := time.After(2 * time.Second)

	for i := 0; i < 2; i++ {
		select {
		case <-sub1.C:
			received1 = true
		case <-sub2.C:
			received2 = true
		case <-timeout:
			break
		}
	}

	assert.True(t, received1 || received2, "at least one subscriber should receive events")

	ms.mu.RLock()
	assert.Equal(t, 2, len(ms.subscribers))
	ms.mu.RUnlock()
}

func TestGatewayWriteHandler_Health(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	handler := NewGatewayWriteHandler(supervisor, "")

	// Test that handler is created properly
	assert.NotNil(t, handler)
	assert.Equal(t, 0, supervisor.ActiveCount())
}
