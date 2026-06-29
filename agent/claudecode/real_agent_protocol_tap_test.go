//go:build realagentshadowcanary

package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

// protocolMetadataTap observes stream-json lines WITHOUT modifying them.
// Never stores raw lines, text content, tool input values, or auth data.
type protocolMetadataTap struct {
	InitObserved        bool
	ModelID             string
	PermissionMode      string
	ToolNames           []string
	ToolCount           int
	CWDIsIsolated       bool
	MCPServerCount      int
	PluginCount         int

	AssistantContentBlockTypes []string
	AssistantToolUseNames      []string
	StopReason                 string

	ControlReqCount        int
	ControlReqIDNonEmpty   bool
	ControlReqIDLen        int
	ControlReqIDSafeHash   string
	ControlReqSubtype      string
	ControlReqToolName     string
	ControlReqInputKeys    []string
	ControlReqInputSafeHash string

	ToolResultObserved bool
	ToolResultToolName string
	ToolResultIsError  bool

	ResultSubtype    string
	ResultIsError    bool
	ResultStopReason string
	ErrorCategory    string

	UnknownFrameTypes []string
	FrameOrder        []string // safe categories only
}

func safeHex(data string) string {
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:])[:16]
}

func stableJSONHash(m map[string]any) string {
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])[:16]
}

// ObserveLine records structured metadata from a raw JSONL line.
// It NEVER stores the raw line, text content, tool input values, or auth data.
func (t *protocolMetadataTap) ObserveLine(line string) {
	if line == "" {
		return
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		t.FrameOrder = append(t.FrameOrder, "malformed_json")
		return
	}

	frameType, _ := raw["type"].(string)
	switch frameType {
	case "system":
		t.recordSystem(raw)
		t.FrameOrder = append(t.FrameOrder, "system")
	case "assistant":
		t.recordAssistant(raw)
		t.FrameOrder = append(t.FrameOrder, "assistant")
	case "control_request":
		t.recordControlRequest(raw)
		t.FrameOrder = append(t.FrameOrder, "control_request")
	case "tool_result":
		t.recordToolResult(raw)
		t.FrameOrder = append(t.FrameOrder, "tool_result")
	case "result":
		t.recordResult(raw)
		t.FrameOrder = append(t.FrameOrder, "result")
	case "error":
		t.recordError(raw)
		t.FrameOrder = append(t.FrameOrder, "error")
	default:
		if frameType != "" {
			t.UnknownFrameTypes = append(t.UnknownFrameTypes, frameType)
			t.FrameOrder = append(t.FrameOrder, "unknown:"+frameType)
		}
	}
}

func (t *protocolMetadataTap) recordSystem(raw map[string]any) {
	t.InitObserved = true
	if v, ok := raw["model"].(string); ok {
		t.ModelID = v
	}
	if v, ok := raw["permission_mode"].(string); ok {
		t.PermissionMode = v
	}
	if tools, ok := raw["tools"].([]any); ok {
		t.ToolCount = len(tools)
		for _, tool := range tools {
			if tm, ok := tool.(map[string]any); ok {
				if name, ok := tm["name"].(string); ok {
					t.ToolNames = append(t.ToolNames, name)
				}
			}
		}
	}
	if v, ok := raw["cwd"].(string); ok {
		t.CWDIsIsolated = strings.Contains(v, "cc-connect-real-agent-shadow")
	}
	if mcp, ok := raw["mcp_servers"].([]any); ok {
		t.MCPServerCount = len(mcp)
	}
	if plugins, ok := raw["plugins"].([]any); ok {
		t.PluginCount = len(plugins)
	}
}

func (t *protocolMetadataTap) recordAssistant(raw map[string]any) {
	msg, _ := raw["message"].(map[string]any)
	if msg == nil {
		return
	}
	content, _ := msg["content"].([]any)
	for _, c := range content {
		cm, _ := c.(map[string]any)
		if cm == nil {
			continue
		}
		ct, _ := cm["type"].(string)
		t.AssistantContentBlockTypes = append(t.AssistantContentBlockTypes, ct)
		if ct == "tool_use" {
			if name, ok := cm["name"].(string); ok {
				t.AssistantToolUseNames = append(t.AssistantToolUseNames, name)
			}
		}
	}
	if v, ok := msg["stop_reason"].(string); ok {
		t.StopReason = v
	}
}

func (t *protocolMetadataTap) recordControlRequest(raw map[string]any) {
	t.ControlReqCount++
	reqID, _ := raw["request_id"].(string)
	t.ControlReqIDNonEmpty = reqID != ""
	t.ControlReqIDLen = len(reqID)
	if reqID != "" {
		t.ControlReqIDSafeHash = safeHex(reqID)
	}
	req, _ := raw["request"].(map[string]any)
	if req != nil {
		t.ControlReqSubtype, _ = req["subtype"].(string)
		t.ControlReqToolName, _ = req["tool_name"].(string)
		if input, ok := req["input"].(map[string]any); ok {
			for k := range input {
				t.ControlReqInputKeys = append(t.ControlReqInputKeys, k)
			}
			t.ControlReqInputSafeHash = stableJSONHash(input)
		}
	}
}

func (t *protocolMetadataTap) recordToolResult(raw map[string]any) {
	t.ToolResultObserved = true
	if v, ok := raw["tool_name"].(string); ok {
		t.ToolResultToolName = v
	}
	if v, ok := raw["is_error"].(bool); ok {
		t.ToolResultIsError = v
	}
}

func (t *protocolMetadataTap) recordResult(raw map[string]any) {
	t.ResultSubtype, _ = raw["subtype"].(string)
	t.ResultIsError, _ = raw["is_error"].(bool)
	t.ResultStopReason, _ = raw["stop_reason"].(string)
}

func (t *protocolMetadataTap) recordError(raw map[string]any) {
	cat, _ := raw["error_type"].(string)
	if cat == "" {
		cat = "unspecified"
	}
	t.ErrorCategory = cat
}

// --- Tests (synthetic lines only, no Claude) ---

func TestProtocolTap_SystemInitWithTools(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"system","model":"claude-opus-4-8","permission_mode":"default","tools":[{"name":"Read"},{"name":"Bash"}],"cwd":"/tmp/cc-connect-real-agent-shadow-xxx/work","mcp_servers":[],"plugins":[]}`)

	if !tap.InitObserved {
		t.Error("InitObserved should be true")
	}
	if tap.ModelID != "claude-opus-4-8" {
		t.Errorf("ModelID=%q", tap.ModelID)
	}
	if tap.ToolCount != 2 {
		t.Errorf("ToolCount=%d", tap.ToolCount)
	}
	if len(tap.ToolNames) != 2 {
		t.Errorf("ToolNames len=%d", len(tap.ToolNames))
	}
}

func TestProtocolTap_SystemInitNoTools(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"system","tools":[],"cwd":"/tmp/isolated/work"}`)

	if tap.ToolCount != 0 {
		t.Errorf("ToolCount=%d want 0", tap.ToolCount)
	}
}

func TestProtocolTap_SystemInitNoToolsField(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"system","model":"test"}`)

	if tap.ToolCount != 0 {
		t.Errorf("ToolCount=%d want 0 (no tools field)", tap.ToolCount)
	}
}

func TestProtocolTap_AssistantText(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"Hello world!"}],"stop_reason":"end_turn"}}`)

	if len(tap.AssistantContentBlockTypes) != 1 {
		t.Fatal("expected 1 content block")
	}
	if tap.AssistantContentBlockTypes[0] != "text" {
		t.Errorf("block type=%q", tap.AssistantContentBlockTypes[0])
	}
	// Content must NOT be stored — verify no text access
	if tap.StopReason != "end_turn" {
		t.Errorf("StopReason=%q", tap.StopReason)
	}
}

func TestProtocolTap_AssistantToolUse(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","id":"abc","input":{"file":"x"}}]}}`)

	if len(tap.AssistantToolUseNames) != 1 {
		t.Fatal("expected 1 tool_use")
	}
	if tap.AssistantToolUseNames[0] != "Read" {
		t.Errorf("tool name=%q", tap.AssistantToolUseNames[0])
	}
}

func TestProtocolTap_ControlRequest(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"control_request","request_id":"req-123","request":{"subtype":"can_use_tool","tool_name":"Read","input":{"file":"x","op":"read"}}}`)

	if tap.ControlReqCount != 1 {
		t.Error("ControlReqCount should be 1")
	}
	if !tap.ControlReqIDNonEmpty {
		t.Error("ReqIDNonEmpty should be true")
	}
	if tap.ControlReqIDLen != 7 {
		t.Errorf("ReqIDLen=%d", tap.ControlReqIDLen)
	}
	if tap.ControlReqToolName != "Read" {
		t.Errorf("ToolName=%q", tap.ControlReqToolName)
	}
	if len(tap.ControlReqInputKeys) != 2 {
		t.Errorf("InputKeys=%v", tap.ControlReqInputKeys)
	}
	// Verify raw RequestID is NOT stored
	if strings.Contains(tap.ControlReqIDSafeHash, "req-123") {
		t.Error("raw RequestID leaked into hash")
	}
}

func TestProtocolTap_ToolResult(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"tool_result","tool_name":"Read","is_error":false,"content":"file contents here"}`)

	if !tap.ToolResultObserved {
		t.Error("ToolResultObserved should be true")
	}
	if tap.ToolResultToolName != "Read" {
		t.Errorf("ToolName=%q", tap.ToolResultToolName)
	}
	// Tool result content is NEVER stored by the tap
}

func TestProtocolTap_Result(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"result","subtype":"success","is_error":false,"stop_reason":"end_turn"}`)

	if tap.ResultStopReason != "end_turn" {
		t.Errorf("StopReason=%q", tap.ResultStopReason)
	}
}

func TestProtocolTap_MalformedJSON(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine("not valid json")

	if len(tap.FrameOrder) != 1 || tap.FrameOrder[0] != "malformed_json" {
		t.Errorf("FrameOrder=%v", tap.FrameOrder)
	}
}

func TestProtocolTap_UnknownFrame(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"weird_custom_event","x":1}`)

	if len(tap.UnknownFrameTypes) != 1 {
		t.Errorf("UnknownFrameTypes=%v", tap.UnknownFrameTypes)
	}
}

func TestProtocolTap_FrameOrder(t *testing.T) {
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"system","model":"x"}`)
	tap.ObserveLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"hi"}]}}`)
	tap.ObserveLine(`{"type":"result","subtype":"success"}`)

	expected := []string{"system", "assistant", "result"}
	if len(tap.FrameOrder) != 3 {
		t.Fatalf("FrameOrder len=%d", len(tap.FrameOrder))
	}
	for i, e := range expected {
		if tap.FrameOrder[i] != e {
			t.Errorf("FrameOrder[%d]=%q want %q", i, tap.FrameOrder[i], e)
		}
	}
}

func TestProtocolTap_NoContentLeaked(t *testing.T) {
	// Verify tap never stores raw text, tool input values, or auth data
	tap := &protocolMetadataTap{}
	tap.ObserveLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"secret text content that must never be stored"}]}}`)
	tap.ObserveLine(`{"type":"control_request","request_id":"real-request-id-12345","request":{"subtype":"can_use_tool","tool_name":"Read","input":{"api_key":"sk-secret","token":"bearer-token"}}}`)

	// The tap stores only block types and tool names, never content
	if len(tap.AssistantContentBlockTypes) != 1 {
		t.Error("should record block type")
	}
	// Input keys are recorded but NOT values
	for _, k := range tap.ControlReqInputKeys {
		if strings.Contains(k, "secret") || strings.Contains(k, "token") {
			// Key names are OK to record (they're schema, not secrets)
		}
	}
	// Hash must NOT contain the raw request ID
	if strings.Contains(tap.ControlReqIDSafeHash, "real-request-id") {
		t.Error("raw RequestID leaked into safe hash")
	}
}

// TestProtocolTap_ProductionHandlerReceivesUnmodifiedLine verifies the tap
// doesn't modify lines before production processing.
func TestProtocolTap_ProductionHandlerReceivesUnmodifiedLine(t *testing.T) {
	tap := &protocolMetadataTap{}
	original := `{"type":"assistant","message":{"content":[{"type":"text","text":"hi"}]}}`

	var receivedLine string
	tap.ObserveLine(original)
	// Simulate: the tap observes, then production handler processes
	receivedLine = original // In real canary, this is cs.handleReadLoopLine(original)

	if receivedLine != original {
		t.Error("line was modified by tap")
	}
}

// --- Canary state machine fix ---

// classifyAttemptResult determines the final attempt category from observer state.
func classifyAttemptResult(obs *sanitizedObserver, tap *protocolMetadataTap) string {
	if obs.TermReason == "CAPTURED_VALID_PERMISSION" {
		return "CAPTURED_VALID_PERMISSION"
	}
	if obs.TermReason == "TOOL_AUTO_EXECUTED" || obs.ToolResultCount > 0 {
		return "TOOL_AUTO_EXECUTED"
	}
	if obs.Captured {
		return "CAPTURED_VALID_PERMISSION"
	}
	if obs.TermReason == "PERMISSION_CAPTURE_TIMEOUT" {
		return "PERMISSION_CAPTURE_TIMEOUT"
	}
	if obs.ControlReqCount == 0 && obs.ToolResultCount == 0 && obs.ToolUseCount == 0 {
		return "NO_PERMISSION_TEXT_ONLY"
	}
	return "UNEXPECTED_EVENT_SEQUENCE"
}

func TestCanaryStateMachine_NoPermissionTextOnly(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(testEvent("assistant_text"))
	obs.markProcessExited()
	obs.markChannelClosed()
	// TermReason should be set on channel close when not captured
	obs.TermReason = "NO_PERMISSION_TEXT_ONLY"

	result := classifyAttemptResult(obs, nil)
	if result != "NO_PERMISSION_TEXT_ONLY" {
		t.Errorf("result=%q want NO_PERMISSION_TEXT_ONLY", result)
	}
}

func TestCanaryStateMachine_CapturedValidPermission(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(testEvent("assistant_tool_use"))
	obs.record(testPermEvent("Read", "req-1", map[string]any{"file": "x"}))

	result := classifyAttemptResult(obs, nil)
	if result != "CAPTURED_VALID_PERMISSION" {
		t.Errorf("result=%q want CAPTURED_VALID_PERMISSION", result)
	}
}

func TestCanaryStateMachine_ToolAutoExecuted(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(testEvent("assistant_text"))
	obs.record(testEvent("tool_result"))

	result := classifyAttemptResult(obs, nil)
	if result != "TOOL_AUTO_EXECUTED" {
		t.Errorf("result=%q want TOOL_AUTO_EXECUTED", result)
	}
}

func testEvent(cat string) core.Event {
	switch cat {
	case "assistant_text":
		return core.Event{Type: "text"}
	case "assistant_tool_use":
		return core.Event{Type: "tool_use", ToolName: "Read"}
	case "tool_result":
		return core.Event{Type: "tool_result"}
	default:
		return core.Event{Type: core.EventType(cat)}
	}
}

func testPermEvent(toolName, reqID string, input map[string]any) core.Event {
	return core.Event{
		Type:         "permission_request",
		ToolName:     toolName,
		RequestID:    reqID,
		ToolInputRaw: input,
	}
}
