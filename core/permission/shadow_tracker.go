package permission

import (
	"log/slog"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// ── Observed types ───────────────────────────────────────────────

// ObservedPermissionRequest carries the information available when the
// Engine creates a real pendingPermission. It deliberately excludes
// ToolInputRaw — only safe metadata is stored.
type ObservedPermissionRequest struct {
	Identity  identity.PermissionIdentity
	ToolName  string
	RiskClass string
	Details   *PermissionDisplayDetails
}

// ObservedResolution carries the result of a real AgentSession.RespondPermission
// call. The Shadow system records this after the real response completes.
type ObservedResolution struct {
	PermissionID           identity.PermissionRequestID
	ExpectedSession        identity.SessionIdentity
	Decision               Decision
	Source                 ResolutionSource
	AgentResponseSucceeded bool
	FailureClass           string
}

// ── Outcomes ─────────────────────────────────────────────────────

// ShadowRegisterOutcome mirrors RegisterOutcome but without responder semantics.
type ShadowRegisterOutcome struct {
	Record         CoreRecord
	Registered     bool
	EventPublished bool
}

// ShadowResolveOutcome mirrors ResolveOutcome.
type ShadowResolveOutcome struct {
	Record         CoreRecord
	Resolved        bool
	EventPublished  bool
}

// ── Shadow Tracker ───────────────────────────────────────────────

// PermissionShadowObserver defines the shadow observation interface.
// Implementations must never call AgentSession.RespondPermission.
type PermissionShadowObserver interface {
	RegisterObserved(request ObservedPermissionRequest) (ShadowRegisterOutcome, error)
	RecordObservedResolution(resolution ObservedResolution) (ShadowResolveOutcome, error)
	CancelByTurn(session identity.SessionIdentity, turn identity.TurnID) []CoreRecord
	CancelBySession(session identity.SessionIdentity) []CoreRecord
}

// PermissionShadowTracker records permission requests and resolutions
// without ever calling the agent. It's a pure observer of the real
// permission flow.
type PermissionShadowTracker struct {
	registry  *PermissionRegistry
	details   *DetailsStore
	publisher PermissionEventPublisher
}

// NewPermissionShadowTracker creates a new shadow tracker.
func NewPermissionShadowTracker(
	registry *PermissionRegistry,
	details *DetailsStore,
	publisher PermissionEventPublisher,
) *PermissionShadowTracker {
	return &PermissionShadowTracker{
		registry:  registry,
		details:   details,
		publisher: publisher,
	}
}

// RegisterObserved records a new permission request that was observed
// in the Engine's real permission flow. Never calls the agent.
func (t *PermissionShadowTracker) RegisterObserved(req ObservedPermissionRequest) (ShadowRegisterOutcome, error) {
	outcome := ShadowRegisterOutcome{}

	regReq := RegisterRequest{
		Identity:  req.Identity,
		ToolName:  req.ToolName,
		RiskClass: req.RiskClass,
	}
	rec, err := t.registry.Register(regReq)
	if err != nil {
		return outcome, err
	}
	outcome.Record = rec
	outcome.Registered = true

	// Store details if provided
	if req.Details != nil {
		t.details.Put(*req.Details) // best-effort
	}

	// Publish requested event
	if t.publisher != nil {
		evt := requestedEventFrom(rec)
		if err := t.publisher.PublishPermissionRequested(evt); err != nil {
			slog.Warn("permission_shadow: failed to publish requested",
				"permission_id", string(rec.Identity.ID), "error", err.Error())
			return outcome, nil // non-fatal
		}
		outcome.EventPublished = true
	}

	return outcome, nil
}

// RecordObservedResolution records the result of a real AgentSession.RespondPermission
// call. Uses BeginResolve (without calling responder) → CommitResolve/FailResolve.
// Never calls the agent.
func (t *PermissionShadowTracker) RecordObservedResolution(res ObservedResolution) (ShadowResolveOutcome, error) {
	outcome := ShadowResolveOutcome{}

	// Atomically claim the request
	claim, err := t.registry.BeginResolve(res.PermissionID, res.ExpectedSession)
	if err != nil {
		if err == ErrAlreadyResolved || err == ErrAlreadyResolving {
			// Already recorded — fetch current state
			rec, ok := t.registry.Get(res.PermissionID)
			if ok {
				outcome.Record = rec
				outcome.Resolved = rec.Status.IsTerminal()
			}
			return outcome, nil
		}
		return outcome, err
	}

	// Commit or fail based on real agent response
	var rec CoreRecord
	if res.AgentResponseSucceeded {
		rec, err = t.registry.CommitResolveWithDecision(claim, res.Decision, res.Source)
	} else {
		rec, err = t.registry.FailResolve(claim, res.FailureClass)
	}
	if err != nil {
		return outcome, err
	}
	outcome.Record = rec
	outcome.Resolved = true

	// Clean up details
	t.details.Delete(res.PermissionID)

	// Publish resolved event
	if t.publisher != nil {
		evt := resolvedEventFrom(rec)
		if err := t.publisher.PublishPermissionResolved(evt); err != nil {
			slog.Warn("permission_shadow: failed to publish resolved",
				"permission_id", string(rec.Identity.ID), "error", err.Error())
			return outcome, nil // non-fatal
		}
		outcome.EventPublished = true
	}

	return outcome, nil
}

// CancelByTurn cancels pending shadow records for a turn.
func (t *PermissionShadowTracker) CancelByTurn(session identity.SessionIdentity, turn identity.TurnID) []CoreRecord {
	count := t.registry.CancelByTurn(session, turn)
	t.details.DeleteByTurn(session, turn)

	if count > 0 && t.publisher != nil {
		// List affected records for publishing
		_ = count // future: iterate records and publish resolved(cancelled)
	}
	return nil // future: return affected records
}

// CancelBySession cancels pending shadow records for a session.
func (t *PermissionShadowTracker) CancelBySession(session identity.SessionIdentity) []CoreRecord {
	count := t.registry.CancelBySession(session)
	if count > 0 && t.publisher != nil {
		_ = count
	}
	return nil
}

// registryForTest exposes the registry for test assertions.
func (t *PermissionShadowTracker) registryForTest() *PermissionRegistry {
	return t.registry
}

// Helper to create a shadow tracker for testing with minimal arguments.
func newShadowTrackerForTest() (*PermissionShadowTracker, *PermissionRegistry, *FakePublisher) {
	r := NewPermissionRegistry()
	pub := &FakePublisher{}
	t := NewPermissionShadowTracker(r, NewDetailsStore(), pub)
	return t, r, pub
}

// Ensure time import is used (for future ExpiresAt support).
var _ = time.Now
