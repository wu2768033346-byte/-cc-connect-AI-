package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/core/permission"
)

// ── AgentSession adapter tests ───────────────────────────────────

type fakeAgentPermSession struct {
	respondPermission func(requestID string, result PermissionResult) error
	lastRequestID     string
	lastBehavior      string
}

func (f *fakeAgentPermSession) RespondPermission(requestID string, result PermissionResult) error {
	f.lastRequestID = requestID
	f.lastBehavior = result.Behavior
	if f.respondPermission != nil {
		return f.respondPermission(requestID, result)
	}
	return nil
}

func TestAgentAdapter_Allow(t *testing.T) {
	s := &fakeAgentPermSession{}
	a, err := NewAgentSessionPermissionResponder(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RespondPermission(context.Background(), "req-001", permission.DecisionAllow); err != nil {
		t.Fatal(err)
	}
	if s.lastBehavior != "allow" || s.lastRequestID != "req-001" {
		t.Error("mapping mismatch")
	}
}

func TestAgentAdapter_Deny(t *testing.T) {
	s := &fakeAgentPermSession{}
	a, _ := NewAgentSessionPermissionResponder(s)
	a.RespondPermission(context.Background(), "req-001", permission.DecisionDeny)
	if s.lastBehavior != "deny" {
		t.Error("deny mapping failed")
	}
}

func TestAgentAdapter_AllowAll_MapsToAllow(t *testing.T) {
	s := &fakeAgentPermSession{}
	a, _ := NewAgentSessionPermissionResponder(s)
	a.RespondPermission(context.Background(), "req-001", permission.DecisionAllowAll)
	if s.lastBehavior != "allow" {
		t.Errorf("AllowAll must map to allow, got %s", s.lastBehavior)
	}
}

func TestAgentAdapter_NilSession(t *testing.T) {
	_, err := NewAgentSessionPermissionResponder(nil)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestAgentAdapter_EmptyRequestID(t *testing.T) {
	a, _ := NewAgentSessionPermissionResponder(&fakeAgentPermSession{})
	if err := a.RespondPermission(context.Background(), "", permission.DecisionAllow); err == nil {
		t.Fatal("expected error")
	}
}

func TestAgentAdapter_ContextCancelled(t *testing.T) {
	s := &fakeAgentPermSession{}
	a, _ := NewAgentSessionPermissionResponder(s)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.RespondPermission(ctx, "req-001", permission.DecisionAllow); err == nil {
		t.Fatal("expected context error")
	}
	if s.lastRequestID != "" {
		t.Error("must not call session when context cancelled")
	}
}

func TestAgentAdapter_AgentError(t *testing.T) {
	s := &fakeAgentPermSession{respondPermission: func(_ string, _ PermissionResult) error {
		return errors.New("agent error")
	}}
	a, _ := NewAgentSessionPermissionResponder(s)
	if err := a.RespondPermission(context.Background(), "req-001", permission.DecisionAllow); err == nil {
		t.Fatal("expected error")
	}
}

func TestAgentAdapter_CalledOnce(t *testing.T) {
	s := &fakeAgentPermSession{}
	a, _ := NewAgentSessionPermissionResponder(s)
	a.RespondPermission(context.Background(), "req-001", permission.DecisionAllow)
	a.RespondPermission(context.Background(), "req-001", permission.DecisionDeny)
	// Each call goes through — Coordinator guarantees exactly-once, not adapter
	if s.lastBehavior != "deny" {
		t.Error("second call should overwrite last (Coordinator enforces exactly-once)")
	}
}

// ── Hub publisher adapter tests ──────────────────────────────────

func TestHubPublisher_RequestedEvent(t *testing.T) {
	hub := NewSessionEventHub()
	defer hub.Close()
	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 10})

	p, err := NewHubPermissionPublisher(hub)
	if err != nil {
		t.Fatal(err)
	}

	evt := permission.PermissionRequestedEvent{
		PermissionID: "perm-001",
		ProjectKey:   "proj-a",
		SessionID:    "s1",
		TurnID:       "turn-1",
		ToolName:     "Bash",
		RiskClass:    "shell_execute",
		RequestedAt:  time.Now(),
	}
	if err := p.PublishPermissionRequested(evt); err != nil {
		t.Fatal(err)
	}

	select {
	case e := <-sub.C:
		if e.Type != HubEventPermissionRequested {
			t.Errorf("expected permission.requested, got %s", e.Type)
		}
		if e.ProjectID != "proj-a" || e.SessionID != "s1" {
			t.Error("identity mismatch")
		}
	case <-time.After(time.Second):
		t.Fatal("timeout")
	}
}

func TestHubPublisher_ResolvedEvent(t *testing.T) {
	hub := NewSessionEventHub()
	defer hub.Close()
	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 10})

	p, _ := NewHubPermissionPublisher(hub)
	evt := permission.PermissionResolvedEvent{
		PermissionID: "perm-001",
		ProjectKey:   "proj-a",
		SessionID:    "s1",
		TurnID:       "turn-1",
		Decision:     "allow",
		Source:       "warp",
		Status:       "allowed",
	}
	if err := p.PublishPermissionResolved(evt); err != nil {
		t.Fatal(err)
	}

	select {
	case e := <-sub.C:
		if e.Type != HubEventPermissionResolved {
			t.Errorf("expected permission.resolved, got %s", e.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timeout")
	}
}

func TestHubPublisher_NilHub(t *testing.T) {
	_, err := NewHubPermissionPublisher(nil)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestHubPublisher_PublishError(t *testing.T) {
	hub := NewSessionEventHub()
	hub.Close()
	p, _ := NewHubPermissionPublisher(hub)
	evt := permission.PermissionRequestedEvent{ProjectKey: "p", SessionID: "s"}
	if err := p.PublishPermissionRequested(evt); err == nil {
		t.Fatal("expected error from closed hub")
	}
}

func TestHubPublisher_DoesNotCloseHub(t *testing.T) {
	hub := NewSessionEventHub()
	p, _ := NewHubPermissionPublisher(hub)
	_ = p
	hub.Close() // publisher must not prevent hub from being used normally
}

// ── EngineIntegrations: Coordinator ──────────────────────────────

func TestEngineIntegration_Coordinator_NilSafe(t *testing.T) {
	e := NewEngine("proj-a", &stubAgentForTurn{name: "stub"}, nil, "", LangEnglish)
	if e.integrations.PermissionCoordinator != nil {
		t.Error("default engine must have nil coordinator")
	}
}

func TestEngineIntegration_Coordinator_Inject(t *testing.T) {
	r := permission.NewPermissionRegistry()
	d := permission.NewDetailsStore()
	coord := permission.NewPermissionCoordinator(r, d, nil)

	e := NewEngineWithIntegrations("proj-a", &stubAgentForTurn{name: "stub"}, nil, "", LangEnglish,
		EngineIntegrations{PermissionCoordinator: coord})
	if e.integrations.PermissionCoordinator != coord {
		t.Error("coordinator must be stored")
	}
}

func TestEngineIntegration_Coordinator_SharedAcrossEngines(t *testing.T) {
	r := permission.NewPermissionRegistry()
	d := permission.NewDetailsStore()
	coord := permission.NewPermissionCoordinator(r, d, nil)

	e1 := NewEngineWithIntegrations("proj-a", &stubAgentForTurn{name: "stub"}, nil, "", LangEnglish,
		EngineIntegrations{PermissionCoordinator: coord})
	e2 := NewEngineWithIntegrations("proj-b", &stubAgentForTurn{name: "stub"}, nil, "", LangEnglish,
		EngineIntegrations{PermissionCoordinator: coord})
	if e1.integrations.PermissionCoordinator != e2.integrations.PermissionCoordinator {
		t.Error("must be same instance")
	}
}

func TestEngineIntegration_Coordinator_EngineDoesNotClose(t *testing.T) {
	r := permission.NewPermissionRegistry()
	d := permission.NewDetailsStore()
	coord := permission.NewPermissionCoordinator(r, d, nil)

	_ = NewEngineWithIntegrations("proj-a", &stubAgentForTurn{name: "stub"}, nil, "", LangEnglish,
		EngineIntegrations{PermissionCoordinator: coord})
	// Coordinator must remain usable after engine creation
	outcome, err := coord.Register(permission.CoordinateRequest{
		RegisterRequest: permission.RegisterRequest{
			Identity: identity.PermissionIdentity{
				ID:             "perm-001",
				Session:        identity.SessionIdentity{Project: "proj-a", Session: "s1"},
				Turn:           "turn-1",
				AgentRequestID: "agent-001",
			},
			ToolName:  "Bash",
			RiskClass: "shell_execute",
		},
		Responder: &permission.FakeResponder{},
	})
	if err != nil || !outcome.Registered {
		t.Fatal("coordinator must still work after engine creation")
	}
}
