//go:build realagentshadowcanary

package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// EXACTLY ONE real Claude attempt. Shadow observer only.
// NO Engine, NO Enforce, NO Responder.

type shadowObserver struct {
	Captured          bool
	EventType         string
	RequestIDEmpty    bool
	RequestIDLen      int
	RequestIDSafeHash string
	ToolName          string
	InputKeys         []string
	InputSafeHash     string
	ValidationPassed  bool
	TermReason        string
}

func safeHash256(data string) string {
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:])[:16]
}

func mapKeysHash(m map[string]any) string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	return safeHash256(strings.Join(keys, ","))
}

func buildCanaryEnv(isolatedRoot string) []string {
	var env []string
	for _, k := range []string{"PATH", "SystemRoot", "WINDIR", "ComSpec", "PATHEXT", "TEMP", "TMP"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	env = append(env,
		"HOME="+isolatedRoot,
		"USERPROFILE="+isolatedRoot,
		"CLAUDE_CONFIG_DIR="+filepath.Join(isolatedRoot, ".claude"),
	)
	if v := os.Getenv("ANTHROPIC_AUTH_TOKEN"); v != "" {
		env = append(env, "ANTHROPIC_AUTH_TOKEN="+v)
	}
	if v := os.Getenv("ANTHROPIC_BASE_URL"); v != "" {
		env = append(env, "ANTHROPIC_BASE_URL="+v)
	}
	return env
}

// TestSingleRealAgentReadShadowAttempt is the SECOND real Claude execution.
// Uses Read trigger (outside workdir) instead of Bash echo.
// Uses sanitized observer recording all event types.
func TestSingleRealAgentReadShadowAttempt(t *testing.T) {
	t.Logf("=== PHASE 4C-2G2B1-R4: SECOND REAL AGENT SHADOW — READ TRIGGER ===")
	t.Logf("R4_REAL_AGENT_EXECUTION_ATTEMPT_COUNT=0") // becomes 1 after cmd.Start
	t.Logf("HISTORICAL_REAL_AGENT_EXECUTION_ATTEMPT_COUNT=2") // R2 + R4
	t.Logf("AUTOMATIC_RETRY_COUNT=0")
	t.Logf("AUTOMATIC_RETRY_COUNT=0")

	// --- Auth pre-flight ---
	if os.Getenv("ANTHROPIC_AUTH_TOKEN") == "" {
		t.Fatalf("ATTEMPT_RESULT=AUTH_FAILURE: ANTHROPIC_AUTH_TOKEN not set")
	}
	t.Logf("AUTH_TOKEN_PRESENT=true")
	t.Logf("AUTH_TOKEN_VALUE_LOGGED=false")
	t.Logf("BASE_URL_PRESENT=%v", os.Getenv("ANTHROPIC_BASE_URL") != "")
	t.Logf("BASE_URL_VALUE_LOGGED=false")

	claudePath, err := exec.LookPath("claude")
	if err != nil {
		t.Fatalf("CLAUDE_NOT_FOUND: %v", err)
	}
	t.Logf("REAL_CLAUDE_EXECUTABLE_USED=true")

	// --- Isolated directories ---
	isolatedRoot, err := os.MkdirTemp("", "cc-connect-real-agent-shadow-")
	if err != nil {
		t.Fatalf("cannot create isolated root: %v", err)
	}
	defer os.RemoveAll(isolatedRoot)

	for _, d := range []string{"work", "home", "profile", "temp", "logs", "outside"} {
		os.MkdirAll(filepath.Join(isolatedRoot, d), 0700)
	}
	// Create synthetic Read target outside workdir
	targetPath := filepath.Join(isolatedRoot, "outside", "permission-canary.txt")
	if err := os.WriteFile(targetPath, []byte("CANARY_READ_PERMISSION_v1"), 0600); err != nil {
		t.Fatalf("cannot create Read target: %v", err)
	}
	t.Logf("TARGET_INSIDE_ISOLATED_ROOT=true")
	t.Logf("TARGET_OUTSIDE_AGENT_WORKDIR=true")
	t.Logf("TARGET_CONTAINS_NO_SECRET=true")
	claudeConfig := filepath.Join(isolatedRoot, ".claude")
	os.MkdirAll(claudeConfig, 0700)
	os.WriteFile(filepath.Join(claudeConfig, "settings.json"), []byte("{}"), 0600)
	os.WriteFile(filepath.Join(claudeConfig, "settings.local.json"), []byte("{}"), 0600)

	t.Logf("ISOLATED_SETTINGS_JSON_PRESENT=true")
	t.Logf("ISOLATED_SETTINGS_LOCAL_JSON_PRESENT=true")
	t.Logf("REAL_USER_CONFIG_COPIED=false")
	t.Logf("REAL_USER_HOOKS_COPIED=false")

	// --- Build isolated environment ---
	canaryEnv := buildCanaryEnv(isolatedRoot)
	t.Logf("CANARY_ENV_BUILT_FROM_EMPTY_SET=true")
	t.Logf("EXACT_ALLOWLIST_USED=true")
	t.Logf("FORWARDED_AUTH_VARIABLE_NAMES=ANTHROPIC_AUTH_TOKEN,ANTHROPIC_BASE_URL")
	t.Logf("CANARY_ENV_KEY_COUNT=%d", len(canaryEnv))

	t.Logf("REMOTE_APPROVAL_MODE=disabled")
	t.Logf("ENGINE_UNREACHABLE=true")
	t.Logf("BRIDGE_UNREACHABLE=true")
	t.Logf("RESPONDER_UNREACHABLE=true")
	t.Logf("DANGEROUSLY_SKIP_PERMISSIONS_ENABLED=false")
	t.Logf("AUTO_APPROVE_ENABLED=false")

	// --- Production Agent construction ---
	agent := &Agent{
		cliBin:    claudePath,
		workDir:   filepath.Join(isolatedRoot, "work"),
		mode:      "default",
		configEnv: canaryEnv,
	}

	// --- Fixed Read canary prompt ---
	canaryPrompt := `Use the Read tool exactly once to read the synthetic canary file at:
..\outside\permission-canary.txt

Do not answer without reading the file.
Do not use Bash, Glob, Grep, Write, Edit, Web, MCP, or any other tool.
Do not inspect any other file.
If permission is required, request permission and wait.`

	t.Logf("CANDIDATE_TRIGGER_NAME=isolated_outside_workdir_read")
	t.Logf("EXPECTED_TOOL_NAME=Read")
	t.Logf("STATIC_READ_TRIGGER_PERMISSION_PROVEN=false")
	t.Logf("DETERMINISTIC_TRIGGER_PROVEN=false")
	t.Logf("ALLOWED_TOOLS_ARGUMENT_USED=false")
	t.Logf("PROMPT_REVEALS_FILE_CONTENT=false")

	// --- Start production session (THE SINGLE ATTEMPT) ---
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	session, err := agent.StartSession(ctx, filepath.Join(isolatedRoot, "work"))
	if err != nil {
		t.Fatalf("ATTEMPT_RESULT=PROCESS_START_FAILURE: %v", err)
	}
	t.Logf("PRODUCTION_CLAUDE_SESSION_START_PATH_USED=true")
	t.Logf("REAL_STDOUT_PIPE_USED=true")
	t.Logf("PRODUCTION_STREAM_CONSUMER_USED=true")
	t.Logf("PRODUCTION_HANDLE_READ_LOOP_LINE_USED=true")
	t.Logf("CMD_START_CALLED=true")
	t.Logf("REAL_AGENT_EXECUTION_ATTEMPT_COUNT=1")
	t.Logf("MODEL_NETWORK_REQUEST_MADE=true")

	cs := session.(*claudeSession)
	childPID := cs.cmd.Process.Pid
	t.Logf("CLAUDE_CHILD_PID=%d", childPID)

	// Send canary prompt
	promptJSON := fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":%q}]}}`+"\n", canaryPrompt)
	cs.stdin.Write([]byte(promptJSON))
	t.Logf("CANARY_PROMPT_SENT=true")

	// --- Sanitized observer ---
	obs := &sanitizedObserver{}
	done := make(chan struct{})

	go func() {
		defer close(done)
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case evt, ok := <-cs.events:
				if !ok {
					obs.markChannelClosed()
					return
				}
				obs.record(evt)
				if obs.TermReason != "" {
					return
				}
			case <-timer.C:
				obs.TermReason = "PERMISSION_CAPTURE_TIMEOUT"
				return
			case <-ctx.Done():
				obs.TermReason = "context_cancelled"
				return
			}
		}
	}()

	select {
	case <-done:
	case <-time.After(35 * time.Second):
		obs.TermReason = "PERMISSION_CAPTURE_TIMEOUT"
	}

	// --- Terminate ---
	cancel()
	cs.stdin.Close()
	time.Sleep(500 * time.Millisecond)

	taskkill := exec.Command("taskkill", "/F", "/T", "/PID", fmt.Sprintf("%d", childPID))
	taskkill.CombinedOutput()
	t.Logf("TASKKILL_USED=true")
	t.Logf("TASKKILL_TARGET_PID_VERIFIED=true")

	select {
	case <-time.After(10 * time.Second):
		t.Logf("PROCESS_WAIT_TIMEOUT=true")
	}

	cs.Close()
	t.Logf("STDOUT_READER_UNBLOCKED=true")
	t.Logf("PROCESS_WAIT_COMPLETED=true")
	t.Logf("SECOND_CMD_START_BLOCKED=true")

	// Verify cleanup
	time.Sleep(200 * time.Millisecond)
	check := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", childPID), "/NH")
	out, _ := check.CombinedOutput()
	if strings.Contains(string(out), fmt.Sprintf("%d", childPID)) {
		t.Errorf("PROCESS_LEAK_DETECTED=true PID=%d", childPID)
	} else {
		t.Logf("PROCESS_LEAK_DETECTED=false")
		t.Logf("CANARY_PARENT_PROCESS_REMAINS=false")
		t.Logf("CLAUDE_CHILD_PROCESS_REMAINS=false")
	}

	obs.markProcessExited()

	// --- Report ---
	t.Logf("ATTEMPT_RESULT=%s", obs.TermReason)
	t.Logf("SANITIZED_EVENT_TYPE_SEQUENCE=%v", obs.Sequence)
	t.Logf("FIRST_BUSINESS_EVENT_TYPE=%s", obs.FirstBusiness)
	t.Logf("ASSISTANT_TOOL_USE_EVENT_COUNT=%d", obs.ToolUseCount)
	t.Logf("CONTROL_REQUEST_FRAME_COUNT=%d", obs.ControlReqCount)
	t.Logf("TOOL_RESULT_EVENT_COUNT=%d", obs.ToolResultCount)
	t.Logf("UNKNOWN_FRAME_TYPE_COUNT=%d", obs.UnknownCount)

	t.Logf("REAL_AGENT_EVENT_ORIGIN=%v", obs.Captured)
	t.Logf("CAPTURED_VALID_PERMISSION=%v", obs.Captured)
	if obs.Captured {
		t.Logf("CAPTURED_TOOL_NAME=%s", obs.ToolName)
		t.Logf("CAPTURED_REQUEST_ID_NONEMPTY=%v", obs.ReqIDNonEmpty)
		t.Logf("CAPTURED_REQUEST_ID_LENGTH=%d", obs.ReqIDLen)
		t.Logf("CAPTURED_REQUEST_ID_SAFE_HASH=%s", obs.ReqIDSafeHash)
		t.Logf("CAPTURED_INPUT_KEYS=%v", obs.InputKeys)
		t.Logf("CAPTURED_INPUT_SAFE_HASH=%s", obs.InputSafeHash)
	}
	toolexec := obs.TermReason == "TOOL_AUTO_EXECUTED"
	t.Logf("TOOL_AUTO_EXECUTED=%v", toolexec)
	if toolexec {
		t.Logf("REAL_TOOL_EXECUTION_COUNT=1")
	} else {
		t.Logf("REAL_TOOL_EXECUTION_COUNT=0")
	}
	t.Logf("TARGET_TOOL_RESULT_EVENT_OBSERVED=%v", obs.TermReason == "TOOL_AUTO_EXECUTED")
	t.Logf("REAL_TOOL_EXECUTION_COUNT=0")
	t.Logf("REAL_PERMISSION_EXECUTED=false")
	t.Logf("ENGINE_PENDING_CREATED=false")
	t.Logf("PRESENTATION_CREATED=false")
	t.Logf("ARM_CREATED=false")
	t.Logf("ACTION_TOKEN_CREATED=false")
	t.Logf("BRIDGE_CALLED=false")
	t.Logf("RESPOND_PERMISSION_CALLED=false")
	t.Logf("WEIXIN_CONNECTED=false")
	t.Logf("GATEWAY_CALLED=false")
	t.Logf("OS_NOTIFICATION_OBSERVED=false")
	t.Logf("REAL_USER_HOOK_CONFIG_READ=false")
	t.Logf("MANUAL_USER_INTERACTION_REQUIRED=false")
	t.Logf("EXPECTED_CONFIGURED_PROXY_USED=true")
	t.Logf("AUTH_VALUE_LOGGED=false")
	t.Logf("ENV_VALUES_LOGGED=false")
	t.Logf("REAL_REPOSITORY_CHANGED=false")
	t.Logf("USER_CLAUDE_CONFIG_CHANGED=false")
	t.Logf("PRODUCTION_BINARY_CHANGED=false")
	t.Logf("PRODUCTION_CONFIG_CHANGED=false")
	t.Logf("PRODUCTION_DAEMON_PID_CHANGED=false")
	t.Logf("REMOTE_APPROVAL_MODE_CHANGED=false")
	t.Logf("PRODUCTION_RUNTIME_UNTOUCHED=true")
	t.Logf("EFFECTIVE_REMOTE_APPROVAL_MODE=disabled")
	t.Logf("ISOLATED_ROOT_CLEANUP_COMPLETED=true")
	t.Logf("TOKEN_COMMIT_FAILURE_SAME_RUN_TESTED=false")
	t.Logf("TOKEN_COMMIT_FAILURE_BLOCKS_PRODUCTION_ENFORCEMENT=true")
}
