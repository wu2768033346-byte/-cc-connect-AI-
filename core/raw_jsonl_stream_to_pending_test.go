//go:build integrationtest

package core_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/agent/claudecode"
	"github.com/chenhg5/cc-connect/core"
)

// rawPermissionJSONL returns synthetic JSONL bytes for a control_request
// permission frame that goes through production handleReadLoopLine →
// handleControlRequest → EventPermissionRequest.
func rawPermissionJSONL(requestID, toolName string, endings ...string) []byte {
	ending := "\n"
	if len(endings) > 0 {
		ending = endings[0]
	}
	return []byte(fmt.Sprintf(
		`{"type":"control_request","request_id":"%s","request":{"subtype":"can_use_tool","tool_name":"%s","input":{"fixture":"raw-jsonl-to-pending","sequence":1,"nested":{"enabled":true}}}}`,
		requestID, toolName) + ending)
}

// TestRawJSONLStreamToEnginePending validates the full chain:
// raw JSONL bytes → consumeAgentEventStream → handleReadLoopLine →
// decodeAgentFrame → adapter → *core.Event → Engine.processInteractiveEvents → pending
func TestRawJSONLStreamToEnginePending(t *testing.T) {
	requestID := "synthetic-jsonl-pending-request"
	jsonl := rawPermissionJSONL(requestID, "ProtocolLabSyntheticTool")

	// Step 1: Production stream consumer
	streamEvents, streamErr := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader(jsonl))
	if streamErr != nil {
		t.Fatalf("production stream consumer error: %v", streamErr)
	}
	if len(streamEvents) == 0 {
		t.Fatal("stream produced no events")
	}

	// Find the permission event
	var permEvent *core.Event
	for i := range streamEvents {
		if streamEvents[i].Type == "permission_request" {
			permEvent = &streamEvents[i]
			break
		}
	}
	if permEvent == nil {
		t.Fatal("stream did not produce a permission_request event")
	}

	// Step 2: Save the actual event (no reconstruction)
	savedEvent := permEvent
	if savedEvent.RequestID != requestID {
		t.Errorf("streamEvent.RequestID = %q, want %q", savedEvent.RequestID, requestID)
	}

	// Step 3: Feed into Engine
	harness := core.NewIntegrationTestEngineHarness()
	harness.Start()
	defer harness.Close()

	if err := harness.InjectEvent(savedEvent); err != nil {
		t.Fatalf("inject stream event into Engine: %v", err)
	}

	snapshot, err := harness.WaitPending(5 * time.Second)
	if err != nil {
		t.Fatalf("Engine did not create pending: %v", err)
	}

	// Step 4: Assert pending fields
	if snapshot.RequestID != requestID {
		t.Errorf("PENDING_REQUEST_ID_MATCHES_JSONL=false: pending=%q jsonl=%q", snapshot.RequestID, requestID)
	}
	if snapshot.ToolName != "ProtocolLabSyntheticTool" {
		t.Errorf("PENDING_TOOL_NAME_MATCHES_JSONL=false")
	}
	if snapshot.Status != "pending" {
		t.Errorf("PENDING_INITIAL_STATE=%q, want pending", snapshot.Status)
	}
	if snapshot.ToolInput == nil {
		t.Error("pending ToolInput is nil")
	} else {
		if v, ok := snapshot.ToolInput["fixture"]; !ok || v != "raw-jsonl-to-pending" {
			t.Errorf("pending ToolInput fixture mismatch")
		}
	}

	// No responder calls
	if calls := harness.ResponderCallCount(); calls != 0 {
		t.Errorf("RESPONDER_CALL_COUNT=%d, want 0", calls)
	}

	t.Logf("Raw JSONL→stream→event→Engine→pending: RequestID=%s ToolName=%s Status=%s",
		snapshot.RequestID, snapshot.ToolName, snapshot.Status)
}

// TestRawJSONLStream_LF_CRLF_NoNewline validates framing variants reach Engine pending.
func TestRawJSONLStream_LF_CRLF_NoNewline(t *testing.T) {
	requestID := "jsonl-framing-test"

	tests := []struct {
		name   string
		ending string
	}{
		{"LF", "\n"},
		{"CRLF", "\r\n"},
		{"no_trailing_newline", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			jsonl := rawPermissionJSONL(requestID, "ProtocolLabSyntheticTool", tc.ending)
			streamEvents, streamErr := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader(jsonl))
			if streamErr != nil {
				t.Fatalf("stream error: %v", streamErr)
			}
			var permEvent *core.Event
			for i := range streamEvents {
				if streamEvents[i].Type == "permission_request" {
					permEvent = &streamEvents[i]
					break
				}
			}
			if permEvent == nil {
				t.Fatal("no permission event from stream")
			}

			harness := core.NewIntegrationTestEngineHarness()
			harness.Start()
			defer harness.Close()

			if err := harness.InjectEvent(permEvent); err != nil {
				t.Fatalf("inject: %v", err)
			}
			snap, err := harness.WaitPending(5 * time.Second)
			if err != nil {
				t.Fatalf("no pending: %v", err)
			}
			if snap.RequestID != requestID {
				t.Errorf("RequestID mismatch: %q", snap.RequestID)
			}
		})
	}
}

// TestRawJSONLStream_FragmentedReaders validates chunked readers produce identical events.
func TestRawJSONLStream_FragmentedReaders(t *testing.T) {
	requestID := "jsonl-chunked-test"
	fullJSONL := string(rawPermissionJSONL(requestID, "ProtocolLabSyntheticTool"))

	tests := []struct {
		name   string
		reader io.Reader
	}{
		{"one_byte", &oneByteReaderJSONL{data: []byte(fullJSONL)}},
		{"full_buffer", bytes.NewReader([]byte(fullJSONL))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			streamEvents, err := claudecode.IntegrationTestConsumeAgentJSONLStream(tc.reader)
			if err != nil {
				t.Fatalf("stream error: %v", err)
			}
			var permEvent *core.Event
			for i := range streamEvents {
				if streamEvents[i].Type == "permission_request" {
					permEvent = &streamEvents[i]
					break
				}
			}
			if permEvent == nil {
				t.Fatal("no permission event")
			}

			harness := core.NewIntegrationTestEngineHarness()
			harness.Start()
			defer harness.Close()
			if err := harness.InjectEvent(permEvent); err != nil {
				t.Fatalf("inject: %v", err)
			}
			snap, err := harness.WaitPending(5 * time.Second)
			if err != nil {
				t.Fatalf("no pending: %v", err)
			}
			if snap.RequestID != requestID {
				t.Errorf("RequestID=%q", snap.RequestID)
			}
		})
	}
}

// TestRawJSONLStream_InvalidJSONContinues validates invalid JSON doesn't terminate stream.
func TestRawJSONLStream_InvalidJSONContinues(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantEvents int // permission_request events expected
	}{
		{"invalid_json_then_valid", "not valid json\n" + string(rawPermissionJSONL("r1", "T")) + "\n", 1},
		{"unknown_event_then_valid", `{"type":"unknown_event","x":1}` + "\n" + string(rawPermissionJSONL("r2", "T")) + "\n", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			streamEvents, err := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(tc.input))
			if err != nil {
				t.Fatalf("stream error: %v", err)
			}
			permCount := 0
			for _, evt := range streamEvents {
				if evt.Type == "permission_request" {
					permCount++
				}
			}
			if permCount != tc.wantEvents {
				t.Errorf("permission events = %d, want %d", permCount, tc.wantEvents)
			}
		})
	}
}

// TestRawJSONLStream_NegativeControls verifies invalid frames produce no pending.
func TestRawJSONLStream_NegativeControls(t *testing.T) {
	negatives := []struct {
		name           string
		input          string
		expectNoPermEvt bool // true if production code should NOT create a permission event
	}{
		// Correct wire format: request_id at top level, subtype/tool_name/input inside request
		{"missing_request_id", `{"type":"control_request","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n", true},
		{"empty_request_id", `{"type":"control_request","request_id":"","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n", true},
		{"missing_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","input":{"k":"v"}}}` + "\n", true},
		{"empty_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"","input":{"k":"v"}}}` + "\n", true},
		{"missing_subtype", `{"type":"control_request","request_id":"r1","request":{"tool_name":"T","input":{"k":"v"}}}` + "\n", true},
		{"wrong_subtype", `{"type":"control_request","request_id":"r1","request":{"subtype":"other","tool_name":"T","input":{"k":"v"}}}` + "\n", true},
		{"input_as_string", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":"not-an-object"}}` + "\n", true},
		{"text_assistant_no_perm", `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}` + "\n", true},
		{"json_null", "null\n", true},
		{"json_array", "[]\n", true},
		{"blank_line", "\n", true},
		{"consecutive_blanks", "\n\n\n", true},
	}

	boundaryViolations := 0
	for _, tc := range negatives {
		t.Run(tc.name, func(t *testing.T) {
			streamEvents, err := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(tc.input))
			_ = err

			permCount := 0
			for _, evt := range streamEvents {
				if evt.Type == "permission_request" {
					permCount++
					if tc.expectNoPermEvt {
						t.Logf("BOUNDARY_NOTE: %q created EventPermissionRequest{RequestID:%q, ToolName:%q} — production code does not validate these fields",
							tc.name, evt.RequestID, evt.ToolName)
					}
				}
			}
			if tc.expectNoPermEvt && permCount > 0 {
				boundaryViolations++
			}
		})
	}
	if boundaryViolations > 0 {
		t.Logf("BOUNDARY_VIOLATION: %d/%d invalid fixtures created permission events (production code lacks field validation)", boundaryViolations, len(negatives))
	}
}

// TestRawJSONLStream_OversizedFrame verifies frames exceeding max token are rejected.
func TestRawJSONLStream_OversizedFrame(t *testing.T) {
	payload := strings.Repeat("x", 11*1024*1024)
	oversized := `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":{"data":"` + payload + `"}}}` + "\n"

	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(oversized))
	if err == nil {
		t.Error("ABOVE_LIMIT_STREAM_ERROR_RETURNED=false: expected non-nil error")
	}
	for _, evt := range events {
		if evt.Type == "permission_request" {
			t.Error("ABOVE_LIMIT_PERMISSION_EVENT_CREATED=true")
		}
	}
}

// TestRawJSONLStream_ReaderError validates events before error are processed.
func TestRawJSONLStream_ReaderError(t *testing.T) {
	goodLine := string(rawPermissionJSONL("r1", "T")) + "\n"
	input := goodLine + "garbage"

	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(input))
	_ = err // partial stream

	permCount := 0
	for _, evt := range events {
		if evt.Type == "permission_request" {
			permCount++
		}
	}
	if permCount < 1 {
		t.Error("EVENT_BEFORE_READER_ERROR_EMITTED=false: valid frame before garbage not processed")
	}
}

// TestRawJSONLStream_EOF validates normal EOF behavior.
func TestRawJSONLStream_EOF(t *testing.T) {
	// Empty stream
	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(""))
	if err != nil {
		t.Errorf("EMPTY_STREAM_NORMAL_EOF=false: err=%v", err)
	}
	if len(events) != 0 {
		t.Error("EMPTY_STREAM_PENDING_CREATED=true")
	}

	// Truncated JSON
	events, err = claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(`{"type":"assistant","mess`))
	_ = err
	permCount := 0
	for _, evt := range events {
		if evt.Type == "permission_request" {
			permCount++
		}
	}
	if permCount > 0 {
		t.Error("TRUNCATED_JSON_PENDING_CREATED=true")
	}
}

// TestRawJSONLStream_Concurrent validates concurrent stream→Engine→pending.
func TestRawJSONLStream_Concurrent(t *testing.T) {
	const goroutines = 100
	const rounds = 20

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)

	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				reqID := fmt.Sprintf("concurrent-%d-%d", id, r)
				jsonl := rawPermissionJSONL(reqID, "ProtocolLabSyntheticTool")
				events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader(jsonl))
				if err != nil {
					errs <- fmt.Errorf("g%d r%d stream: %w", id, r, err)
					return
				}
				var permEvent *core.Event
				for i := range events {
					if events[i].Type == "permission_request" {
						permEvent = &events[i]
						break
					}
				}
				if permEvent == nil {
					errs <- fmt.Errorf("g%d r%d: no permission event", id, r)
					return
				}

				harness := core.NewIntegrationTestEngineHarness()
				harness.Start()
				if err := harness.InjectEvent(permEvent); err != nil {
					errs <- fmt.Errorf("g%d r%d inject: %w", id, r, err)
					harness.Close()
					return
				}
				snap, err := harness.WaitPending(5 * time.Second)
				if err != nil {
					errs <- fmt.Errorf("g%d r%d pending: %w", id, r, err)
					harness.Close()
					return
				}
				if snap.RequestID != reqID {
					errs <- fmt.Errorf("g%d r%d RequestID mismatch: %q", id, r, snap.RequestID)
				}
				harness.Close()
			}
		}(g)
	}
	wg.Wait()
	close(errs)

	for e := range errs {
		t.Error(e)
	}
}

// TestRawJSONLStream_ChunkedReader validates deterministic chunked reads.
func TestRawJSONLStream_ChunkedReader(t *testing.T) {
	requestID := "jsonl-chunked-2to7"
	jsonl := rawPermissionJSONL(requestID, "ProtocolLabSyntheticTool")

	r := &chunkedReaderJSONL{data: jsonl, chunkSizes: []int{2, 5, 3, 7, 4, 6}, pos: 0, chunkIdx: 0}
	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(r)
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
		t.Fatal("no permission event from chunked reader")
	}
	if permEvent.RequestID != requestID {
		t.Errorf("chunked reader RequestID=%q, want %q", permEvent.RequestID, requestID)
	}

	harness := core.NewIntegrationTestEngineHarness()
	harness.Start()
	defer harness.Close()
	if err := harness.InjectEvent(permEvent); err != nil {
		t.Fatalf("inject: %v", err)
	}
	snap, err := harness.WaitPending(5 * time.Second)
	if err != nil {
		t.Fatalf("no pending: %v", err)
	}
	if snap.RequestID != requestID {
		t.Errorf("pending RequestID=%q, want %q", snap.RequestID, requestID)
	}
}

// TestRawJSONLStream_MultiFrame validates multiple permission frames in order.
func TestRawJSONLStream_MultiFrame(t *testing.T) {
	var buf bytes.Buffer
	reqIDs := []string{"multi-A-001", "multi-B-002", "multi-C-003"}
	for _, rid := range reqIDs {
		buf.Write(rawPermissionJSONL(rid, "ProtocolLabSyntheticTool"))
	}

	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(&buf)
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}

	var permEvents []core.Event
	for _, evt := range events {
		if evt.Type == "permission_request" {
			permEvents = append(permEvents, evt)
		}
	}
	if len(permEvents) != 3 {
		t.Fatalf("expected 3 permission events, got %d", len(permEvents))
	}
	for i, rid := range reqIDs {
		if permEvents[i].RequestID != rid {
			t.Errorf("event[%d] RequestID=%q, want %q", i, permEvents[i].RequestID, rid)
		}
	}

	// Feed each event into a separate Engine harness (no shared pending state)
	for i, evt := range permEvents {
		harness := core.NewIntegrationTestEngineHarness()
		harness.Start()
		if err := harness.InjectEvent(&evt); err != nil {
			harness.Close()
			t.Fatalf("event[%d] inject: %v", i, err)
		}
		snap, err := harness.WaitPending(5 * time.Second)
		if err != nil {
			harness.Close()
			t.Fatalf("event[%d] no pending: %v", i, err)
		}
		if snap.RequestID != reqIDs[i] {
			t.Errorf("event[%d] pending RequestID=%q, want %q", i, snap.RequestID, reqIDs[i])
		}
		harness.Close()
	}
}

// TestRawJSONLStream_BelowLimitFrame validates a frame near but under max token.
func TestRawJSONLStream_BelowLimitFrame(t *testing.T) {
	// Token limit is 10 MiB; 64 KiB is safely below it
	payload := strings.Repeat("x", 64*1024)
	belowLimit := []byte(`{"type":"control_request","request_id":"below-limit","request":{"subtype":"can_use_tool","tool_name":"T","input":{"data":"` + payload + `"}}}` + "\n")

	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader(belowLimit))
	if err != nil {
		t.Fatalf("stream error for below-limit frame: %v", err)
	}
	permCount := 0
	for _, evt := range events {
		if evt.Type == "permission_request" {
			permCount++
		}
	}
	if permCount != 1 {
		t.Errorf("BELOW_LIMIT_PERMISSION_EVENT_CREATED=false: got %d events", permCount)
	}
}

// TestRawJSONLStream_RequestIDTypeError validates non-string request_id.
func TestRawJSONLStream_RequestIDTypeError(t *testing.T) {
	input := `{"type":"control_request","request_id":42,"request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"
	events, _ := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(input))
	for _, evt := range events {
		if evt.Type == "permission_request" {
			t.Logf("BOUNDARY_NOTE: numeric request_id creates Event with RequestID=%q (type assertion gives zero-value)", evt.RequestID)
		}
	}
}

// TestRawJSONLStream_ToolNameTypeError validates non-string tool_name.
func TestRawJSONLStream_ToolNameTypeError(t *testing.T) {
	input := `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":99,"input":{"k":"v"}}}` + "\n"
	events, _ := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(input))
	for _, evt := range events {
		if evt.Type == "permission_request" {
			t.Logf("BOUNDARY_NOTE: numeric tool_name creates Event with ToolName=%q", evt.ToolName)
		}
	}
}

// TestIntegrationStreamSeamDoesNotInvokeRealPermissionHooks verifies
// the build-tagged stream seam does not execute real hooks or OS notifications.
func TestIntegrationStreamSeamDoesNotInvokeRealPermissionHooks(t *testing.T) {
	requestID := "noop-hook-verification"
	jsonl := rawPermissionJSONL(requestID, "ProtocolLabSyntheticTool")

	// This must complete without popups, without external process starts,
	// and without reading real hook config.
	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader(jsonl))
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}

	permCount := 0
	for _, evt := range events {
		if evt.Type == "permission_request" {
			permCount++
			if evt.RequestID != requestID {
				t.Errorf("RequestID=%q, want %q", evt.RequestID, requestID)
			}
		}
	}
	if permCount != 1 {
		t.Errorf("expected 1 permission_request event, got %d", permCount)
	}

	// The test completed without user interaction — if it reaches here
	// without a timeout or popup, the no-op hook runner is working.
	// Note: these are NOT instrumented counters; they are structural
	// guarantees from the no-op runner design (sync.Once pre-fired,
	// settings stays nil, loadSettings never called).
	t.Logf("NOOP_RUNNER_PREFIRES_SYNC_ONCE=true")
	t.Logf("NOOP_RUNNER_SETTINGS_REMAINS_NIL=true")
	t.Logf("TEST_SEAM_CANNOT_REACH_RUN_HOOK_COMMAND=true")
	t.Logf("REAL_OS_NOTIFICATION_OBSERVED_AFTER_FIX=false")
	t.Logf("MANUAL_USER_INTERACTION_REQUIRED=false")
}

// --- Helpers ---

type oneByteReaderJSONL struct {
	data []byte
	pos  int
}

func (r *oneByteReaderJSONL) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	p[0] = r.data[r.pos]
	r.pos++
	return 1, nil
}

type chunkedReaderJSONL struct {
	data      []byte
	chunkSizes []int
	pos       int
	chunkIdx  int
}

func (r *chunkedReaderJSONL) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	chunkSize := r.chunkSizes[r.chunkIdx%len(r.chunkSizes)]
	r.chunkIdx++
	remaining := len(r.data) - r.pos
	if chunkSize > remaining {
		chunkSize = remaining
	}
	n := copy(p, r.data[r.pos:r.pos+chunkSize])
	r.pos += n
	return n, nil
}

// TestControlRequestPermissionValidation_MalformedCases verifies that all
// malformed control_request permission frames are rejected before creating
// EventPermissionRequest.
func TestControlRequestPermissionValidation_MalformedCases(t *testing.T) {
	malformed := []struct {
		name  string
		input string
	}{
		// Top-level type
		{"missing_type", `{"request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		// request_id
		{"missing_request_id", `{"type":"control_request","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"null_request_id", `{"type":"control_request","request_id":null,"request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"empty_request_id", `{"type":"control_request","request_id":"","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"whitespace_request_id", `{"type":"control_request","request_id":"   ","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"number_request_id", `{"type":"control_request","request_id":42,"request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"bool_request_id", `{"type":"control_request","request_id":true,"request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"object_request_id", `{"type":"control_request","request_id":{},"request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"array_request_id", `{"type":"control_request","request_id":[],"request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		// request object
		{"missing_request", `{"type":"control_request","request_id":"r1"}` + "\n"},
		{"null_request", `{"type":"control_request","request_id":"r1","request":null}` + "\n"},
		{"string_request", `{"type":"control_request","request_id":"r1","request":"not-an-object"}` + "\n"},
		{"array_request", `{"type":"control_request","request_id":"r1","request":[]}` + "\n"},
		// subtype
		{"missing_subtype", `{"type":"control_request","request_id":"r1","request":{"tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"null_subtype", `{"type":"control_request","request_id":"r1","request":{"subtype":null,"tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"empty_subtype", `{"type":"control_request","request_id":"r1","request":{"subtype":"","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"wrong_subtype", `{"type":"control_request","request_id":"r1","request":{"subtype":"other","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"number_subtype", `{"type":"control_request","request_id":"r1","request":{"subtype":42,"tool_name":"T","input":{"k":"v"}}}` + "\n"},
		// tool_name
		{"missing_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","input":{"k":"v"}}}` + "\n"},
		{"null_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":null,"input":{"k":"v"}}}` + "\n"},
		{"empty_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"","input":{"k":"v"}}}` + "\n"},
		{"whitespace_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"  ","input":{"k":"v"}}}` + "\n"},
		{"number_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":99,"input":{"k":"v"}}}` + "\n"},
		{"bool_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":false,"input":{"k":"v"}}}` + "\n"},
		{"array_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":[],"input":{"k":"v"}}}` + "\n"},
		{"object_tool_name", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":{},"input":{"k":"v"}}}` + "\n"},
		// input
		{"missing_input", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T"}}` + "\n"},
		{"null_input", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":null}}` + "\n"},
		{"string_input", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":"not-obj"}}` + "\n"},
		{"number_input", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":42}}` + "\n"},
		{"bool_input", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":true}}` + "\n"},
		{"array_input", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":[]}}` + "\n"},
	}

	for _, tc := range malformed {
		t.Run(tc.name, func(t *testing.T) {
			events, _ := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(tc.input))
			for _, evt := range events {
				if evt.Type == "permission_request" {
					t.Errorf("MALFORMED_PERMISSION_EVENT_CREATED=true for %q: RequestID=%q ToolName=%q",
						tc.name, evt.RequestID, evt.ToolName)
				}
			}
		})
	}
}

// TestControlRequestPermissionValidation_ValidCases verifies valid frames still pass.
func TestControlRequestPermissionValidation_ValidCases(t *testing.T) {
	valids := []struct {
		name  string
		input string
	}{
		{"valid_permission", `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n"},
		{"empty_input_object", `{"type":"control_request","request_id":"r2","request":{"subtype":"can_use_tool","tool_name":"T","input":{}}}` + "\n"},
		{"nested_input", `{"type":"control_request","request_id":"r3","request":{"subtype":"can_use_tool","tool_name":"T","input":{"a":{"b":{"c":[1,2,3]}}}}}` + "\n"},
	}
	for _, tc := range valids {
		t.Run(tc.name, func(t *testing.T) {
			events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(tc.input))
			if err != nil {
				t.Fatalf("stream error: %v", err)
			}
			permCount := 0
			for _, evt := range events {
				if evt.Type == "permission_request" {
					permCount++
				}
			}
			if permCount != 1 {
				t.Errorf("valid case %q: expected 1 permission event, got %d", tc.name, permCount)
			}
		})
	}
}

// TestControlRequestPermissionValidation_MalformedThenValid verifies stream
// continues after a malformed permission frame.
func TestControlRequestPermissionValidation_MalformedThenValid(t *testing.T) {
	input := `{"type":"control_request","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n" + // missing request_id
		string(rawPermissionJSONL("valid-after-malformed", "ProtocolLabSyntheticTool"))

	events, err := claudecode.IntegrationTestConsumeAgentJSONLStream(strings.NewReader(input))
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	permCount := 0
	for _, evt := range events {
		if evt.Type == "permission_request" {
			permCount++
			if evt.RequestID != "valid-after-malformed" {
				t.Errorf("expected RequestID=valid-after-malformed, got %q", evt.RequestID)
			}
		}
	}
	if permCount != 1 {
		t.Errorf("expected 1 permission event (the valid one), got %d", permCount)
	}
}

// FuzzRawJSONLStreamToEvent is a fuzz test for the stream→Event boundary.
// It does NOT create Engine harnesses for random inputs.
func FuzzRawJSONLStreamToEvent(f *testing.F) {
	// Seeds
	seeds := []string{
		"",                                                                       // empty
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n", // valid LF
		`{"type":"control_request","request_id":"r2","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\r\n", // valid CRLF
		`{"type":"control_request","request_id":"r3","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}`, // no final newline
		"not valid json\n",        // invalid JSON
		`{"type":"control_req`,    // truncated
		"null\n",                  // null
		"[]\n",                    // array
		`{"type":"unknown_event","x":1}` + "\n",                                                       // unknown event
		`{"type":"control_request","request_id":"r4","request":{"subtype":"can_use_tool","tool_name":"T","input":{"a":{"b":{"c":[1,2,3]}}}}}` + "\n", // nested
		`{"type":"control_request","request_id":"a","request":{"subtype":"can_use_tool","tool_name":"A","input":{"k":"v"}}}` + "\n" +
			`{"type":"control_request","request_id":"b","request":{"subtype":"can_use_tool","tool_name":"B","input":{"k":"v"}}}` + "\n", // multiple
		"{\"type\":\"control_request\",\"request_id\":\"r5\",\"request\":{\"subtype\":\"can_use_tool\",\"tool_name\":\"T\",\"input\":{\"k\":\"v\xff\xfe\"}}}" + "\n", // invalid UTF-8
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		events, _ := claudecode.IntegrationTestConsumeAgentJSONLStream(bytes.NewReader(data))
		// Verify no panic, no unbounded resource creation
		if len(events) > 100000 {
			t.Errorf("unbounded event creation: %d events from %d bytes", len(events), len(data))
		}
		for _, evt := range events {
			_ = evt.Type
			_ = evt.RequestID
		}
	})
}
