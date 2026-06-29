// Package eventharness validates the core.EventPermissionRequest → Engine
// → pending → Synthetic Enforce → shared resolver → RespondPermission chain.
// NEVER uses raw JSONL, NEVER starts real Agent, NEVER executes real tools.
package eventharness

import (
	"sync"

	"github.com/chenhg5/cc-connect/core"
)

// FakeResponder records RespondPermission calls without executing anything.
type FakeResponder struct {
	mu             sync.Mutex
	CallCount      int
	LastRequestID  string
	LastBehavior   string
	LastUpdatedInput map[string]any
}

func (f *FakeResponder) RespondPermission(requestID string, result core.PermissionResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.CallCount++
	f.LastRequestID = requestID
	f.LastBehavior = result.Behavior
	f.LastUpdatedInput = result.UpdatedInput
	return nil
}

// Assertions captures key validation results.
type Assertions struct {
	CoreEventConstructed    bool
	RawJSONLProduced        bool
	SessionDecoderCalled    bool
	WireAdapterCalled       bool
	EventProcessorUsed      bool
	PendingCreatedByEngine  bool
	DirectPendingConstructed bool
	ResponderCallCount      int
	RemoteBridgeCalled      bool
	EnforceServiceCalled    bool
	RealAgentStarted        bool
	RealToolExecuted        bool
	ArmConsumed             bool
	TokenConsumed           bool
	PendingFinalState       string
}
