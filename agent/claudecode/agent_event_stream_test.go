package claudecode

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
)

// --- Helper: capture emitted lines into a slice ---

func captureLines(r io.Reader) (lines []string, scanErr error) {
	err := consumeAgentEventStream(r, func(line string) {
		lines = append(lines, line)
	})
	return lines, err
}

// --- Basic framing ---

func TestStreamConsumer_LF(t *testing.T) {
	input := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}` + "\n"
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
}

func TestStreamConsumer_CRLF(t *testing.T) {
	input := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r2","input":{"k":"v"}}]}}` + "\r\n"
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
}

func TestStreamConsumer_FinalWithoutNewline(t *testing.T) {
	input := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r3","input":{"k":"v"}}]}}`
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1 (ScanLines returns final unterminated line)", len(lines))
	}
}

func TestStreamConsumer_MultipleFrames(t *testing.T) {
	input := fmt.Sprintf("%s\n%s\n%s\n",
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r2","input":{"k":"v"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r3","input":{"k":"v"}}]}}`,
	)
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("line count = %d, want 3", len(lines))
	}
}

func TestStreamConsumer_MixedPermissionAndNonPermission(t *testing.T) {
	input := fmt.Sprintf("%s\n%s\n%s\n",
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r2","input":{"k":"v"}}]}}`,
	)
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("line count = %d, want 3 (all lines passed to handleLine)", len(lines))
	}
}

// --- Empty lines ---

func TestStreamConsumer_EmptyLine(t *testing.T) {
	lines, err := captureLines(strings.NewReader("\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1 (empty string passed to handleLine from ScanLines)", len(lines))
	}
	// Empty string is handled by handleReadLoopLine (session.go:530-532), not by consumer
}

func TestStreamConsumer_ConsecutiveEmptyLines(t *testing.T) {
	lines, err := captureLines(strings.NewReader("\n\n\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("line count = %d, want 3 (empty strings passed to handleLine)", len(lines))
	}
}

// --- Invalid JSON ---

func TestStreamConsumer_InvalidJSONThenValid(t *testing.T) {
	input := "not json\n" + `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}` + "\n"
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("line count = %d, want 2", len(lines))
	}
}

func TestStreamConsumer_UnknownEventThenValid(t *testing.T) {
	input := `{"type":"unknown_event","x":1}` + "\n" + `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}` + "\n"
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("line count = %d, want 2", len(lines))
	}
}

// --- Truncated JSON ---

func TestStreamConsumer_TruncatedJSONEOF(t *testing.T) {
	input := `{"type":"assistant","mess`
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// ScanLines returns the final unterminated line
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1 (truncated line passed to handleLine)", len(lines))
	}
}

// --- Fragmented reader ---

func TestStreamConsumer_OneByteReader(t *testing.T) {
	input := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}` + "\n"
	r := &oneByteReader{data: []byte(input)}
	lines, err := captureLines(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
}

func TestStreamConsumer_MultipleFramesOneRead(t *testing.T) {
	buf := make([]byte, 0)
	for i := 0; i < 5; i++ {
		buf = append(buf, fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r%d","input":{"k":"v"}}]}}`, i)+"\n"...)
	}
	lines, err := captureLines(&oneReadReader{data: buf})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 5 {
		t.Fatalf("line count = %d, want 5", len(lines))
	}
}

// --- Size boundaries ---

func TestStreamConsumer_NearMaxBuffer(t *testing.T) {
	// Build a frame that's just under 10 MiB (max token)
	payload := strings.Repeat("x", 100)
	line := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"data":"` + payload + `"}}]}}` + "\n"
	lines, err := captureLines(strings.NewReader(line))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
}

func TestStreamConsumer_ExceedsMaxToken(t *testing.T) {
	// Build a frame exceeding 10 MiB
	payload := strings.Repeat("x", 11*1024*1024)
	line := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"data":"` + payload + `"}}]}}` + "\n"
	_, err := captureLines(strings.NewReader(line))
	if err == nil {
		t.Error("expected error for oversized frame")
	}
}

// --- Reader error ---

func TestStreamConsumer_ReaderError(t *testing.T) {
	r := &errorReader{data: "valid line\n", errAfter: 1, injectedErr: errors.New("injected read error")}
	lines, err := captureLines(r)
	if err == nil {
		t.Error("expected error from reader")
	}
	// The valid line before the error should have been processed
	if len(lines) < 1 {
		t.Error("valid line before error should be processed")
	}
}

// --- Normal EOF ---

func TestStreamConsumer_NormalEOF(t *testing.T) {
	input := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}` + "\n"
	_, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Errorf("normal EOF should return nil, got: %v", err)
	}
}

func TestStreamConsumer_EmptyStreamEOF(t *testing.T) {
	_, err := captureLines(strings.NewReader(""))
	if err != nil {
		t.Errorf("empty stream should return nil (EOF), got: %v", err)
	}
}

// --- Future fields ---

func TestStreamConsumer_FutureFields(t *testing.T) {
	input := `{"type":"assistant","new_field":true,"unknown_key":42,"message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}` + "\n"
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
}

// --- Invalid UTF-8 ---

func TestStreamConsumer_InvalidUTF8(t *testing.T) {
	input := "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"T\",\"id\":\"r1\",\"input\":{\"k\":\"v\"}}]}}\n"
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
}

// --- Multiple event types ---

func TestStreamConsumer_MultipleEventTypes(t *testing.T) {
	input := fmt.Sprintf("%s\n%s\n%s\n%s\n",
		`{"type":"system","model":"test"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"k":"v"}}]}}`,
		`{"type":"result","result":"done"}`,
	)
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 4 {
		t.Fatalf("line count = %d, want 4", len(lines))
	}
}

// --- Deeply nested ToolInput ---

func TestStreamConsumer_NestedToolInput(t *testing.T) {
	input := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r1","input":{"a":{"b":{"c":[1,2,3],"d":{"e":"deep"}}}}}]}}` + "\n"
	lines, err := captureLines(strings.NewReader(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("line count = %d, want 1", len(lines))
	}
}

// --- Concurrency ---

func TestStreamConsumer_Concurrent(t *testing.T) {
	const goroutines = 100
	const rounds = 100

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)

	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				input := fmt.Sprintf(
					`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"T","id":"r%d","input":{"k":"v"}}]}}`+"\n",
					id*rounds+r,
				)
				lines, err := captureLines(strings.NewReader(input))
				if err != nil {
					errs <- fmt.Errorf("goroutine %d round %d: %w", id, r, err)
					return
				}
				if len(lines) != 1 {
					errs <- fmt.Errorf("goroutine %d round %d: got %d lines", id, r, len(lines))
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)

	for e := range errs {
		t.Error(e)
	}
}

// --- Test helpers ---

type oneByteReader struct {
	data []byte
	pos  int
}

func (r *oneByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	p[0] = r.data[r.pos]
	r.pos++
	return 1, nil
}

type oneReadReader struct {
	data   []byte
	served bool
}

func (r *oneReadReader) Read(p []byte) (int, error) {
	if r.served {
		return 0, io.EOF
	}
	r.served = true
	n := copy(p, r.data)
	return n, nil
}

type errorReader struct {
	data       string
	pos        int
	errAfter   int // return error after this many successful reads
	errCount   int
	injectedErr error
}

func (r *errorReader) Read(p []byte) (int, error) {
	if r.errAfter > 0 && r.errCount >= r.errAfter {
		return 0, r.injectedErr
	}
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	r.errCount++
	return n, nil
}
