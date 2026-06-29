package weixinui

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
)

// RemoteApprovalUI is the main coordinator for WeChat approval UI.  It
// generates presentations, routes inbound messages, and delegates to the
// RemotePermissionBridge via the Resolver interface.
type RemoteApprovalUI struct {
	enabled      bool
	transport    ApprovalTransport
	bindings     BindingReader
	tokens       TokenService
	resolver     Resolver
	router       *ApprovalRouter
	presentations map[string]*ApprovalPresentation // keyed by PresentationID
	byDisplayCode map[string]string                // DisplayCode → PresentationID
	mu           sync.Mutex
}

// BindingReader reads controller bindings (read-only, from ControllerBindingStore).
type BindingReader interface {
	CaptureLease(sessionIdentity string) *remoteapproval.ControllerLease
	ValidateLease(lease *remoteapproval.ControllerLease, controller remoteapproval.ControllerIdentity, now time.Time) error
}

// TokenService is a subset of ActionTokenStore used by the UI layer.
type TokenService interface {
	Issue(permRequestID, projectKey, sessionID, turnID, controllerKey string, action remoteapproval.RemoteAction, ttl time.Duration) (remoteapproval.OpaqueActionToken, *remoteapproval.ActionTokenRecord, error)
	InvalidateReservation(plaintext remoteapproval.OpaqueActionToken, reservationID string)
}

// Resolver is the remote permission bridge (or a fake for testing).
type Resolver interface {
	Enabled() bool
	Resolve(candidate RemoteDecisionCandidate) RemoteResolutionResult
}

// RemoteDecisionCandidate mirrors core.RemoteDecisionCandidate without importing core.
type RemoteDecisionCandidate struct {
	ProjectKey          string
	SessionID           string
	PermissionRequestID string
	Action              remoteapproval.RemoteAction
	Source              string
	TokenPlaintext      remoteapproval.OpaqueActionToken
}

// RemoteResolutionResult mirrors core.RemoteResolutionResult.
type RemoteResolutionResult string

const (
	ResolvedAllowed   RemoteResolutionResult = "resolved_allowed"
	ResolvedDenied    RemoteResolutionResult = "resolved_denied"
	AlreadyResolving  RemoteResolutionResult = "already_resolving"
	AlreadyResolved   RemoteResolutionResult = "already_resolved"
	StaleRequest      RemoteResolutionResult = "stale_request"
	InvalidController RemoteResolutionResult = "invalid_controller"
	BindingRevoked    RemoteResolutionResult = "binding_revoked"
	BindingExpired    RemoteResolutionResult = "binding_expired"
	TokenExpired      RemoteResolutionResult = "token_expired"
	TokenReplayed     RemoteResolutionResult = "token_replayed"
	ActionMismatch    RemoteResolutionResult = "action_mismatch"
	SessionMismatch   RemoteResolutionResult = "session_mismatch"
	ProjectMismatch   RemoteResolutionResult = "project_mismatch"
	ResponderFailed   RemoteResolutionResult = "responder_failed"
	RemoteDisabled    RemoteResolutionResult = "disabled"
	RemoteCancelled   RemoteResolutionResult = "cancelled"
)

// NewRemoteApprovalUI creates a new UI coordinator.  All parameters may be nil
// when disabled; when enabled, transport, tokens, and resolver are required.
func NewRemoteApprovalUI(
	enabled bool, transport ApprovalTransport, bindings BindingReader,
	tokens TokenService, resolver Resolver,
) *RemoteApprovalUI {
	return &RemoteApprovalUI{
		enabled:       enabled,
		transport:     transport,
		bindings:      bindings,
		tokens:        tokens,
		resolver:      resolver,
		router:        NewApprovalRouter(),
		presentations: make(map[string]*ApprovalPresentation),
		byDisplayCode: make(map[string]string),
	}
}

// Enabled returns whether the UI is active.
func (ui *RemoteApprovalUI) Enabled() bool { return ui.enabled }

// SendApprovalRequest generates a presentation and sends a notification.
// Returns the display code on success.  On failure, tokens are revoked.
func (ui *RemoteApprovalUI) SendApprovalRequest(
	projectKey, sessionID, permRequestID, turnID string,
	display remoteapproval.SafePermissionDisplay,
	controller remoteapproval.ControllerIdentity,
	recipient string,
) (remoteapproval.DisplayCode, error) {
	if !ui.enabled {
		return "", fmt.Errorf("weixinui: disabled")
	}
	if ui.bindings == nil || ui.tokens == nil || ui.transport == nil {
		return "", fmt.Errorf("weixinui: not configured")
	}

	// Capture lease
	lease := ui.bindings.CaptureLease(sessionID)
	if lease == nil {
		return "", fmt.Errorf("weixinui: no controller binding for session %s", sessionID)
	}

	// Issue allow and deny tokens
	allowToken, _, err := ui.tokens.Issue(permRequestID, projectKey, sessionID, turnID, lease.BindingID, remoteapproval.ActionAllowOnce, DefaultPresentationTTL)
	if err != nil {
		return "", fmt.Errorf("weixinui: issue allow token: %w", err)
	}
	denyToken, _, err := ui.tokens.Issue(permRequestID, projectKey, sessionID, turnID, lease.BindingID, remoteapproval.ActionDeny, DefaultPresentationTTL)
	if err != nil {
		ui.tokens.InvalidateReservation(allowToken, "")
		return "", fmt.Errorf("weixinui: issue deny token: %w", err)
	}

	// Generate unique DisplayCode
	code := generateDisplayCode()

	// Register presentation
	presID := generatePresentationID()
	now := time.Now()
	pres := &ApprovalPresentation{
		PresentationID:      presID,
		DisplayCode:         remoteapproval.DisplayCode(code),
		SessionIdentity:     sessionID,
		PermissionRequestID: permRequestID,
		ControllerLease:     lease,
		Display:             display,
		AllowToken:          allowToken,
		DenyToken:           denyToken,
		CreatedAt:           now,
		ExpiresAt:           now.Add(DefaultPresentationTTL),
		Status:              PresPending,
	}

	ui.mu.Lock()
	ui.presentations[presID] = pres
	ui.byDisplayCode[code] = presID
	ui.mu.Unlock()

	// Send notification
	text := RenderApprovalNotification(pres)
	if err := ui.transport.SendApprovalNotification(recipient, text); err != nil {
		// Delivery failed — revoke tokens and mark presentation
		ui.tokens.InvalidateReservation(allowToken, "")
		ui.tokens.InvalidateReservation(denyToken, "")
		ui.mu.Lock()
		pres.Status = PresDeliveryFailed
		ui.mu.Unlock()
		return "", fmt.Errorf("weixinui: delivery failed: %w", err)
	}

	return remoteapproval.DisplayCode(code), nil
}

// HandleInboundMessage processes an inbound message.  Returns the appropriate
// reply text, the route result, and whether the message was consumed.
func (ui *RemoteApprovalUI) HandleInboundMessage(meta InboundMeta) (reply string, result InboundRouteResult) {
	if !ui.enabled {
		return "", RouteNotHandled
	}

	route := ui.router.RouteMessage(meta)
	if route == RouteNotHandled {
		return "", RouteNotHandled
	}
	if route == RouteRejected {
		return RenderFormatHint(), RouteRejected
	}

	// Parse command
	cmd, err := ui.router.ExtractCommand(meta)
	if err != nil {
		return RenderFormatHint(), RouteRejected
	}

	// Build ControllerIdentity from trusted inbound metadata
	controller := remoteapproval.ControllerIdentity{
		Channel:           remoteapproval.Channel(meta.Channel),
		PlatformAccountKey: meta.PlatformAccountKey,
		ConversationKey:   meta.ConversationKey,
		ActorKey:          meta.ActorKey,
		ChatKind:          remoteapproval.ChatKind(meta.ChatKind),
	}
	if err := controller.Validate(); err != nil {
		return RenderGroupChatRejected(), RouteRejected
	}

	// Look up presentation by DisplayCode
	code := string(remoteapproval.ValidateDisplayCodeNormalized(cmd.DisplayCode))
	ui.mu.Lock()
	presID, ok := ui.byDisplayCode[code]
	var pres *ApprovalPresentation
	if ok {
		pres = ui.presentations[presID]
	}
	ui.mu.Unlock()

	if pres == nil || pres.Status != PresPending {
		return RenderInvalidOrExpired(), RouteRejected
	}
	if time.Now().After(pres.ExpiresAt) {
		ui.mu.Lock()
		pres.Status = PresExpired
		ui.mu.Unlock()
		return RenderInvalidOrExpired(), RouteRejected
	}

	// Select token based on action
	var token remoteapproval.OpaqueActionToken
	switch cmd.Action {
	case remoteapproval.ActionAllowOnce:
		token = pres.AllowToken
	case remoteapproval.ActionDeny:
		token = pres.DenyToken
	default:
		return RenderFormatHint(), RouteRejected
	}

	// Call resolver
	candidate := RemoteDecisionCandidate{
		ProjectKey:          "", // filled by bridge from token record
		SessionID:           pres.SessionIdentity,
		PermissionRequestID: pres.PermissionRequestID,
		Action:              cmd.Action,
		Source:              "remote_weixin_text",
		TokenPlaintext:      token,
	}
	_ = candidate // unused directly — bridge uses token to look up everything

	// For the synthetic test path, call resolver directly
	if ui.resolver != nil {
		res := ui.resolver.Resolve(candidate)
		switch res {
		case ResolvedAllowed, ResolvedDenied:
			ui.mu.Lock()
			pres.Status = PresResolved
			ui.mu.Unlock()
			// Invalidate the unused token
			if cmd.Action == remoteapproval.ActionAllowOnce {
				ui.tokens.InvalidateReservation(pres.DenyToken, "")
			} else {
				ui.tokens.InvalidateReservation(pres.AllowToken, "")
			}
			return RenderAlreadyResolved(), RouteHandled
		case AlreadyResolved, AlreadyResolving:
			return RenderAlreadyResolved(), RouteHandled
		case StaleRequest, RemoteCancelled:
			ui.mu.Lock()
			pres.Status = PresCancelled
			ui.mu.Unlock()
			return RenderInvalidOrExpired(), RouteHandled
		default:
			return RenderInvalidOrExpired(), RouteHandled
		}
	}

	return "", RouteNotHandled
}

// CancelBySession cancels all presentations for a session.
func (ui *RemoteApprovalUI) CancelBySession(sessionID string) {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	for _, p := range ui.presentations {
		if p.SessionIdentity == sessionID && p.Status == PresPending {
			p.Status = PresCancelled
			ui.tokens.InvalidateReservation(p.AllowToken, "")
			ui.tokens.InvalidateReservation(p.DenyToken, "")
		}
	}
}

// CancelByTurn cancels all presentations for a turn.
func (ui *RemoteApprovalUI) CancelByTurn(permRequestID string) {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	for _, p := range ui.presentations {
		if p.PermissionRequestID == permRequestID && p.Status == PresPending {
			p.Status = PresCancelled
			ui.tokens.InvalidateReservation(p.AllowToken, "")
			ui.tokens.InvalidateReservation(p.DenyToken, "")
		}
	}
}

// Close clears all state.
func (ui *RemoteApprovalUI) Close() {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	for _, p := range ui.presentations {
		if p.Status == PresPending {
			p.Status = PresCancelled
		}
	}
	ui.presentations = nil
	ui.byDisplayCode = nil
}

func generateDisplayCode() string {
	return generateRandomCode(6)
}

func generatePresentationID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func generateRandomCode(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	chars := []byte(displayCodeChars)
	for i := range b {
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}
