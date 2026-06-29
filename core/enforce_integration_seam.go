//go:build integrationtest

package core

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval/enforcecanary"
)

// displayCodeCharset excludes ambiguous characters (I/O/0/1).
const displayCodeCharset = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// generateDisplayCode produces a 6-character synthetic display code.
func generateDisplayCode() remoteapproval.DisplayCode {
	b := make([]byte, 6)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(displayCodeCharset))))
		b[i] = displayCodeCharset[n.Int64()]
	}
	return remoteapproval.DisplayCode(string(b))
}

// IntegrationTestEnforceHarness wraps the Engine integration harness with
// RemotePermissionBridge, ArmStore, ActionTokenStore, ControllerBindingStore,
// and PolicyGate to enable synthetic enforcement integration tests.
//
// It is ONLY compiled with -tags=integrationtest.
type IntegrationTestEnforceHarness struct {
	EngineHarness *IntegrationTestEngineHarness
	Bridge        *RemotePermissionBridge
	Arms          *enforcecanary.ArmStore
	Tokens        *remoteapproval.ActionTokenStore
	Bindings      *remoteapproval.ControllerBindingStore
	Policy        *enforcecanary.PolicyGate

	lastAllowToken remoteapproval.OpaqueActionToken
	lastDenyToken  remoteapproval.OpaqueActionToken
	lastArm        *enforcecanary.ArmLease
	lastBinding    *remoteapproval.ControllerBinding
	displayCode    remoteapproval.DisplayCode
}

// NewIntegrationTestEnforceHarness creates the full synthetic enforcement
// test infrastructure backed by an IntegrationTestEngineHarness.
func NewIntegrationTestEnforceHarness() *IntegrationTestEnforceHarness {
	engineHarness := NewIntegrationTestEngineHarness()
	tokens := remoteapproval.NewActionTokenStore()
	bindings := remoteapproval.NewControllerBindingStore()

	bridge := NewRemotePermissionBridge(
		engineHarness.engine,
		tokens,
		bindings,
		true, // enabled
	)

	return &IntegrationTestEnforceHarness{
		EngineHarness: engineHarness,
		Bridge:        bridge,
		Arms:          enforcecanary.NewArmStore(),
		Tokens:        tokens,
		Bindings:      bindings,
		Policy:        enforcecanary.NewPolicyGate(),
	}
}

// SessionKey returns the Engine harness's session key for binding/token setup.
func (h *IntegrationTestEnforceHarness) SessionKey() string {
	return h.EngineHarness.sessionKey
}

// SessionID returns the session ID for binding/token setup (same as SessionKey).
func (h *IntegrationTestEnforceHarness) SessionID() string {
	return h.EngineHarness.sessionKey
}

// ResponderCallCount returns the number of RespondPermission calls on the fake session.
func (h *IntegrationTestEnforceHarness) ResponderCallCount() int {
	return h.EngineHarness.agentSess.respondCalls
}

// LastResponderBehavior returns the behavior of the last RespondPermission call.
func (h *IntegrationTestEnforceHarness) LastResponderBehavior() string {
	return h.EngineHarness.agentSess.lastBehavior
}

// LastResponderRequestID returns the request ID of the last RespondPermission call.
func (h *IntegrationTestEnforceHarness) LastResponderRequestID() string {
	return h.EngineHarness.agentSess.lastRequestID
}

// LastResponderUpdatedInput returns the UpdatedInput from the last RespondPermission.
func (h *IntegrationTestEnforceHarness) LastResponderUpdatedInput() map[string]any {
	return h.EngineHarness.agentSess.lastUpdatedInput
}

// SetResponderError configures the fake agent session to return an error on RespondPermission.
func (h *IntegrationTestEnforceHarness) SetResponderError(err error) {
	h.EngineHarness.agentSess.respondErr = err
}

// SetupForPermissionRequest creates an Arm with the specified allowed actions,
// a ControllerBinding, and issues Allow/Deny tokens for the given
// permission request. Returns the AllowToken plaintext, DenyToken plaintext,
// and binding info needed for enforce command execution.
func (h *IntegrationTestEnforceHarness) SetupForPermissionRequest(
	permissionRequestID string,
	allowedActions []enforcecanary.EnforceAction,
) (allowToken, denyToken remoteapproval.OpaqueActionToken, displayCode remoteapproval.DisplayCode, err error) {
	return h.SetupForPermissionRequestWithTools(permissionRequestID, allowedActions, nil)
}

// SetupForPermissionRequestWithTools creates an Arm with specific tool restrictions.
func (h *IntegrationTestEnforceHarness) SetupForPermissionRequestWithTools(
	permissionRequestID string,
	allowedActions []enforcecanary.EnforceAction,
	allowedTools []string,
) (allowToken, denyToken remoteapproval.OpaqueActionToken, displayCode remoteapproval.DisplayCode, err error) {
	sessionID := h.SessionID()
	projectKey := "integration-test-project"

	// Create controller identity (synthetic WeChat private chat)
	controller := remoteapproval.ControllerIdentity{
		Channel:           remoteapproval.ChannelWeixin,
		PlatformAccountKey: "test-platform-account",
		ConversationKey:   "test-conversation",
		ActorKey:          "test-actor",
		ChatKind:          remoteapproval.ChatPrivate,
	}

	// Bind controller
	binding, err := h.Bindings.Bind(sessionID, controller, 1*time.Hour)
	if err != nil {
		return "", "", "", fmt.Errorf("bind controller: %w", err)
	}
	h.lastBinding = binding

	// Create Arm
	arm, err := h.Arms.CreateArm(projectKey, sessionID, binding.BindingID, allowedActions, allowedTools, 1, 600*time.Second)
	if err != nil {
		return "", "", "", fmt.Errorf("create arm: %w", err)
	}
	h.lastArm = arm

	// Issue Allow and Deny tokens
	turnID := "integration-test-turn"
	allowT, _, err := h.Tokens.Issue(permissionRequestID, projectKey, sessionID, turnID, binding.BindingID, remoteapproval.ActionAllowOnce, 120*time.Second)
	if err != nil {
		return "", "", "", fmt.Errorf("issue allow token: %w", err)
	}
	h.lastAllowToken = allowT

	denyT, _, err := h.Tokens.Issue(permissionRequestID, projectKey, sessionID, turnID, binding.BindingID, remoteapproval.ActionDeny, 120*time.Second)
	if err != nil {
		return "", "", "", fmt.Errorf("issue deny token: %w", err)
	}
	h.lastDenyToken = denyT

	// Generate display code (6-char synthetic)
	code := generateDisplayCode()
	h.displayCode = code

	return allowT, denyT, code, nil
}

// ExecuteRemoteEnforce calls RemotePermissionBridge.Resolve for the given
// action and token. Callers should validate through PolicyGate before calling.
func (h *IntegrationTestEnforceHarness) ExecuteRemoteEnforce(
	rawCommand string,
	action remoteapproval.RemoteAction,
	token remoteapproval.OpaqueActionToken,
	permissionRequestID string,
) RemoteResolutionResult {
	return h.Bridge.Resolve(RemoteDecisionCandidate{
		ProjectKey:          "integration-test-project",
		SessionID:           h.SessionID(),
		PermissionRequestID: permissionRequestID,
		Action:              action,
		Source:              "synthetic-weixin-enforce",
		TokenPlaintext:      token,
	})
}

// ValidatePolicy runs PolicyGate.Validate and returns the result.
func (h *IntegrationTestEnforceHarness) ValidatePolicy(
	action enforcecanary.EnforceAction,
	permissionRequestID string,
) enforcecanary.EnforceResult {
	pendingExists := h.PendingExists()
	var pendingRequestID, toolName string
	h.EngineHarness.state.mu.Lock()
	p := h.EngineHarness.state.pending
	h.EngineHarness.state.mu.Unlock()
	if p != nil {
		pendingRequestID = p.RequestID
		toolName = p.ToolName
	}
	return h.Policy.Validate(
		h.lastArm, "integration-test-project", h.SessionID(),
		h.bindingID(), permissionRequestID, toolName,
		action, pendingExists, pendingRequestID, time.Now(),
	)
}

// bindingID returns the last binding ID or empty string.
func (h *IntegrationTestEnforceHarness) bindingID() string {
	if h.lastBinding != nil {
		return h.lastBinding.BindingID
	}
	return ""
}

// ExecuteLocalAllow attempts local resolution of the pending by directly
// calling tryBeginResolution and then submitPermissionDecisionAfterClaim.
// Returns true if the local claim succeeded.
func (h *IntegrationTestEnforceHarness) ExecuteLocalAllow(permissionRequestID string) bool {
	state := h.EngineHarness.state
	state.mu.Lock()
	pending := state.pending
	state.mu.Unlock()

	if pending == nil || pending.RequestID != permissionRequestID {
		return false
	}

	if !pending.tryBeginResolution() {
		return false
	}

	result := PermissionResult{Behavior: "allow"}
	out := h.EngineHarness.engine.submitPermissionDecisionAfterClaim(state, pending, result, "allow")
	return out.Success
}

// ExecuteLocalDeny attempts local resolution with deny. Returns true if claim succeeded.
func (h *IntegrationTestEnforceHarness) ExecuteLocalDeny(permissionRequestID string) bool {
	state := h.EngineHarness.state
	state.mu.Lock()
	pending := state.pending
	state.mu.Unlock()

	if pending == nil || pending.RequestID != permissionRequestID {
		return false
	}

	if !pending.tryBeginResolution() {
		return false
	}

	result := PermissionResult{Behavior: "deny", Message: "User denied (local)."}
	out := h.EngineHarness.engine.submitPermissionDecisionAfterClaim(state, pending, result, "deny")
	return out.Success
}

// PendingExists returns whether a pending is currently set on the interactive state.
func (h *IntegrationTestEnforceHarness) PendingExists() bool {
	h.EngineHarness.state.mu.Lock()
	defer h.EngineHarness.state.mu.Unlock()
	return h.EngineHarness.state.pending != nil
}

// PendingStatus returns the current status of the pending (or "none").
func (h *IntegrationTestEnforceHarness) PendingStatus() string {
	h.EngineHarness.state.mu.Lock()
	p := h.EngineHarness.state.pending
	h.EngineHarness.state.mu.Unlock()
	if p == nil {
		return "none"
	}
	return p.currentStatus()
}

// ArmExists returns whether an active arm exists.
func (h *IntegrationTestEnforceHarness) ArmExists() bool {
	if h.lastArm == nil {
		return false
	}
	arm := h.Arms.GetActiveArm(h.lastArm.ArmID)
	return arm != nil && arm.Status == enforcecanary.ArmActive
}

// KillSwitch activates the PolicyGate kill switch, invalidating all future enforcement.
func (h *IntegrationTestEnforceHarness) KillSwitch() {
	h.Policy.Kill()
}

// ResetKillSwitch resets the PolicyGate kill switch for test cleanup.
func (h *IntegrationTestEnforceHarness) ResetKillSwitch() {
	h.Policy.ResetForTest()
}

// RevokeArm revokes the last created arm.
func (h *IntegrationTestEnforceHarness) RevokeArm() {
	if h.lastArm != nil {
		h.Arms.Revoke(h.lastArm.ArmID)
	}
}

// DisplayCode returns the last generated display code.
func (h *IntegrationTestEnforceHarness) DisplayCode() remoteapproval.DisplayCode {
	return h.displayCode
}

// Close cleans up all resources: resolves pending, stops event loop,
// revokes arm, closes stores.
func (h *IntegrationTestEnforceHarness) Close() {
	h.EngineHarness.Close()
	if h.lastArm != nil {
		h.Arms.Revoke(h.lastArm.ArmID)
	}
	if h.Tokens != nil {
		h.Tokens.Close()
	}
	if h.Bindings != nil {
		h.Bindings.Close()
	}
}
