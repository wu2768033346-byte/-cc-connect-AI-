package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/chenhg5/cc-connect/internal/gatewayclient"
)

func runStart(args []string) int {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	agentType := fs.String("agent", "claudecode", "Agent type: claudecode or codex")
	projectName := fs.String("project", "", "Project name")
	workDir := fs.String("work-dir", "", "Working directory (default: current directory)")
	fs.Parse(args)

	if *workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "ccw start: cannot determine current directory: %v\n", err)
			return ExitArgError
		}
		*workDir = wd
	}
	absWorkDir, err := filepath.Abs(*workDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw start: invalid work-dir: %v\n", err)
		return ExitArgError
	}

	if *projectName == "" {
		*projectName = filepath.Base(absWorkDir)
	}

	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw start: %v\n", err)
		return ExitConnFailed
	}

	resp, err := client.StartSession(*agentType, absWorkDir, *projectName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw start: %v\n", err)
		return ExitConnFailed
	}

	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw start: %s — %s\n", resp.ErrorCode, resp.Message)
		return ExitBadProtocol
	}

	sessionMap, _ := resp.Data.(map[string]any)
	sessionID := ""
	if sessionMap != nil {
		if sid, ok := sessionMap["session_id"].(string); ok {
			sessionID = sid
		}
	}

	fmt.Printf("Session started\n")
	fmt.Printf("  Session ID:  %s\n", sessionID)
	fmt.Printf("  Project:     %s\n", *projectName)
	fmt.Printf("  Agent:       %s\n", *agentType)
	fmt.Printf("  Work Dir:    %s\n", absWorkDir)
	fmt.Printf("\n")
	fmt.Printf("Next: ccw attach %s\n", sessionID)
	return ExitOK
}

func runList(args []string) int {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	projectName := fs.String("project", "", "Filter by project")
	statusFilter := fs.String("status", "", "Filter by status (idle, running, waiting_permission, exited, failed)")
	jsonOut := fs.Bool("json", false, "JSON output")
	fs.Parse(args)

	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw list: %v\n", err)
		return ExitConnFailed
	}

	resp, err := client.ListSessions(*projectName, *statusFilter)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw list: %v\n", err)
		return ExitConnFailed
	}

	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw list: %s — %s\n", resp.ErrorCode, resp.Message)
		return ExitBadProtocol
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(resp.Data)
		return ExitOK
	}

	sessions, _ := gatewayclient.ParseSessionList(resp.Data)
	if len(sessions) == 0 {
		fmt.Println("No active sessions.")
		return ExitOK
	}

	fmt.Printf("%-30s %-8s %-20s %-10s\n", "SESSION ID", "AGENT", "PROJECT", "STATUS")
	fmt.Println("──────────────────────────────────────────────────────────────────────────────")
	for _, s := range sessions {
		m, ok := s.(map[string]any)
		if !ok {
			continue
		}
		sid, _ := m["session_id"].(string)
		agent, _ := m["agent_type"].(string)
		proj, _ := m["project_id"].(string)
		status, _ := m["status"].(string)
		fmt.Printf("%-30s %-8s %-20s %-10s\n", shortID(sid), shortAgent(agent), proj, status)
	}
	return ExitOK
}

func runProjects(args []string) int {
	fs := flag.NewFlagSet("projects", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "JSON output")
	fs.Parse(args)

	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw projects: %v\n", err)
		return ExitConnFailed
	}

	resp, err := client.ListProjects()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw projects: %v\n", err)
		return ExitConnFailed
	}

	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw projects: %s — %s\n", resp.ErrorCode, resp.Message)
		return ExitBadProtocol
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(resp.Data)
		return ExitOK
	}

	fmt.Println("Projects:")
	if resp.Data != nil {
		data, _ := json.MarshalIndent(resp.Data, "  ", "  ")
		fmt.Println(string(data))
	}
	return ExitOK
}

func runStop(args []string) int {
	if len(args) < 1 {
		fmt.Fprintf(os.Stderr, "Usage: ccw stop <session-id>\n")
		return ExitArgError
	}
	sessionID := args[0]

	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw stop: %v\n", err)
		return ExitConnFailed
	}

	resp, err := client.StopSession(sessionID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw stop: %v\n", err)
		return ExitConnFailed
	}

	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw stop: %s — %s\n", resp.ErrorCode, resp.Message)
		return ExitBadProtocol
	}

	fmt.Printf("Session %s stopped.\n", shortID(sessionID))
	return ExitOK
}

func runResume(args []string) int {
	fs := flag.NewFlagSet("resume", flag.ExitOnError)
	agentType := fs.String("agent", "claudecode", "Agent type: claudecode or codex")
	projectName := fs.String("project", "", "Project name")
	workDir := fs.String("work-dir", "", "Working directory (default: current directory)")
	fs.Parse(args)

	if fs.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Usage: ccw resume <legacy-session-id> [flags]\n")
		return ExitArgError
	}
	legacyID := fs.Arg(0)

	if *workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "ccw resume: cannot determine current directory: %v\n", err)
			return ExitArgError
		}
		*workDir = wd
	}
	absWorkDir, err := filepath.Abs(*workDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw resume: invalid work-dir: %v\n", err)
		return ExitArgError
	}

	if *projectName == "" {
		*projectName = filepath.Base(absWorkDir)
	}

	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw resume: %v\n", err)
		return ExitConnFailed
	}

	resp, err := client.ResumeSession(*agentType, absWorkDir, *projectName, legacyID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw resume: %v\n", err)
		return ExitConnFailed
	}

	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw resume: %s — %s\n", resp.ErrorCode, resp.Message)
		return ExitBadProtocol
	}

	sessionMap, _ := resp.Data.(map[string]any)
	sessionID := ""
	if sessionMap != nil {
		if sid, ok := sessionMap["session_id"].(string); ok {
			sessionID = sid
		}
	}

	fmt.Printf("Session resumed from %s\n", legacyID)
	fmt.Printf("  New Session ID: %s\n", sessionID)
	fmt.Printf("\n")
	fmt.Printf("Next: ccw attach %s\n", sessionID)
	return ExitOK
}

func runStatus(args []string) int {
	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw status: %v\n", err)
		return ExitConnFailed
	}

	// If no session ID given, show daemon health
	if len(args) == 0 {
		if err := client.Health(); err != nil {
			fmt.Fprintf(os.Stderr, "ccw status: daemon not reachable — %v\n", err)
			return ExitConnFailed
		}
		fmt.Println("cc-connect daemon: connected")
		// Also show session count
		resp, err := client.ListSessions("", "")
		if err == nil && resp.OK {
			sessions, _ := gatewayclient.ParseSessionList(resp.Data)
			fmt.Printf("Active sessions: %d\n", len(sessions))
		}
		return ExitOK
	}

	sessionID := args[0]
	resp, err := client.SessionStatus(sessionID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw status: %v\n", err)
		return ExitConnFailed
	}

	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw status: %s — %s\n", resp.ErrorCode, resp.Message)
		return ExitNoSession
	}

	sessionMap, _ := resp.Data.(map[string]any)
	if sessionMap == nil {
		fmt.Println("Session not found.")
		return ExitNoSession
	}

	fmt.Printf("Session: %s\n", shortID(sessionID))
	for k, v := range sessionMap {
		fmt.Printf("  %s: %v\n", k, v)
	}
	return ExitOK
}

func runClaude(args []string) int {
	fs := flag.NewFlagSet("claude", flag.ExitOnError)
	projectID := fs.String("project", "d:/ai", "Project ID")
	workDir := fs.String("work-dir", "", "Working directory (default: current)")
	prompt := fs.String("prompt", "", "Initial prompt to send (optional)")
	fs.Parse(args)

	if *workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "ccw claude: cannot determine current directory: %v\n", err)
			return ExitArgError
		}
		*workDir = wd
	}
	absWorkDir, err := filepath.Abs(*workDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw claude: invalid work-dir: %v\n", err)
		return ExitArgError
	}

	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw claude: %v\n", err)
		return ExitConnFailed
	}

	resp, err := client.StartSession("claudecode", absWorkDir, *projectID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw claude: %v\n", err)
		return ExitConnFailed
	}

	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw claude: %s — %s\n", resp.ErrorCode, resp.Message)
		return ExitBadProtocol
	}

	sessionMap, _ := resp.Data.(map[string]any)
	sessionID := ""
	if sessionMap != nil {
		if sid, ok := sessionMap["session_id"].(string); ok {
			sessionID = sid
		}
	}

	short := shortID(sessionID)

	fmt.Printf("\n")
	fmt.Printf("  ╭────────────────────────────────────────────────╮\n")
	fmt.Printf("  │  ccw-Claude  %s  │\n", short)
	fmt.Printf("  ╰────────────────────────────────────────────────╯\n")
	fmt.Printf("\n")
	fmt.Printf("  微信操作：/sessions → /attach 1 → 实时同步\n")
	fmt.Printf("  Ctrl+C 断开终端，会话不停止。\n")
	fmt.Printf("\n")

	// Try to notify WeChat via the gateway (best-effort)
	client.NotifyWeChat(*projectID, fmt.Sprintf(
		"ccw-Claude %s 已连接\n项目: %s\n发送 /attach 1 附加到此会话",
		short, *projectID))

	// If prompt provided, send it before attaching
	if *prompt != "" {
		client.SendMessage(sessionID, *prompt)
	}

	// Auto-attach: enter interactive mode
	return attachSession(client, sessionID, false)
}

// ── Helpers ────────────────────────────────────────────────────────

func newClient() (*gatewayclient.HTTPClient, error) {
	baseURL := os.Getenv("CCW_GATEWAY_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:19082"
	}
	token := os.Getenv("CCW_GATEWAY_TOKEN")
	return gatewayclient.NewHTTPClient(baseURL, token)
}

func shortID(sid string) string {
	if len(sid) > 20 {
		return sid[:20]
	}
	return sid
}

func shortAgent(agent string) string {
	switch agent {
	case "claudecode":
		return "claude"
	case "codex":
		return "codex"
	default:
		return agent
	}
}
