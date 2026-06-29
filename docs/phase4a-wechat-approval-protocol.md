# Phase 4A — WeChat Approval Protocol

## Session Gateway Boundary

SESSION_GATEWAY_WRITE_COMMANDS_ADDED=false
CCW_CAN_RESOLVE_PERMISSION=false
WECHAT_APPROVAL_USES_INTERNAL_PLATFORM_PATH=true
PRODUCTION_GATEWAY_REMAINS_READ_ONLY=true
  19082 continues to serve read-only subscribe/read events only.

## Approval Controller Model

APPROVAL_CONTROLLER_MODEL=single_bound_controller
MULTIPLE_READONLY_WATCHERS_ALLOWED=true (ccw, multiple sessions)
MULTIPLE_APPROVAL_CONTROLLERS_ALLOWED=false (exactly one)
ACTIVE_SESSION_ALONE_SUFFICIENT=false
GROUP_CHAT_APPROVAL_ALLOWED=false
CONTROLLER_BOUND_AT_REQUEST_TIME=true
NO_CONTROLLER_BEHAVIOR=record_event_only_no_action_prompt

## MVP Command Format

### Allow
```
允许 P7K4M2
```

### Deny
```
拒绝 P7K4M2
```

MVP_ALLOW_ALL_SUPPORTED=false
AMBIGUOUS_YES_NO_REJECTED=true
EXACT_COMMAND_REQUIRED=true
DISPLAY_CODE_IS_AUTHENTICATOR=false (short code only for display)
OPAQUE_NONCE_REQUIRED=true

## Protocol Fields

| Field | Purpose | Security |
|-------|---------|----------|
| PermissionRequestID | Internal canonical ID | Server-authoritative |
| DisplayCode | Short user-visible code | NOT an authenticator |
| ApprovalNonce | High-entropy, one-time | Prevents guessing/replay |
| ProjectKey | Scoped project | Cross-project rejection |
| SessionID | Canonical session | Session binding |
| ControllerIdentity | WeChat user/conversation hash | Authorization |
| ExpiresAt | 120s TTL | Prevents stale approvals |

DEFAULT_TTL_SECONDS=120
LATE_RESPONSE_BEHAVIOR=return_expired_request
DUPLICATE_RESPONSE_BEHAVIOR=return_already_resolved

## Button Protocol

WECHAT_BUTTON_CALLBACK_SUPPORTED=audit_required
BUTTON_PAYLOAD_OPAQUE=true (action token only, no raw input)
PLAIN_TEXT_FALLBACK_SUPPORTED=true
APPROVAL_COMMAND_FORWARDED_TO_AGENT=false
MULTIPLE_PENDING_WITHOUT_CODE_REJECTED=true

## DisplayDetails Sanitization

RAW_TOOL_INPUT_SENT_TO_WECHAT=false
DISPLAY_DETAILS_EPHEMERAL=true
TOOL_SUMMARY_ALLOWLIST_DEFINED=true
SECRET_REDACTION_REQUIRED=true
UNSAFE_SUMMARY_FALLBACK_DEFINED=true

### Allowed fields
- tool name
- project display name
- session display name
- one-line sanitized summary
- risk classification
- expiry time
- short display code

### Redacted fields
- Token/API key, env values, cookie, authorization header
- Full file content, full prompt, full Bash command
- Absolute paths with usernames, WeChat user ID
- AgentSessionID, raw ToolInput JSON

### Unsafe fallback
"该工具请求包含不可安全展示的参数，请在本地终端审查。"
