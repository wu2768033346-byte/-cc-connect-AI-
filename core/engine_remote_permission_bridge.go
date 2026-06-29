package core

import (
	"errors"
	"log/slog"
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// RemoteDecisionCandidate is a structured remote permission decision.
type RemoteDecisionCandidate struct {
	ProjectKey         string
	SessionID          string
	PermissionRequestID string
	Action             remoteapproval.RemoteAction
	Source             string
	TokenPlaintext     remoteapproval.OpaqueActionToken
}

// RemoteResolutionResult is a safe, enumerable outcome of a remote permission
// resolution attempt.  Callers must use these constants; never return raw errors
// that might leak token, controller, or path information.
type RemoteResolutionResult string

const (
	RemoteResolvedAllowed     RemoteResolutionResult = "resolved_allowed"
	RemoteResolvedDenied      RemoteResolutionResult = "resolved_denied"
	RemoteAlreadyResolving    RemoteResolutionResult = "already_resolving"
	RemoteAlreadyResolved     RemoteResolutionResult = "already_resolved"
	RemoteStaleRequest        RemoteResolutionResult = "stale_request"
	RemoteInvalidController   RemoteResolutionResult = "invalid_controller"
	RemoteBindingRevoked      RemoteResolutionResult = "binding_revoked"
	RemoteBindingExpired      RemoteResolutionResult = "binding_expired"
	RemoteTokenExpired        RemoteResolutionResult = "token_expired"
	RemoteTokenReplayed       RemoteResolutionResult = "token_replayed"
	RemoteActionMismatch      RemoteResolutionResult = "action_mismatch"
	RemoteSessionMismatch     RemoteResolutionResult = "session_mismatch"
	RemoteProjectMismatch     RemoteResolutionResult = "project_mismatch"
	RemoteResponderFailed     RemoteResolutionResult = "responder_failed"
	RemoteDisabled            RemoteResolutionResult = "disabled"
	RemoteCancelled           RemoteResolutionResult = "cancelled"
)

// ErrRemoteApprovalDisabled is returned when the feature flag is off.
var ErrRemoteApprovalDisabled = errors.New("remote approval is disabled")

// RemotePermissionBridge integrates ActionTokenStore, ControllerBindingStore,
// and the Engine's pending permission system to allow synthetic remote
// approval.  It does NOT depend on WeChat, sessiongateway, or production config.
type RemotePermissionBridge struct {
	engine    *Engine
	tokens    *remoteapproval.ActionTokenStore
	bindings  *remoteapproval.ControllerBindingStore
	enabled   bool
}

// NewRemotePermissionBridge creates a new bridge.  All parameters except
// engine may be nil when the bridge is disabled.
func NewRemotePermissionBridge(
	engine *Engine,
	tokens *remoteapproval.ActionTokenStore,
	bindings *remoteapproval.ControllerBindingStore,
	enabled bool,
) *RemotePermissionBridge {
	return &RemotePermissionBridge{
		engine:   engine,
		tokens:   tokens,
		bindings: bindings,
		enabled:  enabled,
	}
}

// Enabled returns whether the bridge is active.
func (b *RemotePermissionBridge) Enabled() bool { return b.enabled }

// Resolve attempts to resolve a permission request via a remote decision.
// Order: validate → reserve token → full lease check → claim pending → commit → respond.
// Token outcomes are terminal (invalidated/consumed) for all permanent failures.
func (b *RemotePermissionBridge) Resolve(candidate RemoteDecisionCandidate) RemoteResolutionResult {
	if !b.enabled {
		return RemoteDisabled
	}
	if err := remoteapproval.ValidateAction(candidate.Action); err != nil {
		return RemoteActionMismatch
	}
	if candidate.Action != remoteapproval.ActionAllowOnce && candidate.Action != remoteapproval.ActionDeny {
		return RemoteActionMismatch
	}
	if candidate.ProjectKey == "" || candidate.SessionID == "" || candidate.PermissionRequestID == "" {
		return RemoteInvalidController
	}

	// ── Step 1: Reserve token ──────────────────────────────────
	reservationID, tokenRec, err := b.tokens.Reserve(
		candidate.TokenPlaintext, candidate.Action,
		candidate.ProjectKey, candidate.SessionID, "",
	)
	if err != nil {
		return classifyTokenError(err)
	}

	// ── Step 2: Full controller lease validation ───────────────
	if b.bindings != nil {
		lease := b.bindings.CaptureLease(candidate.SessionID)
		if lease == nil {
			b.tokens.InvalidateReservation(candidate.TokenPlaintext, reservationID)
			return RemoteBindingRevoked
		}
		// Verify binding ID from token matches lease
		if tokenRec.ControllerKey != "" && tokenRec.ControllerKey != lease.BindingID {
			b.tokens.InvalidateReservation(candidate.TokenPlaintext, reservationID)
			return RemoteBindingRevoked
		}
		// Re-validate lease AFTER reservation (protects against revoke/replace race)
		if err := b.bindings.ValidateLease(lease, lease.Controller, timeNow()); err != nil {
			b.tokens.InvalidateReservation(candidate.TokenPlaintext, reservationID)
			return classifyLeaseError(err)
		}
	}

	// ── Step 3: Look up pending and verify RequestID ────────────
	state := b.engine.lookupInteractiveState(candidate.SessionID)
	if state == nil {
		b.tokens.InvalidateReservation(candidate.TokenPlaintext, reservationID)
		return RemoteStaleRequest
	}
	state.mu.Lock()
	pending := state.pending
	state.mu.Unlock()
	if pending == nil {
		b.tokens.InvalidateReservation(candidate.TokenPlaintext, reservationID)
		return RemoteStaleRequest
	}
	if pending.RequestID != candidate.PermissionRequestID {
		b.tokens.InvalidateReservation(candidate.TokenPlaintext, reservationID)
		return RemoteStaleRequest
	}

	// ── Step 4: Atomic claim on pending ─────────────────────────
	if !pending.tryBeginResolution() {
		b.tokens.InvalidateReservation(candidate.TokenPlaintext, reservationID)
		return RemoteAlreadyResolving
	}

	// ── Step 5: Commit token (Model B: claim held, commit cannot fail) ──
	if _, err := b.tokens.CommitReservation(candidate.TokenPlaintext, reservationID); err != nil {
		// Commit failure after claim: finalize pending as failed, release waiter
		pending.finishResolution(permStatusFailed)
		pending.resolve()
		return RemoteResponderFailed
	}

	// ── Step 6: Build result and respond via shared resolver ─────
	behavior := "allow"; shadow := "allow"
	if candidate.Action == remoteapproval.ActionDeny {
		behavior = "deny"; shadow = "deny"
	}
	result := PermissionResult{Behavior: behavior}
	if behavior == "deny" {
		result.Message = "User denied this tool use (remote)."
	} else {
		// Echo back pending.ToolInput so the agent uses the original input.
		// Mirrors local allow path: engine.go:3246 (UpdatedInput: pending.ToolInput).
		// Remote text, candidate, and token never supply or modify ToolInput.
		result.UpdatedInput = pending.ToolInput
	}
	out := b.engine.submitPermissionDecisionAfterClaim(state, pending, result, shadow)
	if !out.Success {
		return RemoteResponderFailed
	}
	if behavior == "allow" {
		return RemoteResolvedAllowed
	}
	return RemoteResolvedDenied
}

// classifyLeaseError maps lease validation errors to safe results.
func classifyLeaseError(err error) RemoteResolutionResult {
	switch {
	case err.Error() == "remoteapproval: token revoked":
		return RemoteBindingRevoked
	case err.Error() == "remoteapproval: token expired":
		return RemoteBindingExpired
	default:
		return RemoteBindingRevoked
	}
}

func timeNow() time.Time { return time.Now() }

// submitPermissionDecisionAfterClaim is like submitPermissionDecision but
// skips the tryBeginResolution step (caller already holds the claim).
func (e *Engine) submitPermissionDecisionAfterClaim(
	state *interactiveState,
	pending *pendingPermission,
	result PermissionResult,
	shadowDecision string,
) resolvedOutcome {
	out := resolvedOutcome{ShadowDecision: shadowDecision}

	err := state.agentSession.RespondPermission(pending.RequestID, result)
	if err != nil {
		slog.Error("permission: responder failed", "request_id", pending.RequestID, "error", err)
		pending.finishResolution(permStatusFailed)
		out.ShadowSuccess = false
	} else {
		out.Success = true
		out.ShadowSuccess = true
		switch result.Behavior {
		case "allow":
			pending.finishResolution(permStatusAllowed)
		case "deny":
			pending.finishResolution(permStatusDenied)
		default:
			pending.finishResolution(permStatusAllowed)
		}
	}

	pending.ShadowDecision = shadowDecision
	pending.ShadowSuccess = out.ShadowSuccess

	state.mu.Lock()
	state.pending = nil
	state.mu.Unlock()

	e.shadowResolvePending(pending)
	pending.resolve()

	return out
}

// lookupInteractiveState returns the interactiveState for a session key.
func (e *Engine) lookupInteractiveState(sessionKey string) *interactiveState {
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()
	return e.interactiveStates[sessionKey]
}

// classifyTokenError maps token store errors to safe resolution results.
func classifyTokenError(err error) RemoteResolutionResult {
	switch {
	case errors.Is(err, remoteapproval.ErrTokenAlreadyConsumed):
		return RemoteTokenReplayed
	case errors.Is(err, remoteapproval.ErrTokenExpired):
		return RemoteTokenExpired
	case errors.Is(err, remoteapproval.ErrTokenRevoked):
		return RemoteTokenReplayed
	case errors.Is(err, remoteapproval.ErrTokenActionMismatch):
		return RemoteActionMismatch
	case errors.Is(err, remoteapproval.ErrTokenProjectMismatch):
		return RemoteProjectMismatch
	case errors.Is(err, remoteapproval.ErrTokenSessionMismatch):
		return RemoteSessionMismatch
	case errors.Is(err, remoteapproval.ErrTokenControllerMismatch):
		return RemoteInvalidController
	default:
		return RemoteDisabled
	}
}

// (classifyTokenError and classifyLeaseError above)
