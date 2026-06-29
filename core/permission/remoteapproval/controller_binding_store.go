package remoteapproval

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sync"
	"time"
)

// DefaultBindingTTL is the default lifetime of a controller binding.
const DefaultBindingTTL = 8 * time.Hour

// MaxBindingTTL is the maximum allowed binding lifetime.
const MaxBindingTTL = 24 * time.Hour

// BindingStatus is the lifecycle state of a binding.
type BindingStatus string

const (
	BindingActive   BindingStatus = "active"
	BindingRevoked  BindingStatus = "revoked"
	BindingExpired  BindingStatus = "expired"
	BindingReplaced BindingStatus = "replaced"
	BindingClosed   BindingStatus = "closed"
)

// generateBindingID creates a new random BindingID (128+ bits).
func generateBindingID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// hashBindingID returns a short audit-safe hash.
func hashBindingID(bindingID string) string {
	return sha256Hash([]byte(bindingID))[:8]
}

// ControllerBinding represents an active controller assignment for a session.
type ControllerBinding struct {
	SessionIdentity string // "project:session" key
	Controller      ControllerIdentity
	BindingID       string
	Version         int
	CreatedAt       time.Time
	UpdatedAt       time.Time
	ExpiresAt       time.Time
	Status          BindingStatus
}

// ControllerBindingStore manages controller-to-session bindings in memory.
// It is NOT persisted — daemon restart invalidates all bindings.
type ControllerBindingStore struct {
	mu       sync.Mutex
	closed   bool
	bindings map[string]*ControllerBinding // keyed by sessionIdentity
}

// NewControllerBindingStore creates an empty binding store.
func NewControllerBindingStore() *ControllerBindingStore {
	return &ControllerBindingStore{bindings: make(map[string]*ControllerBinding)}
}

// Bind assigns a controller to a session.  First binding succeeds; subsequent
// identical bindings are idempotent; a different controller for the same
// session returns a conflict error unless Replace is used.
func (s *ControllerBindingStore) Bind(sessionIdentity string, controller ControllerIdentity, ttl time.Duration) (*ControllerBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	if ttl <= 0 {
		ttl = DefaultBindingTTL
	}
	if ttl > MaxBindingTTL {
		ttl = MaxBindingTTL
	}
	if err := controller.Validate(); err != nil {
		return nil, err
	}

	existing, ok := s.bindings[sessionIdentity]
	if ok && existing.Status == BindingActive {
		if existing.Controller.Equal(controller) {
			// Idempotent: same controller, same session
			return existing, nil
		}
		return nil, fmt.Errorf("remoteapproval: session %s already has a different controller bound — use Replace", sessionIdentity)
	}

	bindingID, err := generateBindingID()
	if err != nil {
		return nil, fmt.Errorf("remoteapproval: binding ID: %w", err)
	}
	now := time.Now()
	b := &ControllerBinding{
		SessionIdentity: sessionIdentity,
		Controller:      controller,
		BindingID:       bindingID,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
		ExpiresAt:       now.Add(ttl),
		Status:          BindingActive,
	}
	s.bindings[sessionIdentity] = b
	return b, nil
}

// Get returns the active binding for a session, or nil.
func (s *ControllerBindingStore) Get(sessionIdentity string) *ControllerBinding {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[sessionIdentity]
	if !ok || b.Status != BindingActive {
		return nil
	}
	if time.Now().After(b.ExpiresAt) {
		b.Status = BindingExpired
		return nil
	}
	return b
}

// Replace atomically replaces a binding.  oldBindingID must match the
// current active binding's ID (CAS semantics).  Returns the new binding.
func (s *ControllerBindingStore) Replace(sessionIdentity, oldBindingID string, newController ControllerIdentity, ttl time.Duration) (*ControllerBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	if err := newController.Validate(); err != nil {
		return nil, err
	}
	existing, ok := s.bindings[sessionIdentity]
	if !ok || existing.Status != BindingActive {
		return nil, fmt.Errorf("remoteapproval: no active binding for session %s", sessionIdentity)
	}
	if existing.BindingID != oldBindingID {
		return nil, fmt.Errorf("remoteapproval: CAS replace failed — expected BindingID %s, got %s", oldBindingID, existing.BindingID)
	}

	// Mark old binding as replaced
	existing.Status = BindingReplaced

	if ttl <= 0 {
		ttl = DefaultBindingTTL
	}
	newID, _ := generateBindingID()
	now := time.Now()
	b := &ControllerBinding{
		SessionIdentity: sessionIdentity,
		Controller:      newController,
		BindingID:       newID,
		Version:         existing.Version + 1,
		CreatedAt:       now,
		UpdatedAt:       now,
		ExpiresAt:       now.Add(ttl),
		Status:          BindingActive,
	}
	s.bindings[sessionIdentity] = b
	return b, nil
}

// Revoke removes the active binding for a session.
func (s *ControllerBindingStore) Revoke(sessionIdentity string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	b, ok := s.bindings[sessionIdentity]
	if !ok || b.Status != BindingActive {
		return nil // already not active
	}
	b.Status = BindingRevoked
	return nil
}

// CancelByProject revokes all active bindings for a project.
func (s *ControllerBindingStore) CancelByProject(projectKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.bindings {
		if b.Status == BindingActive && extractProjectFromKey(b.SessionIdentity) == projectKey {
			b.Status = BindingRevoked
		}
	}
}

// CancelBySession revokes the active binding for a specific session.
func (s *ControllerBindingStore) CancelBySession(sessionIdentity string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bindings[sessionIdentity]
	if ok && b.Status == BindingActive {
		b.Status = BindingRevoked
	}
}

// Close clears the store and prevents further operations.
func (s *ControllerBindingStore) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, b := range s.bindings {
		if b.Status == BindingActive {
			b.Status = BindingClosed
		}
	}
}

// extractProjectFromKey returns the project portion of "project:session".
func extractProjectFromKey(key string) string {
	for i := len(key) - 1; i >= 0; i-- {
		if key[i] == ':' {
			return key[:i]
		}
	}
	return key
}
