//go:build integrationtest

package claudecode

import (
	"context"
	"io"

	"github.com/chenhg5/cc-connect/core"
)

// newIntegrationTestNoopPermissionHookRunner creates a ccPermissionHookRunner
// that NEVER reads user config, NEVER loads real hooks, and NEVER executes
// external commands.  Its sync.Once is pre-fired so loadSettings() is never
// called, and settings stays nil — tryHook returns false immediately.
//
// This is ONLY compiled with -tags=integrationtest.
func newIntegrationTestNoopPermissionHookRunner() *ccPermissionHookRunner {
	r := &ccPermissionHookRunner{
		workDir: "",
	}
	r.once.Do(func() {}) // mark once as consumed; loadSettings never runs
	return r
}

// IntegrationTestConsumeAgentJSONLStream feeds raw JSONL bytes from r
// through the production stream consumer and event dispatch chain:
//
//   consumeAgentEventStream(r, session.handleReadLoopLine)
//     → decodeAgentFrame → switch dispatch → cs.events channel
//
// Returns all events emitted by the production path and the scanner error.
// Uses a minimal claudeSession with zero-valued defaults (no auto-approve,
// no hooks, no process) — events flow through to the channel unmodified.
//
// This function is ONLY compiled with -tags=integrationtest.
func IntegrationTestConsumeAgentJSONLStream(r io.Reader) ([]core.Event, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cs := &claudeSession{
		events:  make(chan core.Event, 64),
		ctx:     ctx,
		cancel:  cancel,
		ccHooks: newIntegrationTestNoopPermissionHookRunner(), // non-nil, zero hooks, never execs
	}

	// Goroutine to drain and capture events
	var events []core.Event
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for evt := range cs.events {
			events = append(events, evt)
		}
	}()

	// Production stream consumer calls handleReadLoopLine which dispatches
	// to handleSystem/handleAssistant/handleControlRequest/etc.
	err := consumeAgentEventStream(r, cs.handleReadLoopLine)

	// Close events channel and wait for drain to complete
	close(cs.events)
	<-drainDone

	return events, err
}
