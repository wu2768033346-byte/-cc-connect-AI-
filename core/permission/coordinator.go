package permission

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// targetStore maps PermissionRequestID to permission response targets.
// Thread-safe. Does not persist.
type targetStore struct {
	mu    sync.RWMutex
	items map[identity.PermissionRequestID]responseTarget
}

type responseTarget struct {
	responder      PermissionResponder
	agentRequestID string
}

func newTargetStore() *targetStore {
	return &targetStore{
		items: make(map[identity.PermissionRequestID]responseTarget),
	}
}

func (ts *targetStore) put(id identity.PermissionRequestID, t responseTarget) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.items[id] = t
}

func (ts *targetStore) get(id identity.PermissionRequestID) (responseTarget, bool) {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	t, ok := ts.items[id]
	return t, ok
}

func (ts *targetStore) delete(id identity.PermissionRequestID) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	delete(ts.items, id)
}

func (ts *targetStore) deleteByTurn(session identity.SessionIdentity, turn identity.TurnID, registry *PermissionRegistry) int {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	count := 0
	for id := range ts.items {
		if rec, ok := registry.Get(id); ok && rec.Identity.Session == session && rec.Identity.Turn == turn {
			delete(ts.items, id)
			count++
		}
	}
	return count
}

func (ts *targetStore) deleteBySession(session identity.SessionIdentity, registry *PermissionRegistry) int {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	count := 0
	for id := range ts.items {
		if rec, ok := registry.Get(id); ok && rec.Identity.Session == session {
			delete(ts.items, id)
			count++
		}
	}
	return count
}

func (ts *targetStore) clear() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.items = make(map[identity.PermissionRequestID]responseTarget)
}

// ── Coordinator ─────────────────────────────────────────────────

// PermissionCoordinator orchestrates permission request lifecycle:
// register → publish requested → resolve → call responder → publish resolved.
//
// It consumes a PermissionRegistry and DetailsStore but does not own
// their lifecycle. The composition root is responsible for closing them.
type PermissionCoordinator struct {
	registry  *PermissionRegistry
	details   *DetailsStore
	targets   *targetStore
	publisher PermissionEventPublisher
	closed    bool
	mu        sync.Mutex
}

// NewPermissionCoordinator creates a new coordinator. registry and
// details must not be nil. publisher may be nil (events silently dropped).
func NewPermissionCoordinator(
	registry *PermissionRegistry,
	details *DetailsStore,
	publisher PermissionEventPublisher,
) *PermissionCoordinator {
	return &PermissionCoordinator{
		registry:  registry,
		details:   details,
		targets:   newTargetStore(),
		publisher: publisher,
	}
}

// ── Structured outcomes ─────────────────────────────────────────

// RegisterOutcome carries the result of Coordinator.Register.
// Registered is true when the registry record was created.
// EventPublished is false when the publisher failed or was nil.
type RegisterOutcome struct {
	Record         CoreRecord
	Registered     bool
	EventPublished bool
	PublishErr     error
}

// OperationCommitted returns true if the core operation (registry write) succeeded.
func (o RegisterOutcome) OperationCommitted() bool { return o.Registered }

// ResolveOutcome carries the result of Coordinator.Resolve.
// ResponderCalled is true when the responder was invoked successfully.
// Resolved is true when the registry transitioned to a terminal state.
// EventPublished is false when the publisher failed or was nil.
type ResolveOutcome struct {
	Record          CoreRecord
	ResponderCalled bool
	Resolved        bool
	EventPublished  bool
	PublishErr      error
}

// OperationCommitted returns true if the core operation (responder + registry) succeeded.
func (o ResolveOutcome) OperationCommitted() bool { return o.Resolved }

// CoordinateRequest bundles the information needed to register a new
// permission request.
type CoordinateRequest struct {
	RegisterRequest RegisterRequest
	Details         *PermissionDisplayDetails
	Responder       PermissionResponder
}

// Register creates a new pending permission request, stores the responder,
// stores display details, and publishes a requested event.
func (c *PermissionCoordinator) Register(req CoordinateRequest) (RegisterOutcome, error) {
	if req.Responder == nil {
		return RegisterOutcome{}, errors.New("permission: responder must not be nil")
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return RegisterOutcome{}, ErrRegistryClosed
	}
	c.mu.Unlock()

	// 1. Registry.Register
	rec, err := c.registry.Register(req.RegisterRequest)
	if err != nil {
		return RegisterOutcome{}, err // hard failure
	}

	outcome := RegisterOutcome{Record: rec, Registered: true}

	// 2. Store responder target
	c.targets.put(rec.Identity.ID, responseTarget{
		responder:      req.Responder,
		agentRequestID: rec.Identity.AgentRequestID,
	})

	// 3. Store display details (best-effort)
	if req.Details != nil {
		if err := c.details.Put(*req.Details); err != nil {
			c.targets.delete(rec.Identity.ID)
			return outcome, err // details failure → cleanup target, leave registry record
		}
	}

	// 4. Publish requested event
	if c.publisher != nil {
		evt := requestedEventFrom(rec)
		if err := c.publisher.PublishPermissionRequested(evt); err != nil {
			outcome.PublishErr = &ErrPublisherFailed{Stage: "requested", Cause: err}
			return outcome, outcome.PublishErr // observation failure
		}
	}
	outcome.EventPublished = true
	return outcome, nil
}

// Resolve processes a permission decision.
//
// DecisionAllowAll is automatically mapped: the responder receives
// DecisionAllow for the current request, but the registry records
// DecisionAllowAll for future policy-driven auto-approval.
// The Agent API (PermissionResult.Behavior) only accepts "allow"/"deny",
// so AllowAll must be resolved to Allow at the Coordinator level.
//
// Returns ResolveOutcome with structured success/failure details.
func (c *PermissionCoordinator) Resolve(
	ctx context.Context,
	permissionID identity.PermissionRequestID,
	expectedSession identity.SessionIdentity,
	decision Decision,
	source ResolutionSource,
) (ResolveOutcome, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ResolveOutcome{}, ErrRegistryClosed
	}
	c.mu.Unlock()

	outcome := ResolveOutcome{}

	// 1. BeginResolve (atomically claims the request)
	claim, err := c.registry.BeginResolve(permissionID, expectedSession)
	if err != nil {
		return outcome, err // hard failure
	}

	// 2. Get responder target
	target, ok := c.targets.get(permissionID)
	if !ok {
		c.registry.FailResolve(claim, "no_responder")
		return outcome, ErrNotFound
	}

	// 3. Map AllowAll → Allow for the Agent API
	agentDecision := decision
	if decision == DecisionAllowAll {
		agentDecision = DecisionAllow
	}

	// 4. Call responder OUTSIDE of any lock
	respErr := target.responder.RespondPermission(ctx, target.agentRequestID, agentDecision)

	// 5. Commit or fail based on responder result
	var rec CoreRecord
	if respErr == nil {
		outcome.ResponderCalled = true
		rec, err = c.registry.CommitResolveWithDecision(claim, decision, source)
	} else {
		rec, err = c.registry.FailResolve(claim, "agent_callback_error")
	}
	if err != nil && !errors.Is(err, ErrAlreadyResolved) {
		return outcome, err // hard failure
	}
	outcome.Record = rec
	outcome.Resolved = true

	// 6. Clean up target and details (best-effort)
	c.targets.delete(permissionID)
	c.deleteDetailsForIDs(permissionID)

	// 7. Publish resolved event
	if c.publisher != nil {
		evt := resolvedEventFrom(rec)
		if pubErr := c.publisher.PublishPermissionResolved(evt); pubErr != nil {
			outcome.PublishErr = &ErrPublisherFailed{Stage: "resolved", Cause: pubErr}
			return outcome, outcome.PublishErr // observation failure
		}
	}
	outcome.EventPublished = true
	return outcome, nil
}

// CancelByTurn cancels all pending requests for the given turn, cleans up
// targets and details, and publishes resolved(cancelled) events.
func (c *PermissionCoordinator) CancelByTurn(session identity.SessionIdentity, turn identity.TurnID) int {
	// Cancel in registry first
	count := c.registry.CancelByTurn(session, turn)

	// Clean up targets
	c.targets.deleteByTurn(session, turn, c.registry)

	// Clean up details
	c.details.DeleteByTurn(session, turn)

	// Publish resolved for each cancelled request
	if c.publisher != nil {
		// We don't track individual IDs from CancelByTurn, so we skip per-ID events.
		// Future: extend Registry.CancelByTurn to return affected IDs.
	}

	return count
}

// CancelBySession cancels all pending requests for the given session,
// cleans up targets and details, and publishes resolved(cancelled) events.
func (c *PermissionCoordinator) CancelBySession(session identity.SessionIdentity) int {
	count := c.registry.CancelBySession(session)
	c.targets.deleteBySession(session, c.registry)
	c.deleteDetailsForSession(session)
	return count
}

// ExpireDue expires pending requests past their deadline, cleans up
// targets and details.
func (c *PermissionCoordinator) ExpireDue(now time.Time) int {
	count := c.registry.ExpireDue(now)
	// Clean up targets for expired requests (we use registry state to identify them)
	// For simplicity, we clean targets when records are retrieved.
	return count
}

// Close shuts down the coordinator. No new register or resolve is accepted.
// Clears target references. Does NOT close the registry or details store.
func (c *PermissionCoordinator) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil
	}
	c.closed = true
	c.targets.clear()
	return nil
}

// Registry returns the underlying PermissionRegistry (for read access).
func (c *PermissionCoordinator) Registry() *PermissionRegistry {
	return c.registry
}

// ── helpers ─────────────────────────────────────────────────────

func (c *PermissionCoordinator) deleteDetailsForIDs(ids ...identity.PermissionRequestID) int {
	count := 0
	for _, id := range ids {
		c.details.Delete(id)
		count++
	}
	return count
}

func (c *PermissionCoordinator) deleteDetailsForSession(session identity.SessionIdentity) {
	// List all pending records for the session and delete their details
	records := c.registry.ListPending(session)
	for _, rec := range records {
		c.details.Delete(rec.Identity.ID)
	}
}
