package claudecode

import (
	"encoding/json"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

// decodeAgentFrame unmarshals a single JSONL frame into a raw wire event map.
// Returns nil on non-JSON or empty input.  This is the exact production
// JSON decoder, extracted from session.go:535 so it can be tested offline.
func decodeAgentFrame(line string) map[string]any {
	if line == "" {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return nil
	}
	return raw
}

// adaptToolUseToPermissionEvent converts a raw tool_use wire event into a
// core.EventPermissionRequest.  This is the extracted production adapter —
// same logic as session.go:824-830 (tool_use handler).
// Returns nil if the raw map is not a tool_use event or is AskUserQuestion.
func adaptToolUseToPermissionEvent(raw map[string]any, requestID, toolName string, input map[string]any) *core.Event {
	if raw == nil || requestID == "" || toolName == "" {
		return nil
	}
	if toolName == "AskUserQuestion" {
		return nil
	}
	inputSummary := summarizeInput(toolName, input)
	return &core.Event{
		Type:         core.EventPermissionRequest,
		RequestID:    requestID,
		ToolName:     toolName,
		ToolInput:    inputSummary,
		ToolInputRaw: input,
	}
}

// extractToolUseFromAssistant extracts the first tool_use item from an assistant
// wire frame's message content array.  Returns (toolName, input, requestID).
func extractToolUseFromAssistant(raw map[string]any) (string, map[string]any, string) {
	msg, ok := raw["message"].(map[string]any)
	if !ok {
		return "", nil, ""
	}
	content, ok := msg["content"].([]any)
	if !ok {
		return "", nil, ""
	}
	for _, item := range content {
		itemMap, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if itemMap["type"] == "tool_use" {
			toolName, _ := itemMap["name"].(string)
			input, _ := itemMap["input"].(map[string]any)
			reqID, _ := itemMap["id"].(string)
			return toolName, input, reqID
		}
	}
	return "", nil, ""
}

// extractRequestIDFromControlRequest extracts the request_id from a
// control_request wire frame (used for permission).
func extractRequestIDFromControlRequest(raw map[string]any) string {
	reqID, _ := raw["request_id"].(string)
	return reqID
}

// extractToolUseFromItem extracts (toolName, input, id) from a single content
// item that is known to be type "tool_use".  Used by the production assistant
// handler and by tests.
func extractToolUseFromItem(item map[string]any) (string, map[string]any, string) {
	toolName, _ := item["name"].(string)
	input, _ := item["input"].(map[string]any)
	reqID, _ := item["id"].(string)
	return toolName, input, reqID
}

// isValidControlPermissionRequest validates the fields extracted from a
// control_request wire frame with subtype "can_use_tool".
//
// Returns false if:
//   - requestID is empty, whitespace-only, or not a non-empty string
//   - toolName is empty, whitespace-only, or not a non-empty string
//   - input is nil (missing, null, or non-object)
//
// Returns true only for well-formed permission requests.  This runs BEFORE
// hooks, auto-approve, and EventPermissionRequest construction.
func isValidControlPermissionRequest(requestID, toolName string, input map[string]any) bool {
	if strings.TrimSpace(requestID) == "" {
		return false
	}
	if strings.TrimSpace(toolName) == "" {
		return false
	}
	if input == nil {
		return false
	}
	return true
}
