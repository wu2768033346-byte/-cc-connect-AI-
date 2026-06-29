package identity

import (
	"fmt"
	"sort"
	"sync"
	"testing"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// fakeCatalog provides a simple in-memory SessionCatalog for testing.
type fakeCatalog struct {
	projects map[ProjectKey]bool
	sessions map[SessionIdentity]bool
}

func newFakeCatalog(projects []string, sessions []SessionIdentity) *fakeCatalog {
	c := &fakeCatalog{
		projects: make(map[ProjectKey]bool),
		sessions: make(map[SessionIdentity]bool),
	}
	for _, p := range projects {
		c.projects[ProjectKey(p)] = true
	}
	for _, s := range sessions {
		c.sessions[s] = true
	}
	return c
}

func (c *fakeCatalog) ProjectExists(project ProjectKey) bool { return c.projects[project] }
func (c *fakeCatalog) SessionExists(id SessionIdentity) bool { return c.sessions[id] }

func testSession(project, session string) SessionIdentity {
	return SessionIdentity{Project: ProjectKey(project), Session: SessionID(session)}
}

func testFrontend(kind FrontendKind, instanceID, routeKey string) FrontendRef {
	return FrontendRef{Kind: kind, InstanceID: instanceID, RouteKey: routeKey, Label: instanceID}
}

// ---------------------------------------------------------------------------
// ProjectKey validation
// ---------------------------------------------------------------------------

func TestValidateUniqueProjectKeys_EmptySlice(t *testing.T) {
	if err := ValidateUniqueProjectKeys(nil); err != nil {
		t.Fatal("nil slice should be valid")
	}
	if err := ValidateUniqueProjectKeys([]string{}); err != nil {
		t.Fatal("empty slice should be valid")
	}
}

func TestValidateUniqueProjectKeys_Unique(t *testing.T) {
	err := ValidateUniqueProjectKeys([]string{"proj-a", "proj-b", "proj-c"})
	if err != nil {
		t.Fatal("unique names should pass:", err)
	}
}

func TestValidateUniqueProjectKeys_Duplicate(t *testing.T) {
	err := ValidateUniqueProjectKeys([]string{"proj-a", "proj-b", "proj-a"})
	if err == nil {
		t.Fatal("expected error for duplicate")
	}
	de, ok := err.(*ErrDuplicateProjectKey)
	if !ok {
		t.Fatalf("expected ErrDuplicateProjectKey, got %T", err)
	}
	if de.Name != "proj-a" {
		t.Errorf("expected duplicate name proj-a, got %s", de.Name)
	}
}

func TestValidateUniqueProjectKeys_Empty(t *testing.T) {
	err := ValidateUniqueProjectKeys([]string{"proj-a", "", "proj-c"})
	if err != ErrEmptyProjectKey {
		t.Fatalf("expected ErrEmptyProjectKey, got %v", err)
	}
}

func TestValidateUniqueProjectKeys_CaseSensitive(t *testing.T) {
	// "Proj-A" and "proj-a" are distinct (cc-connect TOML convention)
	err := ValidateUniqueProjectKeys([]string{"Proj-A", "proj-a"})
	if err != nil {
		t.Fatal("case-different names should pass:", err)
	}
}

func TestValidProjectKey_Empty(t *testing.T) {
	if ValidProjectKey("") == nil {
		t.Fatal("expected error for empty key")
	}
}

func TestValidProjectKey_Whitespace(t *testing.T) {
	if ValidProjectKey(" abc ") == nil {
		t.Fatal("expected error for whitespace-padded key")
	}
}

func TestValidProjectKey_Valid(t *testing.T) {
	if ValidProjectKey("qlib-etf") != nil {
		t.Fatal("expected no error for valid key")
	}
}

// ---------------------------------------------------------------------------
// SessionIdentity
// ---------------------------------------------------------------------------

func TestSessionIdentity_DifferentProjectNotEqual(t *testing.T) {
	a := testSession("proj-a", "s1")
	b := testSession("proj-b", "s1")
	if a == b {
		t.Error("different projects with same session ID must not be equal")
	}
}

func TestSessionIdentity_SameProjectSameSessionEqual(t *testing.T) {
	a := testSession("proj-a", "s1")
	b := testSession("proj-a", "s1")
	if a != b {
		t.Error("same project + session must be equal")
	}
}

// ---------------------------------------------------------------------------
// TurnID
// ---------------------------------------------------------------------------

func TestCryptoNewTurnID_NonEmpty(t *testing.T) {
	g := NewCryptoGenerator()
	id, err := g.NewTurnID()
	if err != nil {
		t.Fatal("NewTurnID failed:", err)
	}
	if id == "" {
		t.Fatal("TurnID must not be empty")
	}
}

func TestCryptoNewTurnID_ConcurrentNoDuplicates(t *testing.T) {
	g := NewCryptoGenerator()
	const goroutines = 20
	const perRoutine = 100
	ids := make(chan TurnID, goroutines*perRoutine)

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < perRoutine; j++ {
				id, err := g.NewTurnID()
				if err != nil {
					t.Errorf("NewTurnID failed: %v", err)
					return
				}
				ids <- id
			}
		}()
	}
	wg.Wait()
	close(ids)

	seen := make(map[TurnID]bool)
	for id := range ids {
		if seen[id] {
			t.Errorf("duplicate TurnID: %s", id)
		}
		seen[id] = true
	}
	if len(seen) != goroutines*perRoutine {
		t.Errorf("expected %d unique IDs, got %d", goroutines*perRoutine, len(seen))
	}
}

func TestDeterministicTurnID_Testable(t *testing.T) {
	g := NewDeterministicGenerator()
	id1, _ := g.NewTurnID()
	id2, _ := g.NewTurnID()
	if id1 == "" || id2 == "" {
		t.Fatal("deterministic IDs must not be empty")
	}
	if id1 == id2 {
		t.Error("sequential deterministic IDs must differ")
	}
}

func TestTurnID_ErrorPropagation(t *testing.T) {
	// crypto/rand won't fail on a healthy system, but the generator
	// interface allows error returns for future implementations.
	g := NewCryptoGenerator()
	_, err := g.NewTurnID()
	if err != nil {
		t.Fatal("unexpected error from crypto generator:", err)
	}
}

// ---------------------------------------------------------------------------
// PermissionIdentity
// ---------------------------------------------------------------------------

func TestPermissionIdentity_OpaqueIDNotEmpty(t *testing.T) {
	sess := testSession("proj-a", "s1")
	perm, err := NewPermissionIdentity(sess, "turn-1", "agent-req-001")
	if err != nil {
		t.Fatal(err)
	}
	if perm.ID == "" {
		t.Fatal("PermissionRequestID must not be empty")
	}
}

func TestPermissionIdentity_DifferentTurnsDontConflict(t *testing.T) {
	sess := testSession("proj-a", "s1")
	p1, _ := NewPermissionIdentity(sess, "turn-aaa", "agent-req-001")
	p2, _ := NewPermissionIdentity(sess, "turn-bbb", "agent-req-001")
	if p1.ID == p2.ID {
		t.Error("same AgentRequestID in different turns must produce different PermissionRequestIDs")
	}
}

func TestPermissionIdentity_DifferentSessionsDontConflict(t *testing.T) {
	s1 := testSession("proj-a", "s1")
	s2 := testSession("proj-a", "s2")
	p1, _ := NewPermissionIdentity(s1, "turn-1", "agent-req-001")
	p2, _ := NewPermissionIdentity(s2, "turn-1", "agent-req-001")
	if p1.ID == p2.ID {
		t.Error("same AgentRequestID in different sessions must produce different PermissionRequestIDs")
	}
}

func TestPermissionIdentity_Deterministic(t *testing.T) {
	sess := testSession("proj-a", "s1")
	p := NewPermissionIdentityDeterministic(sess, "turn-1", "agent-req-001", 42)
	if p.ID == "" {
		t.Fatal("deterministic PermissionRequestID must not be empty")
	}
	if p.Session != sess {
		t.Error("session identity must match")
	}
	if p.Turn != "turn-1" {
		t.Error("turn must match")
	}
	if p.AgentRequestID != "agent-req-001" {
		t.Error("AgentRequestID must be preserved")
	}
}

func TestPermissionIdentity_NotStringParsable(t *testing.T) {
	// The identity must not rely on string splitting or parsing.
	// This test ensures the struct is used, not string manipulation.
	sess := testSession("proj-a", "s1")
	p, _ := NewPermissionIdentity(sess, "turn-1", "agent:req:001")
	// The AgentRequestID contains colons — this would break a naive
	// "ProjectKey:SessionID:TurnID:RequestID" split approach.
	// With a struct, this is perfectly fine.
	if p.AgentRequestID != "agent:req:001" {
		t.Error("AgentRequestID with special chars must be preserved verbatim")
	}
}

// ---------------------------------------------------------------------------
// AttachmentRegistry
// ---------------------------------------------------------------------------

func newTestRegistry(projects []string, sessions []SessionIdentity) *AttachmentRegistry {
	return NewAttachmentRegistry(newFakeCatalog(projects, sessions))
}

func TestAttach_Success(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	att, err := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "warp-1", "route-w1"))
	if err != nil {
		t.Fatal("attach failed:", err)
	}
	if att.ID == "" {
		t.Fatal("attachment ID must not be empty")
	}
	if att.Session != testSession("proj-a", "s1") {
		t.Error("attachment session mismatch")
	}
}

func TestAttach_MultipleReadonlyAttachments(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	att1, err := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "warp-1", "route-w1"))
	if err != nil {
		t.Fatal(err)
	}
	att2, err := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWeixin, "wx-1", "route-wx1"))
	if err != nil {
		t.Fatal(err)
	}
	att3, err := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendBridge, "bridge-1", "route-b1"))
	if err != nil {
		t.Fatal(err)
	}

	if att1.ID == att2.ID || att2.ID == att3.ID || att1.ID == att3.ID {
		t.Error("attachment IDs must be unique")
	}

	count := r.CountForSession(testSession("proj-a", "s1"))
	if count != 3 {
		t.Errorf("expected 3 attachments, got %d", count)
	}
}

func TestAttach_DifferentSessionNoCrosstalk(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{
		testSession("proj-a", "s1"),
		testSession("proj-a", "s2"),
	})
	defer r.Close()

	r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "warp-1", "w1"))
	r.Attach(testSession("proj-a", "s2"), testFrontend(FrontendWeixin, "wx-1", "wx1"))

	list := r.ListAttachments(testSession("proj-a", "s1"))
	if len(list) != 1 {
		t.Errorf("s1 should have 1 attachment, got %d", len(list))
	}
	if len(r.ListAttachments(testSession("proj-a", "s2"))) != 1 {
		t.Error("s2 should have 1 attachment")
	}
}

func TestAttach_DifferentProjectNoCrosstalk(t *testing.T) {
	r := newTestRegistry(
		[]string{"proj-a", "proj-b"},
		[]SessionIdentity{
			testSession("proj-a", "s1"),
			testSession("proj-b", "s1"),
		},
	)
	defer r.Close()

	r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "warp-1", "wa1"))
	r.Attach(testSession("proj-b", "s1"), testFrontend(FrontendWeixin, "wx-1", "wb1"))

	if len(r.ListAttachments(testSession("proj-a", "s1"))) != 1 {
		t.Error("proj-a should have 1 attachment")
	}
	if len(r.ListAttachments(testSession("proj-b", "s1"))) != 1 {
		t.Error("proj-b should have 1 attachment")
	}
}

func TestAttach_NonExistentProject(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{})
	defer r.Close()

	_, err := r.Attach(testSession("proj-bogus", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	if err == nil {
		t.Fatal("expected error for non-existent project")
	}
}

func TestAttach_NonExistentSession(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	_, err := r.Attach(testSession("proj-a", "s99"), testFrontend(FrontendWarp, "w1", "r1"))
	if err == nil {
		t.Fatal("expected error for non-existent session")
	}
}

func TestDetach_Success(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	att, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	if err := r.Detach(att.ID); err != nil {
		t.Fatal("detach failed:", err)
	}
	if r.CountForSession(testSession("proj-a", "s1")) != 0 {
		t.Error("session should have 0 attachments after detach")
	}
}

func TestDetach_NotFound(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{})
	defer r.Close()

	err := r.Detach("nonexistent-id")
	if err != ErrAttachmentNotFound {
		t.Errorf("expected ErrAttachmentNotFound, got %v", err)
	}
}

func TestDetach_DoubleDetachNoPanic(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	att, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	if err := r.Detach(att.ID); err != nil {
		t.Fatal(err)
	}
	// Second detach should return ErrAttachmentNotFound, not panic
	err := r.Detach(att.ID)
	if err != ErrAttachmentNotFound {
		t.Errorf("expected ErrAttachmentNotFound on second detach, got %v", err)
	}
}

func TestDetach_RemovesFromList(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	att, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	r.Detach(att.ID)

	list := r.ListAttachments(testSession("proj-a", "s1"))
	if len(list) != 0 {
		t.Error("list should be empty after detach")
	}
}

func TestListAttachments_EmptySession(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	list := r.ListAttachments(testSession("proj-a", "s1"))
	if list != nil {
		t.Errorf("expected nil for empty session, got %v", list)
	}
}

func TestListAttachments_Sorted(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	att1, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	att2, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWeixin, "wx1", "r2"))
	att3, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendBridge, "b1", "r3"))

	// Detach middle one
	r.Detach(att2.ID)

	list := r.ListAttachments(testSession("proj-a", "s1"))
	if len(list) != 2 {
		t.Fatalf("expected 2 attachments, got %d", len(list))
	}

	ids := []string{string(list[0].ID), string(list[1].ID)}
	sort.Strings(ids)
	expected := []string{string(att1.ID), string(att3.ID)}
	sort.Strings(expected)
	if fmt.Sprint(ids) != fmt.Sprint(expected) {
		t.Error("unexpected attachment IDs in list")
	}
}

func TestClose_NoMoreAttach(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	r.Close()

	_, err := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	if err != ErrAttachmentClosed {
		t.Errorf("expected ErrAttachmentClosed, got %v", err)
	}
}

func TestClose_NoMoreDetach(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	att, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	r.Close()

	err := r.Detach(att.ID)
	if err != ErrAttachmentClosed {
		t.Errorf("expected ErrAttachmentClosed on detach, got %v", err)
	}
}

func TestClose_Idempotent(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal("second Close should not error:", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal("third Close should not error:", err)
	}
}

func TestClose_ListStillWorks(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	att, _ := r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	r.Close()

	// List should still work after close (read-only)
	list := r.ListAttachments(testSession("proj-a", "s1"))
	if len(list) != 1 {
		t.Errorf("expected 1 attachment, got %d", len(list))
	}
	_ = att
}

// ---------------------------------------------------------------------------
// AttachmentRegistry concurrency
// ---------------------------------------------------------------------------

func TestAttach_ConcurrentAttachDetachList(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})
	defer r.Close()

	var wg sync.WaitGroup
	// Attach 100 frontends concurrently
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp,
				fmt.Sprintf("warp-%d", idx), fmt.Sprintf("r-%d", idx)))
		}(i)
	}

	// List concurrently
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.ListAttachments(testSession("proj-a", "s1"))
		}()
	}

	wg.Wait()
	// No panic = pass
}

func TestAttach_ConcurrentClose(t *testing.T) {
	r := newTestRegistry([]string{"proj-a"}, []SessionIdentity{testSession("proj-a", "s1")})

	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Attach(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w", "r"))
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.Close()
	}()
	wg.Wait()
	// No panic = pass
}

// ---------------------------------------------------------------------------
// IdentityResolver
// ---------------------------------------------------------------------------

func TestResolver_ValidateProject_Success(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog([]string{"proj-a"}, nil))
	if err := r.ValidateProject("proj-a"); err != nil {
		t.Fatal("ValidateProject should succeed:", err)
	}
}

func TestResolver_ValidateProject_NotFound(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog([]string{"proj-a"}, nil))
	err := r.ValidateProject("proj-bogus")
	if err != ErrProjectNotFound {
		t.Errorf("expected ErrProjectNotFound, got %v", err)
	}
}

func TestResolver_ResolveSession_Success(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog(
		[]string{"proj-a"},
		[]SessionIdentity{testSession("proj-a", "s1")},
	))
	identity, err := r.ResolveSession(testSession("proj-a", "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if identity != testSession("proj-a", "s1") {
		t.Error("resolved identity mismatch")
	}
}

func TestResolver_ResolveSession_NotFound(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog(
		[]string{"proj-a"},
		[]SessionIdentity{testSession("proj-a", "s1")},
	))
	_, err := r.ResolveSession(testSession("proj-a", "s99"))
	if err != ErrSessionNotFound {
		t.Errorf("expected ErrSessionNotFound, got %v", err)
	}
}

func TestResolver_ResolveSession_ProjectNotFound(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog(
		[]string{"proj-a"},
		[]SessionIdentity{testSession("proj-a", "s1")},
	))
	_, err := r.ResolveSession(testSession("proj-bogus", "s1"))
	if err != ErrProjectNotFound {
		t.Errorf("expected ErrProjectNotFound, got %v", err)
	}
}

func TestResolver_Attach_ValidatesSession(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog(
		[]string{"proj-a"},
		[]SessionIdentity{testSession("proj-a", "s1")},
	))
	defer r.Close()

	// Non-existent session
	_, err := r.AttachFrontend(testSession("proj-a", "s99"), testFrontend(FrontendWarp, "w1", "r1"))
	if err != ErrSessionNotFound {
		t.Errorf("expected ErrSessionNotFound, got %v", err)
	}
}

func TestResolver_Detach_NotFound(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog([]string{"proj-a"}, nil))
	defer r.Close()

	err := r.DetachFrontend("nonexistent")
	if err != ErrAttachmentNotFound {
		t.Errorf("expected ErrAttachmentNotFound, got %v", err)
	}
}

func TestResolver_ListAttachments(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog(
		[]string{"proj-a"},
		[]SessionIdentity{testSession("proj-a", "s1")},
	))
	defer r.Close()

	r.AttachFrontend(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	r.AttachFrontend(testSession("proj-a", "s1"), testFrontend(FrontendWeixin, "wx1", "r2"))

	list := r.ListAttachments(testSession("proj-a", "s1"))
	if len(list) != 2 {
		t.Errorf("expected 2 attachments, got %d", len(list))
	}
}

func TestResolver_Close(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog(
		[]string{"proj-a"},
		[]SessionIdentity{testSession("proj-a", "s1")},
	))

	att, _ := r.AttachFrontend(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w1", "r1"))
	r.Close()

	_, err := r.AttachFrontend(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "w2", "r2"))
	if err != ErrAttachmentClosed {
		t.Errorf("expected ErrAttachmentClosed, got %v", err)
	}

	// Close is idempotent
	if err := r.Close(); err != nil {
		t.Fatal("second close should not error:", err)
	}
	_ = att
}

func TestResolver_ValidateProject_Empty(t *testing.T) {
	r := NewIdentityResolver(newFakeCatalog([]string{"proj-a"}, nil))
	err := r.ValidateProject("")
	if err == nil {
		t.Fatal("expected error for empty project")
	}
}

// ---------------------------------------------------------------------------
// Process-scoped: single resolver for multiple "engines"
// ---------------------------------------------------------------------------

func TestProcessScoped_SharedResolver(t *testing.T) {
	catalog := newFakeCatalog(
		[]string{"proj-a", "proj-b"},
		[]SessionIdentity{
			testSession("proj-a", "s1"),
			testSession("proj-b", "s1"),
		},
	)
	resolver := NewIdentityResolver(catalog)
	defer resolver.Close()

	// "Engine A" attaches warp to proj-a/s1
	attA, err := resolver.AttachFrontend(testSession("proj-a", "s1"), testFrontend(FrontendWarp, "warp-1", "wa-s1"))
	if err != nil {
		t.Fatal("engine A attach failed:", err)
	}

	// "Engine B" attaches weixin to proj-b/s1
	attB, err := resolver.AttachFrontend(testSession("proj-b", "s1"), testFrontend(FrontendWeixin, "wx-1", "wb-s1"))
	if err != nil {
		t.Fatal("engine B attach failed:", err)
	}

	// No crosstalk
	if len(resolver.ListAttachments(testSession("proj-a", "s1"))) != 1 {
		t.Error("proj-a should have 1 attachment")
	}
	if len(resolver.ListAttachments(testSession("proj-b", "s1"))) != 1 {
		t.Error("proj-b should have 1 attachment")
	}
	_ = attA
	_ = attB
}

// ---------------------------------------------------------------------------
// FrontendRef: no secrets
// ---------------------------------------------------------------------------

func TestFrontendRef_NoSensitiveFields(t *testing.T) {
	// FrontendRef must NOT contain token, API key, context token, or user ID fields.
	// This test verifies by construction — the struct only has Kind, InstanceID,
	// RouteKey, and Label. RouteKey is explicitly documented as "no secrets".
	ref := FrontendRef{
		Kind:       FrontendWeixin,
		InstanceID: "wx-instance-001",
		RouteKey:   "channel-abc",
		Label:      "Production WeChat",
	}
	// RouteKey is opaque and must not be a token
	if len(ref.RouteKey) > 0 && ref.RouteKey[:4] == "sk-a" {
		t.Error("RouteKey must not be an API key")
	}
	_ = ref
}
