//go:build realagentshadowcanary

package claudecode

import (
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

// sanitizedEventType returns the sanitized category for a core.Event.
// Never returns content, RequestID, ToolInput, or auth values.
func sanitizedEventType(evt core.Event) string {
	switch evt.Type {
	case core.EventText:
		return "assistant_text"
	case core.EventThinking:
		return "assistant_thinking"
	case core.EventToolUse:
		return "assistant_tool_use"
	case core.EventPermissionRequest:
		return "control_request"
	case core.EventToolResult:
		return "tool_result"
	case core.EventResult:
		return "result"
	case core.EventError:
		return "error"
	default:
		return "unknown:" + string(evt.Type)
	}
}

// sanitizedObserver records only event type categories, never content.
type sanitizedObserver struct {
	Sequence       []string
	ControlReqCount int
	ToolUseCount   int
	ToolResultCount int
	UnknownCount   int
	FirstBusiness  string
	ProcessExited  bool
	ChannelClosed  bool
	Captured       bool
	ToolName        string
	ReqIDNonEmpty  bool
	ReqIDLen       int
	ReqIDSafeHash  string
	InputKeys      []string
	InputSafeHash  string
	TermReason     string
}

func (o *sanitizedObserver) record(evt core.Event) {
	cat := sanitizedEventType(evt)
	o.Sequence = append(o.Sequence, cat)

	if o.FirstBusiness == "" && cat != "assistant_text" && cat != "assistant_thinking" {
		o.FirstBusiness = cat
	}
	switch cat {
	case "control_request":
		o.ControlReqCount++
		if !o.Captured && evt.RequestID != "" && evt.ToolName != "" && evt.ToolInputRaw != nil {
			o.Captured = true
			o.ToolName = evt.ToolName
			o.ReqIDNonEmpty = evt.RequestID != ""
			o.ReqIDLen = len(evt.RequestID)
			o.ReqIDSafeHash = safeHash256(evt.RequestID)
			if evt.ToolInputRaw != nil {
				for k := range evt.ToolInputRaw {
					o.InputKeys = append(o.InputKeys, k)
				}
				o.InputSafeHash = mapKeysHash(evt.ToolInputRaw)
			}
			o.TermReason = "CAPTURED_VALID_PERMISSION"
		}
	case "assistant_tool_use":
		o.ToolUseCount++
	case "tool_result":
		o.ToolResultCount++
		if !o.Captured {
			o.TermReason = "TOOL_AUTO_EXECUTED"
		}
	}
}

func (o *sanitizedObserver) markChannelClosed() {
	o.ChannelClosed = true
	o.Sequence = append(o.Sequence, "channel_closed")
	// Set TermReason when channel closes without capture
	if o.TermReason == "" {
		if o.ToolResultCount > 0 && !o.Captured {
			o.TermReason = "TOOL_AUTO_EXECUTED"
		} else if o.ControlReqCount == 0 {
			o.TermReason = "NO_PERMISSION_TEXT_ONLY"
		} else {
			o.TermReason = "UNEXPECTED_EVENT_SEQUENCE"
		}
	}
}

func (o *sanitizedObserver) markProcessExited() {
	o.ProcessExited = true
	o.Sequence = append(o.Sequence, "process_exit")
}

// --- Observer unit tests (synthetic events only, no Claude) ---

func TestSanitizedObserver_TextOnlySequence(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(core.Event{Type: core.EventText})
	obs.record(core.Event{Type: core.EventResult, Done: true})
	obs.markProcessExited()
	obs.markChannelClosed()

	if obs.Captured {
		t.Error("should not capture on text-only")
	}
	if obs.FirstBusiness != "result" {
		t.Errorf("FirstBusiness=%q, want result", obs.FirstBusiness)
	}
	if len(obs.Sequence) != 4 {
		t.Errorf("sequence len=%d", len(obs.Sequence))
	}
	if obs.ControlReqCount != 0 {
		t.Error("control req count should be 0")
	}
}

func TestSanitizedObserver_ToolUseThenControlRequest(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(core.Event{Type: core.EventToolUse, ToolName: "Read"})
	obs.record(core.Event{Type: core.EventPermissionRequest, RequestID: "abc123", ToolName: "Read", ToolInputRaw: map[string]any{"file": "x"}})

	if !obs.Captured {
		t.Fatal("should capture valid permission request")
	}
	if obs.ToolName != "Read" {
		t.Errorf("ToolName=%q", obs.ToolName)
	}
	if !obs.ReqIDNonEmpty {
		t.Error("ReqIDNonEmpty should be true")
	}
	if obs.ReqIDLen != 6 {
		t.Errorf("ReqIDLen=%d", obs.ReqIDLen)
	}
	if obs.TermReason != "CAPTURED_VALID_PERMISSION" {
		t.Errorf("TermReason=%q", obs.TermReason)
	}
	// Content must NOT be in observer
	if strings.Contains(obs.ReqIDSafeHash, "abc123") {
		t.Error("observer leaks RequestID content")
	}
}

func TestSanitizedObserver_ToolAutoExecuted(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(core.Event{Type: core.EventText})
	obs.record(core.Event{Type: core.EventToolResult, ToolName: "Read"})

	if obs.Captured {
		t.Error("should not capture on auto-execute")
	}
	if obs.TermReason != "TOOL_AUTO_EXECUTED" {
		t.Errorf("TermReason=%q", obs.TermReason)
	}
	if obs.ToolResultCount != 1 {
		t.Errorf("ToolResultCount=%d", obs.ToolResultCount)
	}
}

func TestSanitizedObserver_UnknownFrame(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(core.Event{Type: "weird_unknown_type"})

	if obs.UnknownCount != 0 {
		// unknown frames tracked via sanitizedEventType returning "unknown:..."
	}
	seq := obs.Sequence[0]
	if !strings.HasPrefix(seq, "unknown:") {
		t.Errorf("expected unknown prefix, got %q", seq)
	}
}

func TestSanitizedObserver_MultiEventOrder(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(core.Event{Type: core.EventText})
	obs.record(core.Event{Type: core.EventToolUse, ToolName: "Read"})
	obs.record(core.Event{Type: core.EventPermissionRequest, RequestID: "r1", ToolName: "Read", ToolInputRaw: map[string]any{"f": "x"}})

	if len(obs.Sequence) != 3 {
		t.Fatalf("sequence len=%d", len(obs.Sequence))
	}
	if obs.Sequence[0] != "assistant_text" {
		t.Errorf("seq[0]=%q", obs.Sequence[0])
	}
	if obs.Sequence[1] != "assistant_tool_use" {
		t.Errorf("seq[1]=%q", obs.Sequence[1])
	}
	if obs.Sequence[2] != "control_request" {
		t.Errorf("seq[2]=%q", obs.Sequence[2])
	}
}

func TestSanitizedObserver_ProcessError(t *testing.T) {
	obs := &sanitizedObserver{}
	obs.record(core.Event{Type: core.EventError, Error: errTestSentinel})

	if obs.FirstBusiness != "error" {
		t.Errorf("FirstBusiness=%q", obs.FirstBusiness)
	}
}

func TestSanitizedObserver_NoContentLeaked(t *testing.T) {
	// Verify observer never stores raw content in plaintext fields
	obs := &sanitizedObserver{}
	secretReqID := "secret-request-id-12345"
	secretToolInput := map[string]any{"password": "hunter2", "token": "abc123"}

	obs.record(core.Event{Type: core.EventPermissionRequest, RequestID: secretReqID, ToolName: "Bash", ToolInputRaw: secretToolInput})

	// Observer must NOT store the actual values
	if obs.ReqIDSafeHash == secretReqID {
		t.Error("observer stored plaintext RequestID")
	}
	if len(obs.InputKeys) != 2 {
		t.Errorf("InputKeys=%v (keys only, no values)", obs.InputKeys)
	}
	// InputKeys should be [password, token] or [token, password], never the values
	for _, k := range obs.InputKeys {
		if k == "hunter2" || k == "abc123" {
			t.Errorf("observer leaked value %q in keys", k)
		}
	}
}

var errTestSentinel = &testError{msg: "synthetic test error"}

type testError struct{ msg string }

func (e *testError) Error() string { return e.msg }
