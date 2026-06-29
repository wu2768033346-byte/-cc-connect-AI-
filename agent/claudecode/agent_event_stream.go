package claudecode

import (
	"bufio"
	"io"
)

// consumeAgentEventStream reads JSONL text lines from r, calling
// handleLine for each non-empty line.  Scanner configuration mirrors
// the production stdout reader: bufio.ScanLines, 64 KiB initial / 10 MiB
// maximum buffer.
//
// The caller is responsible for:
//   - reader lifecycle (open, close, unblock)
//   - context and process management
//   - error classification (context cancellation, process exit, genuine I/O)
//   - event-channel lifecycle
//
// Returns scanner.Err() — nil on clean EOF, non-nil on I/O or token errors.
// This function does NOT accept context, close the reader, start goroutines,
// or own process lifecycle.
//
// This is the SINGLE production implementation used by both the stdout
// read loop and (via build-tagged wrapper) offline integration tests.
func consumeAgentEventStream(r io.Reader, handleLine func(string)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		handleLine(scanner.Text())
	}
	return scanner.Err()
}
