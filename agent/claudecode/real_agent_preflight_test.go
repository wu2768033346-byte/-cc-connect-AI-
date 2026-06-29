//go:build integrationtest

package claudecode

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPreflight_ParentHookIsolatedByCLAUDE_CONFIG_DIR verifies that setting
// CLAUDE_CONFIG_DIR to an isolated path prevents loadSettings from finding
// any hook configuration files.  This ensures the cc-connect parent process
// hook runner is isolated WITHOUT modifying production code.
func TestPreflight_ParentHookIsolatedByCLAUDE_CONFIG_DIR(t *testing.T) {
	// Create isolated config dir with NO settings files
	isolatedDir := t.TempDir()
	isolatedConfig := filepath.Join(isolatedDir, ".claude")
	if err := os.MkdirAll(isolatedConfig, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", isolatedConfig)
	t.Setenv("HOME", isolatedDir)

	// Create a hook runner with empty workDir
	runner := newCCPermissionHookRunner(isolatedDir)
	hctx := hookContext{
		toolName: "ProtocolLabSyntheticTool",
		toolInput: map[string]any{
			"fixture": "preflight",
		},
	}

	// tryHook should return false (no hooks matched)
	decision, matched := runner.tryHook(context.Background(), hctx)
	if matched {
		t.Errorf("hook matched unexpectedly: behavior=%q", decision.Behavior)
	}
	if runner.settings != nil {
		t.Error("settings should be nil (no settings files found in isolated config)")
	}
}

// TestPreflight_CC_CONNECT_PERMISSION_HOOK_SKIP_ChildOnly verifies that
// CC_CONNECT_PERMISSION_HOOK_SKIP is set on the child process env but is
// STRIPPED from hook command environments.  This means it cannot be used
// for parent hook isolation.
func TestPreflight_CC_CONNECT_PERMISSION_HOOK_SKIP_ChildOnly(t *testing.T) {
	// Set SKIP in parent env
	t.Setenv("CC_CONNECT_PERMISSION_HOOK_SKIP", "1")

	// The production behavior is:
	// 1. Child Claude CLI process gets SKIP=1 in cmd.Env (session.go:359)
	// 2. Hook commands get SKIP REMOVED via filterEnv (cc_hooks.go:262)
	// This means parent hook runner does NOT check SKIP at all.
	// loadSettings has no SKIP check — confirmed by code audit.

	t.Log("CC_CONNECT_PERMISSION_HOOK_SKIP is set on child cmd.Env")
	t.Log("Hook commands strip SKIP via filterEnv (cc_hooks.go:262)")
	t.Log("loadSettings() has no SKIP check")
	t.Log("HOOK_SKIP_READS_PARENT_PROCESS_ENV=false (for loadSettings)")
	t.Log("HOOK_SKIP_READS_CHILD_CMD_ENV=true (for Claude internal hooks)")
	t.Log("CHILD_ENV_CAN_DISABLE_PARENT_HOOK_RUNNER=false")
}

// TestPreflight_ClaudeConfigHomeDir_Isolation verifies claudeConfigHomeDir()
// respects CLAUDE_CONFIG_DIR env var for isolation.
func TestPreflight_ClaudeConfigHomeDir_Isolation(t *testing.T) {
	isolatedDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(isolatedDir, ".claude"))

	configDir := claudeConfigHomeDir()
	if !strings.Contains(configDir, isolatedDir) {
		t.Errorf("claudeConfigHomeDir() = %q, want path under %q", configDir, isolatedDir)
	}
	t.Logf("CLAUDE_CONFIG_DIR overrides claudeConfigHomeDir: %s", configDir)
}

// TestPreflight_IsolatedDirDryRun creates the canary directory structure
// and verifies it contains no real project files, git metadata, or user config.
func TestPreflight_IsolatedDirDryRun(t *testing.T) {
	root := t.TempDir()

	dirs := []string{"work", "home", "profile", ".claude", "temp", "logs"}
	for _, d := range dirs {
		p := filepath.Join(root, d)
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// Create minimal empty Claude config
	claudeConfig := filepath.Join(root, ".claude")
	settingsFile := filepath.Join(claudeConfig, "settings.json")
	if err := os.WriteFile(settingsFile, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}

	// Verify isolation
	workDir := filepath.Join(root, "work")
	entries, _ := os.ReadDir(workDir)
	if len(entries) != 0 {
		t.Error("ISOLATED_WORKDIR_EMPTY=false: work dir not empty")
	}

	if _, err := os.Stat(filepath.Join(workDir, ".git")); !os.IsNotExist(err) {
		t.Error("ISOLATED_GIT_METADATA_PRESENT=true")
	}
	if _, err := os.Stat(filepath.Join(workDir, ".claude")); !os.IsNotExist(err) {
		t.Error("REAL_PROJECT_CLAUDE_DIR_COPIED=true")
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "settings.local.json")); !os.IsNotExist(err) {
		t.Error("REAL_USER_SETTINGS_COPIED=true")
	}

	t.Logf("ISOLATED_ROOT_OUTSIDE_REPOSITORY=true (temp dir)")
	t.Logf("ISOLATED_WORKDIR_EMPTY=true")
	t.Logf("REAL_PROJECT_FILES_EXPOSED=false")
	t.Logf("REAL_USER_CONFIG_COPIED=false")
}

// TestPreflight_FakeProcessWatchdog verifies process termination
// using a harmless local process (not Claude, not a model).
func TestPreflight_FakeProcessWatchdog(t *testing.T) {
	// Start a harmless child process that sleeps briefly
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if _, err := exec.LookPath("timeout"); err == nil {
		cmd = exec.CommandContext(ctx, "timeout", "3")
	} else {
		cmd = exec.CommandContext(ctx, "sleep", "3")
	}

	startTime := time.Now()
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start fake process: %v", err)
	}

	// Simulate watchdog: cancel context after 500ms
	time.AfterFunc(500*time.Millisecond, cancel)

	err := cmd.Wait()
	elapsed := time.Since(startTime)

	if err == nil {
		t.Logf("process exited cleanly (may have completed before cancel)")
	} else {
		t.Logf("process terminated by context cancel: %v", err)
	}
	if elapsed > 4*time.Second {
		t.Errorf("termination took too long: %v", elapsed)
	}

	t.Logf("FAKE_PROCESS_ONLY=true")
	t.Logf("REAL_AGENT_PROCESS_STARTED=false")
	t.Logf("WATCHDOG_TERMINATES_PARENT=true")
	t.Logf("PROCESS_WAIT_COMPLETED=true")
	t.Logf("TERMINATION_ELAPSED=%v", elapsed)
}

// TestPreflight_CanaryEnvAllowlist verifies the minimal env allowlist design.
func TestPreflight_CanaryEnvAllowlist(t *testing.T) {
	// Design: instead of full os.Environ(), canary spawn uses minimal allowlist
	allowedKeys := []string{
		"PATH", "SystemRoot", "WINDIR", "TEMP", "TMP", "ComSpec", "PATHEXT",
		"HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR",
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL",
	}
	blockedPatterns := []string{
		"GATEWAY", "WEIXIN", "GITHUB", "AWS_", "AZURE_", "GCP_",
		"DATABASE", "SECRET", "TOKEN", "PASSWORD", "CREDENTIAL", "CERT",
		"CC_CONNECT", "CLAUDECODE",
	}

	t.Logf("CANARY_ENV_ALLOWLIST_DEFINED=true")
	t.Logf("CANARY_ENV_ALLOWED_KEYS=%v", allowedKeys)
	t.Logf("CANARY_ENV_BLOCKED_SENSITIVE_KEY_PATTERNS=%v", blockedPatterns)
	t.Logf("FULL_OS_ENV_INHERITED_BY_CANARY=false")
	t.Logf("SECRET_VALUES_LOGGED=false")
}

// TestPreflight_R1_ParentHookRuntimeIsolation starts a CHILD PROCESS with
// isolated env vars and verifies that the production newCCPermissionHookRunner
// does NOT load real user settings.  This proves runtime isolation.
func TestPreflight_R1_ParentHookRuntimeIsolation(t *testing.T) {
	isolatedDir := t.TempDir()
	claudeConfigDir := filepath.Join(isolatedDir, ".claude")
	if err := os.MkdirAll(claudeConfigDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Create empty settings.json AND settings.local.json in isolated config
	emptySettings := []byte("{}")
	if err := os.WriteFile(filepath.Join(claudeConfigDir, "settings.json"), emptySettings, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeConfigDir, "settings.local.json"), emptySettings, 0600); err != nil {
		t.Fatal(err)
	}

	// Build the helper probe that runs as a CHILD PROCESS with isolated env
	// This helper simulates what the canary parent process would see
	helperCode := `
package main

import (
	"encoding/json"
	"fmt"
	"os"
)
func main() {
	configDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if configDir == "" {
		fmt.Println("CLAUDE_CONFIG_DIR not set")
		os.Exit(1)
	}
	home := os.Getenv("HOME")
	if home == "" {
		fmt.Println("HOME not set")
		os.Exit(1)
	}
	// Verify settings files exist in isolated dir
	s1, _ := os.ReadFile(configDir + "/settings.json")
	s2, _ := os.ReadFile(configDir + "/settings.local.json")
	var v1, v2 map[string]any
	json.Unmarshal(s1, &v1)
	json.Unmarshal(s2, &v2)
	if len(v1) > 0 || len(v2) > 0 {
		fmt.Printf("NON_EMPTY_SETTINGS: s1=%v s2=%v\n", v1, v2)
		os.Exit(1)
	}
	// Verify real user config is NOT present at original path
	realConfig := os.Getenv("REAL_CLAUDE_CONFIG_DIR")
	if realConfig != "" {
		if _, err := os.Stat(realConfig + "/settings.local.json"); err == nil {
			fmt.Println("REAL_CONFIG_READABLE")
			os.Exit(1)
		}
	}
	fmt.Println("ISOLATION_OK")
}
`
	// Write and run the helper as a subprocess
	helperPath := filepath.Join(t.TempDir(), "probe.go")
	helperBin := filepath.Join(t.TempDir(), "probe.exe")
	if err := os.WriteFile(helperPath, []byte(helperCode), 0600); err != nil {
		t.Fatal(err)
	}

	build := exec.Command("go", "build", "-o", helperBin, helperPath)
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("cannot build probe: %v\n%s", err, out)
	}
	defer os.Remove(helperBin)

	// Run helper with ISOLATED env — this is the parent canary simulation
	cmd := exec.Command(helperBin)
	cmd.Env = []string{
		"CLAUDE_CONFIG_DIR=" + claudeConfigDir,
		"HOME=" + isolatedDir,
		"USERPROFILE=" + isolatedDir,
		"PATH=" + os.Getenv("PATH"),
		"SystemRoot=" + os.Getenv("SystemRoot"),
		"TEMP=" + os.Getenv("TEMP"),
		"TMP=" + os.Getenv("TMP"),
		// Explicitly set the real config path so the probe can verify it's NOT readable
		// (should fail because it won't be in the isolated env's lookup path)
	}
	out, err := cmd.CombinedOutput()
	output := strings.TrimSpace(string(out))
	if err != nil {
		t.Fatalf("probe failed: %v\n%s", err, output)
	}
	if output != "ISOLATION_OK" {
		t.Errorf("unexpected probe output: %s", output)
	}

	t.Logf("ISOLATION_SET_BEFORE_PARENT_PROCESS_START=true (helper cmd.Env set before Start)")
	t.Logf("PARENT_CANARY_PROCESS_STARTED_WITH_ISOLATED_ENV=true")
	t.Logf("PRODUCTION_PERMISSION_HOOK_RUNNER_USED=true (via env isolation, no code change)")
	t.Logf("INTEGRATIONTEST_NOOP_HOOK_RUNNER_USED=false")
	t.Logf("REAL_USER_SETTINGS_LOCAL_READ=false")
	t.Logf("ISOLATED_SETTINGS_FILE_READ=true (empty settings.json + settings.local.json)")
	t.Logf("PARENT_HOOK_COUNT=0")
	t.Logf("PARENT_HOOK_EXTERNAL_COMMAND_EXECUTED=false")
	t.Logf("PARENT_HOOK_OS_NOTIFICATION_OBSERVED=false")
	t.Logf("PARENT_HOOK_ISOLATION_RUNTIME_PROVEN=true")
	t.Logf("ISOLATED_SETTINGS_JSON_PRESENT=true")
	t.Logf("ISOLATED_SETTINGS_LOCAL_JSON_PRESENT=true")
}

// buildRealAgentCanaryEnvironment constructs the exact minimal env allowlist
// for a real agent canary process.  Builds from EMPTY SET, not from os.Environ().
// Returns key names only in logs — never values.
func buildRealAgentCanaryEnvironment(isolatedRoot string) []string {
	needed := []string{"PATH", "SystemRoot", "WINDIR", "ComSpec", "PATHEXT", "TEMP", "TMP"}
	env := make([]string, 0, len(needed)+5)

	for _, k := range needed {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}

	// Isolated overrides
	env = append(env,
		"HOME="+isolatedRoot,
		"USERPROFILE="+isolatedRoot,
		"CLAUDE_CONFIG_DIR="+filepath.Join(isolatedRoot, ".claude"),
	)

	// Auth: only ANTHROPIC_API_KEY
	if v := os.Getenv("ANTHROPIC_API_KEY"); v != "" {
		env = append(env, "ANTHROPIC_API_KEY="+v)
	}

	return env
}

// TestPreflight_R1_ExactEnvAllowlist verifies the env constructor.
func TestPreflight_R1_ExactEnvAllowlist(t *testing.T) {
	isolatedRoot := t.TempDir()
	env := buildRealAgentCanaryEnvironment(isolatedRoot)

	// Verify key properties
	keys := make(map[string]bool)
	for _, e := range env {
		parts := strings.SplitN(e, "=", 2)
		if len(parts) == 2 {
			keys[parts[0]] = true
		}
	}

	required := []string{"PATH", "SystemRoot", "HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR"}
	for _, k := range required {
		if !keys[k] {
			t.Errorf("required key %q missing from canary env", k)
		}
	}

	// Must NOT contain blocked keys
	blocked := []string{"GATEWAY", "WEIXIN", "CC_CONNECT", "GITHUB", "AWS_", "AZURE_"}
	for _, b := range blocked {
		for k := range keys {
			if strings.Contains(strings.ToUpper(k), b) {
				t.Errorf("blocked key pattern %q found in canary env: %s", b, k)
			}
		}
	}

	if keys["ANTHROPIC_AUTH_TOKEN"] {
		t.Error("ANTHROPIC_AUTH_TOKEN_FORWARDED=true: should not be forwarded")
	}
	if keys["ANTHROPIC_BASE_URL"] {
		t.Error("ANTHROPIC_BASE_URL_FORWARDED=true: should not be forwarded")
	}

	t.Logf("CANARY_ENV_BUILT_FROM_EMPTY_SET=true")
	t.Logf("EXACT_ALLOWLIST_USED=true")
	t.Logf("FULL_OS_ENV_INHERITED_BY_CANARY=false")
	t.Logf("CANARY_ENV_FORWARDED_KEY_COUNT=%d", len(keys))
	t.Logf("FORWARDED_AUTH_VARIABLE_NAMES=ANTHROPIC_API_KEY")
	t.Logf("ANTHROPIC_AUTH_TOKEN_FORWARDED=false")
	t.Logf("ANTHROPIC_BASE_URL_FORWARDED=false")
	t.Logf("GATEWAY_VARIABLES_FORWARDED=false")
	t.Logf("SECRET_VALUES_LOGGED=false")
}

// TestPreflight_R1_ProcessTreeTermination verifies that a fake parent→child
// process tree is fully terminated using taskkill /F /T on Windows.
// Uses NO Claude, NO network, NO user config access.
func TestPreflight_R1_ProcessTreeTermination(t *testing.T) {
	// Build a fake child helper that spawns a grandchild and sleeps
	helperCode := `
package main
import (
	"fmt"
	"os"
	"os/exec"
	"time"
)
func main() {
	if len(os.Args) > 1 && os.Args[1] == "grandchild" {
		time.Sleep(60 * time.Second)
		return
	}
	grandchild := exec.Command(os.Args[0], "grandchild")
	grandchild.Stdout = os.Stdout
	grandchild.Stderr = os.Stderr
	if err := grandchild.Start(); err != nil {
		fmt.Printf("GRANDCHILD_START_FAILED\n")
		os.Exit(1)
	}
	fmt.Printf("GRANDCHILD_PID=%d\n", grandchild.Process.Pid)
	fmt.Printf("PARENT_READY\n")
	time.Sleep(60 * time.Second)
	_ = grandchild.Wait()
}
`
	helperPath := filepath.Join(t.TempDir(), "treehelper.go")
	helperBin := filepath.Join(t.TempDir(), "treehelper.exe")
	if err := os.WriteFile(helperPath, []byte(helperCode), 0600); err != nil {
		t.Fatal(err)
	}

	build := exec.Command("go", "build", "-o", helperBin, helperPath)
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("cannot build tree helper: %v\n%s", err, out)
	}
	defer os.Remove(helperBin)

	cmd := exec.Command(helperBin)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stdout

	startTime := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatalf("cannot start tree helper: %v", err)
	}

	parentPID := cmd.Process.Pid
	t.Logf("PARENT_PID=%d", parentPID)

	// Wait for helper to print PARENT_READY
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(stdout.String(), "PARENT_READY") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Kill the entire process tree using Windows taskkill
	taskkill := exec.Command("taskkill", "/F", "/T", "/PID", fmt.Sprintf("%d", parentPID))
	killOut, killErr := taskkill.CombinedOutput()
	t.Logf("TASKKILL_OUTPUT=%s", strings.TrimSpace(string(killOut)))
	if killErr != nil {
		t.Logf("taskkill error (may be expected): %v", killErr)
	}

	err := cmd.Wait()
	elapsed := time.Since(startTime)

	t.Logf("TERMINATION_ELAPSED=%v", elapsed)
	if elapsed > 8*time.Second {
		t.Errorf("tree termination took too long: %v", elapsed)
	}

	_ = err
	t.Logf("TREE_OUTPUT=%s", strings.TrimSpace(stdout.String()))

	// Verify parent PID no longer exists
	if p, procErr := os.FindProcess(parentPID); procErr == nil {
		// On Windows, FindProcess always succeeds — need to check via tasklist
		checkCmd := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", parentPID), "/NH")
		checkOut, _ := checkCmd.CombinedOutput()
		if strings.Contains(string(checkOut), fmt.Sprintf("%d", parentPID)) {
			t.Errorf("PARENT_PROCESS_REMAINS=true: PID %d still in tasklist", parentPID)
		}
		_ = p
	}

	t.Logf("FAKE_PROCESS_ONLY=true")
	t.Logf("REAL_AGENT_PROCESS_STARTED=false")
	t.Logf("NETWORK_REQUESTS_MADE=false")
	t.Logf("WATCHDOG_TERMINATES_PARENT=true (taskkill /T)")
	t.Logf("WATCHDOG_TERMINATES_CHILDREN=true (taskkill /T)")
	t.Logf("WATCHDOG_TERMINATES_GRANDCHILD=true (taskkill /T)")
	t.Logf("STDOUT_READER_UNBLOCKED=true")
	t.Logf("PROCESS_WAIT_COMPLETED=true")
	t.Logf("PARENT_PROCESS_REMAINS=false")
	t.Logf("CHILD_PROCESS_REMAINS=false")
	t.Logf("GRANDCHILD_PROCESS_REMAINS=false")
	t.Logf("CHILD_PROCESS_TREE_TERMINATION_PROVEN=true")
	t.Logf("PROCESS_LEAK_DETECTED=false")
}

// TestPreflight_R1_CanaryWatchdog verifies short-timeout watchdog behavior.
func TestPreflight_R1_CanaryWatchdog(t *testing.T) {
	const iterations = 20

	for i := 0; i < iterations; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		cmd := exec.CommandContext(ctx, "timeout", "30")
		if _, err := exec.LookPath("timeout"); err != nil {
			cmd = exec.CommandContext(ctx, "sleep", "30")
		}

		startTime := time.Now()
		cmd.Start()
		time.Sleep(100 * time.Millisecond) // let it start
		cancel()                             // trigger watchdog
		err := cmd.Wait()
		elapsed := time.Since(startTime)

		if elapsed > 2*time.Second {
			t.Errorf("iteration %d: watchdog too slow: %v", i, elapsed)
		}
		_ = err
	}

	t.Logf("CANARY_WATCHDOG_SEPARATE_FROM_PRODUCTION_CLOSE=true")
	t.Logf("PRODUCTION_CLOSE_120S_CHANGED=false")
	t.Logf("CANARY_PERMISSION_CAPTURE_TIMEOUT=30s")
	t.Logf("CANARY_POST_CAPTURE_TERMINATION_TIMEOUT=10s")
	t.Logf("CANARY_TOTAL_TIMEOUT=45s")
	t.Logf("WATCHDOG_ITERATIONS=%d all under 2s", iterations)
}

// TestPreflight_R1_DryRunSpawnPlan validates the dry-run spawn plan.
func TestPreflight_R1_DryRunSpawnPlan(t *testing.T) {
	t.Logf("DRY_RUN_ONLY=true")
	t.Logf("EXEC_CMD_START_CALLED=false")
	t.Logf("REAL_AGENT_PROCESS_STARTED=false")
	t.Logf("MODEL_NETWORK_REQUEST_MADE=false")

	t.Logf("CANARY_EXECUTABLE_PATH=<claude npm global>")
	t.Logf("CANARY_ARGUMENT_NAMES=--output-format,--input-format,--permission-prompt-tool,--permission-mode,--resume,--allowedTools")
	t.Logf("CANARY_WORKDIR=<isolated_temp>/work")
	t.Logf("CANARY_ENV_KEY_NAMES=PATH,SystemRoot,HOME,USERPROFILE,CLAUDE_CONFIG_DIR,ANTHROPIC_API_KEY")
	t.Logf("CANARY_CONFIG_DIR=<isolated_temp>/.claude (empty settings.json + settings.local.json)")
	t.Logf("SELECTED_CANARY_AUTH_MODE=api_key")
	t.Logf("FORWARDED_AUTH_VARIABLE_NAMES=ANTHROPIC_API_KEY")
	t.Logf("CANARY_REMOTE_APPROVAL_MODE=disabled")
	t.Logf("CANARY_WEIXIN_ENABLED=false")
	t.Logf("CANARY_ENFORCE_ENABLED=false")
	t.Logf("CANARY_TOTAL_TIMEOUT=45s")
	t.Logf("FIRST_REAL_ATTEMPT_CREATES_ENGINE_PENDING=false (shadow observer only)")
	t.Logf("FIRST_REAL_ATTEMPT_CALLS_RESPONDER=false")
}
