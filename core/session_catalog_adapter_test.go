package core

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/chenhg5/cc-connect/core/identity"
)

// ---------------------------------------------------------------------------
// Constructor tests
// ---------------------------------------------------------------------------

func TestAdapter_NewSessionManagerCatalogAdapter_Success(t *testing.T) {
	sm := NewSessionManager("")
	adapter, err := NewSessionManagerCatalogAdapter("proj-a", sm)
	if err != nil {
		t.Fatal("unexpected error:", err)
	}
	if adapter == nil {
		t.Fatal("adapter must not be nil")
	}
}

func TestAdapter_NewSessionManagerCatalogAdapter_EmptyProject(t *testing.T) {
	sm := NewSessionManager("")
	_, err := NewSessionManagerCatalogAdapter("", sm)
	if err == nil {
		t.Fatal("expected error for empty project")
	}
}

func TestAdapter_NewSessionManagerCatalogAdapter_NilSessionManager(t *testing.T) {
	_, err := NewSessionManagerCatalogAdapter("proj-a", nil)
	if err != ErrNilSessionManager {
		t.Fatalf("expected ErrNilSessionManager, got %v", err)
	}
}

func TestAdapter_NewSessionManagerCatalogAdapter_WhitespaceProject(t *testing.T) {
	sm := NewSessionManager("")
	_, err := NewSessionManagerCatalogAdapter(" bad ", sm)
	if err == nil {
		t.Fatal("expected error for whitespace-padded project")
	}
}

// ---------------------------------------------------------------------------
// ProjectExists tests
// ---------------------------------------------------------------------------

func TestAdapter_ProjectExists_CorrectProject(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	if !adapter.ProjectExists("proj-a") {
		t.Error("correct project should return true")
	}
}

func TestAdapter_ProjectExists_WrongProject(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	if adapter.ProjectExists("proj-b") {
		t.Error("wrong project should return false")
	}
}

func TestAdapter_ProjectExists_CaseSensitive(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	if adapter.ProjectExists("PROJ-A") {
		t.Error("case-different project should return false (case-sensitive)")
	}
}

func TestAdapter_ProjectExists_Empty(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	if adapter.ProjectExists("") {
		t.Error("empty ProjectKey should return false")
	}
}

// ---------------------------------------------------------------------------
// SessionExists tests
// ---------------------------------------------------------------------------

func TestAdapter_SessionExists_ExistingSession(t *testing.T) {
	sm := NewSessionManager("")
	session := sm.NewSession("weixin:dm:user1", "default") // creates "s1"
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	ident := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session.ID)}
	if !adapter.SessionExists(ident) {
		t.Error("existing session should return true")
	}
}

func TestAdapter_SessionExists_NonExistentSession(t *testing.T) {
	sm := NewSessionManager("")
	sm.NewSession("weixin:dm:user1", "default") // s1
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	ident := identity.SessionIdentity{Project: "proj-a", Session: "s99"}
	if adapter.SessionExists(ident) {
		t.Error("non-existent session should return false")
	}
}

func TestAdapter_SessionExists_EmptySessionID(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	ident := identity.SessionIdentity{Project: "proj-a", Session: ""}
	if adapter.SessionExists(ident) {
		t.Error("empty SessionID should return false")
	}
}

func TestAdapter_SessionExists_WrongProject(t *testing.T) {
	sm := NewSessionManager("")
	session := sm.NewSession("weixin:dm:user1", "default")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	// Same SessionID but wrong project
	ident := identity.SessionIdentity{Project: "proj-b", Session: identity.SessionID(session.ID)}
	if adapter.SessionExists(ident) {
		t.Error("session with wrong project should return false")
	}
}

func TestAdapter_SessionExists_SameID_DifferentProjects(t *testing.T) {
	// Simulate two projects each having their own "s1"
	smA := NewSessionManager("")
	smA.NewSession("key-a", "default") // s1 in project A
	adapterA, _ := NewSessionManagerCatalogAdapter("proj-a", smA)

	smB := NewSessionManager("")
	smB.NewSession("key-b", "default") // s1 in project B
	adapterB, _ := NewSessionManagerCatalogAdapter("proj-b", smB)

	// Each adapter sees only its own "s1"
	if !adapterA.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: "s1"}) {
		t.Error("adapterA should see its s1")
	}
	if adapterA.SessionExists(identity.SessionIdentity{Project: "proj-b", Session: "s1"}) {
		t.Error("adapterA should NOT see proj-b's s1")
	}
	if !adapterB.SessionExists(identity.SessionIdentity{Project: "proj-b", Session: "s1"}) {
		t.Error("adapterB should see its s1")
	}
	if adapterB.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: "s1"}) {
		t.Error("adapterB should NOT see proj-a's s1")
	}
}

// ---------------------------------------------------------------------------
// Real-time state: adapter reflects SessionManager mutations
// ---------------------------------------------------------------------------

func TestAdapter_NewSessionImmediatelyVisible(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	ident := identity.SessionIdentity{Project: "proj-a", Session: "s1"}
	if adapter.SessionExists(ident) {
		t.Error("session should not exist before creation")
	}

	sm.NewSession("key", "default") // creates s1
	if !adapter.SessionExists(ident) {
		t.Error("session should exist immediately after creation")
	}
}

func TestAdapter_SessionDeletedImmediatelyGone(t *testing.T) {
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	ident := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session.ID)}
	if !adapter.SessionExists(ident) {
		t.Fatal("session should exist before deletion")
	}

	sm.DeleteByID(session.ID)
	if adapter.SessionExists(ident) {
		t.Error("session should not exist after deletion")
	}
}

func TestAdapter_AgentSessionIDCleared_NoEffect(t *testing.T) {
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	// Clear AgentSessionID (simulating /new behavior)
	session.SetAgentSessionID("", "")
	// SessionExists should be unaffected
	ident := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session.ID)}
	if !adapter.SessionExists(ident) {
		t.Error("clearing AgentSessionID must not affect SessionExists")
	}
}

func TestAdapter_SessionNameChanged_NoEffect(t *testing.T) {
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	session.SetName("renamed")
	ident := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session.ID)}
	if !adapter.SessionExists(ident) {
		t.Error("renaming session must not affect SessionExists")
	}
}

func TestAdapter_ActiveSessionSwitched_NoEffect(t *testing.T) {
	sm := NewSessionManager("")
	session1 := sm.NewSession("key-user", "alice")
	session2 := sm.NewSession("key-user", "bob")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	// Switch active session from alice to bob (both under key-user)
	_, err := sm.SwitchSession("key-user", "bob")
	if err != nil {
		t.Fatal(err)
	}

	// Both sessions should still exist
	if !adapter.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session1.ID)}) {
		t.Error("session1 should still exist after active switch")
	}
	if !adapter.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session2.ID)}) {
		t.Error("session2 should still exist after active switch")
	}
}

// ---------------------------------------------------------------------------
// Persistence recovery
// ---------------------------------------------------------------------------

func TestAdapter_SessionRecoveredFromDisk(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "sessions.json")

	// Create, populate, save
	sm1 := NewSessionManager(storePath)
	session := sm1.NewSession("key", "default")
	sm1.Save()

	// Load from same file into a new SessionManager
	sm2 := NewSessionManager(storePath)
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm2)

	ident := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session.ID)}
	if !adapter.SessionExists(ident) {
		t.Error("recovered session should be visible after disk reload")
	}
}

func TestAdapter_MultipleSessionsRecovered(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "sessions.json")

	sm1 := NewSessionManager(storePath)
	s1 := sm1.NewSession("key1", "default")
	s2 := sm1.NewSession("key2", "work")
	s3 := sm1.NewSession("key1", "experiment")
	sm1.Save()

	sm2 := NewSessionManager(storePath)
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm2)

	for _, sid := range []string{s1.ID, s2.ID, s3.ID} {
		ident := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(sid)}
		if !adapter.SessionExists(ident) {
			t.Errorf("recovered session %s should be visible", sid)
		}
	}
}

func TestAdapter_EmptyStoreNoSessions(t *testing.T) {
	// Fresh SessionManager with no persistence should have no sessions
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	if adapter.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: "s1"}) {
		t.Error("empty SessionManager should have no sessions")
	}
}

// ---------------------------------------------------------------------------
// Does NOT use real session files
// ---------------------------------------------------------------------------

func TestAdapter_DoesNotReadRealSessionFiles(t *testing.T) {
	// All tests use NewSessionManager("") (no persistence) or t.TempDir().
	// This test exists to document the requirement.
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)
	_ = adapter
}

func TestAdapter_DoesNotUseAgentSessionID(t *testing.T) {
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")
	// Set an AgentSessionID — adapter should ignore it
	session.SetAgentSessionID("claude-abc-123", "claudecode")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	// SessionExists must work with Session.ID, not AgentSessionID
	ident := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(session.ID)}
	if !adapter.SessionExists(ident) {
		t.Error("SessionExists must use canonical SessionID, not AgentSessionID")
	}

	// SessionExists must NOT work with AgentSessionID as the lookup key
	badIdent := identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID("claude-abc-123")}
	if adapter.SessionExists(badIdent) {
		t.Error("AgentSessionID must not be usable as a SessionID for lookup")
	}
}

func TestAdapter_DoesNotUseWorkDir(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	// ProjectExists must compare names, not directories
	if adapter.ProjectExists("D:/AI") {
		t.Error("work_dir must not be used as ProjectKey")
	}
	if adapter.ProjectExists("C:/some/other/path") {
		t.Error("arbitrary paths must not match as ProjectKey")
	}
}

// ---------------------------------------------------------------------------
// Concurrency
// ---------------------------------------------------------------------------

func TestAdapter_ConcurrentCreateAndExists(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	var wg sync.WaitGroup
	// 10 goroutines creating sessions, 10 checking existence
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sm.NewSession("key-"+string(rune('a'+idx)), "default")
		}(i)
	}
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				adapter.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: "s1"})
				adapter.ProjectExists("proj-a")
			}
		}()
	}
	wg.Wait()
	// No panic = pass
}

func TestAdapter_ConcurrentDeleteAndExists(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	// Create 20 sessions
	ids := make([]string, 20)
	for i := 0; i < 20; i++ {
		s := sm.NewSession("key", "default")
		ids[i] = s.ID
	}

	var wg sync.WaitGroup
	// 5 goroutines deleting, 5 checking
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, id := range ids {
				sm.DeleteByID(id)
			}
		}()
	}
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, id := range ids {
				adapter.SessionExists(identity.SessionIdentity{Project: "proj-a", Session: identity.SessionID(id)})
			}
		}()
	}
	wg.Wait()
	// No panic, no race, no deadlock = pass
}

func TestAdapter_ConcurrentProjectExists(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			adapter.ProjectExists("proj-a")
			adapter.ProjectExists("proj-b")
			adapter.ProjectExists("")
		}()
	}
	wg.Wait()
	// No panic = pass
}

// ---------------------------------------------------------------------------
// Implements identity.SessionCatalog interface
// ---------------------------------------------------------------------------

func TestAdapter_ImplementsSessionCatalog(t *testing.T) {
	sm := NewSessionManager("")
	adapter, _ := NewSessionManagerCatalogAdapter("proj-a", sm)
	// Compile-time check: adapter must satisfy identity.SessionCatalog
	var _ identity.SessionCatalog = adapter
}
