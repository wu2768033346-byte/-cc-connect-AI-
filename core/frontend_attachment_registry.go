package core

import (
	"fmt"
	"sync"
	"time"
)

// FrontendType distinguishes the kind of frontend.
type FrontendType string

const (
	FrontendTypeTerminal FrontendType = "terminal"
	FrontendTypeWeChat   FrontendType = "wechat"
	FrontendTypeWebAdmin FrontendType = "web-admin"
)

// FrontendAttachment records which session a frontend is currently viewing.
type FrontendAttachment struct {
	FrontendID   string       `json:"frontend_id"`
	FrontendType FrontendType `json:"frontend_type"`
	ProjectID    string       `json:"project_id"`
	SessionID    string       `json:"session_id"`
	AttachedAt   time.Time    `json:"attached_at"`
	ReadOnly     bool         `json:"read_only"`
}

// FrontendAttachmentRegistry tracks which frontend is attached to which session.
// Thread-safe. Does not persist — rebuilt on restart (frontends re-attach).
type FrontendAttachmentRegistry struct {
	mu          sync.RWMutex
	attachments map[string]*FrontendAttachment // frontendID -> attachment
}

// NewFrontendAttachmentRegistry creates an empty registry.
func NewFrontendAttachmentRegistry() *FrontendAttachmentRegistry {
	return &FrontendAttachmentRegistry{
		attachments: make(map[string]*FrontendAttachment),
	}
}

// Attach records a frontend's attachment to a session.
// If the frontend was already attached to another session, it is silently moved.
func (r *FrontendAttachmentRegistry) Attach(frontendID string, frontendType FrontendType, projectID, sessionID string, readOnly bool) *FrontendAttachment {
	r.mu.Lock()
	defer r.mu.Unlock()

	att := &FrontendAttachment{
		FrontendID:   frontendID,
		FrontendType: frontendType,
		ProjectID:    projectID,
		SessionID:    sessionID,
		AttachedAt:   time.Now(),
		ReadOnly:     readOnly,
	}
	r.attachments[frontendID] = att
	return att
}

// Detach removes a frontend's attachment.
// Returns nil if the frontend was not attached.
func (r *FrontendAttachmentRegistry) Detach(frontendID string) *FrontendAttachment {
	r.mu.Lock()
	defer r.mu.Unlock()

	att, ok := r.attachments[frontendID]
	if !ok {
		return nil
	}
	delete(r.attachments, frontendID)
	return att
}

// Current returns the current attachment for a frontend, or nil.
func (r *FrontendAttachmentRegistry) Current(frontendID string) *FrontendAttachment {
	r.mu.RLock()
	defer r.mu.RUnlock()

	att, ok := r.attachments[frontendID]
	if !ok {
		return nil
	}
	cp := *att
	return &cp
}

// ListBySession returns all frontends attached to a specific session.
func (r *FrontendAttachmentRegistry) ListBySession(sessionID string) []FrontendAttachment {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var results []FrontendAttachment
	for _, att := range r.attachments {
		if att.SessionID == sessionID {
			results = append(results, *att)
		}
	}
	return results
}

// ListAll returns all current attachments.
func (r *FrontendAttachmentRegistry) ListAll() []FrontendAttachment {
	r.mu.RLock()
	defer r.mu.RUnlock()

	results := make([]FrontendAttachment, 0, len(r.attachments))
	for _, att := range r.attachments {
		results = append(results, *att)
	}
	return results
}

// RemoveSession removes all attachments to a specific session.
// Called when a session is stopped.
func (r *FrontendAttachmentRegistry) RemoveSession(sessionID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	count := 0
	for id, att := range r.attachments {
		if att.SessionID == sessionID {
			delete(r.attachments, id)
			count++
		}
	}
	return count
}

// Count returns the number of active attachments.
func (r *FrontendAttachmentRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.attachments)
}

// SessionAttachmentCount returns the number of frontends attached to a session.
func (r *FrontendAttachmentRegistry) SessionAttachmentCount(sessionID string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	count := 0
	for _, att := range r.attachments {
		if att.SessionID == sessionID {
			count++
		}
	}
	return count
}

// ValidateAttachment checks whether a frontend is attached to the correct session
// before forwarding events or messages.
func (r *FrontendAttachmentRegistry) ValidateAttachment(frontendID, sessionID string) error {
	r.mu.RLock()
	defer r.mu.RUnlock()

	att, ok := r.attachments[frontendID]
	if !ok {
		return fmt.Errorf("frontend %q is not attached to any session", frontendID)
	}
	if att.SessionID != sessionID {
		return fmt.Errorf("frontend %q is attached to session %q, not %q", frontendID, att.SessionID, sessionID)
	}
	return nil
}
