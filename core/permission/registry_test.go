package permission

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

func testSession(project, session string) identity.SessionIdentity {
	return identity.SessionIdentity{Project: identity.ProjectKey(project), Session: identity.SessionID(session)}
}

func testPermID(seq int) identity.PermissionRequestID {
	return identity.PermissionRequestID(fmt.Sprintf("perm-%04d", seq))
}

func testIdentity(project, session, turn string, seq int) identity.PermissionIdentity {
	return identity.PermissionIdentity{
		ID:             testPermID(seq),
		Session:        testSession(project, session),
		Turn:           identity.TurnID(turn),
		AgentRequestID: fmt.Sprintf("agent-req-%d", seq),
	}
}

func testRegister(id identity.PermissionIdentity) RegisterRequest {
	return RegisterRequest{
		Identity:  id,
		ToolName:  "Bash",
		RiskClass: "shell_execute",
	}
}

// ── Register ─────────────────────────────────────────────────────

func TestRegister_Success(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	rec, err := r.Register(testRegister(id))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusPending {
		t.Errorf("expected pending, got %s", rec.Status)
	}
	if r.Len() != 1 {
		t.Errorf("expected 1 record, got %d", r.Len())
	}
}

func TestRegister_EmptyPermissionID(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	id.ID = ""
	_, err := r.Register(testRegister(id))
	if err != ErrInvalidIdentity {
		t.Errorf("expected ErrInvalidIdentity, got %v", err)
	}
}

func TestRegister_EmptyProjectKey(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("", "s1", "turn-1", 1)
	_, err := r.Register(testRegister(id))
	if err != ErrInvalidIdentity {
		t.Errorf("expected ErrInvalidIdentity, got %v", err)
	}
}

func TestRegister_EmptySessionID(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "", "turn-1", 1)
	_, err := r.Register(testRegister(id))
	if err != ErrInvalidIdentity {
		t.Errorf("expected ErrInvalidIdentity, got %v", err)
	}
}

func TestRegister_EmptyTurnID(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "", 1)
	_, err := r.Register(testRegister(id))
	if err != ErrInvalidIdentity {
		t.Errorf("expected ErrInvalidIdentity, got %v", err)
	}
}

func TestRegister_EmptyAgentRequestID(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	id.AgentRequestID = ""
	_, err := r.Register(testRegister(id))
	if err != ErrInvalidIdentity {
		t.Errorf("expected ErrInvalidIdentity, got %v", err)
	}
}

func TestRegister_DuplicateID(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	_, err := r.Register(testRegister(id))
	if err != ErrDuplicatePermission {
		t.Errorf("expected ErrDuplicatePermission, got %v", err)
	}
}

func TestRegister_SameAgentRequestID_DifferentTurns(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s1", "turn-2", 2)
	id2.AgentRequestID = id1.AgentRequestID // same AgentRequestID

	_, err := r.Register(testRegister(id1))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Register(testRegister(id2))
	if err != nil {
		t.Fatal("same AgentRequestID in different turns must be allowed:", err)
	}
}

func TestRegister_SameAgentRequestID_DifferentProjects(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-b", "s1", "turn-1", 2)
	id2.AgentRequestID = id1.AgentRequestID

	r.Register(testRegister(id1))
	_, err := r.Register(testRegister(id2))
	if err != nil {
		t.Fatal("same AgentRequestID in different projects must be allowed:", err)
	}
}

// ── BeginResolve ─────────────────────────────────────────────────

func TestBeginResolve_Success(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	claim, err := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if claim.PermissionID != id.ID {
		t.Error("claim must carry permission ID")
	}
	if claim.ClaimToken == "" {
		t.Error("claim token must not be empty")
	}

	rec, _ := r.Get(id.ID)
	if rec.Status != StatusResolving {
		t.Errorf("expected resolving, got %s", rec.Status)
	}
}

func TestBeginResolve_NotFound(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	_, err := r.BeginResolve("nonexistent", testSession("proj-a", "s1"))
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestBeginResolve_WrongSession(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	_, err := r.BeginResolve(id.ID, testSession("proj-a", "s99"))
	if err != ErrSessionMismatch {
		t.Errorf("expected ErrSessionMismatch, got %v", err)
	}
}

func TestBeginResolve_WrongProject(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	_, err := r.BeginResolve(id.ID, testSession("proj-b", "s1"))
	if err != ErrSessionMismatch {
		t.Errorf("expected ErrSessionMismatch, got %v", err)
	}
}

func TestBeginResolve_AlreadyResolving(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	r.BeginResolve(id.ID, testSession("proj-a", "s1"))

	_, err := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
	if err != ErrAlreadyResolving {
		t.Errorf("expected ErrAlreadyResolving, got %v", err)
	}
}

func TestBeginResolve_Expired(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	req := testRegister(id)
	r.Register(req)

	// Manually set expiry in the past
	r.mu.Lock()
	r.records[id.ID].ExpiresAt = time.Now().Add(-time.Hour)
	r.mu.Unlock()

	_, err := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
	if err != ErrExpired {
		t.Errorf("expected ErrExpired, got %v", err)
	}
}

// ── CommitResolve ────────────────────────────────────────────────

func TestCommitResolve_Allow(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	claim, _ := r.BeginResolve(id.ID, testSession("proj-a", "s1"))

	rec, err := r.CommitResolveWithDecision(claim, DecisionAllow, SourceWarp)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusAllowed {
		t.Errorf("expected allowed, got %s", rec.Status)
	}
	if rec.Decision != DecisionAllow {
		t.Errorf("expected allow decision")
	}
	if rec.Source != SourceWarp {
		t.Errorf("expected warp source")
	}
}

func TestCommitResolve_Deny(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	claim, _ := r.BeginResolve(id.ID, testSession("proj-a", "s1"))

	rec, err := r.CommitResolveWithDecision(claim, DecisionDeny, SourceWeixin)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusDenied {
		t.Errorf("expected denied, got %s", rec.Status)
	}
}

func TestCommitResolve_AllowAll(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	claim, _ := r.BeginResolve(id.ID, testSession("proj-a", "s1"))

	rec, err := r.CommitResolveWithDecision(claim, DecisionAllowAll, SourceSystem)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusAllowAll {
		t.Errorf("expected allow_all, got %s", rec.Status)
	}
}

func TestCommitResolve_DoubleCommit(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	claim, _ := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
	r.CommitResolveWithDecision(claim, DecisionAllow, SourceWarp)

	_, err := r.CommitResolveWithDecision(claim, DecisionDeny, SourceWeixin)
	if err != ErrAlreadyResolved {
		t.Errorf("expected ErrAlreadyResolved, got %v", err)
	}
}

func TestCommitResolve_WithoutBegin(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	claim := ResolutionClaim{PermissionID: id.ID, ClaimToken: "bogus"}
	_, err := r.CommitResolveWithDecision(claim, DecisionAllow, SourceWarp)
	if err != ErrNotPending {
		t.Errorf("expected ErrNotPending, got %v", err)
	}
}

// ── FailResolve ──────────────────────────────────────────────────

func TestFailResolve_Success(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	claim, _ := r.BeginResolve(id.ID, testSession("proj-a", "s1"))

	rec, err := r.FailResolve(claim, "agent_callback_error")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusFailed {
		t.Errorf("expected failed, got %s", rec.Status)
	}
	if rec.FailureClass != "agent_callback_error" {
		t.Errorf("expected failure class")
	}
}

func TestFailResolve_AfterCommit(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	claim, _ := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
	r.CommitResolveWithDecision(claim, DecisionAllow, SourceWarp)

	_, err := r.FailResolve(claim, "late_failure")
	if err != ErrAlreadyResolved {
		t.Errorf("expected ErrAlreadyResolved, got %v", err)
	}
}

// ── Concurrent resolution ────────────────────────────────────────

func TestConcurrentResolution_OnlyOneWins(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	var wg sync.WaitGroup
	results := make(chan error, 100)

	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claim, err := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
			if err != nil {
				results <- err
				return
			}
			_, err = r.CommitResolveWithDecision(claim, DecisionAllow, SourceWarp)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	successes := 0
	failures := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			failures++
		}
	}
	if successes != 1 {
		t.Errorf("expected 1 successful resolution, got %d", successes)
	}
	if failures != 99 {
		t.Errorf("expected 99 failed resolutions, got %d", failures)
	}
}

// ── CancelByTurn ─────────────────────────────────────────────────

func TestCancelByTurn_OnlyPending(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s1", "turn-1", 2)
	id3 := testIdentity("proj-a", "s1", "turn-2", 3)
	r.Register(testRegister(id1))
	r.Register(testRegister(id2))
	r.Register(testRegister(id3))

	count := r.CancelByTurn(testSession("proj-a", "s1"), "turn-1")
	if count != 2 {
		t.Errorf("expected 2 cancelled, got %d", count)
	}

	rec, _ := r.Get(id3.ID)
	if rec.Status != StatusPending {
		t.Error("turn-2 request should still be pending")
	}
}

func TestCancelByTurn_NotAffectResolving(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	r.BeginResolve(id.ID, testSession("proj-a", "s1"))

	count := r.CancelByTurn(testSession("proj-a", "s1"), "turn-1")
	if count != 0 {
		t.Errorf("expected 0 cancelled (resolving), got %d", count)
	}
}

func TestCancelByTurn_WrongSession(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	count := r.CancelByTurn(testSession("proj-a", "s99"), "turn-1")
	if count != 0 {
		t.Errorf("expected 0 cancelled (wrong session), got %d", count)
	}
}

func TestCancelBySession(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s1", "turn-2", 2)
	id3 := testIdentity("proj-a", "s2", "turn-1", 3)
	r.Register(testRegister(id1))
	r.Register(testRegister(id2))
	r.Register(testRegister(id3))

	count := r.CancelBySession(testSession("proj-a", "s1"))
	if count != 2 {
		t.Errorf("expected 2 cancelled, got %d", count)
	}

	rec, _ := r.Get(id3.ID)
	if rec.Status != StatusPending {
		t.Error("s2 request should still be pending")
	}
}

// ── Expiration ───────────────────────────────────────────────────

func TestExpireDue_OnlyExpired(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	req1 := testRegister(id1)
	r.Register(req1)

	id2 := testIdentity("proj-a", "s1", "turn-1", 2)
	req2 := testRegister(id2)
	r.Register(req2)

	// Set id1 to expire in the past
	r.mu.Lock()
	r.records[id1.ID].ExpiresAt = time.Now().Add(-time.Hour)
	r.mu.Unlock()

	count := r.ExpireDue(time.Now())
	if count != 1 {
		t.Errorf("expected 1 expired, got %d", count)
	}

	rec, _ := r.Get(id1.ID)
	if rec.Status != StatusExpired {
		t.Errorf("expected expired, got %s", rec.Status)
	}
	rec2, _ := r.Get(id2.ID)
	if rec2.Status != StatusPending {
		t.Errorf("expected pending, got %s", rec2.Status)
	}
}

func TestExpireDue_NotAffectTerminal(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	req := testRegister(id)
	r.Register(req)
	claim, _ := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
	r.CommitResolveWithDecision(claim, DecisionAllow, SourceWarp)

	// Set expired in past
	r.mu.Lock()
	r.records[id.ID].ExpiresAt = time.Now().Add(-time.Hour)
	r.mu.Unlock()

	count := r.ExpireDue(time.Now())
	if count != 0 {
		t.Errorf("expected 0 expired (terminal), got %d", count)
	}
}

// ── Close ────────────────────────────────────────────────────────

func TestClose_NoMoreRegister(t *testing.T) {
	r := NewPermissionRegistry()
	r.Close()

	_, err := r.Register(testRegister(testIdentity("proj-a", "s1", "turn-1", 1)))
	if err != ErrRegistryClosed {
		t.Errorf("expected ErrRegistryClosed, got %v", err)
	}
}

func TestClose_NoMoreBeginResolve(t *testing.T) {
	r := NewPermissionRegistry()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	r.Close()

	_, err := r.BeginResolve(id.ID, testSession("proj-a", "s1"))
	if err != ErrRegistryClosed {
		t.Errorf("expected ErrRegistryClosed, got %v", err)
	}
}

func TestClose_GetStillWorks(t *testing.T) {
	r := NewPermissionRegistry()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))
	r.Close()

	rec, ok := r.Get(id.ID)
	if !ok {
		t.Fatal("Get must work after close")
	}
	if rec.Status != StatusPending {
		t.Error("status must be preserved")
	}
}

func TestClose_Idempotent(t *testing.T) {
	r := NewPermissionRegistry()
	r.Close()
	r.Close()
	r.Close()
}

// ── Get and ListPending ──────────────────────────────────────────

func TestGet_CopyIsIndependent(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	rec, _ := r.Get(id.ID)
	rec.Status = StatusAllowed // mutate copy
	rec2, _ := r.Get(id.ID)
	if rec2.Status != StatusPending {
		t.Error("Get must return independent copy")
	}
}

func TestListPending_OnlyNonTerminal(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s1", "turn-1", 2)
	r.Register(testRegister(id1))
	r.Register(testRegister(id2))
	claim, _ := r.BeginResolve(id1.ID, testSession("proj-a", "s1"))
	r.CommitResolveWithDecision(claim, DecisionAllow, SourceWarp)

	list := r.ListPending(testSession("proj-a", "s1"))
	if len(list) != 1 {
		t.Errorf("expected 1 pending, got %d", len(list))
	}
}

func TestListPending_WrongSession(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	list := r.ListPending(testSession("proj-a", "s99"))
	if len(list) != 0 {
		t.Error("ListPending must not return records from other sessions")
	}
}

// ── Concurrency ──────────────────────────────────────────────────

func TestConcurrentRegister(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(seq int) {
			defer wg.Done()
			id := testIdentity("proj-a", "s1", "turn-1", seq)
			r.Register(testRegister(id))
		}(i)
	}
	wg.Wait()

	if r.Len() != 100 {
		t.Errorf("expected 100 records, got %d", r.Len())
	}
}

func TestConcurrentRegisterGetList(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	r.Register(testRegister(id))

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Get(id.ID)
			r.ListPending(testSession("proj-a", "s1"))
		}()
	}
	wg.Wait()
}

func TestConcurrentCancelExpire(t *testing.T) {
	r := NewPermissionRegistry()
	defer r.Close()

	for i := 0; i < 50; i++ {
		id := testIdentity("proj-a", "s1", "turn-1", i)
		r.Register(testRegister(id))
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		r.CancelBySession(testSession("proj-a", "s1"))
	}()
	go func() {
		defer wg.Done()
		r.ExpireDue(time.Now().Add(time.Hour)) // none expired
	}()
	wg.Wait()
}

func TestConcurrentClose(t *testing.T) {
	r := NewPermissionRegistry()

	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(seq int) {
			defer wg.Done()
			id := testIdentity("proj-a", "s1", "turn-1", seq)
			r.Register(testRegister(id))
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.Close()
	}()
	wg.Wait()
}
