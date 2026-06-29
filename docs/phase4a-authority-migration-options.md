# Phase 4A — Authority Migration Options

## Scheme A: Legacy Bridge

WeChat approval commands are converted into the same internal response
format as current platform buttons/text, entering `checkPermissionResponse`.

ARCHITECTURE_A_LEGACY_BRIDGE_SAFE=true
| Files modified       | ~3 (engine.go, weixin adapter, new command parser) |
| Changes approval     | No — same checkPermissionResponse path |
| Exactly-once         | Yes — pendingPermission.resolveOnce |
| pending waiter       | Released by existing resolve() |
| Local approval       | Fully compatible (same code path) |
| Remote approval      | Injected as synthetic platform message |
| Cross-session        | Guarded by existing pending identity |
| Rollback complexity  | Low (feature flag disable) |
| Production risk      | Low — existing code paths unchanged |

## Scheme B: Coordinator Authority

All sources call PermissionCoordinator.Resolve, which is the ONLY
entry point that calls agentSession.RespondPermission.

ARCHITECTURE_B_COORDINATOR_AUTHORITY_SAFE=true
| Files modified       | ~8 (engine.go, coordinator, permission/*, main.go) |
| Changes approval     | Yes — all paths now go through Coordinator |
| Exactly-once         | Yes — Coordinator.BeginResolve |
| pending waiter       | Coordinator must also call pending.resolve() |
| Local approval       | Must be re-routed through Coordinator |
| Remote approval      | Native support (Coordinator designed for this) |
| Cross-session        | Coordinator validates SessionIdentity |
| Rollback complexity  | Medium (plumbing reversed) |
| Production risk      | Medium — changes to engine interactive path |

## Scheme C: Dual Authority (REJECTED)

ARCHITECTURE_C_DUAL_AUTHORITY_ALLOWED=false
  Reason: Both legacy pendingPermission and Coordinator may independently
  call agentSession.RespondPermission. The second call fails, and the
  pending.Resolved channel may or may not be closed, causing engine hangs.
  No benefit over A or B, only risk.

## Recommendation

RECOMMENDED_AUTHORITY_MODEL=A
RECOMMENDATION_REASON=
  Scheme A (Legacy Bridge) preserves the existing battle-tested permission
  path. WeChat approval is injected as a synthetic platform response that
  flows through the same `checkPermissionResponse` function. This is the
  lowest-risk approach for MVP. Scheme B is the long-term target but
  should follow after Scheme A is validated in production, with a
  separate migration phase.
