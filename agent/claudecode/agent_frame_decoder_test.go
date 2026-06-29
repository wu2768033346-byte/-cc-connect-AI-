package claudecode

import (
	"strings"
	"testing"
)

func TestDecodeAgentFrameValidPermission(t *testing.T) {
	// Synthetic single-frame JSON — never from real Agent logs
	frame := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"ProtocolLabSyntheticTool","id":"syn-req-001","input":{"fixture":"single-frame-test","seq":1}}]}}`

	raw := decodeAgentFrame(frame)
	if raw == nil {
		t.Fatal("valid frame must decode")
	}

	toolName, input, reqID := extractToolUseFromAssistant(raw)
	if toolName != "ProtocolLabSyntheticTool" {
		t.Errorf("toolName = %q", toolName)
	}
	if reqID != "syn-req-001" {
		t.Errorf("reqID = %q", reqID)
	}
	if input == nil {
		t.Fatal("input must be non-nil")
	}

	evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
	if evt == nil {
		t.Fatal("permission event must be created")
	}
	if evt.Type != "permission_request" {
		t.Errorf("event type = %q", evt.Type)
	}
	if evt.RequestID != "syn-req-001" {
		t.Errorf("event RequestID = %q", evt.RequestID)
	}
	if evt.ToolName != "ProtocolLabSyntheticTool" {
		t.Errorf("event ToolName = %q", evt.ToolName)
	}
}

func TestDecodeAgentFrameInvalidJSON(t *testing.T) {
	if raw := decodeAgentFrame("not json"); raw != nil {
		t.Error("invalid JSON must return nil")
	}
	if raw := decodeAgentFrame(""); raw != nil {
		t.Error("empty must return nil")
	}
	if raw := decodeAgentFrame("null"); raw != nil {
		t.Error("JSON null must return nil (current legacy behavior)")
	}
}

func TestDecodeAgentFrameAskUserQuestionFiltered(t *testing.T) {
	frame := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"AskUserQuestion","id":"aq-001","input":{"question":"test"}}]}}`
	raw := decodeAgentFrame(frame)
	toolName, input, reqID := extractToolUseFromAssistant(raw)
	evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
	if evt != nil {
		t.Error("AskUserQuestion must not create permission event")
	}
}

func TestDecodeAgentFrameNonPermissionEvents(t *testing.T) {
	tests := []struct {
		name  string
		frame string
	}{
		{"text assistant", `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`},
		{"system event", `{"type":"system","session_id":"s1"}`},
		{"unknown event", `{"type":"unknown_event","data":"x"}`},
		{"empty object", `{}`},
		{"JSON array", `[1,2,3]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := decodeAgentFrame(tt.frame)
			toolName, input, reqID := extractToolUseFromAssistant(raw)
			evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
			if evt != nil {
				t.Errorf("non-permission frame must not create permission event: %s", tt.name)
			}
		})
	}
}

func TestDecodeAgentFrameMissingFields(t *testing.T) {
	noID := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T1","input":{"k":"v"}}]}}`
	raw := decodeAgentFrame(noID)
	toolName, input, reqID := extractToolUseFromAssistant(raw)
	evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
	if evt != nil {
		t.Error("missing request ID must not create permission event")
	}

	noName := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"r1","input":{"k":"v"}}]}}`
	raw2 := decodeAgentFrame(noName)
	toolName2, input2, reqID2 := extractToolUseFromAssistant(raw2)
	evt2 := adaptToolUseToPermissionEvent(raw2, reqID2, toolName2, input2)
	if evt2 != nil {
		t.Error("missing tool name must not create permission event")
	}
}

func TestAdaptToolUseToPermissionEventNilSafety(t *testing.T) {
	if evt := adaptToolUseToPermissionEvent(nil, "r", "t", nil); evt != nil {
		t.Error("nil raw must not create event")
	}
}

func TestExtractToolUseFromItem(t *testing.T) {
	item := map[string]any{"name": "Bash", "id": "req-1", "input": map[string]any{"cmd": "ls"}}
	name, input, id := extractToolUseFromItem(item)
	if name != "Bash" || id != "req-1" || input == nil {
		t.Errorf("extract failed: name=%q id=%q", name, id)
	}
}

func TestConcurrentDecodeAndAdapt(t *testing.T) {
	frame := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"a":1}}]}}`
	done := make(chan bool, 100)
	for i := 0; i < 100; i++ {
		go func() {
			raw := decodeAgentFrame(frame)
			toolName, input, reqID := extractToolUseFromAssistant(raw)
			adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
			done <- true
		}()
	}
	for i := 0; i < 100; i++ {
		select {
		case <-done:
		}
	}
}

func TestFuzzSeedSafety(t *testing.T) {
	seeds := []string{
		"", "null", "[]", "{}", "42", `"string"`,
		`{"type":"assistant"}`, `{"type":"assistant","message":null}`,
		`{"type":"assistant","message":{"content":"notarray"}}`,
		`not json at all`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r","input":null}]}}`,
	}
	for _, s := range seeds {
		raw := decodeAgentFrame(s)
		toolName, input, reqID := extractToolUseFromAssistant(raw)
		adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
		// Must not panic
	}
	if t.Failed() {
		// collect failure info
	}
	_ = strings.Contains("", "") // keep import
}
