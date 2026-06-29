// Package echo provides a minimal echo agent for E2E testing.
// It does NOT require any external CLI tool — it simulates an AI agent
// by echoing back messages as text events. Used for verifying the
// ccw ↔ daemon ↔ Gateway write API pipeline without real AI backends.
package echo

import (
	"context"
	"fmt"
	"sync"

	"github.com/chenhg5/cc-connect/core"
)

func init() {
	core.RegisterAgent("echo", New)
}

// Agent implements core.Agent for E2E testing.
type Agent struct {
	opts map[string]any
}

// New creates a new echo agent. opts may contain "work_dir".
func New(opts map[string]any) (core.Agent, error) {
	return &Agent{opts: opts}, nil
}

func (a *Agent) Name() string { return "echo" }

func (a *Agent) StartSession(ctx context.Context, sessionID string) (core.AgentSession, error) {
	return newSession(), nil
}

func (a *Agent) ListSessions(ctx context.Context) ([]core.AgentSessionInfo, error) {
	return nil, nil
}

func (a *Agent) Stop() error { return nil }

// session implements core.AgentSession for testing.
type session struct {
	events chan core.Event
	alive  bool
	mu     sync.Mutex
}

func newSession() *session {
	return &session{
		events: make(chan core.Event, 100),
		alive:  true,
	}
}

func (s *session) Send(prompt string, images []core.ImageAttachment, files []core.FileAttachment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive {
		return fmt.Errorf("echo: session closed")
	}
	// Echo the prompt back as a text event, then a result event
	s.events <- core.Event{
		Type:    core.EventText,
		Content: fmt.Sprintf("[echo] %s", prompt),
		Done:    true,
	}
	return nil
}

func (s *session) RespondPermission(requestID string, result core.PermissionResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events <- core.Event{
		Type:      core.EventResult,
		Content:   fmt.Sprintf("permission %s: %s", result.Behavior, requestID),
		RequestID: requestID,
		Done:      true,
	}
	return nil
}

func (s *session) Events() <-chan core.Event { return s.events }

func (s *session) CurrentSessionID() string { return "echo-session" }

func (s *session) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alive
}

func (s *session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alive {
		s.alive = false
		close(s.events)
	}
	return nil
}
