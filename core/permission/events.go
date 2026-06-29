package permission

import (
	"fmt"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// ── PermissionEventPublisher ────────────────────────────────────

// PermissionEventPublisher is a narrow interface for publishing permission
// lifecycle events. The Coordinator uses this to publish requested/resolved
// events without depending on SessionEventHub or Engine directly.
type PermissionEventPublisher interface {
	PublishPermissionRequested(evt PermissionRequestedEvent) error
	PublishPermissionResolved(evt PermissionResolvedEvent) error
}

// ── Event payloads ──────────────────────────────────────────────

// PermissionRequestedEvent carries metadata about a new permission request.
// It deliberately excludes command text, tool arguments, file paths, tokens,
// user IDs, and platform secrets.
type PermissionRequestedEvent struct {
	PermissionID identity.PermissionRequestID
	ProjectKey   identity.ProjectKey
	SessionID    identity.SessionID
	TurnID       identity.TurnID
	ToolName     string
	RiskClass    string
	RequestedAt  time.Time
	ExpiresAt    time.Time
}

// PermissionResolvedEvent carries metadata about a resolved permission.
type PermissionResolvedEvent struct {
	PermissionID identity.PermissionRequestID
	ProjectKey   identity.ProjectKey
	SessionID    identity.SessionID
	TurnID       identity.TurnID
	Decision     Decision
	Source       ResolutionSource
	Status       Status
	ResolvedAt   time.Time
	FailureClass string // set when Status == StatusFailed
}

// ── Fake publisher for tests ────────────────────────────────────

// FakePublisher records published events for test assertions.
// Thread-safe for concurrent use.
type FakePublisher struct {
	mu        sync.Mutex
	Requested []PermissionRequestedEvent
	Resolved  []PermissionResolvedEvent
	ReqErr    error
	ResErr    error
}

func (p *FakePublisher) PublishPermissionRequested(evt PermissionRequestedEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Requested = append(p.Requested, evt)
	if p.ReqErr != nil {
		return p.ReqErr
	}
	return nil
}

func (p *FakePublisher) PublishPermissionResolved(evt PermissionResolvedEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Resolved = append(p.Resolved, evt)
	if p.ResErr != nil {
		return p.ResErr
	}
	return nil
}

// ── Helpers to build events from records ────────────────────────

func requestedEventFrom(rec CoreRecord) PermissionRequestedEvent {
	return PermissionRequestedEvent{
		PermissionID: rec.Identity.ID,
		ProjectKey:   rec.Identity.Session.Project,
		SessionID:    rec.Identity.Session.Session,
		TurnID:       rec.Identity.Turn,
		ToolName:     rec.ToolName,
		RiskClass:    rec.RiskClass,
		RequestedAt:  rec.RequestedAt,
		ExpiresAt:    rec.ExpiresAt,
	}
}

func resolvedEventFrom(rec CoreRecord) PermissionResolvedEvent {
	return PermissionResolvedEvent{
		PermissionID: rec.Identity.ID,
		ProjectKey:   rec.Identity.Session.Project,
		SessionID:    rec.Identity.Session.Session,
		TurnID:       rec.Identity.Turn,
		Decision:     rec.Decision,
		Source:       rec.Source,
		Status:       rec.Status,
		ResolvedAt:   rec.ResolvedAt,
		FailureClass: rec.FailureClass,
	}
}

// ErrPublisherFailed is returned when event publishing fails.
// It does not roll back registry state.
type ErrPublisherFailed struct {
	Stage string // "requested" or "resolved"
	Cause error
}

func (e *ErrPublisherFailed) Error() string {
	return fmt.Sprintf("permission: event publisher failed at %s: %v", e.Stage, e.Cause)
}

func (e *ErrPublisherFailed) Unwrap() error { return e.Cause }
