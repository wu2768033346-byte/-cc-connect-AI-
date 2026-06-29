# Phase 4C-2F1: Rollout Plan

## Phase Sequence

### Phase 4C-2F2A: Stream Consumer Minimal Extraction
**Goal:** Extract consumeAgentEventStream without behavior change.
**Scope:**
1. Create consumeAgentEventStream in agent/claudecode/stream_consumer.go (production, no build tag)
2. Modify readLoop to call consumeAgentEventStream
3. Verify existing tests pass: `go test ./agent/claudecode -count=20`
4. Add integrationtest characterization: old-path capture vs new-path output comparison
5. Remove old inline scanner loop code

**Acceptance:** All existing tests pass. Equivalence characterization shows identical output for all 22 golden fixtures.

### Phase 4C-2F2B: Raw JSONL Stream to Engine Pending
**Goal:** Prove synthetic JSONL stream → Engine pending chain.
**Scope:**
1. Use consumeAgentEventStream with synthetic bytes.Reader
2. Feed each emitted *core.Event to IntegrationTestEngineHarness
3. Verify pending creation for permission frames in stream
4. Verify non-permission frames in stream are skipped
5. Run 22 golden fixtures through Engine pending

**Acceptance:** `RAW_JSONL_STREAM_TO_ENGINE_PENDING_VALIDATED=true`

### Phase 4C-2F2C: Raw JSONL Stream to Synthetic Enforce
**Goal:** Prove synthetic JSONL stream → Enforce chain.
**Scope:**
1. Use consumeAgentEventStream → IntegrationTestEngineHarness → IntegrationTestEnforceHarness
2. Verify remote deny on permission frame from stream
3. Verify remote allow_once on permission frame from stream
4. Run race tests on stream events

**Acceptance:** `RAW_JSONL_STREAM_TO_SYNTHETIC_ENFORCE_VALIDATED=true`

**IMPORTANT: Even after 4C-2F2C completes:**
```
REAL_AGENT_PROCESS_STARTED=false
REAL_AGENT_EVENT_ORIGIN=false
READY_FOR_PHASE_4C3_DENY_CANARY=false
```

## Go/No-Go Gate: 4C-2F2A

READY_FOR_PHASE_4C2F2A_STREAM_EXTRACTION=true

Conditions met:
- Recommendation: Option B (stream consumer with emit callback)
- Risk: Low — no process lifecycle, event delivery, or scanner parameter changes
- Single implementation for production and test
- Behavior equivalence verifiable via golden fixtures
- Test entrypoint production-unreachable (integrationtest build tag)
- No network, WeChat, or Gateway exposure
- Rollback: revert session.go readLoop to inline code (one function call change)

READY_FOR_PHASE_4C2F2B_RAW_JSONL_TO_PENDING=false
  (Gated on 4C-2F2A completion with equivalence verification)

READY_FOR_PHASE_4C2F2C_RAW_JSONL_TO_ENFORCE=false
  (Gated on 4C-2F2B completion)

## Token Commit Failure Technical Debt

Carried forward from Phase 4C-2E2C-R:
```
TOKEN_COMMIT_FAILURE_SAME_RUN_TESTED=false
TOKEN_COMMIT_FAILURE_TEST_INJECTION_DEFERRED=true
```

This gap:
- Does NOT block scanner extraction (different subsystem)
- DOES block final production enforcement acceptance
- Requires future narrow ActionTokenStore interface or integrationtest fault injection

## Git Strategy

- Branch per phase (design/phase4c2f1-*, test/phase4c2f2a-*, etc.)
- Annotated tags at each phase completion
- No push until explicitly authorized
- Baseline commits referenced in each phase report
