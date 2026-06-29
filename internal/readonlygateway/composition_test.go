package readonlygateway

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/config"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/identity"
)

// newTestCatalog returns a live SessionManager-backed catalog that supports
// real-time session creation, deletion, and lookup — no shadow registry.
func newTestCatalog(t *testing.T, project identity.ProjectKey) identity.SessionCatalog {
	t.Helper()
	tmp := t.TempDir()
	sm := core.NewSessionManager(tmp + "/sessions.json")
	// Create a bootstrap session so the manager has at least one.
	s := sm.NewSession("test-user-key", "test-agent")
	s.ID = "s1"
	sm.Save()
	adapter, err := core.NewSessionManagerCatalogAdapter(project, sm)
	if err != nil {
		t.Fatalf("NewSessionManagerCatalogAdapter: %v", err)
	}
	return adapter
}

// liveCatalog is a test fake that provides real-time session lookup
// without a real SessionManager. Sessions can be added/removed dynamically.
type liveCatalog struct {
	mu       sync.RWMutex
	project  identity.ProjectKey
	sessions map[string]bool
}

func newLiveCatalog(project identity.ProjectKey) *liveCatalog {
	return &liveCatalog{project: project, sessions: make(map[string]bool)}
}

func (c *liveCatalog) ProjectExists(project identity.ProjectKey) bool {
	return project == c.project
}

func (c *liveCatalog) SessionExists(ident identity.SessionIdentity) bool {
	if ident.Project != c.project {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessions[string(ident.Session)]
}

func (c *liveCatalog) addSession(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions[id] = true
}

func (c *liveCatalog) removeSession(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, id)
}

// ── Tests ────────────────────────────────────────────────────────

func TestDisabledCompositionIsNoop(t *testing.T) {
	cfg := config.GatewayConfig{Enabled: false}
	c, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New(disabled): %v", err)
	}
	if c.Enabled() {
		t.Error("disabled must report Enabled=false")
	}
	if c.Hub() != nil {
		t.Error("disabled must have nil Hub")
	}
	if c.Addr() != nil {
		t.Error("disabled must have nil Addr")
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close on disabled: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Errorf("double Close on disabled: %v", err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Errorf("Start on disabled: %v", err)
	}
}

func TestDisabledDoesNotReadTokenEnv(t *testing.T) {
	readCount := 0
	getenv := func(key string) string { readCount++; return "secret" }
	cfg := config.GatewayConfig{Enabled: false}
	_, err := New(cfg, getenv)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if readCount > 0 {
		t.Errorf("disabled must not read env vars, got %d reads", readCount)
	}
}

func TestEnabledMissingTokenFails(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "MISSING_TOKEN_VAR", ReadOnly: true,
	}
	_, err := New(cfg, func(k string) string { return "" })
	if err == nil {
		t.Fatal("enabled with missing token must fail")
	}
	if !strings.Contains(err.Error(), "MISSING_TOKEN_VAR") {
		t.Errorf("error must mention env var name, got: %v", err)
	}
}

func TestEnabledReadOnlyFalseRejected(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: false,
	}
	_, err := New(cfg, func(k string) string { return "t" })
	if err == nil {
		t.Fatal("read_only=false must be rejected")
	}
}

func TestEnabledCorrectTokenCreatesHub(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TEST_TOKEN", ReadOnly: true,
	}
	c, err := New(cfg, func(k string) string { return "test-token" })
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer c.Close()
	if c.Hub() == nil {
		t.Fatal("enabled composition must create a Hub")
	}
}

func TestAllEngineIntegrationsShareSameHub(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()
	ei1 := c.EngineIntegrations()
	ei2 := c.EngineIntegrations()
	if ei1.EventHub != ei2.EventHub {
		t.Fatal("all EngineIntegrations must share the same Hub pointer")
	}
	if ei1.EventHub == nil {
		t.Fatal("EventHub must not be nil")
	}
}

func TestStartRequiresRegisteredProject(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()
	// No project registered — Start must fail.
	err := c.Start(context.Background())
	if err == nil {
		t.Fatal("Start must fail when no project is registered")
	}
}

func TestStartBindsLoopback(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	cat := newLiveCatalog("p1")
	cat.addSession("s1")
	if err := c.RegisterProject("p1", cat); err != nil {
		t.Fatalf("RegisterProject: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	addr := c.Addr()
	if addr == nil {
		t.Fatal("Addr must be non-nil after Start")
	}
	tcpAddr, ok := addr.(*net.TCPAddr)
	if !ok {
		t.Fatalf("Addr must be *net.TCPAddr, got %T", addr)
	}
	if tcpAddr.IP.String() != "127.0.0.1" {
		t.Errorf("Addr must be loopback, got %s", tcpAddr.IP)
	}
	if tcpAddr.Port == 0 {
		t.Error("port must be non-zero")
	}
}

func TestEmptyProjectKeyRejected(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()
	err := c.RegisterProject("", newLiveCatalog("p1"))
	if err == nil {
		t.Fatal("empty project key must be rejected")
	}
}

func TestNilCatalogRejected(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()
	err := c.RegisterProject("p1", nil)
	if err == nil {
		t.Fatal("nil catalog must be rejected")
	}
}

func TestDuplicateProjectSameCatalogIdempotent(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()
	cat := newLiveCatalog("p1")
	if err := c.RegisterProject("p1", cat); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := c.RegisterProject("p1", cat); err != nil {
		t.Errorf("duplicate same catalog must be idempotent: %v", err)
	}
}

func TestDuplicateProjectDifferentCatalogRejected(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()
	if err := c.RegisterProject("p1", newLiveCatalog("p1")); err != nil {
		t.Fatalf("first register: %v", err)
	}
	err := c.RegisterProject("p1", newLiveCatalog("p1"))
	if err == nil {
		t.Fatal("different catalog for same project must be rejected")
	}
}

func TestSessionValidationLiveLookup(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	cat := newLiveCatalog("proj-a")
	cat.addSession("s1")
	c.RegisterProject("proj-a", cat)

	// Existing session
	if !c.catalog.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: "s1"}) {
		t.Error("registered session must exist")
	}
	// Wrong project
	if c.catalog.SessionExists(identity.SessionIdentity{Project: "proj-b", Session: "s1"}) {
		t.Error("session must not exist under wrong project")
	}
}

func TestLateCreatedSessionVisible(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	cat := newLiveCatalog("p1")
	c.RegisterProject("p1", cat)
	if err := c.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Session created AFTER Start — must be visible immediately (live lookup).
	cat.addSession("s-late")
	if !c.catalog.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-late"}) {
		t.Fatal("LATE_CREATED_SESSION_VISIBLE failed: session created after Start must be visible")
	}
}

func TestDeletedSessionRejected(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	cat := newLiveCatalog("p1")
	cat.addSession("s-del")
	c.RegisterProject("p1", cat)
	c.Start(context.Background())

	// Session deleted after Start — must be rejected immediately.
	cat.removeSession("s-del")
	if c.catalog.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-del"}) {
		t.Fatal("DELETED_SESSION_REJECTED failed: deleted session must be rejected")
	}
}

func TestRestoredSessionVisible(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	cat := newLiveCatalog("p1")
	cat.addSession("s-restore")
	c.RegisterProject("p1", cat)
	c.Start(context.Background())

	// Simulate delete + restore
	cat.removeSession("s-restore")
	if c.catalog.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-restore"}) {
		t.Fatal("session must be rejected after delete")
	}
	cat.addSession("s-restore")
	if !c.catalog.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-restore"}) {
		t.Fatal("RESTORED_SESSION_VISIBLE failed: restored session must be visible")
	}
}

func TestCrossProjectSessionIsolated(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	catA := newLiveCatalog("proj-a")
	catA.addSession("shared-id")
	catB := newLiveCatalog("proj-b")
	catB.addSession("shared-id")
	c.RegisterProject("proj-a", catA)
	c.RegisterProject("proj-b", catB)

	// Same session ID, different projects — independently validated.
	if !c.catalog.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: "shared-id"}) {
		t.Error("proj-a session must exist")
	}
	if !c.catalog.SessionExists(identity.SessionIdentity{Project: "proj-b", Session: "shared-id"}) {
		t.Error("proj-b session must exist")
	}
	// Delete from A only
	catA.removeSession("shared-id")
	if c.catalog.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: "shared-id"}) {
		t.Fatal("cross-project isolation failed: session deleted in A must not exist in A")
	}
	if !c.catalog.SessionExists(identity.SessionIdentity{Project: "proj-b", Session: "shared-id"}) {
		t.Fatal("cross-project isolation failed: session deleted in A must still exist in B")
	}
}

func TestSessionResultNotCached(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	cat := newLiveCatalog("p1")
	c.RegisterProject("p1", cat)

	// Query, add, query again — must reflect live state.
	if c.catalog.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-cache"}) {
		t.Fatal("session must not exist before add")
	}
	cat.addSession("s-cache")
	if !c.catalog.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-cache"}) {
		t.Fatal("session must exist after add — caching disabled")
	}
	cat.removeSession("s-cache")
	if c.catalog.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-cache"}) {
		t.Fatal("session must not exist after remove — caching disabled")
	}
}

func TestCloseIdempotent(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	cat := newLiveCatalog("p1")
	cat.addSession("s1")
	c.RegisterProject("p1", cat)
	c.Start(context.Background())

	for i := 0; i < 3; i++ {
		if err := c.Close(); err != nil {
			t.Errorf("Close #%d: %v", i+1, err)
		}
	}
}

func TestStartFailureStillSafeToClose(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "192.168.1.1:8080",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	err := c.Start(context.Background())
	if err == nil {
		c.Close()
		t.Fatal("Start with non-loopback must fail")
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close after Start failure must be safe: %v", err)
	}
}

func TestTokenNotInErrorMessages(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "SECRET_TOKEN", ReadOnly: true,
	}
	_, err := New(cfg, func(k string) string { return "my-secret-token-value" })
	if err != nil && strings.Contains(err.Error(), "my-secret-token-value") {
		t.Fatalf("error must not contain token value: %v", err)
	}
}

func TestConcurrentRegistrationNoDataRace(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			cat := newLiveCatalog(identity.ProjectKey("p" + string(rune('a'+n%3))))
			_ = c.RegisterProject(identity.ProjectKey("p"+string(rune('a'+n%3))), cat)
		}(i)
	}
	wg.Wait()
}

func TestNoSecondHubCreated(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c1, _ := New(cfg, func(k string) string { return "t1" })
	defer c1.Close()
	c2, _ := New(cfg, func(k string) string { return "t2" })
	defer c2.Close()

	ei1a := c1.EngineIntegrations()
	ei1b := c1.EngineIntegrations()
	if ei1a.EventHub != ei1b.EventHub {
		t.Fatal("same Composition must return same Hub")
	}
	if c1.Hub() == c2.Hub() {
		t.Error("different Compositions should have different Hubs")
	}
}

func TestStartTwiceRejected(t *testing.T) {
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()
	cat := newLiveCatalog("p1")
	cat.addSession("s1")
	c.RegisterProject("p1", cat)

	if err := c.Start(context.Background()); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if err := c.Start(context.Background()); err == nil {
		t.Fatal("second Start must be rejected")
	}
}

func TestRealSessionManagerCatalogAdapter(t *testing.T) {
	// Verify the production adapter works with the gateway validator.
	adapter := newTestCatalog(t, "proj")
	cfg := config.GatewayConfig{
		Enabled: true, Listen: "127.0.0.1:0",
		TokenEnv: "TOKEN", ReadOnly: true,
	}
	c, _ := New(cfg, func(k string) string { return "t" })
	defer c.Close()

	if err := c.RegisterProject("proj", adapter); err != nil {
		t.Fatalf("RegisterProject with real adapter: %v", err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatalf("Start with real adapter: %v", err)
	}
	if c.Addr() == nil {
		t.Fatal("Addr must be non-nil")
	}
}

func TestAgentSessionIDNotUsedAsSessionID(t *testing.T) {
	// SessionManagerCatalogAdapter.SessionExists checks identity.Session,
	// not AgentSessionID. Verify the live catalog also enforces this.
	cat := newLiveCatalog("p1")
	// Only SessionID "s-real" exists, not "agent-abc"
	cat.addSession("s-real")
	if cat.SessionExists(identity.SessionIdentity{Project: "p1", Session: ""}) {
		t.Fatal("empty SessionID must be rejected")
	}
	if !cat.SessionExists(identity.SessionIdentity{Project: "p1", Session: "s-real"}) {
		t.Fatal("correct SessionID must be found")
	}
	if cat.SessionExists(identity.SessionIdentity{Project: "p1", Session: "agent-abc"}) {
		t.Fatal("AgentSessionID must not be used as SessionID")
	}
}
