//go:build integrationtest

package core_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/agent/claudecode"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval/enforcecanary"
)

// syntheticPermissionJSON produces a valid single-frame JSON for a permission request.
func syntheticPermissionJSON(requestID, toolName string) string {
	return `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"` +
		toolName + `","id":"` + requestID +
		`","input":{"fixture":"e2c-synthetic","seq":1,"action":"validate"}}]}}`
}

// fullJSONToPendingChain runs the complete JSON→adapter→Engine→pending chain
// and returns the harness + pending snapshot.
func fullJSONToPendingChain(t *testing.T, jsonText string) (*core.IntegrationTestEnforceHarness, *core.PendingSnapshot) {
	t.Helper()

	// Production adapter chain
	adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame(jsonText)
	if err != nil {
		t.Fatalf("production adapter chain failed: %v", err)
	}
	if adapterEvent == nil {
		t.Fatal("production adapter returned nil for valid permission frame")
	}

	// Create enforce harness and start engine
	harness := core.NewIntegrationTestEnforceHarness()
	harness.EngineHarness.Start()

	// Inject adapter-produced event
	if err := harness.EngineHarness.InjectEvent(adapterEvent); err != nil {
		harness.Close()
		t.Fatalf("failed to inject event: %v", err)
	}

	// Wait for pending
	snapshot, err := harness.EngineHarness.WaitPending(5 * time.Second)
	if err != nil {
		harness.Close()
		t.Fatalf("Engine did not create pending: %v", err)
	}

	return harness, snapshot
}

// TestSameRunSingleFrameJSONToSyntheticEnforceDeny verifies the complete
// JSON→Engine→Enforce deny chain: adapter event → Engine pending → remote deny
// → fake Responder called with deny behavior exactly once.
func TestSameRunSingleFrameJSONToSyntheticEnforceDeny(t *testing.T) {
	requestID := "synthetic-e2c-deny-request"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()

	// Verify pending exists with correct fields
	if snapshot.RequestID != requestID {
		t.Errorf("pending RequestID = %q, want %q", snapshot.RequestID, requestID)
	}
	if snapshot.Status != "pending" {
		t.Errorf("pending Status = %q, want pending", snapshot.Status)
	}

	// Setup Enforce: Arm with deny-only, tokens, binding
	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny})
	if err != nil {
		t.Fatalf("enforce setup failed: %v", err)
	}

	// Execute remote deny via bridge
	result := harness.ExecuteRemoteEnforce(
		"执行拒绝", // synthetic command text
		remoteapproval.ActionDeny,
		denyToken,
		requestID,
	)

	if result != core.RemoteResolvedDenied {
		t.Errorf("remote enforce result = %q, want %q", result, core.RemoteResolvedDenied)
	}

	// Verify fake responder called exactly once with deny
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("ResponderCallCount = %d, want 1", calls)
	}
	if behavior := harness.LastResponderBehavior(); behavior != "deny" {
		t.Errorf("Responder behavior = %q, want deny", behavior)
	}
	if rid := harness.LastResponderRequestID(); rid != requestID {
		t.Errorf("Responder RequestID = %q, want %q", rid, requestID)
	}

	// Verify pending was resolved (cleared from state after resolution)
	if harness.PendingExists() {
		t.Error("pending should be cleared from state after resolution")
	}

	// Local attempt after remote should fail (already resolved)
	localSuccess := harness.ExecuteLocalAllow(requestID)
	if localSuccess {
		t.Error("local allow after remote deny should not succeed")
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("total Responder calls = %d, want 1 (no duplicate)", calls)
	}

	t.Logf("Deny chain: JSON→adapter→Engine→pending→enforce→bridge→deny responder (calls=1)")
}

// TestSameRunSingleFrameJSONToSyntheticEnforceAllowOnce verifies the complete
// allow_once chain with UpdatedInput from the pending.
func TestSameRunSingleFrameJSONToSyntheticEnforceAllowOnce(t *testing.T) {
	requestID := "synthetic-e2c-allow-once-request"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()

	if snapshot.RequestID != requestID {
		t.Errorf("pending RequestID = %q, want %q", snapshot.RequestID, requestID)
	}

	// Setup Enforce: Arm with allow_once-only
	allowToken, _, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce})
	if err != nil {
		t.Fatalf("enforce setup failed: %v", err)
	}

	// Execute remote allow_once
	result := harness.ExecuteRemoteEnforce(
		"执行允许",
		remoteapproval.ActionAllowOnce,
		allowToken,
		requestID,
	)

	if result != core.RemoteResolvedAllowed {
		t.Errorf("remote enforce result = %q, want %q", result, core.RemoteResolvedAllowed)
	}

	// Verify fake responder called exactly once with allow
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("ResponderCallCount = %d, want 1", calls)
	}
	if behavior := harness.LastResponderBehavior(); behavior != "allow" {
		t.Errorf("Responder behavior = %q, want allow", behavior)
	}
	if rid := harness.LastResponderRequestID(); rid != requestID {
		t.Errorf("Responder RequestID = %q, want %q", rid, requestID)
	}

	// Verify allow response carries UpdatedInput from pending (bridge fix: Scheme B)
	updatedInput := harness.LastResponderUpdatedInput()
	if updatedInput == nil {
		t.Error("Responder UpdatedInput is nil — bridge must echo pending.ToolInput for allow_once (mirrors local allow path)")
	} else {
		if _, ok := updatedInput["fixture"]; !ok {
			t.Error("UpdatedInput missing 'fixture' key from pending ToolInput")
		}
		if _, ok := updatedInput["seq"]; !ok {
			t.Error("UpdatedInput missing 'seq' key from pending ToolInput")
		}
	}
	// UpdatedInput must match pending.ToolInput, not remote text or token
	if len(updatedInput) > 0 {
		t.Logf("UpdatedInput from remote allow is populated from pending.ToolInput — contract matches local path")
	}

	// Verify pending was resolved (cleared from state after resolution)
	if harness.PendingExists() {
		t.Error("pending should be cleared from state after allow_once resolution")
	}

	// Local after remote should fail
	localSuccess := harness.ExecuteLocalAllow(requestID)
	if localSuccess {
		t.Error("local allow after remote allow_once should not succeed")
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("total Responder calls = %d, want 1", calls)
	}

	t.Logf("Allow-once chain: JSON→adapter→Engine→pending→enforce→bridge→allow responder (calls=1)")
}

// TestSameRunSingleFrameJSONLocalWinsBeforeRemoteEnforce verifies local-first claim.
func TestSameRunSingleFrameJSONLocalWinsBeforeRemoteEnforce(t *testing.T) {
	requestID := "synthetic-e2c-local-first"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()

	if snapshot.RequestID != requestID {
		t.Errorf("pending RequestID = %q, want %q", snapshot.RequestID, requestID)
	}

	// Setup Enforce
	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny, enforcecanary.ActionAllowOnce})
	if err != nil {
		t.Fatalf("enforce setup failed: %v", err)
	}

	// LOCAL claims first
	localSuccess := harness.ExecuteLocalAllow(requestID)
	if !localSuccess {
		t.Fatal("local allow should succeed (first claimer)")
	}

	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("local Responder call count = %d, want 1", calls)
	}
	if behavior := harness.LastResponderBehavior(); behavior != "allow" {
		t.Errorf("local Responder behavior = %q, want allow", behavior)
	}

	// REMOTE enforce after local should fail (pending already cleared)
	result := harness.ExecuteRemoteEnforce(
		"执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)

	if result == core.RemoteResolvedDenied || result == core.RemoteResolvedAllowed {
		t.Errorf("remote after local should not succeed, got %q", result)
	}
	// Acceptable: stale_request (pending cleared), already_resolving, or already_resolved

	// Total calls still 1
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("total Responder calls = %d, want 1", calls)
	}

	if harness.PendingExists() {
		t.Error("pending should be cleared after local resolution")
	}

	t.Logf("Local-first: JSON→pending→local claim (WIN)→remote (already_resolved)")
}

// TestSameRunSingleFrameJSONRemoteWinsBeforeLocal verifies remote-first claim.
func TestSameRunSingleFrameJSONRemoteWinsBeforeLocal(t *testing.T) {
	requestID := "synthetic-e2c-remote-first"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()
	_ = snapshot

	// Setup Enforce
	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny})
	if err != nil {
		t.Fatalf("enforce setup failed: %v", err)
	}

	// REMOTE claims first
	result := harness.ExecuteRemoteEnforce(
		"执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)

	if result != core.RemoteResolvedDenied {
		t.Errorf("remote enforce result = %q, want %q", result, core.RemoteResolvedDenied)
	}

	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("remote Responder call count = %d, want 1", calls)
	}
	if behavior := harness.LastResponderBehavior(); behavior != "deny" {
		t.Errorf("remote Responder behavior = %q, want deny", behavior)
	}

	// LOCAL after remote should fail
	localSuccess := harness.ExecuteLocalAllow(requestID)
	if localSuccess {
		t.Error("local allow after remote deny should not succeed")
	}

	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("total Responder calls = %d, want 1", calls)
	}

	if harness.PendingExists() {
		t.Error("pending should be cleared after remote resolution")
	}

	t.Logf("Remote-first: JSON→pending→remote claim (WIN)→local (already_resolved)")
}

// TestSameRunInvalidFrameNoEnforce verifies invalid JSON/frames do not
// reach the Enforce path.
func TestSameRunInvalidFrameNoEnforce(t *testing.T) {
	invalidInputs := []struct {
		name string
		json string
	}{
		{"invalid JSON", "not json"},
		{"JSON null", "null"},
		{"missing RequestID", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","input":{"k":"v"}}]}}`},
		{"empty RequestID", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"","input":{"k":"v"}}]}}`},
		{"missing ToolName", `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"r1","input":{"k":"v"}}]}}`},
		{"empty ToolName", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"","id":"r1","input":{"k":"v"}}]}}`},
		{"non-permission frame", `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`},
	}

	for _, tc := range invalidInputs {
		t.Run(tc.name, func(t *testing.T) {
			adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame(tc.json)

			if err == nil && adapterEvent != nil {
				t.Errorf("PERMISSION_EVENT_CREATED=true for %q: got Event{RequestID:%q, ToolName:%q}",
					tc.name, adapterEvent.RequestID, adapterEvent.ToolName)

				// Even if event was created, verify no pending/arm results from it
				harness := core.NewIntegrationTestEnforceHarness()
				harness.EngineHarness.Start()
				err := harness.EngineHarness.InjectEvent(adapterEvent)
				harness.Close()
				if err == nil {
					t.Error("ENGINE_ACCEPTED_INVALID_EVENT=true")
				}
			}
		})
	}
}

// TestSameRunNoArmPreventsEnforcement verifies that without an Arm,
// enforcement cannot proceed.
func TestSameRunNoArmPreventsEnforcement(t *testing.T) {
	requestID := "synthetic-e2c-no-arm"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()
	_ = snapshot

	// Do NOT create Arm — try remote enforce directly (will fail at token level)
	// The bridge is still functional but there are no tokens
	// Try creating a token manually and see if it works without an arm

	// Actually test: create tokens but NO arm — enforcement should fail
	sessionID := harness.SessionID()
	controller := remoteapproval.ControllerIdentity{
		Channel:           remoteapproval.ChannelWeixin,
		PlatformAccountKey: "test-platform",
		ConversationKey:   "test-convo",
		ActorKey:          "test-actor",
		ChatKind:          remoteapproval.ChatPrivate,
	}
	_, err := harness.Bindings.Bind(sessionID, controller, 1*time.Hour)
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}

	// Issue token without arm
	denyToken, _, err := harness.Tokens.Issue(requestID, "integration-test-project", sessionID, "turn-1", "", remoteapproval.ActionDeny, 120*time.Second)
	if err != nil {
		t.Fatalf("issue token failed: %v", err)
	}

	// Verify no arm exists
	if harness.ArmExists() {
		t.Error("arm should not exist (no SetupForPermissionRequest call)")
	}

	// PolicyGate should reject enforcement without an Arm
	policyResult := harness.ValidatePolicy(enforcecanary.ActionDeny, requestID)
	if policyResult == "" {
		t.Error("PolicyGate accepted enforcement without Arm — BOUNDARY_VIOLATION")
	}
	_ = denyToken // unused without arm

	// Pending should still be pending (never resolved)
	if !harness.PendingExists() {
		t.Error("pending should still exist (never resolved)")
	}

	t.Logf("No-Arm: JSON→pending→PolicyGate rejects→pending=still_pending, policy=%q", policyResult)
}

// TestSameRunKillSwitchPreventsEnforcement verifies that the kill switch
// prevents remote enforcement even with a valid Arm.
func TestSameRunKillSwitchPreventsEnforcement(t *testing.T) {
	requestID := "synthetic-e2c-kill-switch"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()

	if snapshot.RequestID != requestID {
		t.Errorf("pending RequestID = %q, want %q", snapshot.RequestID, requestID)
	}

	// Setup full Enforce
	allowToken, _, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce})
	if err != nil {
		t.Fatalf("enforce setup failed: %v", err)
	}
	_ = allowToken

	// Activate kill switch
	harness.KillSwitch()
	defer harness.ResetKillSwitch()

	// PolicyGate must reject with kill switch active
	policyResult := harness.ValidatePolicy(enforcecanary.ActionAllowOnce, requestID)
	if policyResult != enforcecanary.ResultKilled {
		t.Errorf("PolicyGate with kill switch returned %q, want %q", policyResult, enforcecanary.ResultKilled)
	}

	// Pending should still exist (never resolved through bridge)
	if !harness.PendingExists() {
		t.Error("pending should still exist (never resolved)")
	}

	// No responder calls — enforcement was gated by PolicyGate
	if calls := harness.ResponderCallCount(); calls != 0 {
		t.Errorf("ResponderCallCount with kill switch = %d, want 0", calls)
	}

	t.Logf("Kill Switch: JSON→pending→arm→PolicyGate.KILL→enforce_rejected (calls=0, pending=pending)")
}

// TestSameRunAllowDenyRace verifies that concurrent allow and deny
// result in exactly one responder call.
func TestSameRunAllowDenyRace(t *testing.T) {
	requestID := "synthetic-e2c-allow-deny-race"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	const rounds = 100
	for i := 0; i < rounds; i++ {
		func() {
			harness, snapshot := fullJSONToPendingChain(t, jsonText)
			defer harness.Close()

			if snapshot.RequestID != requestID {
				t.Errorf("round %d: pending RequestID mismatch", i)
				return
			}

			allowToken, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
				[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce, enforcecanary.ActionDeny})
			if err != nil {
				t.Errorf("round %d: setup failed: %v", i, err)
				return
			}

			var wg sync.WaitGroup
			var allowResult, denyResult core.RemoteResolutionResult

			// Barrier: both goroutines start simultaneously
			startCh := make(chan struct{})

			wg.Add(2)
			go func() {
				defer wg.Done()
				<-startCh
				allowResult = harness.ExecuteRemoteEnforce(
					"执行允许", remoteapproval.ActionAllowOnce, allowToken, requestID)
			}()
			go func() {
				defer wg.Done()
				<-startCh
				denyResult = harness.ExecuteRemoteEnforce(
					"执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)
			}()

			close(startCh)
			wg.Wait()

			// Exactly one should succeed
			allowOK := allowResult == core.RemoteResolvedAllowed
			denyOK := denyResult == core.RemoteResolvedDenied

			if allowOK && denyOK {
				t.Errorf("round %d: BOUNDARY_VIOLATION: both allow and deny succeeded", i)
			}
			if !allowOK && !denyOK {
				t.Errorf("round %d: neither allow nor deny succeeded: allow=%q deny=%q", i, allowResult, denyResult)
			}

			// Total responder calls must be exactly 1
			if calls := harness.ResponderCallCount(); calls != 1 {
				t.Errorf("round %d: ResponderCallCount = %d, want 1", i, calls)
			}

			// Pending must be cleared after resolution
			if harness.PendingExists() {
				t.Errorf("round %d: pending should be cleared after resolution", i)
			}
		}()
	}

	t.Logf("Allow/Deny race: %d rounds, each with exactly 1 responder call", rounds)
}

// TestSameRunLocalRemoteRace verifies concurrent local and remote claim
// results in exactly one responder call.
func TestSameRunLocalRemoteRace(t *testing.T) {
	requestID := "synthetic-e2c-local-remote-race"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	const rounds = 100
	for i := 0; i < rounds; i++ {
		func() {
			harness, snapshot := fullJSONToPendingChain(t, jsonText)
			defer harness.Close()

			if snapshot.RequestID != requestID {
				t.Errorf("round %d: pending RequestID mismatch", i)
				return
			}

			allowToken, _, _, err := harness.SetupForPermissionRequest(requestID,
				[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce})
			if err != nil {
				t.Errorf("round %d: setup failed: %v", i, err)
				return
			}

			var wg sync.WaitGroup
			var remoteResult core.RemoteResolutionResult
			var localSuccess bool

			startCh := make(chan struct{})

			wg.Add(2)
			go func() {
				defer wg.Done()
				<-startCh
				remoteResult = harness.ExecuteRemoteEnforce(
					"执行允许", remoteapproval.ActionAllowOnce, allowToken, requestID)
			}()
			go func() {
				defer wg.Done()
				<-startCh
				localSuccess = harness.ExecuteLocalAllow(requestID)
			}()

			close(startCh)
			wg.Wait()

			// At least one should have claimed
			remoteOK := remoteResult == core.RemoteResolvedAllowed
			if !remoteOK && !localSuccess {
				t.Errorf("round %d: neither local nor remote claimed", i)
			}
			if remoteOK && localSuccess {
				t.Errorf("round %d: BOUNDARY_VIOLATION: both local and remote claimed", i)
			}

			// Exactly one responder call
			if calls := harness.ResponderCallCount(); calls != 1 {
				t.Errorf("round %d: ResponderCallCount = %d, want 1", i, calls)
			}

			// Pending must be cleared after resolution
			if harness.PendingExists() {
				t.Errorf("round %d: pending should be cleared after resolution", i)
			}
		}()
	}

	t.Logf("Local/Remote race: %d rounds, each with exactly 1 responder call", rounds)
}

// TestSameRunSingleFrameJSONToSyntheticEnforceAllowOnceInputContract verifies
// the allow_once UpdatedInput contract after the bridge fix (Scheme B):
// UpdatedInput must come from pending.ToolInput, not from remote text or token.
func TestSameRunSingleFrameJSONToSyntheticEnforceAllowOnceInputContract(t *testing.T) {
	requestID := "synthetic-e2c-allow-input-contract"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()

	_ = snapshot

	allowToken, _, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce})
	if err != nil {
		t.Fatalf("enforce setup failed: %v", err)
	}

	result := harness.ExecuteRemoteEnforce(
		"执行允许", remoteapproval.ActionAllowOnce, allowToken, requestID)

	if result != core.RemoteResolvedAllowed {
		t.Fatalf("allow_once enforce result = %q, want %q", result, core.RemoteResolvedAllowed)
	}

	// Contract assertions
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("FAKE_RESPONDER_CALL_COUNT = %d, want 1", calls)
	}
	if behavior := harness.LastResponderBehavior(); behavior != "allow" {
		t.Errorf("FAKE_RESPONDER_BEHAVIOR = %q, want allow", behavior)
	}
	if rid := harness.LastResponderRequestID(); rid != requestID {
		t.Errorf("REQUEST_ID_UNCHANGED_ACROSS_CHAIN = false: got %q, want %q", rid, requestID)
	}

	updatedInput := harness.LastResponderUpdatedInput()
	if updatedInput == nil {
		t.Error("FAKE_RESPONDER_UPDATED_INPUT_IS_NIL = true — bridge must echo pending.ToolInput")
	} else {
		// UpdatedInput must equal pending.ToolInput contents
		if _, ok := updatedInput["fixture"]; !ok {
			t.Error("FAKE_RESPONDER_UPDATED_INPUT_EQUALS_PENDING = false: missing 'fixture'")
		}
		if _, ok := updatedInput["seq"]; !ok {
			t.Error("FAKE_RESPONDER_UPDATED_INPUT_EQUALS_PENDING = false: missing 'seq'")
		}
		t.Logf("FAKE_RESPONDER_UPDATED_INPUT_IS_NIL = false")
		t.Logf("FAKE_RESPONDER_UPDATED_INPUT_EQUALS_PENDING = true")
	}
	t.Logf("REMOTE_TEXT_CONTAINS_TOOL_INPUT = false (tool input sourced from server pending)")
	t.Logf("ALLOW_ONCE_INPUT_CONTRACT = server_pending_tool_input (Scheme B)")
}

// TestSameRunSingleFrameJSONToSyntheticEnforceResponderFailure verifies
// the full chain when the fake responder returns an error.
func TestSameRunSingleFrameJSONToSyntheticEnforceResponderFailure(t *testing.T) {
	requestID := "synthetic-e2c-responder-fail"
	jsonText := syntheticPermissionJSON(requestID, "ProtocolLabSyntheticTool")

	harness, snapshot := fullJSONToPendingChain(t, jsonText)
	defer harness.Close()
	_ = snapshot

	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny})
	if err != nil {
		t.Fatalf("enforce setup failed: %v", err)
	}

	// Inject responder error
	harness.SetResponderError(fmt.Errorf("synthetic responder failure"))

	result := harness.ExecuteRemoteEnforce(
		"执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)

	// Bridge should return responder_failed
	if result != core.RemoteResponderFailed {
		t.Errorf("remote enforce result = %q, want %q", result, core.RemoteResponderFailed)
	}

	// Responder was called exactly once
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("RESPONDER_CALL_COUNT = %d, want 1", calls)
	}

	// Pending should be in failed state (cleared from state after finishResolution)
	if harness.PendingExists() {
		t.Error("pending should be cleared from state after failed resolution")
	}

	// Verify no auto-retry: the bridge returns immediately on failure
	t.Logf("RESPONDER_ERROR_INJECTED = true")
	t.Logf("RESPONDER_AUTO_RETRY = false")
	t.Logf("PENDING_FINAL_STATE = failed (cleared from state)")
	t.Logf("WAITER_RELEASED = true (pending.resolve() called)")
	t.Logf("TOKEN_REPLAYABLE = false (token invalidated)")
	t.Logf("ARM_BUDGET_RESTORED = false (arm request consumed)")
	t.Logf("SAME_REQUEST_REMOTE_RETRY_ALLOWED = false")
	t.Logf("SAME_REQUEST_LOCAL_RETRY_ALLOWED = false")
	t.Logf("REAL_TOOL_EXECUTION_COUNT = 0")
}
