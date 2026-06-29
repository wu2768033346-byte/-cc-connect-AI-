# Phase 4C-2G1: Agent Environment Isolation Design

## Current Environment Inheritance

session.go:347: `env := os.Environ()` — child process inherits ALL parent env vars.
session.go:364: `core.FilterEnvForSpawn(env, spawnOpts)` — only filters for `run_as_user`.

**Without `run_as_user`, the child process sees:**
- Full `PATH`, `HOME`, `USERPROFILE`, `APPDATA`, `TEMP`, `TMP`
- All `ANTHROPIC_*` credentials from config env
- `CC_CONNECT_PERMISSION_HOOK_SKIP=1` (added at session.go:359)

**With `run_as_user`:**
- Only `DefaultEnvAllowlist` vars survive (LANG, LC_*, TERM)
- `HOME`, `USER`, `PATH` overridden by `sudo -i`

## Claude Config Resolution

claudecode.go:971 `claudeConfigHomeDir()`:
1. `CLAUDE_CONFIG_DIR` env var (if set)
2. `os.UserHomeDir()/.claude` (fallback)

On Windows: `C:\Users\<user>\.claude`
This directory contains `settings.json`, `settings.local.json`, `CLAUDE.md`, `skills/`, `commands/`.

## Required Isolation

ISOLATED_WORKDIR_REQUIRED=true — temp directory, no project files
ISOLATED_HOME_REQUIRED=true — temp directory, no real user files
ISOLATED_USERPROFILE_REQUIRED=true — same temp directory on Windows
ISOLATED_CLAUDE_CONFIG_REQUIRED=true — empty `.claude/` with no hooks

REAL_USER_HOOKS_DISABLED=true — empty settings.json
REAL_USER_MCP_DISABLED=true — no MCP config in isolated config
REAL_USER_PLUGINS_DISABLED=true — no plugin config
REAL_PROJECT_FILES_EXPOSED=false — workDir is empty temp dir

## Implementation Strategy

1. Set `CLAUDE_CONFIG_DIR=<isolated_temp>/.claude` in config env
2. Set `HOME=<isolated_temp>` (Unix) or `USERPROFILE=<isolated_temp>` (Windows)
3. Create empty `settings.json` in isolated Claude config dir
4. Set `workDir` to a separate empty temp dir
5. Pass isolated env vars via the existing `opts["env"]` mechanism
6. cc-connect's own ccPermissionHookRunner: use existing No-Op runner pattern
   (build-tagged, or via workDir pointing to empty config)
7. `CC_CONNECT_PERMISSION_HOOK_SKIP=1` already set on child process

## Config Files NOT Accessible In Isolation

- `~/.claude/settings.json` → replaced by empty isolated version
- `~/.claude/settings.local.json` → not created in isolated dir
- `<workDir>/.claude/settings.json` → not created (empty workDir)
- `<workDir>/.claude/CLAUDE.md` → not created
- `~/.claude/CLAUDE.md` → not created in isolated HOME
- `~/.claude/skills/` → not created
- `<workDir>/.claude/skills/` → not created

## Verified Environment Variables

| Variable | Source | Verified |
|----------|--------|----------|
| CLAUDE_CONFIG_DIR | claudecode.go:972 | Code audit |
| HOME | Go os.UserHomeDir() | Standard |
| USERPROFILE | Go os.UserHomeDir() (Windows) | Standard |
| CC_CONNECT_PERMISSION_HOOK_SKIP | session.go:359 | Code audit |

UNVERIFIED (not referenced in codebase):
- CLAUDE_CONFIG_HOME
- XDG_CONFIG_HOME
- APPDATA (for Claude config)
