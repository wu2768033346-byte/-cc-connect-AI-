package permission

import (
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// DetailsStore holds PermissionDisplayDetails in memory. It is
// process-scoped and completely separate from PermissionRegistry.
// Display details are only accessible via session-scoped access.
//
// Thread-safe. Does not persist. No raw command text, tokens, or
// platform secrets are stored.
type DetailsStore struct {
	mu      sync.RWMutex
	entries map[identity.PermissionRequestID]*PermissionDisplayDetails
	closed  bool
}

// NewDetailsStore creates an empty details store.
func NewDetailsStore() *DetailsStore {
	return &DetailsStore{
		entries: make(map[identity.PermissionRequestID]*PermissionDisplayDetails),
	}
}

// Put stores display details for a permission request.
// Returns ErrRegistryClosed if the store is closed.
func (s *DetailsStore) Put(details PermissionDisplayDetails) error {
	if details.PermissionID == "" {
		return ErrInvalidIdentity
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return ErrRegistryClosed
	}

	cp := details
	s.entries[details.PermissionID] = &cp
	return nil
}

// Get retrieves display details, validating that the caller's session
// matches. Returns false if not found, session mismatch, or store closed.
func (s *DetailsStore) Get(
	permissionID identity.PermissionRequestID,
	expectedSession identity.SessionIdentity,
) (PermissionDisplayDetails, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, ok := s.entries[permissionID]
	if !ok {
		return PermissionDisplayDetails{}, false
	}
	if entry.Session != expectedSession {
		return PermissionDisplayDetails{}, false
	}
	cp := *entry
	return cp, true
}

// Delete removes details for a permission ID. Idempotent.
func (s *DetailsStore) Delete(permissionID identity.PermissionRequestID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, permissionID)
}

// DeleteByTurn removes details for all permission requests belonging to
// the given turn within the given session. Returns count deleted.
func (s *DetailsStore) DeleteByTurn(session identity.SessionIdentity, turn identity.TurnID) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := 0
	for id, entry := range s.entries {
		if entry.Session == session && entry.TurnID == turn {
			delete(s.entries, id)
			count++
		}
	}
	return count
}

// CleanupTerminal removes details for permission IDs whose status is
// terminal according to the provided set of terminal IDs.
func (s *DetailsStore) CleanupTerminal(terminalIDs map[identity.PermissionRequestID]bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := 0
	for id := range terminalIDs {
		if _, ok := s.entries[id]; ok {
			delete(s.entries, id)
			count++
		}
	}
	return count
}

// Close shuts down the store. Subsequent Put returns ErrRegistryClosed.
// Get/Delete still work. Idempotent.
func (s *DetailsStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil
	}
	s.closed = true
	return nil
}

// Len returns the number of stored details (for testing).
func (s *DetailsStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entries)
}

// Helper to make test details quickly.
func testDetails(id identity.PermissionRequestID, session identity.SessionIdentity, turn identity.TurnID) PermissionDisplayDetails {
	return PermissionDisplayDetails{
		PermissionID:     id,
		Session:          session,
		TurnID:           turn,
		ApprovalSummary:  "test: echo hello",
		WorkingDirectory: "/tmp/test",
		TargetSummary:    "no targets",
		RiskExplanation:  "test risk",
		CreatedAt:        time.Now(),
	}
}
