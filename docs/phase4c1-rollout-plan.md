# Phase 4C-1 Rollout Plan

## Current Baseline

BASELINE_COMMIT=608e219
PHASE_4B3B2_FROZEN=true
PRODUCTION_REMOTE_APPROVAL_MODE=disabled
SAFE_DETERMINISTIC_REAL_PERMISSION_TRIGGER=false
REAL_AGENT_PERMISSION_CANARY_CURRENTLY_FEASIBLE=false
BLOCKING_REASON=No safe deterministic way to trigger real Agent permission request without running real Claude Code on user workspace

## Phase Gates

### Phase 4C-2: Synthetic Enforce Harness
GO: YES — shared resolver proven, atomic claim proven, arm/kill-switch design complete.
NO production changes. Fake AgentSession only.

### Phase 4C-3: Deny-only Real Canary
GO: NO — blocked by SAFE_DETERMINISTIC_REAL_PERMISSION_TRIGGER=false.
Cannot guarantee a real permission request will be generated without dangerous commands.

### Phase 4C-4: Allow-once Real Canary
GO: NO — blocked by 4C-3 and same trigger issue.

### Production Enforce
READY_FOR_PRODUCTION_ENFORCEMENT=false — blocked by all real canary gates.

## Implementation Sequence

1. 4C-2: Synthetic Enforce Harness (synthetic AgentSession, fake transport)
2. Audit safe real trigger (separate investigation phase)
3. 4C-3: Deny-only Canary (only if trigger found)
4. 4C-4: Allow-once Canary (only if deny passes)
5. Production Enforce rollout (only after all canaries pass)
