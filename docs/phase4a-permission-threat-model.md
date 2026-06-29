# Phase 4A — Permission Threat Model

| # | Attack | Impact | Prevention | Detection | Residual Risk |
|---|--------|--------|------------|-----------|---------------|
| 1 | Guess short display code | Unauthorized approval | Opaque nonce required; code is NOT authenticator | Rate-limit invalid codes | Low — nonce is 256-bit random |
| 2 | Replay button callback | Duplicate approve/deny | Action token is one-time; registry tracks state | Already-resolved response | Low |
| 3 | Forward approval message | Cross-user approval | Controller identity bound at request time | Identity mismatch rejection | Low |
| 4 | Other WeChat user approves | Unauthorized | Conversation/controller binding | Audit log with hashed identity | Low |
| 5 | Group member approves | Unauthorized | Group chat approval forced false | Policy enforcement | Low |
| 6 | Cross-project approval | Session confusion | ProjectKey validated against request | 404/403 response | Low |
| 7 | Cross-session approval | Session confusion | SessionID validated | Rejection logged | Low |
| 8 | Old session approves new request | Stale binding | Controller bound at request creation | Expired binding rejection | Low |
| 9 | Duplicate allow/deny race | Double resolution | BeginResolve exactly-once; registry claims | Already-resolved | Low |
| 10 | Daemon restart: old callback | Replay | Nonces not persisted; PENDING_NOT_RECOVERED | Expired response | Low |
| 11 | Token leak in audit log | Credential exposure | Audit schema excludes raw input/token | Review | Low |
| 12 | Tool summary prompt injection | Misleading display | Ephemeral display details; sanitizer | Redaction | Medium — needs rigorous sanitizer |
| 13 | Malicious ToolInput mimics approval | False authorization | ToolInput never sent to WeChat | Display-only | Low |
| 14 | Expired request approval | Stale authorization | TTL enforced; ExpiresAt checked | Late response | Low |
| 15 | Callback payload tampering | Forged approval | Opaque action token verified server-side | Hash mismatch | Low |
| 16 | Local+remote race | Double RespondPermission | First valid claim wins; second fails | Already-resolved | Low |
| 17 | Active session switch mid-request | Wrong controller | Controller bound at request time, not active session | Identity mismatch | Low |
| 18 | Session deleted during pending | Orphaned request | Request cancelled on session delete | Cleanup | Low |
| 19 | Resolved event publish failure | Missing audit | Event published after agent response; best-effort | Retry | Low — resolution already happened |
| 20 | Agent responder failure | Hung turn | Status marked failed; no retry | Error logged | Medium — turn may hang |

## Residual Risk Summary

All 20 threats have mitigations. The two medium-residual items:
- #12: Tool summary sanitizer must be rigorously tested
- #20: Agent responder failure should time out (existing engine Turn timeout covers this)
