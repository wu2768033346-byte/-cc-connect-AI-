package remoteapproval

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"sync"
	"time"
)

// tokenByteLen is the entropy length for opaque action tokens (256 bits).
const tokenByteLen = 32

// DefaultTTL is the default lifetime of an action token.
const DefaultTTL = 120 * time.Second

// MaxTTL is the maximum allowed token lifetime.
const MaxTTL = 300 * time.Second

// GenerateActionToken creates a new high-entropy opaque token.
func GenerateActionToken() (OpaqueActionToken, error) {
	b := make([]byte, tokenByteLen)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("remoteapproval: generate token: %w", err)
	}
	return OpaqueActionToken(base64.RawURLEncoding.EncodeToString(b)), nil
}

// hashToken returns the SHA-256 hash of the plaintext token.
func hashToken(token OpaqueActionToken) string {
	return sha256Hash([]byte(token))
}

// sha256Hash returns a base64-encoded SHA-256 hash of data.
func sha256Hash(data []byte) string {
	h := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// ActionTokenStore is an in-memory, process-scoped store for one-time action
// tokens.  It is safe for concurrent use.  Tokens are NOT persisted — daemon
// restart invalidates all existing tokens.
type ActionTokenStore struct {
	mu     sync.Mutex
	closed bool
	tokens map[string]*ActionTokenRecord // keyed by token hash
}

// NewActionTokenStore creates an empty token store.
func NewActionTokenStore() *ActionTokenStore {
	return &ActionTokenStore{tokens: make(map[string]*ActionTokenRecord)}
}

// Issue creates a new action token record and returns the plaintext token
// (which is NEVER stored) and the hash-based record.
func (s *ActionTokenStore) Issue(permRequestID, projectKey, sessionID, turnID, controllerKey string, action RemoteAction, ttl time.Duration) (OpaqueActionToken, *ActionTokenRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", nil, ErrStoreClosed
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl > MaxTTL {
		ttl = MaxTTL
	}
	token, err := GenerateActionToken()
	if err != nil {
		return "", nil, err
	}
	now := time.Now()
	rec := &ActionTokenRecord{
		TokenHash:          hashToken(token),
		PermissionRequestID: permRequestID,
		ProjectKey:         projectKey,
		SessionID:          sessionID,
		TurnID:             turnID,
		ControllerKey:      controllerKey,
		Action:             action,
		CreatedAt:          now,
		ExpiresAt:          now.Add(ttl),
		Status:             StatusPending,
	}
	s.tokens[rec.TokenHash] = rec
	return token, rec, nil
}

// Consume validates and atomically consumes a token.  Returns the record on
// success.  Only one concurrent caller succeeds; others get an error.
func (s *ActionTokenStore) Consume(plaintext OpaqueActionToken, expectedAction RemoteAction, expectedProject, expectedSession, expectedController string) (*ActionTokenRecord, error) {
	h := hashToken(plaintext)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	rec, ok := s.tokens[h]
	if !ok {
		return nil, ErrTokenNotFound
	}
	if rec.Status != StatusPending {
		switch rec.Status {
		case StatusReserved, StatusConsumed, StatusInvalidated:
			return nil, ErrTokenAlreadyConsumed
		case StatusExpired:
			return nil, ErrTokenExpired
		case StatusRevoked:
			return nil, ErrTokenRevoked
		default:
			return nil, ErrTokenNotFound
		}
	}
	if time.Now().After(rec.ExpiresAt) {
		rec.Status = StatusExpired
		return nil, ErrTokenExpired
	}
	// Validate binding fields
	if rec.Action != expectedAction {
		return nil, ErrTokenActionMismatch
	}
	if expectedProject != "" && rec.ProjectKey != expectedProject {
		return nil, ErrTokenProjectMismatch
	}
	if expectedSession != "" && rec.SessionID != expectedSession {
		return nil, ErrTokenSessionMismatch
	}
	if expectedController != "" && rec.ControllerKey != expectedController {
		return nil, ErrTokenControllerMismatch
	}
	rec.Status = StatusConsumed
	rec.ConsumedAt = time.Now()
	return rec, nil
}

// Revoke invalidates a token by its hash.
func (s *ActionTokenStore) Revoke(plaintext OpaqueActionToken) error {
	h := hashToken(plaintext)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	rec, ok := s.tokens[h]
	if !ok {
		return ErrTokenNotFound
	}
	if rec.Status != StatusPending {
		return nil // already terminal
	}
	rec.Status = StatusRevoked
	return nil
}

// CancelBySession revokes all pending tokens for a given session.
func (s *ActionTokenStore) CancelBySession(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.tokens {
		if rec.SessionID == sessionID && rec.Status == StatusPending {
			rec.Status = StatusRevoked
		}
	}
}

// CancelByTurn revokes all pending tokens for a given turn.
func (s *ActionTokenStore) CancelByTurn(turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.tokens {
		if rec.TurnID == turnID && rec.Status == StatusPending {
			rec.Status = StatusRevoked
		}
	}
}

// CancelByBinding revokes all pending tokens associated with a binding ID.
func (s *ActionTokenStore) CancelByBinding(bindingID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.tokens {
		if rec.ControllerKey == bindingID && rec.Status == StatusPending {
			rec.Status = StatusRevoked
		}
	}
}

// ExpireAll marks all pending tokens past their TTL as expired.
func (s *ActionTokenStore) ExpireAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, rec := range s.tokens {
		if rec.Status == StatusPending && now.After(rec.ExpiresAt) {
			rec.Status = StatusExpired
		}
	}
}

// Close prevents further operations on this store.
func (s *ActionTokenStore) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.tokens = nil
}

// Reserve atomically transitions a token from pending → reserved.
// Returns a reservation ID on success.  The token is NOT consumed until Commit.
// On failure (wrong controller, expired, wrong project/session/action), the
// token remains pending so a legitimate controller can still use it.
func (s *ActionTokenStore) Reserve(
	plaintext OpaqueActionToken,
	expectedAction RemoteAction,
	expectedProject, expectedSession, expectedController string,
) (string, *ActionTokenRecord, error) {
	h := hashToken(plaintext)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", nil, ErrStoreClosed
	}
	rec, ok := s.tokens[h]
	if !ok {
		return "", nil, ErrTokenNotFound
	}
	if rec.Status != StatusPending {
		switch rec.Status {
		case StatusReserved, StatusConsumed, StatusInvalidated:
			return "", nil, ErrTokenAlreadyConsumed
		case StatusExpired:
			return "", nil, ErrTokenExpired
		case StatusRevoked:
			return "", nil, ErrTokenRevoked
		default:
			return "", nil, ErrTokenAlreadyConsumed
		}
	}
	if time.Now().After(rec.ExpiresAt) {
		rec.Status = StatusExpired
		return "", nil, ErrTokenExpired
	}
	// Validate bindings — failure keeps token pending for legitimate controller
	if rec.Action != expectedAction {
		return "", nil, ErrTokenActionMismatch
	}
	if expectedProject != "" && rec.ProjectKey != expectedProject {
		return "", nil, ErrTokenProjectMismatch
	}
	if expectedSession != "" && rec.SessionID != expectedSession {
		return "", nil, ErrTokenSessionMismatch
	}
	if expectedController != "" && rec.ControllerKey != expectedController {
		return "", nil, ErrTokenControllerMismatch
	}
	rec.Status = StatusReserved
	reservationID := sha256Hash([]byte(string(plaintext) + rec.PermissionRequestID))[:16]
	return reservationID, rec, nil
}

// CommitReservation finalises a reserved token to consumed.  Returns the record
// on success.  The reservationID must match the one returned by Reserve.
func (s *ActionTokenStore) CommitReservation(plaintext OpaqueActionToken, reservationID string) (*ActionTokenRecord, error) {
	h := hashToken(plaintext)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	rec, ok := s.tokens[h]
	if !ok {
		return nil, ErrTokenNotFound
	}
	if rec.Status != StatusReserved {
		return nil, ErrTokenAlreadyConsumed
	}
	expectedID := sha256Hash([]byte(string(plaintext) + rec.PermissionRequestID))[:16]
	if reservationID != expectedID {
		return nil, ErrTokenNotFound
	}
	rec.Status = StatusConsumed
	rec.ConsumedAt = time.Now()
	return rec, nil
}

// AbortReservation returns a reserved token to pending if the Bridge could not
// acquire the pending claim.  The reservationID must match.
func (s *ActionTokenStore) AbortReservation(plaintext OpaqueActionToken, reservationID string) error {
	h := hashToken(plaintext)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	rec, ok := s.tokens[h]
	if !ok {
		return ErrTokenNotFound
	}
	if rec.Status != StatusReserved {
		return nil // already final
	}
	expectedID := sha256Hash([]byte(string(plaintext) + rec.PermissionRequestID))[:16]
	if reservationID != expectedID {
		return ErrTokenNotFound
	}
	rec.Status = StatusPending
	return nil
}

// InvalidateReservation permanently invalidates a reserved or pending token.
// Use this when the request is stale, cancelled, or another resolver won.
// The reservationID must match.  Unlike AbortReservation, the token CANNOT
// return to pending.
func (s *ActionTokenStore) InvalidateReservation(plaintext OpaqueActionToken, reservationID string) {
	h := hashToken(plaintext)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.tokens[h]
	if !ok { return }
	if rec.Status == StatusConsumed || rec.Status == StatusRevoked || rec.Status == StatusExpired { return }
	expectedID := sha256Hash([]byte(string(plaintext) + rec.PermissionRequestID))[:16]
	if reservationID != expectedID { return }
	rec.Status = StatusInvalidated
}

// Peek returns the record for a token without consuming it (debug/status only).
func (s *ActionTokenStore) Peek(plaintext OpaqueActionToken) (*ActionTokenRecord, error) {
	h := hashToken(plaintext)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	rec, ok := s.tokens[h]
	if !ok {
		return nil, ErrTokenNotFound
	}
	return rec, nil
}
