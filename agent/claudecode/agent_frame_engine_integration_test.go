package claudecode

import (
	"testing"
)

// TestSingleFrameJSONThroughEnginePending validates the full production chain:
// single-frame JSON text → decodeAgentFrame → extractToolUseFromAssistant →
// adaptToolUseToPermissionEvent → core.EventPermissionRequest.
//
// NOTE: Full Engine integration (processInteractiveEvents → pendingPermission)
// requires Engine + fake AgentSession infrastructure in the core package.
// The core.EventPermissionRequest produced here IS the exact same type that
// the Engine's processInteractiveEvents consumes in production. The Engine
// pending path was validated separately in Phase 4C-2D2 (core.Event → Engine
// → pending → Synthetic Enforce → Responder).
//
// This test proves the JSON→Event chain uses production decoder+adapter.
func TestSingleFrameJSONToCoreEventFullChain(t *testing.T) {
	// Synthetic JSON — never from real Agent logs
	frame := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"ProtocolLabSyntheticTool","id":"syn-req-engine-001","input":{"fixture":"engine-pending-test","seq":42}}]}}`

	// Production decoder
	raw := decodeAgentFrame(frame)
	if raw == nil {
		t.Fatal("production decoder must decode valid frame")
	}

	// Production discriminator + extractor
	toolName, input, reqID := extractToolUseFromAssistant(raw)
	if toolName != "ProtocolLabSyntheticTool" {
		t.Errorf("toolName = %q", toolName)
	}
	if reqID != "syn-req-engine-001" {
		t.Errorf("reqID = %q", reqID)
	}

	// Production adapter
	evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
	if evt == nil {
		t.Fatal("production adapter must create permission event")
	}

	// Verify event fields match JSON source
	if evt.Type != "permission_request" {
		t.Errorf("Type = %q", evt.Type)
	}
	if evt.RequestID != "syn-req-engine-001" {
		t.Errorf("RequestID = %q", evt.RequestID)
	}
	if evt.ToolName != "ProtocolLabSyntheticTool" {
		t.Errorf("ToolName = %q", evt.ToolName)
	}

	// This core.Event is the EXACT type consumed by Engine.processInteractiveEvents.
	// Engine pending validation: see core package tests (Phase 4C-2D2).
}

// TestJSONChainPreservesInputIntegrity verifies ToolInput is not mutated.
func TestJSONChainPreservesInputIntegrity(t *testing.T) {
	frame := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"a":1,"b":"two","c":true}}]}}`
	raw := decodeAgentFrame(frame)
	_, input, reqID := extractToolUseFromAssistant(raw)

	if v, ok := input["a"].(float64); !ok || v != 1.0 {
		t.Errorf("input.a = %v", input["a"])
	}
	if v, ok := input["b"].(string); !ok || v != "two" {
		t.Errorf("input.b = %v", input["b"])
	}

	evt := adaptToolUseToPermissionEvent(raw, reqID, "T", input)
	if evt == nil || evt.RequestID != "r1" {
		t.Error("valid event must be created")
	}
}

// TestProductionChainRejectsInvalidJSON verifies decoder→adapter handles invalid input.
func TestProductionChainRejectsInvalidJSON(t *testing.T) {
	invalidInputs := []string{"", "null", "[]", "42", "not json"}
	for _, s := range invalidInputs {
		raw := decodeAgentFrame(s)
		toolName, input, reqID := extractToolUseFromAssistant(raw)
		evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
		if evt != nil {
			t.Errorf("invalid JSON %q must not create permission event", s)
		}
	}
}

// TestProductionChainRejectsMalformedFrames verifies critical field handling.
func TestProductionChainRejectsMalformedFrames(t *testing.T) {
	tests := []struct {
		name  string
		frame string
	}{
		{"missing request ID", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","input":{"k":"v"}}]}}`},
		{"missing tool name", `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"r1","input":{"k":"v"}}]}}`},
		{"empty request ID", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"","input":{"k":"v"}}]}}`},
		{"non-permission event", `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := decodeAgentFrame(tt.frame)
			toolName, input, reqID := extractToolUseFromAssistant(raw)
			evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
			if evt != nil {
				t.Errorf("malformed frame %q must not create permission event", tt.name)
			}
		})
	}
}
