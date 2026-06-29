//go:build integrationtest

package claudecode

import (
	"fmt"

	"github.com/chenhg5/cc-connect/core"
)

// IntegrationTestDecodeAndAdaptPermissionFrame runs the full production
// decoder→discriminator→adapter chain on a single synthetic JSONL line.
//
// Internally calls (in order):
//   - decodeAgentFrame        — production JSONL decoder
//   - extractToolUseFromAssistant — production tool_use discriminator
//   - adaptToolUseToPermissionEvent — production wire→core.Event adapter
//
// Returns the adapter-produced *core.Event (never reconstructed).
// Returns nil if the line does not contain a valid permission-requesting
// tool_use frame (missing fields, non-tool_use content, or invalid JSON).
//
// This function is ONLY compiled with -tags=integrationtest and is invisible
// in normal builds and production binaries.
func IntegrationTestDecodeAndAdaptPermissionFrame(line string) (*core.Event, error) {
	raw := decodeAgentFrame(line)
	if raw == nil {
		return nil, fmt.Errorf("decodeAgentFrame: not valid JSON or empty line")
	}

	toolName, input, reqID := extractToolUseFromAssistant(raw)
	if reqID == "" || toolName == "" {
		return nil, fmt.Errorf(
			"extractToolUseFromAssistant: missing required fields (reqID=%q, toolName=%q)",
			reqID, toolName)
	}

	evt := adaptToolUseToPermissionEvent(raw, reqID, toolName, input)
	if evt == nil {
		return nil, fmt.Errorf(
			"adaptToolUseToPermissionEvent: returned nil (toolName=%q, AskUserQuestion or nil raw)",
			toolName)
	}

	return evt, nil
}
