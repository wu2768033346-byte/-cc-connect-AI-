package enforcecanary

import (
	"time"
)

// PolicyGate validates that a remote enforcement request is authorized.
// Checks: kill switch, arm, project/session/binding, action, tools, pending state.
type PolicyGate struct {
	killed bool
}

func NewPolicyGate() *PolicyGate { return &PolicyGate{} }

func (g *PolicyGate) IsKilled() bool           { return g.killed }
func (g *PolicyGate) Kill()                    { g.killed = true }
func (g *PolicyGate) ResetForTest()            { g.killed = false }

// Validate checks all policy conditions in order.
func (g *PolicyGate) Validate(
	arm *ArmLease,
	project, session, bindingID, requestID, toolName string,
	action EnforceAction,
	pendingExists bool,
	pendingRequestID string,
	now time.Time,
) EnforceResult {
	// 1. Kill switch
	if g.killed {
		return ResultKilled
	}
	// 2. Arm exists and active
	if arm == nil {
		return ResultArmRevoked
	}
	if arm.Status != ArmActive {
		return ResultArmRevoked
	}
	if now.After(arm.ExpiresAt) {
		return ResultArmExpired
	}
	// 3. Project/session/binding exact match
	if arm.ProjectKey != project {
		return ResultPolicyDenied
	}
	if arm.CanonicalSessionID != session {
		return ResultPolicyDenied
	}
	if arm.ControllerBindingID != bindingID {
		return ResultPolicyDenied
	}
	// 4. Action allowed
	actionAllowed := false
	for _, a := range arm.AllowedActions {
		if a == action {
			actionAllowed = true
			break
		}
	}
	if !actionAllowed {
		return ResultPolicyDenied
	}
	// 5. Action must be deny or allow_once
	if action != ActionDeny && action != ActionAllowOnce {
		return ResultPolicyDenied
	}
	// 6. Tool in whitelist
	if len(arm.AllowedTools) > 0 {
		toolAllowed := false
		for _, t := range arm.AllowedTools {
			if t == toolName {
				toolAllowed = true
				break
			}
		}
		if !toolAllowed {
			return ResultPolicyDenied
		}
	}
	// 7. Pending must exist and match RequestID
	if !pendingExists {
		return ResultStaleRequest
	}
	if pendingRequestID != requestID {
		return ResultStaleRequest
	}
	// 8. Arm must have remaining budget
	if arm.RemainingRequests <= 0 {
		return ResultArmConsumed
	}
	return "" // empty = passed
}
