# Phase 4C-2G1: Real Agent Risk Assessment

## Risk: REAL_AGENT_TRIGGER_RISK=medium

### Risk Factors

| Factor | Level | Mitigation |
|--------|-------|------------|
| Environment inheritance | High | Isolated HOME/USERPROFILE/CLAUDE_CONFIG_DIR |
| User hook execution | High | No-op hook runner + CC_CONNECT_PERMISSION_HOOK_SKIP |
| Real API credentials | Medium | Inherited from config env but never used for tool execution |
| Model network requests | Medium | Required for model inference; canary prompt is minimal |
| Project file exposure | Low | Empty temp workDir, no project .claude |
| Process tree leak | Medium | Windows Job Object + CREATE_NEW_PROCESS_GROUP |
| Tool side effects | Low | Echo command, zero filesystem impact |
| Production daemon impact | Low | Separate process, no shared state |

### Go/No-Go Assessment

READY_FOR_PHASE_4C2G2_REAL_AGENT_SHADOW_TRIGGER=true

**Conditions met:**
- Isolated HOME/USERPROFILE/CLAUDE_CONFIG_DIR via config env
- No-op hook runner for cc-connect side
- CC_CONNECT_PERMISSION_HOOK_SKIP for child process
- Empty temp workDir
- Pre/post filesystem/process snapshot plan
- Process termination via existing Kill mechanism (session.go Close)
- Shadow capture only — no Enforce, no Bridge, no RespondPermission
- Only echo command — no filesystem side effects

**Conditions NOT met (deferred):**
- Token commit failure testing (deferred from 4C-2E2C-R)
- Synthetic Weixin UI integration (parser bypassed)
- Production deployment readiness
- Real WeChat connectivity

## First Trigger Mode

FIRST_REAL_TRIGGER_MODE=shadow_capture_only
REMOTE_ENFORCEMENT_ENABLED=false
RESPOND_PERMISSION_CALLED=false
WEIXIN_NOTIFICATION_SENT=false

The first real agent trigger will ONLY:
1. Start Claude CLI in isolated environment with canary prompt
2. Capture the first control_request event from stdout
3. Verify event fields are valid
4. Terminate the process immediately
5. Compare pre/post snapshots

No Arm, Token, Presentation, Bridge, Enforce, or RespondPermission calls.

## Process Termination

PROCESS_TERMINATION_OWNER=claudeSession.Close (session.go:1081-1138)
PROCESS_WAIT_REQUIRED=true
STDOUT_DRAIN_STRATEGY=readLoop drains until scanner.Scan returns false
STDERR_DRAIN_STRATEGY=bytes.Buffer captured in finishReadLoop
CHILD_PROCESS_TREE_CONTROL=Windows: CREATE_NEW_PROCESS_GROUP + TerminateProcess; Unix: Setpgid + kill(-pid)
PROCESS_LEAK_RISK=medium (mitigated by Job Object on Windows, process group on Unix)
TERMINATION_TIMEOUT=120s default graceful stop, 5s SIGTERM grace, then SIGKILL

## Observer Design

Read-only observer records:
- Frame type and subtype
- RequestID (non-empty check)
- ToolName
- Input key names (not values)
- Timestamp
- Safe hash of ToolInput

Observer must NOT:
- Claim pending
- Write Tokens or Arms
- Call Bridge or Responder

## Pre/Post Snapshots

PRE_POST_FILESYSTEM_SNAPSHOT=true (temp dir file list + hashes)
PRE_POST_PROCESS_SNAPSHOT=true (process list before/after)
PRE_POST_PRODUCTION_HASH_CHECK=true (production binary and config unchanged)
PRE_POST_USER_CONFIG_HASH_CHECK=true (real user config files untouched)
PRE_POST_NETWORK_SNAPSHOT=true (no unexpected connections)

## Hook Isolation

REAL_AGENT_INTERNAL_HOOKS_DISABLED=true (empty settings.json in isolated CLAUDE_CONFIG_DIR)
CC_CONNECT_PERMISSION_HOOKS_DISABLED=true (no-op hook runner, isolated workDir)
NO_OS_NOTIFICATION_EXPECTED=true
NO_EXTERNAL_HOOK_COMMAND_EXPECTED=true
