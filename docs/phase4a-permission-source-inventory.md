# Phase 4A — Permission Source Inventory

## Current Authoritative Path

CURRENT_AUTHORITATIVE_PERMISSION_PATH=
  Agent EventPermissionRequest
  → engine.go processInteractiveEvents (interactive) or unsolicited reader
  → Engine.sendPermissionPrompt (platform notification)
  → Platform user response (button/text)
  → Engine.checkPermissionResponse
  → agentSession.RespondPermission (the ONLY caller)
  → pendingPermission.resolve() (sync.Once, releases waiter)

LEGACY_PENDING_PERMISSION_AUTHORITATIVE=true

## Coordinator Status

COORDINATOR_AUTHORITATIVE=false
  PermissionCoordinator.Resolve() exists but is NOT wired into production
  engine path. It is currently used only in:
  - Gateway Lab V2 composition (shadow observation)
  - Unit tests

COORDINATOR_HAS_EXACTLY_ONCE=true (BeginResolve/registry)

## ShadowTracker

SHADOW_TRACKER_OBSERVATION_ONLY=true
  PermissionShadowTracker publishes to SessionEventHub for readonly
  observers (ccw). It does NOT call RespondPermission or resolve pending.

## RespondPermission Call Sites

REAL_RESPOND_PERMISSION_CALL_COUNT_PER_REQUEST=1 (exactly once per request)
  Called only from: engine.go lines 3107, 3134, 3145, 3156 (interactive)
  and line 4271 (unsolicited reader)

## Wait Mechanism

ENGINE_WAIT_RELEASE_MECHANISM=
  pendingPermission.Resolved channel (line 536)
  Closed by pendingPermission.resolve() (sync.Once, line 576)
  Interactive event loop blocks on <-pending.Resolved

## Dual Responder Risk

DUAL_RESPONDER_RISK_IDENTIFIED=true
  If both engine.go AND Coordinator.Resolve call RespondPermission:
  - Second call would fail (AgentSession likely rejects duplicate)
  - pending.Resolved might not be closed
  - Engine would hang
  Solution: Coordinator must also call pendingPermission.resolve()
  OR Coordinator path must be the ONLY path.
