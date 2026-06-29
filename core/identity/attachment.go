package identity

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrAttachmentNotFound is returned when an attachment ID is not found.
var ErrAttachmentNotFound = errors.New("attachment not found")

// ErrSessionNotFound is returned when a session does not exist in the catalog.
var ErrSessionNotFound = errors.New("session not found")

// ErrProjectNotFound is returned when a project does not exist in the catalog.
var ErrProjectNotFound = errors.New("project not found")

// ErrAttachmentClosed is returned when the registry has been closed.
var ErrAttachmentClosed = errors.New("attachment registry is closed")

// SessionCatalog is a read-only view of existing projects and sessions.
// The AttachmentRegistry uses it to validate attach requests without
// depending on SessionManager or Engine.
type SessionCatalog interface {
	ProjectExists(project ProjectKey) bool
	SessionExists(identity SessionIdentity) bool
}

// AttachmentRegistry tracks frontend attachments to sessions.
// Thread-safe. Does not persist attachments to disk.
type AttachmentRegistry struct {
	mu          sync.RWMutex
	attachments map[AttachmentID]*Attachment
	bySession   map[SessionIdentity]map[AttachmentID]struct{}
	closed      bool
	catalog     SessionCatalog
}

// NewAttachmentRegistry creates a new AttachmentRegistry.
// catalog must not be nil.
func NewAttachmentRegistry(catalog SessionCatalog) *AttachmentRegistry {
	return &AttachmentRegistry{
		attachments: make(map[AttachmentID]*Attachment),
		bySession:   make(map[SessionIdentity]map[AttachmentID]struct{}),
		catalog:     catalog,
	}
}

// Attach registers a frontend to a session. Returns ErrSessionNotFound
// or ErrProjectNotFound if the session or project does not exist in
// the catalog. Returns ErrAttachmentClosed if the registry is closed.
func (r *AttachmentRegistry) Attach(identity SessionIdentity, frontend FrontendRef) (Attachment, error) {
	if err := ValidProjectKey(identity.Project); err != nil {
		return Attachment{}, fmt.Errorf("attach: %w", err)
	}
	if identity.Session == "" {
		return Attachment{}, fmt.Errorf("attach: session ID must not be empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return Attachment{}, ErrAttachmentClosed
	}

	if !r.catalog.ProjectExists(identity.Project) {
		return Attachment{}, ErrProjectNotFound
	}
	if !r.catalog.SessionExists(identity) {
		return Attachment{}, ErrSessionNotFound
	}

	id, err := newAttachmentID()
	if err != nil {
		return Attachment{}, fmt.Errorf("attach: %w", err)
	}

	att := &Attachment{
		ID:        id,
		Session:   identity,
		Frontend:  frontend,
		CreatedAt: time.Now(),
	}

	r.attachments[id] = att
	if r.bySession[identity] == nil {
		r.bySession[identity] = make(map[AttachmentID]struct{})
	}
	r.bySession[identity][id] = struct{}{}

	return *att, nil
}

// Detach removes an attachment. Returns ErrAttachmentNotFound if the ID
// is not found. Idempotent on subsequent calls for the same ID (second
// call returns ErrAttachmentNotFound).
func (r *AttachmentRegistry) Detach(id AttachmentID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return ErrAttachmentClosed
	}

	att, ok := r.attachments[id]
	if !ok {
		return ErrAttachmentNotFound
	}

	delete(r.attachments, id)
	sessionSet := r.bySession[att.Session]
	delete(sessionSet, id)
	if len(sessionSet) == 0 {
		delete(r.bySession, att.Session)
	}

	return nil
}

// ListAttachments returns all attachments for a session. Returns nil if
// the session has no attachments.
func (r *AttachmentRegistry) ListAttachments(identity SessionIdentity) []Attachment {
	r.mu.RLock()
	defer r.mu.RUnlock()

	sessionSet := r.bySession[identity]
	if len(sessionSet) == 0 {
		return nil
	}
	result := make([]Attachment, 0, len(sessionSet))
	for id := range sessionSet {
		if att, ok := r.attachments[id]; ok {
			result = append(result, *att)
		}
	}
	return result
}

// GetAttachment returns the attachment for an ID, or nil if not found.
func (r *AttachmentRegistry) GetAttachment(id AttachmentID) *Attachment {
	r.mu.RLock()
	defer r.mu.RUnlock()

	att, ok := r.attachments[id]
	if !ok {
		return nil
	}
	cp := *att
	return &cp
}

// Close shuts down the registry. Subsequent operations return
// ErrAttachmentClosed. Idempotent.
func (r *AttachmentRegistry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil
	}
	r.closed = true
	return nil
}

// Count returns the total number of attachments.
func (r *AttachmentRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.attachments)
}

// CountForSession returns the number of attachments for a session.
func (r *AttachmentRegistry) CountForSession(identity SessionIdentity) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.bySession[identity])
}

func newAttachmentID() (AttachmentID, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return AttachmentID(hex.EncodeToString(b[:])), nil
}
