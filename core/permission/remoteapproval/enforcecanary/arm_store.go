package enforcecanary

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sync"
	"time"
)

// ArmStore manages local-only, in-memory enforcement arms.
// NOT persisted. Daemon restart clears all state.
type ArmStore struct {
	mu    sync.Mutex
	arms  map[string]*ArmLease
	next  int
}

func NewArmStore() *ArmStore { return &ArmStore{arms: make(map[string]*ArmLease)} }

// CreateArm creates a new active arm lease.  Only local callers can create arms.
func (s *ArmStore) CreateArm(project, session, bindingID string, actions []EnforceAction, tools []string, maxRequests int, ttl time.Duration) (*ArmLease, error) {
	if ttl <= 0 || ttl > DefaultArmTTL {
		ttl = DefaultArmTTL
	}
	if maxRequests <= 0 {
		maxRequests = 1
	}
	if len(actions) == 0 {
		return nil, fmt.Errorf("enforcecanary: at least one action required")
	}
	for _, a := range actions {
		if a != ActionDeny && a != ActionAllowOnce {
			return nil, fmt.Errorf("enforcecanary: unsupported action %q", a)
		}
	}

	b := make([]byte, 12)
	rand.Read(b)
	id := base64.RawURLEncoding.EncodeToString(b)
	now := time.Now()

	arm := &ArmLease{
		ArmID:               id,
		ProjectKey:          project,
		CanonicalSessionID:  session,
		ControllerBindingID: bindingID,
		AllowedActions:      actions,
		AllowedTools:        tools,
		MaxRequests:         maxRequests,
		RemainingRequests:   maxRequests,
		CreatedAt:           now,
		ExpiresAt:           now.Add(ttl),
		Status:              ArmActive,
		Version:             1,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.arms[id] = arm
	return arm, nil
}

// GetActiveArm returns the arm if it exists and is active.
func (s *ArmStore) GetActiveArm(armID string) *ArmLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.arms[armID]
	if !ok || a.Status != ArmActive {
		return nil
	}
	if time.Now().After(a.ExpiresAt) {
		a.Status = ArmExpired
		return nil
	}
	return a
}

// ReserveRequest atomically reserves one request budget. Returns the arm on success.
func (s *ArmStore) ReserveRequest(armID string) (*ArmLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.arms[armID]
	if !ok {
		return nil, fmt.Errorf("enforcecanary: arm not found")
	}
	if a.Status != ArmActive {
		return nil, fmt.Errorf("enforcecanary: arm not active (status=%s)", a.Status)
	}
	if time.Now().After(a.ExpiresAt) {
		a.Status = ArmExpired
		return nil, fmt.Errorf("enforcecanary: arm expired")
	}
	if a.RemainingRequests <= 0 {
		return nil, fmt.Errorf("enforcecanary: arm consumed")
	}
	a.RemainingRequests--
	return a, nil
}

// CommitRequest finalizes the arm budget consumption.
func (s *ArmStore) CommitRequest(armID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.arms[armID]
	if !ok {
		return
	}
	if a.RemainingRequests <= 0 && a.Status == ArmActive {
		a.Status = ArmConsumed
	}
}

// AbortReservation returns a reserved request budget.
func (s *ArmStore) AbortReservation(armID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.arms[armID]
	if !ok || a.Status != ArmActive {
		return
	}
	a.RemainingRequests++
}

// Revoke cancels an arm.
func (s *ArmStore) Revoke(armID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.arms[armID]
	if ok && a.Status == ArmActive {
		a.Status = ArmRevoked
	}
}

// KillAll marks all active arms as killed.
func (s *ArmStore) KillAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.arms {
		if a.Status == ArmActive {
			a.Status = ArmKilled
		}
	}
}
