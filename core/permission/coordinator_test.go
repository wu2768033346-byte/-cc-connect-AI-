package permission

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func testCoordinator() (*PermissionCoordinator, *PermissionRegistry, *DetailsStore, *FakePublisher) {
	r := NewPermissionRegistry()
	d := NewDetailsStore()
	pub := &FakePublisher{}
	c := NewPermissionCoordinator(r, d, pub)
	return c, r, d, pub
}

func testCoordReq(seq int, project, session, turn string) CoordinateRequest {
	id := testIdentity(project, session, turn, seq)
	details := testDetails(id.ID, id.Session, id.Turn)
	return CoordinateRequest{RegisterRequest: testRegister(id), Details: &details, Responder: &FakeResponder{}}
}

func TestCoordinator_Register_Success(t *testing.T) {
	c, r, _, pub := testCoordinator(); defer c.Close()
	outcome, err := c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Registered || outcome.Record.Status != StatusPending {
		t.Errorf("unexpected outcome")
	}
	if r.Len() != 1 || len(pub.Requested) != 1 {
		t.Error("expected registry + event")
	}
}

func TestCoordinator_Register_NilResponder(t *testing.T) {
	c, _, _, _ := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	req.Responder = nil
	if _, err := c.Register(req); err == nil {
		t.Fatal("expected error")
	}
}

func TestCoordinator_Register_PublisherFailure_RegisteredTrue(t *testing.T) {
	c, r, _, pub := testCoordinator(); defer c.Close()
	pub.ReqErr = errors.New("publish failed")
	outcome, err := c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	if err == nil {
		t.Fatal("expected publisher error")
	}
	if !outcome.Registered || outcome.EventPublished {
		t.Error("outcome mismatch: Registered must be true, EventPublished false")
	}
	var pubErr *ErrPublisherFailed
	if !errors.As(err, &pubErr) {
		t.Fatalf("expected ErrPublisherFailed, got %T", err)
	}
	if r.Len() != 1 {
		t.Error("registry must have record")
	}
}

func TestCoordinator_Resolve_Allow(t *testing.T) {
	c, _, _, pub := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	outcome, _ := c.Register(req)
	resOutcome, err := c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionAllow, SourceWarp)
	if err != nil || !resOutcome.Resolved || resOutcome.Record.Status != StatusAllowed {
		t.Fatal("resolve failed")
	}
	if resp.TotalCalls() != 1 || resp.LastDecision != DecisionAllow {
		t.Error("responder mismatch")
	}
	if len(pub.Resolved) != 1 {
		t.Error("expected resolved event")
	}
}

func TestCoordinator_Resolve_Deny(t *testing.T) {
	c, _, _, pub := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	outcome, _ := c.Register(req)
	resOutcome, _ := c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionDeny, SourceWeixin)
	if resOutcome.Record.Status != StatusDenied || resp.LastDecision != DecisionDeny || len(pub.Resolved) != 1 {
		t.Error("deny failed")
	}
}

func TestCoordinator_Resolve_AllowAll_AgentReceivesAllow(t *testing.T) {
	c, _, _, _ := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	outcome, _ := c.Register(req)
	resOutcome, _ := c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionAllowAll, SourceSystem)
	if resOutcome.Record.Status != StatusAllowAll || resOutcome.Record.Decision != DecisionAllowAll {
		t.Error("registry must record AllowAll")
	}
	if resp.LastDecision != DecisionAllow {
		t.Errorf("agent must receive allow, got %s", resp.LastDecision)
	}
}

func TestCoordinator_Resolve_ExactlyOnce(t *testing.T) {
	c, _, _, _ := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	outcome, _ := c.Register(req)
	c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionAllow, SourceWarp)
	c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionDeny, SourceWeixin)
	if resp.TotalCalls() != 1 {
		t.Errorf("expected 1, got %d", resp.TotalCalls())
	}
}

func TestCoordinator_Resolve_ResponderFailure(t *testing.T) {
	c, _, _, pub := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	resp.Err = errors.New("callback failed")
	outcome, _ := c.Register(req)
	resOutcome, _ := c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionAllow, SourceWarp)
	if resOutcome.Record.Status != StatusFailed || len(pub.Resolved) != 1 {
		t.Error("expected failed + resolved event")
	}
}

func TestCoordinator_Resolve_WrongSession(t *testing.T) {
	c, _, _, _ := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	outcome, _ := c.Register(req)
	_, err := c.Resolve(context.Background(), outcome.Record.Identity.ID, testSession("proj-a", "s99"), DecisionAllow, SourceWarp)
	if err != ErrSessionMismatch || resp.TotalCalls() != 0 {
		t.Error("wrong session must not call responder")
	}
}

func TestCoordinator_Resolve_PublisherFailure_ResolvedTrue(t *testing.T) {
	c, _, _, pub := testCoordinator(); defer c.Close()
	pub.ResErr = errors.New("publish failed")
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	outcome, _ := c.Register(req)
	resOutcome, err := c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionAllow, SourceWarp)
	if err == nil {
		t.Fatal("expected publisher error")
	}
	if !resOutcome.Resolved || resOutcome.EventPublished {
		t.Error("Resolved must be true, EventPublished false")
	}
	if resp.TotalCalls() != 1 {
		t.Error("responder must be called once")
	}
}

func TestCoordinator_ConcurrentAllowDeny(t *testing.T) {
	c, _, _, pub := testCoordinator(); defer c.Close()
	req := testCoordReq(1, "proj-a", "s1", "turn-1")
	resp := req.Responder.(*FakeResponder)
	outcome, _ := c.Register(req)
	var wg sync.WaitGroup
	successes := 0
	var mu sync.Mutex
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionAllow, SourceWarp); err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}()
	}
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionDeny, SourceWeixin); err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if successes != 1 || resp.TotalCalls() != 1 || len(pub.Resolved) != 1 {
		t.Errorf("expected 1 success/%d calls/%d events, got %d/%d/%d", 1, 1, successes, resp.TotalCalls(), len(pub.Resolved))
	}
}

func TestCoordinator_CancelByTurn(t *testing.T) {
	c, _, d, _ := testCoordinator(); defer c.Close()
	c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	c.Register(testCoordReq(2, "proj-a", "s1", "turn-1"))
	c.Register(testCoordReq(3, "proj-a", "s1", "turn-2"))
	if c.CancelByTurn(testSession("proj-a", "s1"), "turn-1") != 2 {
		t.Error("expected 2 cancelled")
	}
	if _, ok := d.Get(testPermID(3), testSession("proj-a", "s1")); !ok {
		t.Error("turn-2 details should remain")
	}
}

func TestCoordinator_CancelBySession(t *testing.T) {
	c, r, _, _ := testCoordinator(); defer c.Close()
	c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	c.Register(testCoordReq(2, "proj-a", "s2", "turn-1"))
	if c.CancelBySession(testSession("proj-a", "s1")) != 1 {
		t.Error("expected 1 cancelled")
	}
	rec, _ := r.Get(testPermID(2))
	if rec.Status != StatusPending {
		t.Error("s2 should still be pending")
	}
}

func TestCoordinator_ExpireDue(t *testing.T) {
	c, r, _, _ := testCoordinator(); defer c.Close()
	outcome, _ := c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	r.mu.Lock()
	r.records[outcome.Record.Identity.ID].ExpiresAt = time.Now().Add(-time.Hour)
	r.mu.Unlock()
	if c.ExpireDue(time.Now()) != 1 {
		t.Error("expected 1 expired")
	}
}

func TestCoordinator_Close_CleansTargets(t *testing.T) {
	c, _, _, _ := testCoordinator()
	c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	c.Close()
	if _, ok := c.targets.get(testPermID(1)); ok {
		t.Error("targets must be cleaned")
	}
}

func TestCoordinator_Close_NoMoreRegister(t *testing.T) {
	c, _, _, _ := testCoordinator(); c.Close()
	_, err := c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	if err != ErrRegistryClosed {
		t.Errorf("expected ErrRegistryClosed, got %v", err)
	}
}

func TestCoordinator_ConcurrentCloseResolve(t *testing.T) {
	c, _, _, _ := testCoordinator()
	outcome, _ := c.Register(testCoordReq(1, "proj-a", "s1", "turn-1"))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Resolve(context.Background(), outcome.Record.Identity.ID, outcome.Record.Identity.Session, DecisionAllow, SourceWarp)
		}()
	}
	wg.Add(1)
	go func() { defer wg.Done(); c.Close() }()
	wg.Wait()
}
