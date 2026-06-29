package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInspectDataDirScopeTrueTopLevel(t *testing.T) {
	path := writeTempConfig(t, `data_dir = "/tmp/cc"

[gateway]
enabled = false
`)
	scope, err := inspectDataDirScope(path)
	if err != nil {
		t.Fatal(err)
	}
	if !scope.TrueTopLevel || scope.Line != 1 || scope.FirstTableLine != 3 || scope.PrecedingTable != "" {
		t.Fatalf("scope = %+v, want true top-level at line 1 before first table line 3", scope)
	}
}

func TestInspectDataDirScopeDetectsAfterTable(t *testing.T) {
	path := writeTempConfig(t, `[projects.agent.options]
work_dir = "/tmp/project"
data_dir = "/tmp/wrong"
`)
	scope, err := inspectDataDirScope(path)
	if err != nil {
		t.Fatal(err)
	}
	if scope.TrueTopLevel || scope.PrecedingTable != "projects.agent.options" {
		t.Fatalf("scope = %+v, want nested under projects.agent.options", scope)
	}
}

func TestInspectDataDirScopePrefersNonEmptyCanaryOverride(t *testing.T) {
	path := writeTempConfig(t, `data_dir = ""

[[projects]]
name = "p"

[projects.platforms.options]
token_env = "SAFE_ENV_NAME"
data_dir = "/tmp/canary/state"
`)
	scope, err := inspectDataDirScope(path)
	if err != nil {
		t.Fatal(err)
	}
	if scope.Line != 8 || scope.TrueTopLevel || scope.PrecedingTable != "projects.platforms.options" {
		t.Fatalf("scope = %+v, want non-empty nested data_dir at line 8", scope)
	}
}

func TestSessionStorePathMatchesProductionLayout(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "state")
	workDir := filepath.Join(t.TempDir(), "work")
	got := sessionStorePath(dataDir, "qlib-etf", workDir)
	if !strings.HasPrefix(got, filepath.Join(dataDir, "sessions")+string(os.PathSeparator)) {
		t.Fatalf("sessionStorePath = %q, want under dataDir/sessions", got)
	}
	if !strings.HasPrefix(filepath.Base(got), "qlib-etf_") || !strings.HasSuffix(got, ".json") {
		t.Fatalf("sessionStorePath = %q, want project_hash.json", got)
	}
}

func TestInsideDir(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "run", "state")
	if !insideDir(child, root) {
		t.Fatalf("insideDir(%q, %q) = false, want true", child, root)
	}
	outside := filepath.Dir(root)
	if runtime.GOOS != "windows" && outside == "/" {
		t.Skip("root temp parent edge case")
	}
	if insideDir(outside, child) {
		t.Fatalf("insideDir(%q, %q) = true, want false", outside, child)
	}
}

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
