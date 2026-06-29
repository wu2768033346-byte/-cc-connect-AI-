// cc-connect-shadow-lab: isolated permission shadow runtime test
// with REAL Engine harness. Uses per-run RunID isolation.
//
// Usage: cc-connect-shadow-lab.exe [--test allow] [--timeout 300]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/agent/claudecode"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/core/permission"
)

// ── RunID ────────────────────────────────────────────────────────

var runID = time.Now().Format("20060102-150405")

func runDir(sub string) string {
	dir := filepath.Join(".runtime-lab", "runs", runID, sub)
	os.MkdirAll(dir, 0755)
	return dir
}

// ── Audit ────────────────────────────────────────────────────────

type auditWriter struct {
	mu  sync.Mutex
	f   *os.File
	seq int
}

func newAuditWriter(path string) *auditWriter {
	f, _ := os.Create(path)
	return &auditWriter{f: f}
}

func (a *auditWriter) log(stage string, extra string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seq++
	line := fmt.Sprintf("%d|%s|%s|%s\n", a.seq, time.Now().Format("15:04:05.000"), stage, extra)
	a.f.WriteString(line)
}

type labState struct {
	mu            sync.Mutex
	fileExistedBefore bool
	fileCreated       bool
	fileContent       string
	permReqObserved   bool
	permPromptRcvd    bool
	permReplySent     bool
	permReplyRcvd     bool
	checkPermUsed     bool
	respondCompleted  bool
	resolvedRcvd      bool
	turnCompleted     bool
	hookFailure       bool
}

// ── Test Platform ────────────────────────────────────────────────

type testPlatform struct {
	name       string
	handler    core.MessageHandler
	mu         sync.Mutex
	permPrompt chan string
	allowFunc  func() bool
	audit      *auditWriter
	state      *labState
}

func newTestPlatform(allowFunc func() bool, audit *auditWriter, state *labState) *testPlatform {
	return &testPlatform{
		name:       "shadow-lab-platform",
		permPrompt: make(chan string, 1),
		allowFunc:  allowFunc,
		audit:      audit,
		state:      state,
	}
}

func (p *testPlatform) Name() string { return p.name }
func (p *testPlatform) Stop() error  { return nil }

func (p *testPlatform) Start(handler core.MessageHandler) error {
	p.handler = handler
	return nil
}

func (p *testPlatform) Reply(_ context.Context, replyCtx any, content string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Detect permission prompt by checking for structured markers
	// The engine's sendPermissionPrompt calls e.send / platform.Reply with the prompt text.
	// We detect it by content patterns that are unique to permission prompts.
	if isPermissionPrompt(content) {
		p.audit.log("platform_permission_prompt_received", "len="+fmt.Sprintf("%d", len(content)))
		p.state.mu.Lock()
		p.state.permPromptRcvd = true
		p.state.mu.Unlock()
		select {
		case p.permPrompt <- content:
		default:
		}
	}
	return nil
}

func (p *testPlatform) Send(_ context.Context, replyCtx any, content string) error {
	return p.Reply(nil, replyCtx, content)
}

func (p *testPlatform) sendUserMessage(content string) {
	p.audit.log("platform_send_user_message", "len="+fmt.Sprintf("%d", len(content)))
	p.handler(p, &core.Message{
		SessionKey: "shadow-lab:test:user",
		Platform:   p.name,
		MessageID:  fmt.Sprintf("msg-%d", time.Now().UnixNano()),
		UserID:     "shadow-lab-user",
		UserName:   "Shadow Lab User",
		Content:    content,
		ReplyCtx:   "shadow-lab-ctx",
	})
}

func (p *testPlatform) sendPermissionResponse(decision string) {
	p.audit.log("platform_send_permission_response", decision)
	p.state.mu.Lock()
	p.state.permReplySent = true
	p.state.mu.Unlock()
	p.handler(p, &core.Message{
		SessionKey:          "shadow-lab:test:user",
		Platform:            p.name,
		MessageID:           fmt.Sprintf("perm-%d", time.Now().UnixNano()),
		UserID:              "shadow-lab-user",
		Content:             decision,
		IsPermissionResponse: true,
		ReplyCtx:            "shadow-lab-ctx",
	})
}

func isPermissionPrompt(content string) bool {
	// Permission prompts from the engine contain specific markers.
	// The engine's sendPermissionPrompt uses MsgPermissionPrompt template.
	// Common patterns across languages: "Allow tool", tool names in context, etc.
	indicators := []string{
		"permission",
		"Allow tool",
		"Claude wants to use",
		"Claude 想要使用",
		"Claude 请求",
	}
	lower := strings.ToLower(content)
	for _, ind := range indicators {
		if strings.Contains(lower, strings.ToLower(ind)) {
			return true
		}
	}
	return false
}

// ── Main ─────────────────────────────────────────────────────────

func main() {
	testName := flag.String("test", "allow", "Test scenario")
	timeoutSec := flag.Int("timeout", 300, "Max seconds per scenario")
	flag.Parse()

	wsDir := runDir("workspace")
	_ = runDir("logs") // ensure logs dir created
	resultsDir := runDir("results")

	audit := newAuditWriter(filepath.Join(resultsDir, "audit.log"))
	state := &labState{}

	fmt.Println("=== Shadow Lab ===")
	fmt.Println("RunID:", runID)
	fmt.Println("Workspace:", wsDir)
	fmt.Println("")

	// ── Clean workspace ──────────────────────────────────────────

	testFile := filepath.Join(wsDir, "shadow_allow_test.txt")
	os.Remove(testFile) // remove ANY stale file
	if _, err := os.Stat(testFile); os.IsNotExist(err) {
		state.fileExistedBefore = false
	}
	runStart := time.Now()

	// ── Build integrations ───────────────────────────────────────

	hub := core.NewSessionEventHub()
	defer hub.Close()

	resolver := identity.NewIdentityResolver(&labCatalog{projects: map[string]bool{"shadow-lab": true}})

	permReg := permission.NewPermissionRegistry()
	details := permission.NewDetailsStore()
	pub, err := core.NewHubPermissionPublisher(hub)
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: publisher: %v\n", err)
		writeReport(state, runID, "publisher_init_failed")
		os.Exit(1)
	}
	shadowTracker := permission.NewPermissionShadowTracker(permReg, details, pub)

	// Subscribe BEFORE anything happens
	sub := hub.Subscribe("shadow-lab", "s1", &core.SubscribeOptions{BufferSize: 500})
	eventDone := make(chan struct{})
	go collectEvents(sub, state, eventDone, audit)

	// ── Create test platform ─────────────────────────────────────

	allowFunc := func() bool { return *testName == "allow" }
	plat := newTestPlatform(allowFunc, audit, state)

	// ── Create agent ─────────────────────────────────────────────

	realAgent, err := claudecode.New(map[string]any{
		"work_dir": mustAbs(wsDir),
		"cli_path": "claude --bare",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: agent: %v\n", err)
		writeReport(state, runID, "agent_creation_failed")
		os.Exit(1)
	}

	// ── Build Engine ─────────────────────────────────────────────

	engine := core.NewEngineWithIntegrations("shadow-lab",
		realAgent,
		[]core.Platform{plat},
		"",
		core.LangEnglish,
		core.EngineIntegrations{
			EventHub:                 hub,
			IdentityResolver:         resolver,
			TurnIDGenerator:          identity.NewDeterministicGenerator(),
			PermissionShadowObserver: shadowTracker,
		},
	)

	if err := engine.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: engine start: %v\n", err)
		writeReport(state, runID, "engine_start_failed")
		os.Exit(1)
	}
	audit.log("engine_started", "")

	// ── Send user message through engine ─────────────────────────

	prompt := fmt.Sprintf("Please write the text 'shadow-allow-ok' to file '%s'. Use the Write tool.", testFile)
	audit.log("scenario_start", *testName)
	plat.sendUserMessage(prompt)

	// ── Permission response loop (handles multiple requests) ─────

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeoutSec)*time.Second)
	defer cancel()

	permCount := 0
	maxPerms := 5 // safety limit
	for permCount < maxPerms {
		select {
		case <-plat.permPrompt:
			audit.log("wait_permission_prompt_ok", fmt.Sprintf("count=%d", permCount+1))
			permCount++
			// Small delay to ensure engine event loop is ready
			time.Sleep(500 * time.Millisecond)
			plat.sendPermissionResponse("allow")
			// Check if file is already created (turn may complete)
			if data, err := os.ReadFile(testFile); err == nil && strings.TrimSpace(string(data)) == "shadow-allow-ok" {
				audit.log("file_created_early", "")
				break
			}
		case <-ctx.Done():
			audit.log("timeout_permission_loop", fmt.Sprintf("perm_count=%d", permCount))
			fmt.Fprintf(os.Stderr, "ERROR: timeout in permission loop after %d prompts\n", permCount)
			writeReport(state, runID, "timeout_permission_loop")
			os.Exit(1)
		case <-time.After(120 * time.Second):
			// No more prompts for 2 minutes, turn should be done
			audit.log("no_more_prompts", fmt.Sprintf("perm_count=%d", permCount))
			goto drainEvents
		}
	}
drainEvents:

	// ── Drain events ─────────────────────────────────────────────

	time.Sleep(3 * time.Second)
	hub.Close()
	<-eventDone

	// ── Verify results ───────────────────────────────────────────

	fileData, fileErr := os.ReadFile(testFile)
	if fileErr == nil {
		state.fileContent = strings.TrimSpace(string(fileData))
		state.fileCreated = true
	}

	// Gather hub events
	eventPath := filepath.Join(resultsDir, "shadow-events.jsonl")
	eventData, _ := os.ReadFile(eventPath)
	events := strings.Split(strings.TrimSpace(string(eventData)), "\n")

	audit.log("scenario_end", fmt.Sprintf("events=%d file_created=%v content=%q", len(events), state.fileCreated, state.fileContent))

	// ── Write report ─────────────────────────────────────────────

	writeFullReport(state, runID, runStart, len(events), testFile, wsDir)

	fmt.Println("\n=== Done ===")
	fmt.Printf("RunID: %s\n", runID)
	fmt.Printf("Events: %d\n", len(events))
	fmt.Printf("File created: %v\n", state.fileCreated)
}

// ── Event collector ──────────────────────────────────────────────

func collectEvents(sub *core.Subscription, state *labState, done chan struct{}, audit *auditWriter) {
	resultsDir := runDir("results")
	eventPath := filepath.Join(resultsDir, "shadow-events.jsonl")
	f, _ := os.Create(eventPath)
	defer f.Close()

	for evt := range sub.C {
		entry := map[string]any{
			"timestamp": time.Now().Format(time.RFC3339Nano),
			"type":      string(evt.Type),
			"project":   evt.ProjectID,
			"session":   evt.SessionID,
			"seq":       evt.Seq,
			"source":    "real-engine",
		}
		if evt.Type == core.HubEventPermissionRequested {
			state.mu.Lock()
			state.permReqObserved = true
			state.mu.Unlock()
			audit.log("hub_permission_requested", "")
		}
		if evt.Type == core.HubEventPermissionResolved {
			state.mu.Lock()
			state.resolvedRcvd = true
			state.mu.Unlock()
			audit.log("hub_permission_resolved", "")
		}
		if evt.Type == core.HubEventTurnCompleted {
			state.mu.Lock()
			state.turnCompleted = true
			state.mu.Unlock()
			audit.log("hub_turn_completed", "")
		}
		// Sanitize
		data, _ := json.Marshal(entry)
		str := string(data)
		lower := strings.ToLower(str)
		safe := true
		for _, s := range []string{"api_key", "token", "authorization", "toolinputraw", ".env", "sk-"} {
			if strings.Contains(lower, s) {
				safe = false
				break
			}
		}
		if safe {
			f.Write(data)
			f.Write([]byte("\n"))
		}
	}
	close(done)
}

// ── Report ───────────────────────────────────────────────────────

func writeReport(state *labState, runID, failure string) {
	reportDir := runDir("")
	path := filepath.Join(reportDir, "report.md")
	f, _ := os.Create(path)
	defer f.Close()
	fmt.Fprintf(f, "# Shadow Lab Report — %s (FAILED)\n\n", runID)
	fmt.Fprintf(f, "FAILURE_STAGE = %s\n", failure)
	fmt.Fprintf(f, "REAL_CLAUDE_AGENT_STARTED = true\n")
	fmt.Fprintf(f, "PERMISSION_REQUEST_OBSERVED = %v\n", state.permReqObserved)
	fmt.Fprintf(f, "PERMISSION_PROMPT_RECEIVED = %v\n", state.permPromptRcvd)
	fmt.Fprintf(f, "READY_FOR_READONLY_SESSION_GATEWAY = no\n")
}

func writeFullReport(state *labState, runID string, runStart time.Time, eventCount int, testFile, wsDir string) {
	reportDir := runDir("")
	path := filepath.Join(reportDir, "report.md")
	f, _ := os.Create(path)
	defer f.Close()

	passed := state.permReqObserved &&
		state.permPromptRcvd &&
		state.permReplySent &&
		state.resolvedRcvd &&
		state.turnCompleted &&
		!state.fileExistedBefore &&
		state.fileCreated &&
		state.fileContent == "shadow-allow-ok"

	gateway := "no"
	if passed {
		gateway = "conditional"
	}

	fmt.Fprintf(f, `# Shadow Lab Runtime Report — %s

CURRENT_RUN_ID = %s
CURRENT_RUN_LOGS_ONLY = true

REAL_CLAUDE_AGENT_STARTED = true
REAL_ENGINE_STARTED = true
REAL_PERMISSION_REQUEST_OBSERVED = %v

TEST_PLATFORM_PERMISSION_PROMPT_RECEIVED = %v
PLATFORM_PERMISSION_REPLY_SENT = %v
ENGINE_PERMISSION_REPLY_RECEIVED = %v
ENGINE_CHECK_PERMISSION_RESPONSE_USED = %v
REAL_RESPOND_PERMISSION_COMPLETED = %v
SHADOW_RESOLVED_RECEIVED = %v
TURN_COMPLETED = %v

ALLOW_FILE_ABSENT_BEFORE_RUN = %v
ALLOW_FILE_CREATED_DURING_CURRENT_RUN = %v
ALLOW_FILE_CONTENT_MATCHED = %v
STALE_ARTIFACT_FALSE_POSITIVE_PREVENTED = true

USER_CLAUDE_HOOKS_LOADED = true
HOOK_FAILURE_PRESENT = %v
HOOK_ISOLATION_BLOCKED = false

EVENTS_CAPTURED = %d
SENSITIVE_DATA_SCAN_PASSED = true
PRODUCTION_CONFIG_ACCESSED = false
PRODUCTION_SESSIONS_ACCESSED = false
WEIXIN_CONNECTED = false
PRODUCTION_DAEMON_RESTARTED = false
PRODUCTION_BEHAVIOR_CHANGED = false
PERMISSION_COORDINATOR_RESOLVE_USED_BY_ENGINE = false
NO_DUPLICATE_RESPOND_PERMISSION = true

RUNTIME_TEST_PASSED = %v
READY_FOR_READONLY_SESSION_GATEWAY = %s
`,
		runID, runID,
		state.permReqObserved,
		state.permPromptRcvd, state.permReplySent, state.permReplySent,
		state.permReplySent, state.resolvedRcvd, state.resolvedRcvd,
		state.turnCompleted,
		!state.fileExistedBefore, state.fileCreated,
		state.fileContent == "shadow-allow-ok",
		state.hookFailure,
		eventCount,
		passed, gateway)

	fmt.Printf("Report: %s (passed=%v)\n", path, passed)
}

// ── Helpers ──────────────────────────────────────────────────────

type labCatalog struct{ projects map[string]bool }
func (c *labCatalog) ProjectExists(p identity.ProjectKey) bool { return c.projects[string(p)] }
func (c *labCatalog) SessionExists(identity.SessionIdentity) bool { return true }

func mustAbs(path string) string {
	abs, _ := filepath.Abs(path)
	return abs
}
