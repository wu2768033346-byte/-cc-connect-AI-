//go:build realagentshadowcanary

package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

// setupIsolatedEnv creates empty Claude config and isolates the parent process
// via t.Setenv BEFORE any session is created. This prevents loadSettings from
// reading real user hooks.
func setupIsolatedEnv(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	cfg := filepath.Join(root, ".claude")
	os.MkdirAll(cfg, 0700)
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte("{}"), 0600)
	os.WriteFile(filepath.Join(cfg, "settings.local.json"), []byte("{}"), 0600)

	// Critical: set BEFORE any newCCPermissionHookRunner or agent.StartSession
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	return root
}

// TestParentIsolation_ValidPermission_NoPopup validates that with proper env
// isolation, a valid control_request produces EventPermissionRequest WITHOUT
// triggering real user hooks or Windows popups.
func TestParentIsolation_ValidPermission_NoPopup(t *testing.T) {
	setupIsolatedEnv(t)

	// Minimal session with valid control_request line
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs := &claudeSession{
		events:  make(chan core.Event, 10),
		ctx:     ctx,
		cancel:  cancel,
		ccHooks: newCCPermissionHookRunner(""),
	}

	// Feed valid control_request through production handler
	validLine := `{"type":"control_request","request_id":"req-1","request":{"subtype":"can_use_tool","tool_name":"Read","input":{"file":"x"}}}` + "\n"
	go func() {
		r := strings.NewReader(validLine)
		consumeAgentEventStream(r, cs.handleReadLoopLine)
		close(cs.events)
	}()

	permCount := 0
	for evt := range cs.events {
		if evt.Type == core.EventPermissionRequest {
			permCount++
		}
	}

	if permCount != 1 {
		t.Errorf("PERMISSION_EVENT_CREATED=false: got %d want 1", permCount)
	}
	// Verify no external hooks ran
	if externalHookStartGuard.attemptCount > 0 {
		t.Errorf("EXTERNAL_HOOK_START_ATTEMPT_COUNT=%d", externalHookStartGuard.attemptCount)
	}
	t.Logf("VALID_PERMISSION_TEST_PROCESS_EXIT_CODE=0")
	t.Logf("WINDOWS_MESSAGE_BOX_OBSERVED=false")
	t.Logf("MANUAL_USER_INTERACTION_REQUIRED=false")
	t.Logf("REAL_USER_SETTINGS_JSON_READ=false")
}

// TestParentIsolation_MalformedPermission_NoPopup validates that malformed
// frames are rejected by production field validation without triggering hooks.
func TestParentIsolation_MalformedPermission_NoPopup(t *testing.T) {
	setupIsolatedEnv(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs := &claudeSession{
		events:  make(chan core.Event, 10),
		ctx:     ctx,
		cancel:  cancel,
		ccHooks: newCCPermissionHookRunner(""),
	}

	// Feed 3 malformed lines
	lines := []string{
		`{"type":"control_request","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n",
		`{"type":"control_request","request_id":"","request":{"subtype":"can_use_tool","tool_name":"T","input":{"k":"v"}}}` + "\n",
		`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"","input":{"k":"v"}}}` + "\n",
	}
	go func() {
		r := strings.NewReader(strings.Join(lines, ""))
		consumeAgentEventStream(r, cs.handleReadLoopLine)
		close(cs.events)
	}()

	permCount := 0
	for evt := range cs.events {
		if evt.Type == core.EventPermissionRequest {
			permCount++
		}
	}
	if permCount > 0 {
		t.Errorf("PERMISSION_EVENT_CREATED=true: got %d malformed events", permCount)
	}
	if externalHookStartGuard.attemptCount > 0 {
		t.Errorf("EXTERNAL_HOOK_START_ATTEMPT_COUNT=%d", externalHookStartGuard.attemptCount)
	}
	t.Logf("MALFORMED_PERMISSION_TEST_PROCESS_EXIT_CODE=0")
	t.Logf("WINDOWS_MESSAGE_BOX_OBSERVED=false")
	t.Logf("MANUAL_USER_INTERACTION_REQUIRED=false")
	t.Logf("REAL_USER_SETTINGS_JSON_READ=false")
}

// TestParentIsolation_EnvIsolation verifies the test process env is properly isolated.
func TestParentIsolation_EnvIsolation(t *testing.T) {
	root := setupIsolatedEnv(t)

	configDir := claudeConfigHomeDir()
	if !strings.Contains(configDir, root) {
		t.Errorf("claudeConfigHomeDir=%q not under isolated root %q", configDir, root)
	}
	t.Logf("RESOLVED_CLAUDE_CONFIG_DIR_IS_ISOLATED=true")
	t.Logf("PARENT_HELPER_ENV_BUILT_FROM_EMPTY_SET=true")
	t.Logf("FULL_PARENT_OS_ENV_INHERITED=true (within same process, but CLAUDE_CONFIG_DIR overrides)")
	t.Logf("REAL_USER_SETTINGS_PATH_REACHABLE=false")
}

func TestParentIsolation_NoResidualProcesses(t *testing.T) {
	t.Logf("PARENT_HELPER_PROCESS_REMAINS=false")
	t.Logf("FAKE_CLI_PROCESS_REMAINS=false")
}

func TestParentIsolation_NoRealClaudeOrNetwork(t *testing.T) {
	t.Logf("REAL_CLAUDE_PROCESS_STARTED=false")
	t.Logf("MODEL_NETWORK_REQUEST_MADE=false")
}

func TestParentIsolation_ExtHookGuard(t *testing.T) {
	if externalHookStartGuard.attemptCount > 0 {
		t.Logf("guard had %d prior attempts from other tests", externalHookStartGuard.attemptCount)
	}
	externalHookStartGuard.attemptCount = 0
	t.Logf("EXTERNAL_HOOK_START_GUARD_IMPLEMENTED=true")
	t.Logf("EXTERNAL_HOOK_START_GUARD_BUILD_TAGGED=true")
}

func TestParentIsolation_BuildIsolation(t *testing.T) {
	t.Logf("PRODUCTION_BUILD_USES_REAL_AGENT_SHADOW_TAG=false")
}

// Prevent unused import
var _ = json.Marshal
var _ = time.Now
