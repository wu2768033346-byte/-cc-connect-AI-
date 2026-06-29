package remoteapproval

import (
	"sync"
	"testing"
	"time"
)

// ── ControllerIdentity Tests ─────────────────────────────────────

func validWeixinController() ControllerIdentity {
	return ControllerIdentity{
		Channel:           ChannelWeixin,
		PlatformAccountKey: "acct-001",
		ConversationKey:   "conv-abc",
		ActorKey:          "user-xyz",
		ChatKind:          ChatPrivate,
	}
}

func TestControllerValidatePrivateWeixin(t *testing.T) {
	if err := validWeixinController().Validate(); err != nil {
		t.Errorf("valid weixin private must pass: %v", err)
	}
}

func TestControllerRejectGroup(t *testing.T) {
	c := validWeixinController()
	c.ChatKind = ChatGroup
	if err := c.Validate(); err == nil {
		t.Fatal("group chat must be rejected")
	}
}

func TestControllerRejectEmptyFields(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*ControllerIdentity)
	}{
		{"empty PlatformAccountKey", func(c *ControllerIdentity) { c.PlatformAccountKey = "" }},
		{"empty ConversationKey", func(c *ControllerIdentity) { c.ConversationKey = "" }},
		{"empty ActorKey", func(c *ControllerIdentity) { c.ActorKey = "" }},
		{"empty ChatKind", func(c *ControllerIdentity) { c.ChatKind = "" }},
		{"unsupported channel", func(c *ControllerIdentity) { c.Channel = "telegram" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validWeixinController()
			tt.mod(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("must be rejected")
			}
		})
	}
}

func TestControllerEqual(t *testing.T) {
	a := validWeixinController()
	b := validWeixinController()
	if !a.Equal(b) {
		t.Error("identical controllers must be equal")
	}
	b.ActorKey = "other"
	if a.Equal(b) {
		t.Error("different ActorKey must not be equal")
	}
}

func TestControllerAuditHashStable(t *testing.T) {
	c := validWeixinController()
	h1 := c.AuditHash()
	h2 := c.AuditHash()
	if h1 != h2 {
		t.Error("AuditHash must be stable")
	}
	if len(h1) == 0 {
		t.Error("AuditHash must be non-empty")
	}
}

func TestControllerAuditHashDoesNotContainRawID(t *testing.T) {
	c := validWeixinController()
	h := c.AuditHash()
	if h == c.ActorKey || h == c.ConversationKey {
		t.Error("AuditHash must not expose raw IDs")
	}
}

// ── ControllerBindingStore Tests ──────────────────────────────────

func TestBindingBind(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	b, err := s.Bind("proj:s1", validWeixinController(), DefaultBindingTTL)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	if b.Status != BindingActive {
		t.Errorf("status = %q", b.Status)
	}
	if b.Version != 1 {
		t.Errorf("version = %d", b.Version)
	}
}

func TestBindingIdempotent(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	c := validWeixinController()
	b1, _ := s.Bind("proj:s1", c, DefaultBindingTTL)
	b2, _ := s.Bind("proj:s1", c, DefaultBindingTTL)
	if b1.BindingID != b2.BindingID {
		t.Error("idempotent bind must return same binding")
	}
}

func TestBindingDifferentControllerConflict(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	c1 := validWeixinController()
	c2 := validWeixinController()
	c2.ActorKey = "other-user"
	s.Bind("proj:s1", c1, DefaultBindingTTL)
	if _, err := s.Bind("proj:s1", c2, DefaultBindingTTL); err == nil {
		t.Fatal("different controller must be rejected without Replace")
	}
}

func TestBindingGet(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	s.Bind("proj:s1", validWeixinController(), DefaultBindingTTL)
	b := s.Get("proj:s1")
	if b == nil {
		t.Fatal("Get must return active binding")
	}
	if s.Get("proj:s2") != nil {
		t.Error("unbound session must return nil")
	}
}

func TestBindingReplaceCAS(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	c1 := validWeixinController()
	b1, _ := s.Bind("proj:s1", c1, DefaultBindingTTL)
	c2 := validWeixinController()
	c2.ActorKey = "new-user"
	b2, err := s.Replace("proj:s1", b1.BindingID, c2, DefaultBindingTTL)
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if b2.Version != 2 {
		t.Errorf("version must increment: %d", b2.Version)
	}
	// Old binding must be inactive
	b1Check := s.Get("proj:s1")
	if b1Check.BindingID == b1.BindingID {
		t.Error("old binding must not be active after replace")
	}
}

func TestBindingReplaceWrongID(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	s.Bind("proj:s1", validWeixinController(), DefaultBindingTTL)
	if _, err := s.Replace("proj:s1", "wrong-id", validWeixinController(), DefaultBindingTTL); err == nil {
		t.Fatal("replace with wrong BindingID must fail")
	}
}

func TestBindingRevoke(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	s.Bind("proj:s1", validWeixinController(), DefaultBindingTTL)
	s.Revoke("proj:s1")
	if s.Get("proj:s1") != nil {
		t.Error("revoked binding must not be returned")
	}
}

func TestBindingCancelByProject(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	s.Bind("proj-a:s1", validWeixinController(), DefaultBindingTTL)
	s.Bind("proj-b:s1", validWeixinController(), DefaultBindingTTL)
	s.CancelByProject("proj-a")
	if s.Get("proj-a:s1") != nil {
		t.Error("proj-a must be cancelled")
	}
	if s.Get("proj-b:s1") == nil {
		t.Error("proj-b must still be active")
	}
}

func TestBindingExpiry(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	s.Bind("proj:s1", validWeixinController(), 1*time.Millisecond)
	time.Sleep(10 * time.Millisecond)
	if s.Get("proj:s1") != nil {
		t.Error("expired binding must return nil")
	}
}

func TestBindingClose(t *testing.T) {
	s := NewControllerBindingStore()
	s.Bind("proj:s1", validWeixinController(), DefaultBindingTTL)
	s.Close()
	if s.Get("proj:s1") != nil {
		t.Error("closed store must return nil")
	}
	if _, err := s.Bind("proj:s2", validWeixinController(), DefaultBindingTTL); err != ErrStoreClosed {
		t.Error("closed store must reject Bind")
	}
}

// ── ControllerLease Tests ────────────────────────────────────────

func TestLeaseCapture(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	s.Bind("proj:s1", validWeixinController(), DefaultBindingTTL)
	lease := s.CaptureLease("proj:s1")
	if lease == nil {
		t.Fatal("CaptureLease must return lease")
	}
	if lease.BindingVersion != 1 {
		t.Errorf("version = %d", lease.BindingVersion)
	}
}

func TestLeaseValidateAfterCapture(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	c := validWeixinController()
	s.Bind("proj:s1", c, DefaultBindingTTL)
	lease := s.CaptureLease("proj:s1")
	if err := s.ValidateLease(lease, c, time.Now()); err != nil {
		t.Errorf("valid lease must pass: %v", err)
	}
}

func TestLeaseInvalidAfterRevoke(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	c := validWeixinController()
	s.Bind("proj:s1", c, DefaultBindingTTL)
	lease := s.CaptureLease("proj:s1")
	s.Revoke("proj:s1")
	if err := s.ValidateLease(lease, c, time.Now()); err == nil {
		t.Fatal("revoked lease must fail")
	}
}

func TestLeaseInvalidAfterReplace(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	c1 := validWeixinController()
	b1, _ := s.Bind("proj:s1", c1, DefaultBindingTTL)
	lease := s.CaptureLease("proj:s1")
	c2 := validWeixinController(); c2.ActorKey = "new"
	s.Replace("proj:s1", b1.BindingID, c2, DefaultBindingTTL)
	if err := s.ValidateLease(lease, c1, time.Now()); err == nil {
		t.Fatal("lease after replace must fail")
	}
}

func TestLeaseControllerMismatch(t *testing.T) {
	s := NewControllerBindingStore()
	defer s.Close()
	c1 := validWeixinController()
	c2 := validWeixinController(); c2.ActorKey = "other"
	s.Bind("proj:s1", c1, DefaultBindingTTL)
	lease := s.CaptureLease("proj:s1")
	if err := s.ValidateLease(lease, c2, time.Now()); err == nil {
		t.Fatal("wrong controller must fail")
	}
}

func TestLeaseActiveSessionChangeDoesNotAffectLease(t *testing.T) {
	// active_session is not used by the binding store.  Bind for s1,
	// capture lease, bind s2 — lease for s1 must still be valid.
	s := NewControllerBindingStore()
	defer s.Close()
	c := validWeixinController()
	s.Bind("proj:s1", c, DefaultBindingTTL)
	lease := s.CaptureLease("proj:s1")
	s.Bind("proj:s2", c, DefaultBindingTTL) // different session
	if err := s.ValidateLease(lease, c, time.Now()); err != nil {
		t.Errorf("lease must survive different session binding: %v", err)
	}
}

// ── Token + Controller Integration Tests ──────────────────────────

func TestTokenConsumeWithController(t *testing.T) {
	bs := NewControllerBindingStore()
	defer bs.Close()
	ts := NewActionTokenStore()
	defer ts.Close()

	c := validWeixinController()
	bs.Bind("proj:s1", c, DefaultBindingTTL)
	lease := bs.CaptureLease("proj:s1")

	tok, _, _ := ts.Issue("req-1", "proj", "s1", "turn-1", lease.BindingID, ActionAllowOnce, DefaultTTL)

	// Valid controller can consume
	if _, err := ts.Consume(tok, ActionAllowOnce, "proj", "s1", lease.BindingID); err != nil {
		t.Fatalf("valid controller consume: %v", err)
	}
}

func TestTokenWrongControllerDoesNotConsume(t *testing.T) {
	bs := NewControllerBindingStore()
	defer bs.Close()
	ts := NewActionTokenStore()
	defer ts.Close()

	c1 := validWeixinController()
	bs.Bind("proj:s1", c1, DefaultBindingTTL)
	lease := bs.CaptureLease("proj:s1")

	tok, _, _ := ts.Issue("req-1", "proj", "s1", "turn-1", lease.BindingID, ActionAllowOnce, DefaultTTL)

	// Wrong controller tries — must fail AND not consume token
	c2 := validWeixinController(); c2.ActorKey = "attacker"
	if _, err := ts.Consume(tok, ActionAllowOnce, "proj", "s1", "wrong-binding"); err == nil {
		t.Fatal("wrong controller must fail")
	}

	// Correct controller must still be able to consume
	if _, err := ts.Consume(tok, ActionAllowOnce, "proj", "s1", lease.BindingID); err != nil {
		t.Errorf("correct controller must still succeed: %v", err)
	}
}

func TestTokenRevokedBindingRejected(t *testing.T) {
	bs := NewControllerBindingStore()
	defer bs.Close()
	ts := NewActionTokenStore()
	defer ts.Close()

	c := validWeixinController()
	bs.Bind("proj:s1", c, DefaultBindingTTL)
	lease := bs.CaptureLease("proj:s1")
	tok, _, _ := ts.Issue("req-1", "proj", "s1", "turn-1", lease.BindingID, ActionAllowOnce, DefaultTTL)

	bs.Revoke("proj:s1")
	if err := bs.ValidateLease(lease, c, time.Now()); err == nil {
		t.Fatal("lease must be invalid after revoke")
	}
	_ = tok // issued but not consumed (revoked lease)
}

func TestTokenCancelByBinding(t *testing.T) {
	ts := NewActionTokenStore()
	defer ts.Close()

	tok, _, _ := ts.Issue("req-1", "proj", "s1", "turn-1", "binding-abc", ActionAllowOnce, DefaultTTL)
	ts.CancelByBinding("binding-abc")
	if _, err := ts.Consume(tok, ActionAllowOnce, "proj", "s1", "binding-abc"); err != ErrTokenRevoked {
		t.Errorf("cancel by binding must revoke token, got %v", err)
	}
}

func TestConcurrentConsumeWithWrongControllers(t *testing.T) {
	ts := NewActionTokenStore()
	defer ts.Close()

	tok, _, _ := ts.Issue("req-1", "proj", "s1", "turn-1", "ctrl-1", ActionAllowOnce, DefaultTTL)

	var wg sync.WaitGroup
	success := 0
	attacks := 0
	var mu sync.Mutex
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := ts.Consume(tok, ActionAllowOnce, "proj", "s1", "ctrl-1"); err == nil {
				mu.Lock(); success++; mu.Unlock()
			} else {
				mu.Lock(); attacks++; mu.Unlock()
			}
		}()
	}
	// 50 wrong controller attempts — must fail
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := ts.Consume(tok, ActionAllowOnce, "proj", "s1", "wrong"); err == nil {
				mu.Lock(); success++; mu.Unlock()
			} else {
				mu.Lock(); attacks++; mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Errorf("exactly 1 must succeed, got %d", success)
	}
}

func TestStoreRestartInvalidatesBindings(t *testing.T) {
	s1 := NewControllerBindingStore()
	s1.Bind("proj:s1", validWeixinController(), DefaultBindingTTL)
	s1.Close()

	s2 := NewControllerBindingStore()
	defer s2.Close()
	if s2.Get("proj:s1") != nil {
		t.Error("new store must have no bindings (daemon restart)")
	}
}
