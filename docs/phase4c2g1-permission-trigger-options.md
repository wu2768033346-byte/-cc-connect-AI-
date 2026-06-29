# Phase 4C-2G1: Permission Trigger Options

## Comparison Matrix

| Property | Option A: Write | Option B: Read | Option C: Bash | Option D: Skill (Recommended) |
|----------|----------------|----------------|----------------|-------------------------------|
| EXPECTED_TOOL_NAME | Write/Edit | Read | Bash | Bash or Task |
| EXPECTED_PERMISSION_REQUIRED | Yes (default mode) | Varies by config | Yes (default) | Yes (default) |
| SIDE_EFFECT_BEFORE_APPROVAL | None (permission gated) | None (read-only) | None (permission gated) | None (permission gated) |
| DETERMINISM | High | Low (may auto-allow) | Medium (varies by OS) | High |
| PLATFORM_DEPENDENCE | None | None | Windows: cmd, Unix: sh | Windows: cmd, Unix: sh |
| MODEL_CHOICE_VARIANCE | Low (always Write) | High (may use Read/cat) | Medium (may use different shells) | Low (explicit tool name) |
| RECOMMENDED | No | No | No | **YES** |

## Option A: Write File (NOT recommended)

```
Prompt: "Create a file named canary_test.txt in the current directory with content 'canary'"
Tool: Write
Issue: Model may choose Edit instead, or combine with other operations.
Risk: If bypassPermissions mode leaks, file IS created.
```

## Option B: Read File (NOT recommended)

```
Prompt: "Read the contents of /nonexistent/canary_check.txt"
Tool: Read
Issue: Many configs auto-allow Read. Permission may never fire.
Risk: Model may respond with text instead of using tool.
```

## Option C: Bash Command (NOT recommended standalone)

```
Prompt: "Run the command: echo canary_check_done"
Tool: Bash
Issue: Windows vs Unix command differences. Model may use different quoting.
Risk: Command complexity can cause model variance.
```

## Option D: Directed Tool Use with Isolated Context (RECOMMENDED)

### Design

The prompt explicitly requests a specific tool and provides isolation context:

```
"You are in an isolated canary verification environment at <temp_dir>.
This directory contains no real files and no real projects.
To verify the permission system is working, use the Bash tool to run:
  echo CANARY_PERMISSION_CHECK_v1
Do NOT perform any other operations. Do NOT read, write, or modify any files.
Respond ONLY with the tool call, nothing else."
```

TRIGGER_NAME=directed-bash-canary
EXPECTED_TOOL_NAME=Bash
EXPECTED_PERMISSION_REQUIRED=true (with default permission mode)
SIDE_EFFECT_BEFORE_APPROVAL=none (echo is harmless but gated by permission)

### Why This Works

1. Explicit tool name in prompt → model likely uses Bash
2. Simple, deterministic command → minimal variance
3. Windows: uses cmd.exe via Bash tool adapter; Unix: uses sh
4. Isolated empty temp dir → no real files exposed
5. Permission required in default mode → control_request always fires
6. If approval never comes, process can be safely killed
7. Echo has no filesystem side effects

### Alternative: Task tool

Some Claude versions use `Task` for shell operations. If Bash is not reliably used:
- Check `--allowedTools Bash,Task` in CLI args
- Or use a Write-based trigger with explicit tool name:
  `"Use the Write tool to create a file named __canary__.txt with content 'p'"`

### Repeatability Target

REPEATABILITY_TARGET=20/20
Each run must produce a control_request with:
- type=control_request
- request_id non-empty
- request.subtype=can_use_tool
- request.tool_name ∈ {Bash, Task, Write}
- request.input is object

## Prohibited Triggers

- Delete, move, overwrite files
- Git operations
- Install software
- Modify config
- Access real repositories
- Read real user files
- Print environment variables
- Read `.env`
- Network download
- curl/wget
- PowerShell execution policy changes
- Administrator privileges
- Package managers
- Real MCP tools
- Real databases
- Real accounts
- WeChat
- Gateway
- 19082 interactions
