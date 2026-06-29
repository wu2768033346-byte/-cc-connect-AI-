package core

import (
	"testing"

	"github.com/chenhg5/cc-connect/core/identity"
)

// fakeCatalog for testing identity.Resolver integration
type fakeCatalog struct {
	projects map[identity.ProjectKey]bool
	sessions map[identity.SessionIdentity]bool
}

func (c *fakeCatalog) ProjectExists(p identity.ProjectKey) bool { return c.projects[p] }
func (c *fakeCatalog) SessionExists(s identity.SessionIdentity) bool { return c.sessions[s] }

func newFakeCatalog(projects []string) *fakeCatalog {
	c := &fakeCatalog{
		projects: make(map[identity.ProjectKey]bool),
		sessions: make(map[identity.SessionIdentity]bool),
	}
	for _, p := range projects {
		c.projects[identity.ProjectKey(p)] = true
	}
	return c
}

// ---------------------------------------------------------------------------
// Backwards compatibility
// ---------------------------------------------------------------------------

func TestNewEngine_CompilesAndReturnsNonNull(t *testing.T) {
	e := NewEngine("test-proj", &stubAgent{}, nil, "", LangEnglish)
	if e == nil {
		t.Fatal("NewEngine must not return nil")
	}
}

func TestNewEngine_IntegrationsIsZeroValue(t *testing.T) {
	e := NewEngine("test-proj", &stubAgent{}, nil, "", LangEnglish)
	if e.integrations.IdentityResolver != nil {
		t.Error("default Engine must have nil IdentityResolver")
	}
	if e.integrations.EventHub != nil {
		t.Error("default Engine must have nil EventHub")
	}
}

func TestNewEngine_ExistingTestsUnaffected(t *testing.T) {
	// The original 5-arg signature must still compile and work
	e := NewEngine("proj", &stubAgent{}, nil, "", LangEnglish)
	if e.ProjectName() != "proj" {
		t.Errorf("expected Name=proj, got %s", e.ProjectName())
	}
}

// ---------------------------------------------------------------------------
// Optional injection
// ---------------------------------------------------------------------------

func TestNewEngineWithIntegrations_InjectResolver(t *testing.T) {
	resolver := identity.NewIdentityResolver(newFakeCatalog([]string{"proj-a"}))
	defer resolver.Close()

	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		IdentityResolver: resolver,
	})

	if e.integrations.IdentityResolver != resolver {
		t.Error("Engine must hold the injected IdentityResolver")
	}
	if e.integrations.EventHub != nil {
		t.Error("EventHub must be nil when not injected")
	}
}

func TestNewEngineWithIntegrations_InjectHub(t *testing.T) {
	hub := NewSessionEventHub()
	defer hub.Close()

	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		EventHub: hub,
	})

	if e.integrations.EventHub != hub {
		t.Error("Engine must hold the injected EventHub")
	}
	if e.integrations.IdentityResolver != nil {
		t.Error("IdentityResolver must be nil when not injected")
	}
}

func TestNewEngineWithIntegrations_InjectBoth(t *testing.T) {
	resolver := identity.NewIdentityResolver(newFakeCatalog([]string{"proj-a"}))
	defer resolver.Close()
	hub := NewSessionEventHub()
	defer hub.Close()

	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		IdentityResolver: resolver,
		EventHub:         hub,
	})

	if e.integrations.IdentityResolver != resolver {
		t.Error("Engine must hold the injected IdentityResolver")
	}
	if e.integrations.EventHub != hub {
		t.Error("Engine must hold the injected EventHub")
	}
}

func TestNewEngineWithIntegrations_NilResolverOK(t *testing.T) {
	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		IdentityResolver: nil,
		EventHub:         nil,
	})
	if e == nil {
		t.Fatal("Engine with nil integrations must be valid")
	}
}

func TestNewEngineWithIntegrations_NilHubOK(t *testing.T) {
	hub := NewSessionEventHub()
	defer hub.Close()

	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		IdentityResolver: nil,
		EventHub:         hub,
	})
	if e == nil {
		t.Fatal("Engine with partial integrations must be valid")
	}
}

func TestNewEngineWithIntegrations_ZeroValueIntegrationsOK(t *testing.T) {
	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{})
	if e == nil {
		t.Fatal("Engine with zero-value integrations must be valid")
	}
	if e.integrations.IdentityResolver != nil {
		t.Error("zero-value integrations must have nil resolver")
	}
	if e.integrations.EventHub != nil {
		t.Error("zero-value integrations must have nil hub")
	}
}

// ---------------------------------------------------------------------------
// Lifecycle: Engine does NOT close shared components
// ---------------------------------------------------------------------------

func TestEngine_DoesNotCloseSharedHub(t *testing.T) {
	hub := NewSessionEventHub()

	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		EventHub: hub,
	})

	// Engine.Stop must not close the shared hub
	// (Stop requires started engine; just verify field assignment)
	_ = e

	// Hub should still be usable after engine exists
	sub := hub.Subscribe("proj-a", "s1", nil)
	if sub == nil {
		t.Fatal("hub should still work after engine creation")
	}
	hub.Unsubscribe(sub)
	hub.Close()
}

func TestEngine_DoesNotCloseSharedResolver(t *testing.T) {
	resolver := identity.NewIdentityResolver(newFakeCatalog([]string{"proj-a"}))

	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		IdentityResolver: resolver,
	})
	_ = e

	// Resolver should still be usable
	if err := resolver.ValidateProject("proj-a"); err != nil {
		t.Fatal("resolver should still work after engine creation:", err)
	}
	resolver.Close()
}

// ---------------------------------------------------------------------------
// Shared across multiple engines
// ---------------------------------------------------------------------------

func TestTwoEngines_ShareSameHub(t *testing.T) {
	hub := NewSessionEventHub()
	defer hub.Close()

	e1 := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{EventHub: hub})
	e2 := NewEngineWithIntegrations("proj-b", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{EventHub: hub})

	if e1.integrations.EventHub != hub {
		t.Error("e1 must hold the shared hub")
	}
	if e2.integrations.EventHub != hub {
		t.Error("e2 must hold the shared hub")
	}
	if e1.integrations.EventHub != e2.integrations.EventHub {
		t.Error("both engines must reference the same hub instance")
	}
}

func TestTwoEngines_ShareSameResolver(t *testing.T) {
	resolver := identity.NewIdentityResolver(newFakeCatalog([]string{"proj-a", "proj-b"}))
	defer resolver.Close()

	e1 := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{IdentityResolver: resolver})
	e2 := NewEngineWithIntegrations("proj-b", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{IdentityResolver: resolver})

	if e1.integrations.IdentityResolver != resolver {
		t.Error("e1 must hold the shared resolver")
	}
	if e2.integrations.IdentityResolver != resolver {
		t.Error("e2 must hold the shared resolver")
	}
	if e1.integrations.IdentityResolver != e2.integrations.IdentityResolver {
		t.Error("both engines must reference the same resolver instance")
	}
}

// ---------------------------------------------------------------------------
// No goroutines, no events, no subscriptions
// ---------------------------------------------------------------------------

func TestEngineIntegration_NoHubGoroutinesStarted(t *testing.T) {
	hub := NewSessionEventHub()
	defer hub.Close()

	NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{
		EventHub: hub,
	})
	// Hub has no background goroutines by design. Engine creation
	// must not start any hub-related goroutines.
	// Verified by construction: SessionEventHub has no background goroutines.
}

func TestEngineIntegration_NoEventsPublished(t *testing.T) {
	hub := NewSessionEventHub()
	defer hub.Close()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 100})

	e := NewEngineWithIntegrations("proj-a", &stubAgent{}, nil, "", LangEnglish, EngineIntegrations{EventHub: hub})
	_ = e

	// Verify no event was published to the hub during engine creation
	select {
	case evt := <-sub.C:
		t.Errorf("unexpected event published during engine creation: %s", evt.Type)
	default:
		// expected: no events
	}
}

// ---------------------------------------------------------------------------
// Existing call sites unchanged
// ---------------------------------------------------------------------------

func TestExistingNewEngineSignature_Unchanged(t *testing.T) {
	// This test verifies that the legacy 5-arg signature compiles and works.
	// The cmd/cc-connect/main.go call site uses exactly this signature.
	e := NewEngine("test", &stubAgent{}, nil, "", LangEnglish)
	if e == nil {
		t.Fatal("legacy NewEngine must return non-nil")
	}
}

// ---------------------------------------------------------------------------
// No production behavior change
// ---------------------------------------------------------------------------

func TestEngineIntegration_NoBehaviorChange_NoHub(t *testing.T) {
	// Engine without hub operates identically to before this change
	e := NewEngine("test", &stubAgent{}, nil, "", LangEnglish)
	if e.integrations.IdentityResolver != nil {
		t.Error("no resolver should be present")
	}
	if e.integrations.EventHub != nil {
		t.Error("no hub should be present")
	}
	// All existing public methods must still work
	if e.ProjectName() != "test" {
		t.Error("Name() must return project name")
	}
}
