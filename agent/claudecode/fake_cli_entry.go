//go:build realagentshadowcanary

package claudecode

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

// externalHookStartGuard prevents real hook commands from executing.
// This is a build-tagged fail-closed guard.
var externalHookStartGuard = struct {
	attemptCount int
}{}

func init() {
	if os.Getenv("FAKE_CLI_MODE") == "1" {
		FakeCLIEntry()
	}
	if os.Getenv("PROTOCOL_TEST_PARENT_HELPER") == "1" {
		parentHelperMain()
	}
}

func parentHelperMain() {
	resultPath := os.Getenv("PROTOCOL_TEST_RESULT_PATH")
	if resultPath == "" {
		os.Exit(1)
	}
	binPath := os.Getenv("FAKE_CLI_BIN_PATH")
	workDir := os.Getenv("CANARY_WORKDIR")

	result := map[string]any{
		"schema_version":                  1,
		"permission_event_count":          0,
		"external_hook_start_attempt":     0,
		"external_hook_actually_started":  false,
	}

	configDir := claudeConfigHomeDir()
	_ = configDir

	agent := &Agent{cliBin: binPath, workDir: workDir, mode: "default", configEnv: os.Environ()}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	session, err := agent.StartSession(ctx, workDir)
	if err != nil {
		writeResultFile(resultPath, result)
		os.Exit(1)
	}
	cs := session.(*claudeSession)
	cs.Send("canary test prompt", nil, nil)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for evt := range cs.events {
			if evt.Type == core.EventPermissionRequest {
				n := result["permission_event_count"].(int)
				result["permission_event_count"] = n + 1
			}
		}
	}()

	select {
	case <-cs.done:
	case <-time.After(10 * time.Second):
	}

	cs.stdin.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	cs.Close()

	result["external_hook_start_attempt"] = externalHookStartGuard.attemptCount
	result["external_hook_actually_started"] = externalHookStartGuard.attemptCount > 0

	writeResultFile(resultPath, result)
	os.Exit(0)
}

func writeResultFile(path string, data map[string]any) {
	b, _ := json.Marshal(data)
	os.WriteFile(path, b, 0600)
}

// FakeCLIEntry is the main entry point for fake CLI mode.
func FakeCLIEntry() {
	capturePath := os.Getenv("FAKE_CLI_CAPTURE_PATH")
	if capturePath == "" {
		os.Exit(1)
	}

	capture := &fakeCLICapture{Argv: os.Args, StdinOpen: true}
	for _, a := range os.Args {
		if strings.HasPrefix(a, "--") {
			capture.ArgvSafe = append(capture.ArgvSafe, a)
		} else if strings.Contains(a, string(filepath.Separator)) {
			capture.ArgvSafe = append(capture.ArgvSafe, "<path>")
		} else if a == os.Args[0] {
			capture.ArgvSafe = append(capture.ArgvSafe, "<exe>")
		} else {
			capture.ArgvSafe = append(capture.ArgvSafe, a)
		}
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		capture.StdinMsgCount++
		var raw map[string]any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		for k := range raw {
			capture.StdinKeys = append(capture.StdinKeys, k)
		}
		if tp, ok := raw["type"].(string); ok {
			capture.StdinTypes = append(capture.StdinTypes, tp)
		}
		if msg, ok := raw["message"].(map[string]any); ok {
			if role, ok := msg["role"].(string); ok {
				capture.StdinRole = role
			}
			if content, ok := msg["content"].([]any); ok {
				for _, c := range content {
					if cm, ok := c.(map[string]any); ok {
						if ct, ok := cm["type"].(string); ok {
							capture.StdinBlocks = append(capture.StdinBlocks, ct)
						}
					}
				}
			}
		}
		h := sha256.Sum256([]byte(line))
		capture.StdinHash = hex.EncodeToString(h[:])[:16]
		break
	}
	capture.StdinOpen = scanner.Err() == nil
	data, _ := json.Marshal(capture)
	os.WriteFile(capturePath, data, 0600)

	scenario := os.Getenv("FAKE_CLI_SCENARIO")
	switch scenario {
	case "init_with_tools_then_permission":
		fmt.Println(`{"type":"system","model":"claude-opus","permission_mode":"default","tools":[{"name":"Read"},{"name":"Bash"}],"cwd":"<isolated>/work"}`)
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","id":"req-1","input":{"file":"x"}}],"stop_reason":"tool_use"}}`)
		fmt.Println(`{"type":"control_request","request_id":"req-1","request":{"subtype":"can_use_tool","tool_name":"Read","input":{"file":"x"}}}`)
	case "text_only_complete":
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn"}}`)
		fmt.Println(`{"type":"result","subtype":"success","stop_reason":"end_turn"}`)
	default:
		fmt.Println(`{"type":"result","subtype":"success","stop_reason":"end_turn"}`)
	}
	os.Exit(0)
}

type fakeCLICapture struct {
	Argv         []string `json:"argv"`
	ArgvSafe     []string `json:"argv_safe"`
	StdinKeys    []string `json:"stdin_keys"`
	StdinTypes   []string `json:"stdin_types"`
	StdinRole    string   `json:"stdin_role"`
	StdinBlocks  []string `json:"stdin_blocks"`
	StdinMsgCount int     `json:"stdin_msg_count"`
	StdinHash    string   `json:"stdin_hash"`
	StdinOpen    bool     `json:"stdin_open_after_first"`
}
