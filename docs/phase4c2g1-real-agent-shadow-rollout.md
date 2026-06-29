# Phase 4C-2G1: Real Agent Shadow Rollout Plan

## Phase Sequence

### Phase 4C-2G2: Real Agent Shadow Trigger Implementation (Next)
1. Isolate HOME/USERPROFILE/CLAUDE_CONFIG_DIR
2. Create empty Claude config with no hooks
3. Start Claude CLI with canary prompt in isolated env
4. Capture first control_request via shadow observer
5. Terminate process, compare pre/post snapshots
6. Repeat 20 times, verify consistency

### Phase 4C-2G3: Real Agent → Engine Pending
1. Same isolation setup
2. Route real stdout through production consumeAgentEventStream
3. Feed resulting Event to Engine.processInteractiveEvents
4. Verify pendingPermission created
5. NO Enforce, NO Bridge, NO RespondPermission

### Phase 4C-2G4: Real Agent → Synthetic Enforcement (Future)
1. Full chain: real stdout → Engine pending → Enforce → Responder
2. Only after shadow phases are proven safe
3. Requires Token commit failure injection

## Go/No-Go Gates

### 4C-2G2 Gate (Shadow Trigger)
- Isolated env clearly defined → YES
- No real hooks reachable → YES
- Trigger deterministic → TBD (requires empirical validation)
- Process termination reliable → YES (existing Close path)
- Pre/post snapshots show no contamination → TBD
- Risk: medium → acceptable for canary

### Post-4C-2G3 Gate (Engine Pending)
- 20/20 consistent control_request events
- All events have valid fields
- No real tool execution
- No production daemon impact

### Post-4C-2G4 Gate (Enforcement)
- Token commit failure tested
- Production WeChat not connected
- All canary phases passed
- Ready for controlled production deployment design

## Rollback Capability

Each phase is isolated:
- Isolated temp directories removed after test
- No production config modified
- No production daemon restarted
- Process tree terminated via existing Close path
- Windows Job Object ensures child cleanup

## Build Tag Strategy

Shadow trigger tests: `//go:build integrationtest` (same as existing offline tests)
No new production code paths created for canary testing.
Production binary continues to exclude integrationtest symbols.

## Current Phase Status

READY_FOR_PHASE_4C2G2_REAL_AGENT_SHADOW_TRIGGER=true
READY_FOR_PHASE_4C3_DENY_CANARY=false
READY_FOR_PRODUCTION_ENFORCEMENT=false

BUILD_TAGGED_STREAM_SEAM_USED_FOR_REAL_ORIGIN=false
SYNTHETIC_READER_USED_FOR_REAL_ORIGIN=false
