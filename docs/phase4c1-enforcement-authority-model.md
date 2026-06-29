# Phase 4C-1 Enforcement Authority Model

## Current Authority Paths (confirmed by code audit)

### Local path
EventPermissionRequest → pendingPermission → checkPermissionResponse →
tryBeginResolution (atomic claim) → submitPermissionDecision →
AgentSession.RespondPermission (shared resolver, engine.go:604)

### Remote Bridge path
RemoteDecisionCandidate → Token Reserve → ControllerLease validation →
pending lookup by Project+Session+RequestID → tryBeginResolution (atomic claim) →
submitPermissionDecisionAfterClaim (skips re-claim) →
AgentSession.RespondPermission (engine_remote_permission_bridge.go:189)

## Authority Model

LOCAL_PATH_REMAINS_AVAILABLE=true
REMOTE_PATH_CAN_WIN_ONLY_BY_ATOMIC_FIRST_CLAIM=true
LOCAL_ALWAYS_WINS=false
REMOTE_ALWAYS_WINS=false
RESPONDER_EXACTLY_ONCE_REQUIRED=true

Both local and remote are valid entries to the same pending. First valid claim wins.
Neither path has permanent priority. The shared authoritative resolver guarantees
exactly-one RespondPermission call regardless of which path wins.

## Risk Tiers

### Tier 0: Permanently Forbidden
- allow_all
- policy_update
- cross-session approval
- batch approval
- fuzzy "yes/ok" approval without code
- group chat approval
- unknown tool approval
- tool input override from WeChat message body

### Tier 1: Deny (lowest risk)
- Deny current exact RequestID only
- No tool execution
- Requires Controller, Token, Lease, TTL, atomic claim
- Canary phase first

### Tier 2: Allow-once (medium risk)
- Allow current exact RequestID only
- Uses UpdatedInput from pending (never from WeChat)
- Requires arm lease, tool whitelist, sandbox
- Single request budget
- Dual human confirmation

### Tier 3: Forbidden (permanent)
REMOTE_ALLOW_ALL_SUPPORTED=false
REMOTE_TOOL_INPUT_OVERRIDE_SUPPORTED=false
REMOTE_BATCH_APPROVAL_SUPPORTED=false

## Arm Mechanism

LOCAL_ARM_REQUIRED=true
REMOTE_CAN_ARM_ENFORCEMENT=false
ARM_LEASE_PERSISTED=false
ARM_LEASE_SURVIVES_RESTART=false
MAX_CANARY_REQUESTS_DEFAULT=1

Local terminal command creates one-time memory lease binding Project+Session+Action+tools.
TTL <= 10 min. Perishes on daemon restart. Cannot be created/refreshed via WeChat or 19082.

## Kill Switch Layers
1. Memory kill: cancel arm, revoke tokens, presentations → local path unaffected
2. Config kill: mode=disabled → restart picks up
3. Process kill: stop canary binary → restore production daemon

## Shadow vs Enforce Commands

SHADOW_AND_ENFORCE_COMMANDS_DISTINCT=true

Shadow: "允许 ABCDEF" / "拒绝 ABCDEF" (non-enforcing, records only)
Enforce: "执行允许 ABCDEF" / "执行拒绝 ABCDEF" (actually calls RespondPermission)
