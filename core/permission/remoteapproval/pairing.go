package remoteapproval

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

// PairingStatus tracks the lifecycle of a pairing code.
type PairingStatus string

const (
	PairingPending  PairingStatus = "pending"
	PairingConsumed PairingStatus = "consumed"
	PairingExpired  PairingStatus = "expired"
	PairingRevoked  PairingStatus = "revoked"
)

// PairingRecord binds a one-time code to a session for controller pairing.
// The CodeHash stores SHA-256 of the plaintext code — the plaintext is
// returned once at issue time and never stored.
type PairingRecord struct {
	CodeHash     string
	SessionIdentity string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	Status       PairingStatus
}

// PairingStore manages one-time controller pairing codes.
type PairingStore struct {
	mu     sync.Mutex
	closed bool
	codes  map[string]*PairingRecord // keyed by code hash
}

// NewPairingStore creates an empty pairing store.
func NewPairingStore() *PairingStore {
	return &PairingStore{codes: make(map[string]*PairingRecord)}
}

// pairingRandomBytes is the entropy source size for pairing codes.
const pairingRandomBytes = 16

// GeneratePairingCode creates a new one-time pairing code for a session.
// 16 random bytes → base64.RawURLEncoding → ~22 characters → ≥128 bits of
// visible entropy.  Only the SHA-256 hash is stored; the plaintext is
// returned once and never persisted.
func (s *PairingStore) GeneratePairingCode(sessionIdentity string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = 300 * time.Second
	}
	b := make([]byte, pairingRandomBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	plaintext := base64.RawURLEncoding.EncodeToString(b)
	codeHash := sha256Hash([]byte(plaintext))

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", ErrStoreClosed
	}
	s.codes[codeHash] = &PairingRecord{
		CodeHash:        codeHash,
		SessionIdentity: sessionIdentity,
		CreatedAt:       time.Now(),
		ExpiresAt:       time.Now().Add(ttl),
		Status:          PairingPending,
	}
	return plaintext, nil
}

// ConsumePairingCode atomically consumes a pairing code.  Returns the
// session identity on success.  One-time only.
func (s *PairingStore) ConsumePairingCode(plaintext string) (string, error) {
	codeHash := sha256Hash([]byte(plaintext))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", ErrStoreClosed
	}
	rec, ok := s.codes[codeHash]
	if !ok {
		return "", ErrTokenNotFound
	}
	if rec.Status != PairingPending {
		return "", ErrTokenAlreadyConsumed
	}
	if time.Now().After(rec.ExpiresAt) {
		rec.Status = PairingExpired
		return "", ErrTokenExpired
	}
	rec.Status = PairingConsumed
	return rec.SessionIdentity, nil
}

// Close clears all state.
func (s *PairingStore) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.codes = nil
}
