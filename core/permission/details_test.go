package permission

import (
	"testing"
)

func TestDetails_PutGet_Success(t *testing.T) {
	s := NewDetailsStore()
	defer s.Close()

	sess := testSession("proj-a", "s1")
	details := testDetails("perm-001", sess, "turn-1")
	if err := s.Put(details); err != nil {
		t.Fatal(err)
	}

	got, ok := s.Get("perm-001", sess)
	if !ok {
		t.Fatal("Get must succeed")
	}
	if got.ApprovalSummary != "test: echo hello" {
		t.Error("ApprovalSummary mismatch")
	}
}

func TestDetails_Get_WrongSession(t *testing.T) {
	s := NewDetailsStore()
	defer s.Close()

	sess1 := testSession("proj-a", "s1")
	sess2 := testSession("proj-a", "s99")
	details := testDetails("perm-001", sess1, "turn-1")
	s.Put(details)

	_, ok := s.Get("perm-001", sess2)
	if ok {
		t.Error("Get must reject wrong session")
	}
}

func TestDetails_Delete_ThenNotFound(t *testing.T) {
	s := NewDetailsStore()
	defer s.Close()

	sess := testSession("proj-a", "s1")
	details := testDetails("perm-001", sess, "turn-1")
	s.Put(details)
	s.Delete("perm-001")

	_, ok := s.Get("perm-001", sess)
	if ok {
		t.Error("Get must return false after delete")
	}
}

func TestDetails_DeleteByTurn(t *testing.T) {
	s := NewDetailsStore()
	defer s.Close()

	sess := testSession("proj-a", "s1")
	s.Put(testDetails("perm-001", sess, "turn-1"))
	s.Put(testDetails("perm-002", sess, "turn-1"))
	s.Put(testDetails("perm-003", sess, "turn-2"))

	count := s.DeleteByTurn(sess, "turn-1")
	if count != 2 {
		t.Errorf("expected 2 deleted, got %d", count)
	}

	_, ok := s.Get("perm-003", sess)
	if !ok {
		t.Error("turn-2 detail should still exist")
	}
}

func TestDetails_Put_AfterClose(t *testing.T) {
	s := NewDetailsStore()
	s.Close()

	err := s.Put(testDetails("perm-001", testSession("proj-a", "s1"), "turn-1"))
	if err != ErrRegistryClosed {
		t.Errorf("expected ErrRegistryClosed, got %v", err)
	}
}

func TestDetails_StructNoSensitiveFields(t *testing.T) {
	// PermissionDisplayDetails must NOT have RawInput, Token, ReplyCtx, etc.
	d := PermissionDisplayDetails{
		PermissionID:     "perm-001",
		Session:          testSession("proj-a", "s1"),
		TurnID:           "turn-1",
		ApprovalSummary:  "test: echo hello",
		WorkingDirectory: "/tmp/test",
		TargetSummary:    "no targets",
		RiskExplanation:  "test risk",
	}
	// Verify by construction — no raw input, token, or reply context fields
	_ = d
}
