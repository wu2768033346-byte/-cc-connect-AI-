//go:build integrationtest

package core_test

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/agent/claudecode"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval/enforcecanary"
)

// rawJSONLToPendingEnforce feeds raw JSONL through the production stream consumer,
// then injects the resulting permission event into the enforce harness.
func rawJSONLToPendingEnforce(t *testing.T, requestID string) (*core.IntegrationTestEnforceHarness, *core.PendingSnapshot) {
	t.Helper()
	jsonl := rawPermissionJSONL(requestID, "ProtocolLabSyntheticTool")
	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader(jsonl))
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	var permEvent *core.Event
	for i := range events {
		if events[i].Type == "permission_request" {
			permEvent = &events[i]
			break
		}
	}
	if permEvent == nil {
		t.Fatal("no permission_request event from stream")
	}

	harness := core.NewIntegrationTestEnforceHarness()
	harness.EngineHarness.Start()

	if err := harness.EngineHarness.InjectEvent(permEvent); err != nil {
		harness.Close()
		t.Fatalf("inject: %v", err)
	}
	snapshot, err := harness.EngineHarness.WaitPending(5 * time.Second)
	if err != nil {
		harness.Close()
		t.Fatalf("no pending: %v", err)
	}
	return harness, snapshot
}

// TestRawJSONLStreamToSyntheticEnforceDeny validates the full raw JSONL → deny chain.
func TestRawJSONLStreamToSyntheticEnforceDeny(t *testing.T) {
	requestID := "synthetic-jsonl-enforce-deny"
	harness, snapshot := rawJSONLToPendingEnforce(t, requestID)
	defer harness.Close()
	_ = snapshot

	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny})
	if err != nil {
		t.Fatalf("enforce setup: %v", err)
	}

	result := harness.ExecuteRemoteEnforce("执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)
	if result != core.RemoteResolvedDenied {
		t.Errorf("result=%q, want %q", result, core.RemoteResolvedDenied)
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("responder calls=%d, want 1", calls)
	}
	if harness.LastResponderBehavior() != "deny" {
		t.Errorf("behavior=%q, want deny", harness.LastResponderBehavior())
	}
	if harness.LastResponderRequestID() != requestID {
		t.Errorf("responder RequestID=%q, want %q", harness.LastResponderRequestID(), requestID)
	}
	localOK := harness.ExecuteLocalAllow(requestID)
	if localOK {
		t.Error("local after remote deny should fail")
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("total responder calls=%d, want 1", calls)
	}
	t.Logf("Raw JSONL deny: stream→event→pending→bridge→deny responder (calls=1)")
}

// TestRawJSONLStreamToSyntheticEnforceAllowOnce validates the full raw JSONL → allow_once chain.
func TestRawJSONLStreamToSyntheticEnforceAllowOnce(t *testing.T) {
	requestID := "synthetic-jsonl-enforce-allow-once"
	harness, snapshot := rawJSONLToPendingEnforce(t, requestID)
	defer harness.Close()
	_ = snapshot

	allowToken, _, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce})
	if err != nil {
		t.Fatalf("enforce setup: %v", err)
	}

	result := harness.ExecuteRemoteEnforce("执行允许", remoteapproval.ActionAllowOnce, allowToken, requestID)
	if result != core.RemoteResolvedAllowed {
		t.Errorf("result=%q, want %q", result, core.RemoteResolvedAllowed)
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("responder calls=%d, want 1", calls)
	}
	if harness.LastResponderBehavior() != "allow" {
		t.Errorf("behavior=%q, want allow", harness.LastResponderBehavior())
	}
	updatedInput := harness.LastResponderUpdatedInput()
	if updatedInput == nil {
		t.Error("UpdatedInput is nil — must come from pending.ToolInput")
	} else {
		if _, ok := updatedInput["fixture"]; !ok {
			t.Error("UpdatedInput missing fixture key")
		}
	}
	t.Logf("Raw JSONL allow_once: stream→event→pending→bridge→allow responder (calls=1)")
}

// TestRawJSONLStreamLocalWinsBeforeRemoteEnforce validates local-first claim from raw JSONL.
func TestRawJSONLStreamLocalWinsBeforeRemoteEnforce(t *testing.T) {
	requestID := "synthetic-jsonl-local-first"
	harness, _ := rawJSONLToPendingEnforce(t, requestID)
	defer harness.Close()

	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny, enforcecanary.ActionAllowOnce})
	if err != nil {
		t.Fatalf("enforce setup: %v", err)
	}

	localOK := harness.ExecuteLocalAllow(requestID)
	if !localOK {
		t.Fatal("local claim should succeed")
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("local calls=%d, want 1", calls)
	}

	result := harness.ExecuteRemoteEnforce("执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)
	if result == core.RemoteResolvedDenied || result == core.RemoteResolvedAllowed {
		t.Errorf("remote after local should not succeed, got %q", result)
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("total calls=%d, want 1", calls)
	}
	t.Logf("Raw JSONL local-first: stream→pending→local(WIN)→remote(rejected)")
}

// TestRawJSONLStreamRemoteWinsBeforeLocal validates remote-first from raw JSONL.
func TestRawJSONLStreamRemoteWinsBeforeLocal(t *testing.T) {
	requestID := "synthetic-jsonl-remote-first"
	harness, _ := rawJSONLToPendingEnforce(t, requestID)
	defer harness.Close()

	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny})
	if err != nil {
		t.Fatalf("enforce setup: %v", err)
	}

	result := harness.ExecuteRemoteEnforce("执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)
	if result != core.RemoteResolvedDenied {
		t.Errorf("result=%q, want %q", result, core.RemoteResolvedDenied)
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("remote calls=%d, want 1", calls)
	}

	localOK := harness.ExecuteLocalAllow(requestID)
	if localOK {
		t.Error("local after remote should fail")
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("total calls=%d, want 1", calls)
	}
	t.Logf("Raw JSONL remote-first: stream→pending→remote(WIN)→local(rejected)")
}

// TestRawJSONLStreamLocalRemoteRace validates concurrent local/remote from raw JSONL.
func TestRawJSONLStreamLocalRemoteRace(t *testing.T) {
	const rounds = 100
	for i := 0; i < rounds; i++ {
		requestID := fmt.Sprintf("synthetic-race-lr-%d", i)
		func() {
			harness, _ := rawJSONLToPendingEnforce(t, requestID)
			defer harness.Close()

			allowToken, _, _, err := harness.SetupForPermissionRequest(requestID,
				[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce})
			if err != nil {
				t.Errorf("round %d setup: %v", i, err)
				return
			}

			var wg sync.WaitGroup
			startCh := make(chan struct{})
			var remoteResult core.RemoteResolutionResult
			var localSuccess bool

			wg.Add(2)
			go func() { defer wg.Done(); <-startCh; remoteResult = harness.ExecuteRemoteEnforce("执行允许", remoteapproval.ActionAllowOnce, allowToken, requestID) }()
			go func() { defer wg.Done(); <-startCh; localSuccess = harness.ExecuteLocalAllow(requestID) }()
			close(startCh)
			wg.Wait()

			remoteOK := remoteResult == core.RemoteResolvedAllowed
			if !remoteOK && !localSuccess {
				t.Errorf("round %d: neither claimed", i)
			}
			if remoteOK && localSuccess {
				t.Errorf("round %d: both claimed", i)
			}
			if calls := harness.ResponderCallCount(); calls != 1 {
				t.Errorf("round %d: calls=%d, want 1", i, calls)
			}
		}()
	}
	t.Logf("Raw JSONL local/remote race: %d rounds, 1 call each", rounds)
}

// TestRawJSONLStreamAllowDenyRace validates concurrent allow/deny from raw JSONL.
func TestRawJSONLStreamAllowDenyRace(t *testing.T) {
	const rounds = 100
	for i := 0; i < rounds; i++ {
		requestID := fmt.Sprintf("synthetic-race-ad-%d", i)
		func() {
			harness, _ := rawJSONLToPendingEnforce(t, requestID)
			defer harness.Close()

			allowToken, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
				[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce, enforcecanary.ActionDeny})
			if err != nil {
				t.Errorf("round %d setup: %v", i, err)
				return
			}

			var wg sync.WaitGroup
			startCh := make(chan struct{})
			var allowResult, denyResult core.RemoteResolutionResult

			wg.Add(2)
			go func() { defer wg.Done(); <-startCh; allowResult = harness.ExecuteRemoteEnforce("执行允许", remoteapproval.ActionAllowOnce, allowToken, requestID) }()
			go func() { defer wg.Done(); <-startCh; denyResult = harness.ExecuteRemoteEnforce("执行拒绝", remoteapproval.ActionDeny, denyToken, requestID) }()
			close(startCh)
			wg.Wait()

			allowOK := allowResult == core.RemoteResolvedAllowed
			denyOK := denyResult == core.RemoteResolvedDenied
			if allowOK && denyOK {
				t.Errorf("round %d: both allow and deny succeeded", i)
			}
			if !allowOK && !denyOK {
				t.Errorf("round %d: neither succeeded: allow=%q deny=%q", i, allowResult, denyResult)
			}
			if calls := harness.ResponderCallCount(); calls != 1 {
				t.Errorf("round %d: calls=%d, want 1", i, calls)
			}
		}()
	}
	t.Logf("Raw JSONL allow/deny race: %d rounds, 1 call each", rounds)
}

// TestRawJSONLStreamToSyntheticEnforceResponderFailure validates responder failure from raw JSONL.
func TestRawJSONLStreamToSyntheticEnforceResponderFailure(t *testing.T) {
	requestID := "synthetic-jsonl-responder-fail"
	harness, _ := rawJSONLToPendingEnforce(t, requestID)
	defer harness.Close()

	_, denyToken, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionDeny})
	if err != nil {
		t.Fatalf("enforce setup: %v", err)
	}

	harness.SetResponderError(fmt.Errorf("synthetic responder failure"))
	result := harness.ExecuteRemoteEnforce("执行拒绝", remoteapproval.ActionDeny, denyToken, requestID)

	if result != core.RemoteResponderFailed {
		t.Errorf("result=%q, want %q", result, core.RemoteResponderFailed)
	}
	if calls := harness.ResponderCallCount(); calls != 1 {
		t.Errorf("responder calls=%d, want 1", calls)
	}
	t.Logf("Raw JSONL responder failure: stream→pending→bridge→responder_failed")
}

// TestMalformedRawJSONLNoEnforce verifies malformed raw JSONL can't reach Enforce.
func TestMalformedRawJSONLNoEnforce(t *testing.T) {
	malformed := []string{
		`{"type":"control_request","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n", // missing request_id
		`{"type":"control_request","request_id":"","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n", // empty request_id
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","input":{"k":"v"}}}` + "\n", // missing tool_name
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"","input":{"k":"v"}}}` + "\n", // empty tool_name
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":null}}` + "\n", // null input
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":"str"}}` + "\n", // string input
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T"}}` + "\n", // missing input
		`{"type":"control_request","request_id":"r1","request":{"subtype":"wrong","tool_name":"T","input":{"k":"v"}}}` + "\n", // wrong subtype
		`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}` + "\n", // text assistant
		"not json\n", // invalid JSON
	}

	for i, input := range malformed {
		events, _ := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader([]byte(input)))
		for _, evt := range events {
			if evt.Type == "permission_request" {
				t.Errorf("case %d: MALFORMED_PERMISSION_EVENT_CREATED=true: RequestID=%q", i, evt.RequestID)
			}
		}
	}
	t.Logf("Malformed raw JSONL: %d cases, 0 permission events", len(malformed))
}

// TestRawJSONLStreamNoArmPreventsEnforcement validates no-Arm blocks enforcement.
func TestRawJSONLStreamNoArmPreventsEnforcement(t *testing.T) {
	requestID := "synthetic-jsonl-no-arm"
	harness, _ := rawJSONLToPendingEnforce(t, requestID)
	defer harness.Close()

	if harness.ArmExists() {
		t.Error("arm should not exist")
	}
	policyResult := harness.ValidatePolicy(enforcecanary.ActionDeny, requestID)
	if policyResult == "" {
		t.Error("policy should reject without Arm")
	}
	if harness.ResponderCallCount() != 0 {
		t.Error("no responder calls without Arm")
	}
	t.Logf("No-Arm: stream→pending→policy_rejects→calls=0")
}

// TestRawJSONLStreamKillSwitchPreventsEnforcement validates kill switch blocks.
func TestRawJSONLStreamKillSwitchPreventsEnforcement(t *testing.T) {
	requestID := "synthetic-jsonl-kill-switch"
	harness, _ := rawJSONLToPendingEnforce(t, requestID)
	defer harness.Close()

	_, _, _, err := harness.SetupForPermissionRequest(requestID,
		[]enforcecanary.EnforceAction{enforcecanary.ActionAllowOnce})
	if err != nil {
		t.Fatalf("setup: %v", err)
	}

	harness.KillSwitch()
	defer harness.ResetKillSwitch()

	policyResult := harness.ValidatePolicy(enforcecanary.ActionAllowOnce, requestID)
	if policyResult != enforcecanary.ResultKilled {
		t.Errorf("policy result=%q, want %q", policyResult, enforcecanary.ResultKilled)
	}
	if harness.ResponderCallCount() != 0 {
		t.Error("no responder calls with kill switch")
	}
	t.Logf("Kill Switch: stream→pending→arm→kill→policy_rejects→calls=0")
}
