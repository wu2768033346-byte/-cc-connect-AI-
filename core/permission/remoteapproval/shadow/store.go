package shadow

import (
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// key builds the composite index for a shadow record.
func recordKey(project, session, requestID string) string {
	return project + ":" + session + ":" + requestID
}

// RecordStore is an in-memory store for shadow approval records.
// It is NOT persisted — daemon restart clears all state.
type RecordStore struct {
	mu      sync.Mutex
	records map[string]*ShadowRecord
	closed  bool
}

// NewRecordStore creates an empty store.
func NewRecordStore() *RecordStore {
	return &RecordStore{records: make(map[string]*ShadowRecord)}
}

// Create initializes a new record in awaiting_remote status.
// Returns false if a record already exists for this request.
func (s *RecordStore) Create(project, session, requestID, turnID string) (*ShadowRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	key := recordKey(project, session, requestID)
	if _, ok := s.records[key]; ok {
		return nil, false // duplicate
	}
	now := time.Now()
	rec := &ShadowRecord{
		ProjectKey:          project,
		CanonicalSessionID:  session,
		PermissionRequestID: requestID,
		TurnID:              turnID,
		FinalStatus:         StatusAwaitingRemote,
		CreatedAt:           now,
		ExpiresAt:           now.Add(DefaultShadowTTL),
	}
	s.records[key] = rec
	return rec, true
}

// Get returns the record for a request, or nil.
func (s *RecordStore) Get(project, session, requestID string) *ShadowRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.records[recordKey(project, session, requestID)]
}

// RecordProposal atomically records a remote proposal.  Only the first
// valid proposal is accepted; duplicates return false.  Does NOT modify
// pending state or call RespondPermission.
func (s *RecordStore) RecordProposal(project, session, requestID string, action remoteapproval.RemoteAction, transport string, lease *remoteapproval.ControllerLease) (*ShadowRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	rec := s.records[recordKey(project, session, requestID)]
	if rec == nil {
		return nil, false
	}
	if rec.RemoteAction != "" {
		return nil, false // already recorded
	}
	if rec.FinalStatus == StatusLocalResolved || rec.FinalStatus == StatusCompared ||
		rec.FinalStatus == StatusCancelled || rec.FinalStatus == StatusExpired {
		return nil, false
	}
	rec.RemoteAction = action
	rec.RemoteTransport = transport
	rec.ControllerLease = lease
	rec.ProposedAt = time.Now()
	rec.FinalStatus = StatusRemoteRecorded
	return rec, true
}

// RecordLocalResult atomically records the local authoritative result.
// Returns the comparison outcome.
func (s *RecordStore) RecordLocalResult(project, session, requestID, localAction, localSource string) (*ShadowRecord, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.records[recordKey(project, session, requestID)]
	if rec == nil {
		return nil, ComparisonLocalOnly
	}
	rec.LocalAction = localAction
	rec.LocalSource = localSource
	rec.LocalResolvedAt = time.Now()

	if rec.RemoteAction == "" {
		rec.FinalStatus = StatusLocalResolved
		rec.ComparisonResult = ComparisonLocalOnly
		return rec, ComparisonLocalOnly
	}

	// Compare
	cmp := compareRemoteLocal(string(rec.RemoteAction), localAction)
	rec.ComparisonResult = cmp
	rec.FinalStatus = StatusCompared
	return rec, cmp
}

func compareRemoteLocal(remote, local string) string {
	switch {
	case remote == "allow_once" && (local == "allow" || local == "allow_all"):
		return ComparisonMatch
	case remote == "allow_once" && local == "deny":
		return ComparisonMismatch
	case remote == "deny" && local == "deny":
		return ComparisonMatch
	case remote == "deny" && (local == "allow" || local == "allow_all"):
		return ComparisonMismatch
	case local == "failed" || local == "cancelled" || local == "expired":
		return local
	default:
		return ComparisonNoDecision
	}
}

// CancelBySession cancels all pending records for a session.
func (s *RecordStore) CancelBySession(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.records {
		if rec.CanonicalSessionID == session && (rec.FinalStatus == StatusAwaitingRemote || rec.FinalStatus == StatusRemoteRecorded) {
			rec.FinalStatus = StatusCancelled
			rec.ComparisonResult = ComparisonCancelled
		}
	}
}

// Close clears all state.
func (s *RecordStore) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, rec := range s.records {
		if rec.FinalStatus != StatusCompared && rec.FinalStatus != StatusCancelled {
			rec.FinalStatus = StatusClosed
		}
	}
}
