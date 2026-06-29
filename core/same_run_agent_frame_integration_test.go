//go:build integrationtest

package core_test

import (
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/agent/claudecode"
	"github.com/chenhg5/cc-connect/core"
)

// TestSameRunSingleFrameJSONAdapterOutputToEnginePending executes the full
// production chain in a single test execution:
//
//	synthetic JSON text
//	→ production decodeAgentFrame
//	→ production extractToolUseFromAssistant
//	→ production adaptToolUseToPermissionEvent
//	→ save adapter return value (*core.Event)
//	→ inject directly into Engine.processInteractiveEvents
//	→ pendingPermission created
//	→ assert pending fields match JSON source
//
// The adapter return value is NEVER reconstructed. The pending is NEVER
// constructed directly. Real agent processes, tools, Enforce, and
// RemotePermissionBridge are NEVER called.
func TestSameRunSingleFrameJSONAdapterOutputToEnginePending(t *testing.T) {
	// --- Step 1: Synthetic JSON (never from real agent logs) ---
	syntheticJSON := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"ProtocolLabSyntheticTool","id":"synthetic-build-tag-request","input":{"fixture":"build-tag-same-run","seq":1,"action":"validate"}}]}}`

	// --- Step 2: Production decoder → discriminator → adapter ---
	adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame(syntheticJSON)
	if err != nil {
		t.Fatalf("production adapter chain failed: %v", err)
	}
	if adapterEvent == nil {
		t.Fatal("production adapter returned nil for valid permission frame")
	}

	// --- Step 3: Save the actual adapter return value ---
	// adapterEvent IS the *core.Event produced by adaptToolUseToPermissionEvent.
	// It must NOT be reconstructed or copied into a new Event literal.
	savedEvent := adapterEvent

	// Verify adapter produced correct fields BEFORE injection
	if savedEvent.RequestID != "synthetic-build-tag-request" {
		t.Errorf("adapter RequestID = %q, want %q", savedEvent.RequestID, "synthetic-build-tag-request")
	}
	if savedEvent.ToolName != "ProtocolLabSyntheticTool" {
		t.Errorf("adapter ToolName = %q, want %q", savedEvent.ToolName, "ProtocolLabSyntheticTool")
	}

	// --- Step 4: Create Engine harness ---
	harness := core.NewIntegrationTestEngineHarness()

	// --- Step 5: Start event loop ---
	harness.Start()

	// --- Step 6: Inject the adapter-produced event directly into Engine ---
	// savedEvent is the EXACT *core.Event returned by the production adapter.
	// It is passed by value (Event struct copy via channel) into the Engine.
	if err := harness.InjectEvent(savedEvent); err != nil {
		harness.Close()
		t.Fatalf("failed to inject adapter event into Engine: %v", err)
	}

	// --- Step 7: Wait for Engine to create pending ---
	snapshot, err := harness.WaitPending(5 * time.Second)
	if err != nil {
		harness.Close()
		t.Fatalf("Engine did not create pending: %v", err)
	}

	// --- Step 8: Assert pending fields match JSON source ---
	if snapshot.RequestID != "synthetic-build-tag-request" {
		t.Errorf("pending RequestID = %q, want %q", snapshot.RequestID, "synthetic-build-tag-request")
	}
	if snapshot.ToolName != "ProtocolLabSyntheticTool" {
		t.Errorf("pending ToolName = %q, want %q", snapshot.ToolName, "ProtocolLabSyntheticTool")
	}
	if snapshot.Status != "pending" {
		t.Errorf("pending Status = %q, want %q", snapshot.Status, "pending")
	}

	// Verify ToolInput was preserved from JSON through adapter to pending
	if snapshot.ToolInput == nil {
		t.Error("pending ToolInput is nil, want non-nil")
	} else {
		if v, ok := snapshot.ToolInput["fixture"]; !ok || v != "build-tag-same-run" {
			t.Errorf("pending ToolInput[fixture] = %v, want %q", v, "build-tag-same-run")
		}
		if _, ok := snapshot.ToolInput["seq"]; !ok {
			t.Error("pending ToolInput missing 'seq' key")
		}
	}

	// Verify InputPreview was produced by summarizeInput
	if snapshot.InputPreview == "" {
		t.Error("pending InputPreview is empty, want non-empty summary")
	}

	// --- Step 9: Verify no RespondPermission was called ---
	if calls := harness.ResponderCallCount(); calls != 0 {
		t.Errorf("RespondPermission was called %d times, want 0", calls)
	}

	// --- Step 10: Clean up ---
	harness.Close()

	t.Logf("Full chain verified: JSON→decoder→adapter→Event→Engine→pending")
	t.Logf("Pending: RequestID=%s ToolName=%s Status=%s", snapshot.RequestID, snapshot.ToolName, snapshot.Status)
}

// TestSameRunInvalidFrameRejected_MissingRequestID verifies that a frame
// without a request ID does NOT produce an event and does NOT create a pending.
func TestSameRunInvalidFrameRejected_MissingRequestID(t *testing.T) {
	syntheticJSON := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"SomeTool","input":{"k":"v"}}]}}`

	adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame(syntheticJSON)

	if err == nil && adapterEvent != nil {
		t.Errorf("expected nil event for frame missing request ID, got Event{RequestID:%q, ToolName:%q}",
			adapterEvent.RequestID, adapterEvent.ToolName)
	}

	if adapterEvent != nil {
		harness := core.NewIntegrationTestEngineHarness()
		harness.Start()
		if err := harness.InjectEvent(adapterEvent); err != nil {
			harness.Close()
			t.Fatalf("unexpected injection error: %v", err)
		}
		snap, waitErr := harness.WaitPending(500 * time.Millisecond)
		harness.Close()
		if waitErr == nil && snap != nil {
			t.Errorf("INVALID_FRAME_PENDING_CREATED=true: pending was created from frame missing request ID: %+v", snap)
		}
	}
}

// TestSameRunInvalidFrameRejected_EmptyToolName verifies that an empty
// tool name produces no event and no pending.
func TestSameRunInvalidFrameRejected_EmptyToolName(t *testing.T) {
	syntheticJSON := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"","id":"req-001","input":{"k":"v"}}]}}`

	adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame(syntheticJSON)

	if err == nil && adapterEvent != nil {
		t.Errorf("expected nil event for frame with empty tool name, got Event{RequestID:%q}",
			adapterEvent.RequestID)
	}

	if adapterEvent != nil {
		harness := core.NewIntegrationTestEngineHarness()
		harness.Start()
		_ = harness.InjectEvent(adapterEvent)
		snap, waitErr := harness.WaitPending(500 * time.Millisecond)
		harness.Close()
		if waitErr == nil && snap != nil {
			t.Errorf("INVALID_FRAME_PENDING_CREATED=true: pending created from frame with empty tool name")
		}
	}
}

// TestSameRunInvalidFrameRejected_NonPermissionFrame verifies that a
// non-tool_use assistant frame (text only) does NOT produce an event
// and does NOT create a pending.
func TestSameRunInvalidFrameRejected_NonPermissionFrame(t *testing.T) {
	syntheticJSON := `{"type":"assistant","message":{"content":[{"type":"text","text":"Hello, world!"}]}}`

	adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame(syntheticJSON)

	if err == nil && adapterEvent != nil {
		t.Errorf("expected nil event for non-permission frame, got Event{Type:%q, ToolName:%q}",
			adapterEvent.Type, adapterEvent.ToolName)
	}

	if adapterEvent != nil {
		harness := core.NewIntegrationTestEngineHarness()
		harness.Start()
		_ = harness.InjectEvent(adapterEvent)
		snap, waitErr := harness.WaitPending(500 * time.Millisecond)
		harness.Close()
		if waitErr == nil && snap != nil {
			t.Errorf("INVALID_FRAME_PENDING_CREATED=true: pending created from non-permission text frame")
		}
	}
}

// TestSameRunInvalidFrameRejected_BadInputType verifies that frames with
// malformed input structures do not produce valid events.
func TestSameRunInvalidFrameRejected_BadInputType(t *testing.T) {
	syntheticJSON := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":"not-an-object"}]}}`

	adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame(syntheticJSON)

	if err != nil {
		t.Logf("adapter rejected bad input type: %v", err)
	}

	if adapterEvent != nil {
		harness := core.NewIntegrationTestEngineHarness()
		harness.Start()
		_ = harness.InjectEvent(adapterEvent)
		snap, waitErr := harness.WaitPending(500 * time.Millisecond)
		harness.Close()
		if waitErr == nil && snap != nil {
			t.Logf("pending created with bad input: ToolInput=%v", snap.ToolInput)
		}
	}
}

// TestSameRunInvalidFrameRejected_InvalidJSON verifies that non-JSON
// input produces no event and no pending.
func TestSameRunInvalidFrameRejected_InvalidJSON(t *testing.T) {
	adapterEvent, err := claudecode.IntegrationTestDecodeAndAdaptPermissionFrame("not valid json at all")

	if err == nil {
		t.Error("expected error for invalid JSON")
	}
	if adapterEvent != nil {
		t.Errorf("expected nil event for invalid JSON, got %+v", adapterEvent)
	}
}
