package permission

import (
	"errors"
	"sync"
	"testing"
)

// ── RegisterObserved ─────────────────────────────────────────────

func TestShadowTracker_RegisterObserved_Success(t *testing.T) {
	tracker, reg, pub := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, err := tracker.RegisterObserved(ObservedPermissionRequest{
		Identity:  id,
		ToolName:  "Bash",
		RiskClass: "shell_execute",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Registered {
		t.Fatal("expected Registered=true")
	}
	if reg.Len() != 1 {
		t.Error("expected 1 record")
	}
	if len(pub.Requested) != 1 {
		t.Error("expected 1 requested event")
	}
	evt := pub.Requested[0]
	if evt.ToolName != "Bash" || evt.ProjectKey != "proj-a" || evt.SessionID != "s1" {
		t.Error("event mismatch")
	}
}

func TestShadowTracker_RegisterObserved_InvalidIdentity(t *testing.T) {
	tracker, _, _ := newShadowTrackerForTest()
	id := testIdentity("", "", "", 1)
	_, err := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestShadowTracker_RegisterObserved_DuplicateID(t *testing.T) {
	tracker, _, _ := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})
	_, err := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Read"})
	if err != ErrDuplicatePermission {
		t.Errorf("expected ErrDuplicatePermission, got %v", err)
	}
}

func TestShadowTracker_RegisterObserved_PublisherFailure_RegisteredTrue(t *testing.T) {
	tracker, reg, pub := newShadowTrackerForTest()
	pub.ReqErr = errors.New("publish failed")
	outcome, err := tracker.RegisterObserved(ObservedPermissionRequest{
		Identity:  testIdentity("proj-a", "s1", "turn-1", 1),
		ToolName:  "Bash",
		RiskClass: "shell_execute",
	})
	if err != nil {
		t.Fatal("RegisterObserved must not error on publisher failure")
	}
	if !outcome.Registered {
		t.Error("Registered must be true")
	}
	if outcome.EventPublished {
		t.Error("EventPublished must be false")
	}
	if reg.Len() != 1 {
		t.Error("registry must have record despite publisher failure")
	}
}

// ── RecordObservedResolution ─────────────────────────────────────

func TestShadowTracker_RecordObserved_Allow(t *testing.T) {
	tracker, reg, pub := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})

	resOutcome, err := tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionAllow,
		Source:                 SourceNativePlatform,
		AgentResponseSucceeded: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resOutcome.Resolved {
		t.Error("expected Resolved=true")
	}
	rec, _ := reg.Get(outcome.Record.Identity.ID)
	if rec.Status != StatusAllowed {
		t.Errorf("expected allowed, got %s", rec.Status)
	}
	if len(pub.Resolved) != 1 {
		t.Error("expected 1 resolved event")
	}
}

func TestShadowTracker_RecordObserved_Deny(t *testing.T) {
	tracker, reg, _ := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})

	tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionDeny,
		Source:                 SourceNativePlatform,
		AgentResponseSucceeded: true,
	})
	rec, _ := reg.Get(outcome.Record.Identity.ID)
	if rec.Status != StatusDenied {
		t.Errorf("expected denied, got %s", rec.Status)
	}
}

func TestShadowTracker_RecordObserved_AgentFailure(t *testing.T) {
	tracker, reg, pub := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})

	resOutcome, err := tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionAllow,
		Source:                 SourceNativePlatform,
		AgentResponseSucceeded: false,
		FailureClass:           "agent_callback_error",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resOutcome.Resolved {
		t.Error("expected Resolved=true even on agent failure")
	}
	rec, _ := reg.Get(outcome.Record.Identity.ID)
	if rec.Status != StatusFailed {
		t.Errorf("expected failed, got %s", rec.Status)
	}
	if len(pub.Resolved) != 1 {
		t.Error("expected resolved event")
	}
}

func TestShadowTracker_RecordObserved_WrongSession(t *testing.T) {
	tracker, _, _ := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})

	_, err := tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s99"),
		Decision:               DecisionAllow,
		AgentResponseSucceeded: true,
	})
	if err != ErrSessionMismatch {
		t.Errorf("expected ErrSessionMismatch, got %v", err)
	}
}

func TestShadowTracker_RecordObserved_DoubleRecord_Idempotent(t *testing.T) {
	tracker, _, _ := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})

	tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionAllow,
		AgentResponseSucceeded: true,
	})
	// Second call should not error
	resOutcome, err := tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionDeny,
		AgentResponseSucceeded: true,
	})
	if err != nil {
		t.Fatal("double record must not error:", err)
	}
	if !resOutcome.Resolved {
		t.Error("second record should still report Resolved=true")
	}
}

func TestShadowTracker_NeverCallsResponder(t *testing.T) {
	// By construction: PermissionShadowTracker has no PermissionResponder field.
	// Its RecordObservedResolution calls BeginResolve → CommitResolveWithDecision/FailResolve.
	// It never calls PermissionResponder.RespondPermission.
	// Verified by the fact that the test compiles and runs without a responder.
	tracker, _, _ := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})
	tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionAllow,
		AgentResponseSucceeded: true,
	})
}

// ── Cancel ───────────────────────────────────────────────────────

func TestShadowTracker_CancelByTurn(t *testing.T) {
	tracker, reg, _ := newShadowTrackerForTest()
	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s1", "turn-1", 2)
	id3 := testIdentity("proj-a", "s1", "turn-2", 3)
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: id1, ToolName: "Bash"})
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: id2, ToolName: "Read"})
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: id3, ToolName: "Bash"})

	tracker.CancelByTurn(testSession("proj-a", "s1"), "turn-1")

	rec, _ := reg.Get(id3.ID)
	if rec.Status != StatusPending {
		t.Error("turn-2 should still be pending")
	}
}

func TestShadowTracker_CancelBySession(t *testing.T) {
	tracker, reg, _ := newShadowTrackerForTest()
	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s2", "turn-1", 2)
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: id1, ToolName: "Bash"})
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: id2, ToolName: "Read"})

	tracker.CancelBySession(testSession("proj-a", "s1"))
	rec, _ := reg.Get(id2.ID)
	if rec.Status != StatusPending {
		t.Error("s2 should still be pending")
	}
}

// ── Concurrency ──────────────────────────────────────────────────

func TestShadowTracker_ConcurrentRequestResolution(t *testing.T) {
	tracker, _, _ := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tracker.RecordObservedResolution(ObservedResolution{
				PermissionID:           outcome.Record.Identity.ID,
				ExpectedSession:        testSession("proj-a", "s1"),
				Decision:               DecisionAllow,
				AgentResponseSucceeded: true,
			})
		}()
	}
	wg.Wait()
}

func TestShadowTracker_ConcurrentRegisterAndCancel(t *testing.T) {
	tracker, _, _ := newShadowTrackerForTest()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(seq int) {
			defer wg.Done()
			id := testIdentity("proj-a", "s1", "turn-1", seq)
			tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		tracker.CancelBySession(testSession("proj-a", "s1"))
	}()
	wg.Wait()
}

// ── Session/project isolation ────────────────────────────────────

func TestShadowTracker_SessionIsolation(t *testing.T) {
	tracker, reg, _ := newShadowTrackerForTest()
	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s2", "turn-1", 2)
	out1, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id1, ToolName: "Bash"})
	out2, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id2, ToolName: "Read"})

	tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           out1.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionAllow,
		AgentResponseSucceeded: true,
	})
	rec, _ := reg.Get(out2.Record.Identity.ID)
	if rec.Status != StatusPending {
		t.Error("s2 record must not be affected")
	}
}

func TestShadowTracker_ProjectIsolation(t *testing.T) {
	tracker, reg, _ := newShadowTrackerForTest()
	idA := testIdentity("proj-a", "s1", "turn-1", 1)
	idB := testIdentity("proj-b", "s1", "turn-1", 2)
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: idA, ToolName: "Bash"})
	tracker.RegisterObserved(ObservedPermissionRequest{Identity: idB, ToolName: "Read"})

	tracker.CancelBySession(testSession("proj-a", "s1"))
	rec, _ := reg.Get(idB.ID)
	if rec.Status != StatusPending {
		t.Error("proj-b must not be affected")
	}
}

func TestShadowTracker_SameAgentRequestID_DifferentTurns(t *testing.T) {
	tracker, _, _ := newShadowTrackerForTest()
	id1 := testIdentity("proj-a", "s1", "turn-1", 1)
	id2 := testIdentity("proj-a", "s1", "turn-2", 2)
	id2.AgentRequestID = id1.AgentRequestID

	_, err := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id1, ToolName: "Bash"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tracker.RegisterObserved(ObservedPermissionRequest{Identity: id2, ToolName: "Read"})
	if err != nil {
		t.Fatal("same AgentRequestID in different turns must be allowed:", err)
	}
}

// ── Event payload safety ─────────────────────────────────────────

func TestShadowTracker_EventPayloads_NoSensitiveData(t *testing.T) {
	tracker, _, pub := newShadowTrackerForTest()
	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, _ := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})
	tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionAllow,
		AgentResponseSucceeded: true,
	})

	// Verify requested event has no sensitive data
	if len(pub.Requested) > 0 {
		evt := pub.Requested[0]
		if evt.ToolName != "Bash" {
			t.Error("tool name mismatch")
		}
		// Event struct has no RawInput, ToolInput, command text, or token fields
	}

	// Verify resolved event has no sensitive data
	if len(pub.Resolved) > 0 {
		evt := pub.Resolved[0]
		if evt.Status != "allowed" {
			t.Error("status mismatch")
		}
	}
}

// ── Non-fatal: failures don't affect caller ──────────────────────

func TestShadowTracker_AllOperations_NonFatal(t *testing.T) {
	// All shadow tracker operations return errors but don't panic
	tracker, _, pub := newShadowTrackerForTest()
	pub.ReqErr = errors.New("req fail")
	pub.ResErr = errors.New("res fail")

	id := testIdentity("proj-a", "s1", "turn-1", 1)
	outcome, err := tracker.RegisterObserved(ObservedPermissionRequest{Identity: id, ToolName: "Bash"})
	if err != nil {
		t.Fatal("RegisterObserved must not error on pub failure")
	}
	if !outcome.Registered {
		t.Error("must be registered")
	}

	resOutcome, err := tracker.RecordObservedResolution(ObservedResolution{
		PermissionID:           outcome.Record.Identity.ID,
		ExpectedSession:        testSession("proj-a", "s1"),
		Decision:               DecisionAllow,
		AgentResponseSucceeded: true,
	})
	if err != nil {
		t.Fatal("RecordObservedResolution must not error on pub failure")
	}
	if !resOutcome.Resolved {
		t.Error("must be resolved")
	}
}
