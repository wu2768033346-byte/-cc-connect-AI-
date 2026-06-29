package permission

import "context"

// PermissionResponder is the narrowest interface for responding to a
// permission request. It is NOT the same as AgentSession.RespondPermission.
// The Coordinator owns the mapping from PermissionRequestID to responder.
//
// Implementations must be safe for a single call — the Coordinator
// guarantees at most one invocation per request.
type PermissionResponder interface {
	// RespondPermission sends a decision to the agent (or other backend).
	// agentRequestID is the agent-provided request ID.
	RespondPermission(ctx context.Context, agentRequestID string, decision Decision) error
}

// FakeResponder is a test double that records calls.
type FakeResponder struct {
	AllowCalls    int
	DenyCalls     int
	AllowAllCalls int
	LastDecision  Decision
	LastRequestID string
	Err           error // if set, RespondPermission returns this error
}

func (f *FakeResponder) RespondPermission(_ context.Context, agentRequestID string, decision Decision) error {
	f.LastRequestID = agentRequestID
	f.LastDecision = decision
	switch decision {
	case DecisionAllow:
		f.AllowCalls++
	case DecisionDeny:
		f.DenyCalls++
	case DecisionAllowAll:
		f.AllowAllCalls++
	}
	return f.Err
}

// TotalCalls returns the sum of all decision calls.
func (f *FakeResponder) TotalCalls() int {
	return f.AllowCalls + f.DenyCalls + f.AllowAllCalls
}
