package remoteapproval

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// ── Command Parser Tests ─────────────────────────────────────────

func TestParseAllow(t *testing.T) {
	cmd, err := ParseApprovalCommand("允许 ABCDEF")
	if err != nil {
		t.Fatalf("valid allow: %v", err)
	}
	if cmd.Action != ActionAllowOnce {
		t.Errorf("action = %q, want allow_once", cmd.Action)
	}
	if cmd.DisplayCode != "ABCDEF" {
		t.Errorf("code = %q, want ABCDEF", cmd.DisplayCode)
	}
}

func TestParseDeny(t *testing.T) {
	cmd, err := ParseApprovalCommand("拒绝 ABCDEF")
	if err != nil {
		t.Fatalf("valid deny: %v", err)
	}
	if cmd.Action != ActionDeny {
		t.Errorf("action = %q, want deny", cmd.Action)
	}
}

func TestParseCodeCaseInsensitive(t *testing.T) {
	cmd, err := ParseApprovalCommand("允许 abcdef")
	if err != nil {
		t.Fatalf("lowercase code: %v", err)
	}
	if cmd.DisplayCode != "abcdef" {
		t.Errorf("code preserved as-is: %q", cmd.DisplayCode)
	}
}

func TestParseMultiSpace(t *testing.T) {
	cmd, err := ParseApprovalCommand("允许   ABCDEF")
	if err != nil {
		t.Fatalf("multi space: %v", err)
	}
	if cmd.Action != ActionAllowOnce {
		t.Error("action mismatch")
	}
}

func TestRejectWithoutCode(t *testing.T) {
	tests := []string{"允许", "拒绝", "允许 ", "拒绝 "}
	for _, s := range tests {
		if _, err := ParseApprovalCommand(s); err == nil {
			t.Errorf("%q must be rejected", s)
		}
	}
}

func TestRejectAmbiguousYesNo(t *testing.T) {
	tests := []string{"是", "好", "可以", "允许", "拒绝", "ok", "yes"}
	for _, s := range tests {
		if !RejectAmbiguousTerms(s) {
			t.Errorf("RejectAmbiguousTerms(%q) must be true", s)
		}
	}
}

func TestRejectExtraText(t *testing.T) {
	tests := []string{
		"允许 ABCDEF 好的",
		"我觉得应该允许 ABCDEF",
		"允许 ABCDEF\n谢谢",
	}
	for _, s := range tests {
		if _, err := ParseApprovalCommand(s); err == nil {
			t.Errorf("extra text %q must be rejected", s)
		}
	}
}

func TestRejectAllowAll(t *testing.T) {
	tests := []string{"允许全部", "允许所有", "永久允许", "always allow", "allow all"}
	for _, s := range tests {
		if !RejectAmbiguousTerms(s) {
			t.Errorf("RejectAmbiguousTerms(%q) must be true", s)
		}
	}
}

func TestRejectInvalidCodeChars(t *testing.T) {
	tests := []string{"允许 AB", "允许 ABCDEF1", "允许 ABCDEF-", "允许 ABCDEF*"}
	for _, s := range tests {
		if _, err := ParseApprovalCommand(s); err == nil {
			t.Errorf("invalid code %q must be rejected", s)
		}
	}
}

func TestRejectControlChars(t *testing.T) {
	tests := []string{"允许 ABCDEF\x00", "允许 ABCDEF\x1b", "允许 ​ABCDEF"}
	for _, s := range tests {
		if _, err := ParseApprovalCommand(s); err == nil {
			t.Errorf("control char %q must be rejected", s)
		}
	}
}

func TestValidateAction(t *testing.T) {
	if err := ValidateAction(ActionAllowOnce); err != nil {
		t.Error("allow_once must be valid")
	}
	if err := ValidateAction(ActionDeny); err != nil {
		t.Error("deny must be valid")
	}
	if err := ValidateAction("allow_all"); err == nil {
		t.Error("allow_all must be invalid")
	}
	if err := ValidateAction(""); err == nil {
		t.Error("empty action must be invalid")
	}
}

func TestDisplayCodeValidation(t *testing.T) {
	valid := []string{"ABCDEF", "ABCDEFG", "ABCDEFGH"}
	for _, c := range valid {
		if !isValidDisplayCode(c) {
			t.Errorf("valid code %q must pass", c)
		}
	}
	invalid := []string{"", "A", "ABCDE", "ABCDEFGHI", "ABCDEF0", "ABCDEF1", "ABCDEFI", "ABCDEFO"}
	for _, c := range invalid {
		if isValidDisplayCode(c) {
			t.Errorf("invalid code %q must fail", c)
		}
	}
}

// ── Action Token Store Tests ──────────────────────────────────────

func TestTokenIssueAndConsume(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, err := s.Issue("req-1", "proj", "s1", "turn-1", "ctrl", ActionAllowOnce, DefaultTTL)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if len(tok) < 32 {
		t.Error("token too short")
	}
	rec, err := s.Consume(tok, ActionAllowOnce, "proj", "s1", "ctrl")
	if err != nil {
		t.Fatalf("Consume: %v", err)
	}
	if rec.Status != StatusConsumed {
		t.Errorf("status = %q, want consumed", rec.Status)
	}
}

func TestTokenReplayRejected(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c", ActionAllowOnce, DefaultTTL)
	s.Consume(tok, ActionAllowOnce, "p", "s", "c")
	if _, err := s.Consume(tok, ActionAllowOnce, "p", "s", "c"); err != ErrTokenAlreadyConsumed {
		t.Errorf("replay must return ErrTokenAlreadyConsumed, got %v", err)
	}
}

func TestTokenExpiry(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c", ActionAllowOnce, 1*time.Millisecond)
	time.Sleep(10 * time.Millisecond)
	if _, err := s.Consume(tok, ActionAllowOnce, "p", "s", "c"); err != ErrTokenExpired {
		t.Errorf("expired must return ErrTokenExpired, got %v", err)
	}
}

func TestTokenProjectMismatch(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "proj-a", "s", "t", "c", ActionAllowOnce, DefaultTTL)
	if _, err := s.Consume(tok, ActionAllowOnce, "proj-b", "s", "c"); err != ErrTokenProjectMismatch {
		t.Errorf("project mismatch must fail, got %v", err)
	}
}

func TestTokenSessionMismatch(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s1", "t", "c", ActionAllowOnce, DefaultTTL)
	if _, err := s.Consume(tok, ActionAllowOnce, "p", "s2", "c"); err != ErrTokenSessionMismatch {
		t.Errorf("session mismatch must fail, got %v", err)
	}
}

func TestTokenControllerMismatch(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c1", ActionAllowOnce, DefaultTTL)
	if _, err := s.Consume(tok, ActionAllowOnce, "p", "s", "c2"); err != ErrTokenControllerMismatch {
		t.Errorf("controller mismatch must fail, got %v", err)
	}
}

func TestTokenActionMismatch(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c", ActionAllowOnce, DefaultTTL)
	if _, err := s.Consume(tok, ActionDeny, "p", "s", "c"); err != ErrTokenActionMismatch {
		t.Errorf("action mismatch must fail, got %v", err)
	}
}

func TestTokenRevoke(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c", ActionAllowOnce, DefaultTTL)
	s.Revoke(tok)
	if _, err := s.Consume(tok, ActionAllowOnce, "p", "s", "c"); err != ErrTokenRevoked {
		t.Errorf("revoked must fail, got %v", err)
	}
}

func TestTokenCancelBySession(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok1, _, _ := s.Issue("r1", "p", "s1", "t", "c", ActionAllowOnce, DefaultTTL)
	tok2, _, _ := s.Issue("r2", "p", "s2", "t", "c", ActionAllowOnce, DefaultTTL)
	s.CancelBySession("s1")
	if _, err := s.Consume(tok1, ActionAllowOnce, "p", "s1", "c"); err != ErrTokenRevoked {
		t.Errorf("s1 token must be revoked, got %v", err)
	}
	if _, err := s.Consume(tok2, ActionAllowOnce, "p", "s2", "c"); err != nil {
		t.Errorf("s2 token must still be valid, got %v", err)
	}
}

func TestTokenCancelByTurn(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok1, _, _ := s.Issue("r1", "p", "s", "t1", "c", ActionAllowOnce, DefaultTTL)
	tok2, _, _ := s.Issue("r2", "p", "s", "t2", "c", ActionAllowOnce, DefaultTTL)
	s.CancelByTurn("t1")
	if _, err := s.Consume(tok1, ActionAllowOnce, "p", "s", "c"); err != ErrTokenRevoked {
		t.Errorf("t1 token must be revoked")
	}
	if _, err := s.Consume(tok2, ActionAllowOnce, "p", "s", "c"); err != nil {
		t.Errorf("t2 token must still be valid")
	}
}

func TestTokenConcurrentConsume(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c", ActionAllowOnce, DefaultTTL)
	var wg sync.WaitGroup
	success := 0
	var mu sync.Mutex
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Consume(tok, ActionAllowOnce, "p", "s", "c"); err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Errorf("concurrent consume: exactly 1 must succeed, got %d", success)
	}
}

func TestTokenStoreClosed(t *testing.T) {
	s := NewActionTokenStore()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c", ActionAllowOnce, DefaultTTL)
	s.Close()
	if _, err := s.Consume(tok, ActionAllowOnce, "p", "s", "c"); err != ErrStoreClosed {
		t.Errorf("closed store must fail, got %v", err)
	}
	if _, _, err := s.Issue("r2", "p", "s", "t", "c", ActionAllowOnce, DefaultTTL); err != ErrStoreClosed {
		t.Errorf("closed store Issue must fail, got %v", err)
	}
}

func TestTokenStoreDoesNotStorePlaintext(t *testing.T) {
	s := NewActionTokenStore()
	defer s.Close()
	tok, _, _ := s.Issue("r", "p", "s", "t", "c", ActionAllowOnce, DefaultTTL)
	// The store only holds the hash; verify the plaintext isn't in any record
	rec, _ := s.Peek(tok)
	if rec == nil {
		t.Fatal("Peek must return record")
	}
	if rec.TokenHash == string(tok) {
		t.Fatal("store must NOT contain plaintext token")
	}
}

// ── Display Sanitizer Tests ─────────────────────────────────────

func TestSanitizeBashDoesNotLeakCommand(t *testing.T) {
	d := SanitizePermissionDisplay("Bash", map[string]any{
		"command": "rm -rf /home/user/secret",
	}, "proj", "sess", "MYCODE", nil)
	if strings.Contains(d.Summary, "rm -rf") {
		t.Error("Bash summary must not contain full command")
	}
	if strings.Contains(d.Summary, "/home/user") {
		t.Error("Bash summary must not contain user paths")
	}
}

func TestSanitizeReadDoesNotLeakPath(t *testing.T) {
	d := SanitizePermissionDisplay("Read", map[string]any{
		"file_path": "/home/user/.env",
	}, "proj", "sess", "CODE", nil)
	if strings.Contains(d.Summary, "/home/user") {
		t.Error("Read summary must not contain user paths")
	}
}

func TestSanitizeWriteMediumRisk(t *testing.T) {
	d := SanitizePermissionDisplay("Write", map[string]any{
		"file_path": "/tmp/test.txt",
	}, "proj", "sess", "CODE", nil)
	if d.RiskLevel != RiskMedium {
		t.Errorf("Write risk = %q, want medium", d.RiskLevel)
	}
}

func TestSanitizeRedactsBearer(t *testing.T) {
	d := SanitizePermissionDisplay("Bash", map[string]any{
		"command": "curl -H 'Authorization: Bearer sk-abc123' https://example.com",
	}, "proj", "sess", "CODE", nil)
	if strings.Contains(d.Summary, "sk-abc123") {
		t.Error("Bearer token must be redacted")
	}
	if strings.Contains(d.Summary, "Bearer") {
		t.Error("Bearer keyword must be redacted")
	}
}

func TestSanitizeRedactsAPIKey(t *testing.T) {
	d := SanitizePermissionDisplay("Bash", map[string]any{
		"command": "export API_KEY=sk-secret-123",
	}, "proj", "sess", "CODE", nil)
	if strings.Contains(d.Summary, "sk-secret") {
		t.Error("API key must be redacted")
	}
}

func TestSanitizeWebFetchShowsHostOnly(t *testing.T) {
	d := SanitizePermissionDisplay("WebFetch", map[string]any{
		"url": "https://api.example.com/v1/data?token=secret&key=val",
	}, "proj", "sess", "CODE", nil)
	if strings.Contains(d.Summary, "token") {
		t.Error("URL query secrets must not appear")
	}
	if !strings.Contains(d.Summary, "api.example.com") {
		t.Error("host should appear in summary")
	}
}

func TestSanitizeUnknownTool(t *testing.T) {
	d := SanitizePermissionDisplay("UnknownTool", map[string]any{
		"dangerous": "payload",
	}, "proj", "sess", "CODE", nil)
	if !strings.Contains(d.Summary, "无法安全展示") {
		t.Errorf("unknown tool must show fallback, got: %s", d.Summary)
	}
	if d.RiskLevel != RiskUnknown {
		t.Errorf("unknown risk = %q, want unknown", d.RiskLevel)
	}
}

func TestSanitizeTruncatesLongSummary(t *testing.T) {
	longCmd := strings.Repeat("x", 300)
	d := SanitizePermissionDisplay("Bash", map[string]any{
		"command": longCmd,
	}, "proj", "sess", "CODE", nil)
	if len([]rune(d.Summary)) > 130 {
		t.Errorf("summary too long: %d runes", len([]rune(d.Summary)))
	}
}

func TestSanitizeRiskHighForRm(t *testing.T) {
	d := SanitizePermissionDisplay("Bash", map[string]any{
		"command": "rm -rf /tmp/test",
	}, "proj", "sess", "CODE", nil)
	if d.RiskLevel != RiskHigh {
		t.Errorf("rm risk = %q, want high", d.RiskLevel)
	}
}
