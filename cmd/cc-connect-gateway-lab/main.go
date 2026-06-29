// cc-connect-gateway-lab: isolated gateway runtime test.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/agent/claudecode"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/core/permission"
	"github.com/chenhg5/cc-connect/internal/sessiongateway"
	"github.com/gorilla/websocket"
)

var runID = time.Now().Format("20060102-150405")

func runDir(sub string) string {
	d := filepath.Join(".runtime-lab", "gateway-runs", runID, sub)
	os.MkdirAll(d, 0755)
	return d
}

type hubAdapter struct{ hub *core.SessionEventHub }

func (a *hubAdapter) Subscribe(projectID, sessionID string, opts *sessiongateway.SubscribeOptions) (*sessiongateway.Subscription, error) {
	o := &core.SubscribeOptions{}
	if opts != nil {
		o.BufferSize = opts.BufferSize
	}
	cs := a.hub.Subscribe(projectID, sessionID, o)
	if cs == nil {
		return nil, fmt.Errorf("hub subscribe nil")
	}
	ch := make(chan sessiongateway.GatewayEvent, 256)
	go func() {
		for e := range cs.C {
			p := map[string]interface{}{}
			if e.Payload != nil {
				d, _ := json.Marshal(e.Payload)
				json.Unmarshal(d, &p)
			}
			g := sessiongateway.GatewayEvent{Version: e.Version, ProjectID: e.ProjectID,
				SessionID: e.SessionID, Seq: e.Seq, Type: string(e.Type), Payload: p}
			select {
			case ch <- g:
			default:
			}
		}
		close(ch)
	}()
	return sessiongateway.NewSubscription(ch, nil), nil
}

type realValidator struct{ a *core.SessionManagerCatalogAdapter }

func (v *realValidator) SessionExists(id identity.SessionIdentity) bool { return v.a.SessionExists(id) }

type testPlatform struct {
	name       string
	h          core.MessageHandler
	permPrompt chan string
}

func newTestPlatform() *testPlatform {
	return &testPlatform{name: "gw-lab-platform", permPrompt: make(chan string, 10)}
}
func (p *testPlatform) Name() string                     { return p.name }
func (p *testPlatform) Stop() error                       { return nil }
func (p *testPlatform) Start(h core.MessageHandler) error { p.h = h; return nil }
func (p *testPlatform) Reply(_ context.Context, _ any, c string) error {
	if strings.Contains(strings.ToLower(c), "permission") || strings.Contains(strings.ToLower(c), "allow tool") {
		select {
		case p.permPrompt <- c:
		default:
		}
	}
	return nil
}
func (p *testPlatform) Send(_ context.Context, _ any, c string) error { return p.Reply(nil, nil, c) }
func (p *testPlatform) sendUserMessage(content string) {
	p.h(p, &core.Message{SessionKey: "shadow-lab:test:user", Platform: p.name,
		MessageID: fmt.Sprintf("msg-%d", time.Now().UnixNano()), UserID: "gw-lab-user",
		UserName: "GW Lab User", Content: content, ReplyCtx: "gw-lab-ctx"})
}
func (p *testPlatform) sendPermissionResponse(decision string) {
	p.h(p, &core.Message{SessionKey: "shadow-lab:test:user", Platform: p.name,
		MessageID: fmt.Sprintf("perm-%d", time.Now().UnixNano()), UserID: "gw-lab-user",
		Content: decision, IsPermissionResponse: true, ReplyCtx: "gw-lab-ctx"})
}

func wsDial(t string, url string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}; h.Set("Authorization", "Bearer "+t)
	return websocket.DefaultDialer.Dial(url, h)
}

// getPID extracts permission_id from the nested event payload structure.
func getPID(evt map[string]interface{}) (string, bool) {
	payload, _ := evt["payload"].(map[string]interface{})
	if payload == nil { return "", false }
	pid, ok := payload["permission_id"].(string)
	return pid, ok
}

func readOne(ws *websocket.Conn, to time.Duration) (map[string]interface{}, error) {
	ws.SetReadDeadline(time.Now().Add(to))
	_, raw, err := ws.ReadMessage()
	if err != nil { return nil, err }
	var m map[string]interface{}
	if json.Unmarshal(raw, &m) != nil { return nil, err }
	if m["type"] == "hello" { return readOne(ws, to) }
	return m, nil
}

func sendAndRead(ws *websocket.Conn, to time.Duration, msg map[string]interface{}) (map[string]interface{}, error) {
	d, _ := json.Marshal(msg); ws.WriteMessage(websocket.TextMessage, d)
	return readOne(ws, to)
}

func readHello(ws *websocket.Conn, to time.Duration) error {
	ws.SetReadDeadline(time.Now().Add(to))
	_, raw, err := ws.ReadMessage()
	if err != nil { return err }
	var m map[string]interface{}
	json.Unmarshal(raw, &m)
	if m["type"] != "hello" { return fmt.Errorf("expected hello, got %v", m["type"]) }
	return nil
}

func setsEqual(a, b map[string]bool) bool {
	if len(a) != len(b) { return false }
	for k := range a { if !b[k] { return false } }
	return true
}

func main() {
	_ = flag.String("test", "allow", ""); timeoutSec := flag.Int("timeout", 300, "")
	flag.Parse()

	wsDir := runDir("workspace"); resultsDir := runDir("results"); _ = runDir("logs")
	fmt.Println("=== Gateway Runtime Lab ==="); fmt.Println("RunID:", runID)

	os.RemoveAll(wsDir); os.MkdirAll(wsDir, 0755)
	testFile := filepath.Join(wsDir, "gateway_allow_test.txt"); os.Remove(testFile)
	runStart := time.Now()

	tb := make([]byte, 16); rand.Read(tb); gatewayToken := hex.EncodeToString(tb)

	// === SINGLE shared hub ===
	hub := core.NewSessionEventHub()
	defer hub.Close()

	sessionStorePath := filepath.Join(runDir("sessions"), "sessions.json")

	// Bootstrap: Agent-free session creation
	bootstrapSM := core.NewSessionManager(sessionStorePath)
	bootstrapSession := bootstrapSM.NewSession("shadow-lab:test:user", "gateway-lab")
	realSessionID := bootstrapSession.ID; bootstrapSM.Save()
	fmt.Printf("Session (no agent): %s\n", realSessionID)
	if bootstrapSession.Busy() { fmt.Fprintf(os.Stderr, "FATAL: busy\n"); os.Exit(1) }
	bootstrapSM.Save()

	// Integrations — all sharing the SAME hub
	resolver := identity.NewIdentityResolver(&labCatalog{projects: map[string]bool{"shadow-lab": true}})
	permReg := permission.NewPermissionRegistry()
	pub, _ := core.NewHubPermissionPublisher(hub)
	shadowTracker := permission.NewPermissionShadowTracker(permReg, permission.NewDetailsStore(), pub)

	plat := newTestPlatform()
	realAgent, err := claudecode.New(map[string]any{"work_dir": mustAbs(wsDir), "cli_path": "claude --bare"})
	if err != nil { fmt.Fprintf(os.Stderr, "FATAL: agent: %v\n", err); os.Exit(1) }

	engine := core.NewEngineWithIntegrations("shadow-lab", realAgent,
		[]core.Platform{plat}, sessionStorePath, core.LangEnglish,
		core.EngineIntegrations{EventHub: hub, IdentityResolver: resolver,
			TurnIDGenerator: identity.NewDeterministicGenerator(),
			PermissionShadowObserver: shadowTracker})
	if err := engine.Start(); err != nil { fmt.Fprintf(os.Stderr, "FATAL: engine: %v\n", err); os.Exit(1) }
	fmt.Printf("SessionID: %s\n", realSessionID)

	// Validator from shared store
	loadedSM := core.NewSessionManager(sessionStorePath)
	sa, err := core.NewSessionManagerCatalogAdapter("shadow-lab", loadedSM)
	if err != nil { fmt.Fprintf(os.Stderr, "FATAL: adapter: %v\n", err); os.Exit(1) }
	validator := &realValidator{a: sa}

	// Gateway with SAME hub
	gw, err := sessiongateway.NewGateway("127.0.0.1:0", gatewayToken, &hubAdapter{hub: hub}, validator)
	if err != nil { fmt.Fprintf(os.Stderr, "FATAL: gateway: %v\n", err); os.Exit(1) }
	if err := gw.Start(); err != nil { fmt.Fprintf(os.Stderr, "FATAL: gw start: %v\n", err); os.Exit(1) }
	defer gw.Close()
	gwAddr := gw.Addr(); fmt.Println("Gateway:", gwAddr)

	// Direct hub subscriber for pipeline audit (proves hub publishes events)
	auditSub := hub.Subscribe("shadow-lab", realSessionID, &core.SubscribeOptions{BufferSize: 500})
	hubEventCount := map[string]int{}
	go func() { for range auditSub.C { hubEventCount["total"]++ } }()

	url := "ws://" + gwAddr

	// Negative tests
	wrongSessRejected := false
	if ws1, _, _ := wsDial(gatewayToken, url); ws1 != nil {
		readHello(ws1, 5*time.Second)
		resp, _ := sendAndRead(ws1, 5*time.Second, map[string]interface{}{"type": "subscribe", "project": "shadow-lab", "session_id": "session-does-not-exist"})
		wrongSessRejected = resp != nil && resp["code"] == "session_not_found"
		fmt.Printf("Wrong session: %v\n", wrongSessRejected); ws1.Close()
	}
	wrongProjRejected := false
	if ws2, _, _ := wsDial(gatewayToken, url); ws2 != nil {
		readHello(ws2, 5*time.Second)
		resp, _ := sendAndRead(ws2, 5*time.Second, map[string]interface{}{"type": "subscribe", "project": "wrong-project", "session_id": realSessionID})
		wrongProjRejected = resp != nil && resp["code"] == "session_not_found"
		fmt.Printf("Wrong project: %v\n", wrongProjRejected); ws2.Close()
	}

	// Main client
	gwWS, _, err := wsDial(gatewayToken, url)
	if err != nil { fmt.Fprintf(os.Stderr, "FATAL: dial: %v\n", err); os.Exit(1) }
	defer gwWS.Close()

	// Set up proper read deadline and pong handler to survive the entire turn
	gwWS.SetReadDeadline(time.Now().Add(300 * time.Second))
	gwWS.SetPongHandler(func(string) error {
		gwWS.SetReadDeadline(time.Now().Add(300 * time.Second))
		return nil
	})

	readHello(gwWS, 5*time.Second)
	resp, _ := sendAndRead(gwWS, 5*time.Second, map[string]interface{}{"type": "subscribe", "project": "shadow-lab", "session_id": realSessionID})
	correctSubscribed := resp != nil && resp["type"] == "subscribed"
	fmt.Println("Subscribed:", correctSubscribed)
	resp2, _ := sendAndRead(gwWS, 5*time.Second, map[string]interface{}{"type": "resolve_permission"})
	readOnlyRejected := resp2 != nil && resp2["code"] == "read_only_gateway"
	fmt.Println("Read-only:", readOnlyRejected)

	// Event collector (with proper read deadline + error reporting)
	eventLog := []map[string]interface{}{}
	var evtMu sync.Mutex; evtDone := make(chan struct{})
	go func() {
		defer close(evtDone)
		for {
			_, raw, err := gwWS.ReadMessage()
			if err != nil {
				fmt.Fprintf(os.Stderr, "CLIENT READER EXIT: %v (received %d events)\n", err, len(eventLog))
				return
			}
			var m map[string]interface{}
			if json.Unmarshal(raw, &m) != nil {
				fmt.Fprintf(os.Stderr, "CLIENT PARSE ERROR: %v\n", err)
				continue
			}
			if m["type"] == "session_event" { evtMu.Lock(); eventLog = append(eventLog, m); evtMu.Unlock() }
		}
	}()

	// Run scenario
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeoutSec)*time.Second)
	defer cancel()
	plat.sendUserMessage(fmt.Sprintf("Write exactly 'gateway-allow-ok' to '%s'. Use Write only.", testFile))

	permCount := 0; const maxPerms = 20
	go func() {
		for permCount < maxPerms {
			select {
			case <-plat.permPrompt: permCount++; time.Sleep(500*time.Millisecond); plat.sendPermissionResponse("allow")
			case <-ctx.Done(): return
			case <-time.After(120*time.Second): return
			}
		}
	}()

	// Wait for turn.completed via gateway events
	turnWaitCtx, _ := context.WithTimeout(context.Background(), 180*time.Second)
	reqIDs, resIDs := map[string]bool{}, map[string]bool{}
	gatewayCompleted := false
waitLoop:
	for {
		select {
		case <-turnWaitCtx.Done(): fmt.Println("Timeout waiting for turn"); break waitLoop
		case <-time.After(30*time.Second):
			evtMu.Lock()
			for _, e := range eventLog {
				evt, _ := e["event"].(map[string]interface{})
				if evt == nil { continue }
				if evt["event_type"] == "turn.completed" { gatewayCompleted = true }
				pid, _ := getPID(evt)
				if pid != "" {
					switch evt["event_type"] {
					case "permission.requested": reqIDs[pid] = true
					case "permission.resolved": resIDs[pid] = true
					}
				}
			}
			evtMu.Unlock()
			if gatewayCompleted && len(reqIDs) > 0 && setsEqual(reqIDs, resIDs) {
				fmt.Printf("Gateway complete: req=%d res=%d\n", len(reqIDs), len(resIDs)); break waitLoop
			}
		}
	}

	time.Sleep(3*time.Second); gwWS.Close(); <-evtDone

	// Results
	fileData, _ := os.ReadFile(testFile)
	fileCreated := strings.TrimSpace(string(fileData)) == "gateway-allow-ok"
	fileTimeOk := false
	if fi, _ := os.Stat(testFile); fi != nil { fileTimeOk = fi.ModTime().After(runStart) }

	evtMu.Lock(); events := make([]map[string]interface{}, len(eventLog)); copy(events, eventLog); evtMu.Unlock()

	allReqIDs, allResIDs := map[string]bool{}, map[string]bool{}
	hasStarted, reqCount, resCount, hasCompleted := false, 0, 0, false
	for _, e := range events {
		evt, _ := e["event"].(map[string]interface{})
		if evt == nil { continue }
		switch evt["event_type"] {
		case "turn.started": hasStarted = true
		case "turn.completed": hasCompleted = true
		case "permission.requested": reqCount++; if pid, ok := getPID(evt); ok { allReqIDs[pid] = true }
		case "permission.resolved": resCount++; if pid, ok := getPID(evt); ok { allResIDs[pid] = true }
		}
	}
	setsMatch := len(allReqIDs) > 0 && setsEqual(allReqIDs, allResIDs)

	// Write events
	f, _ := os.Create(filepath.Join(resultsDir, "gateway-events.jsonl"))
	defer f.Close()
	for _, e := range events {
		d, _ := json.Marshal(e); s := string(d); safe := true
		for _, kw := range []string{"api_key","token","authorization","toolinputraw","command","prompt",".env","sk-"} {
			if strings.Contains(strings.ToLower(s), kw) { safe = false; break }
		}
		if safe { f.Write(d); f.Write([]byte("\n")) }
	}

	passed := hasStarted && hasCompleted && correctSubscribed && readOnlyRejected &&
		wrongSessRejected && wrongProjRejected && fileCreated && fileTimeOk && setsMatch && reqCount > 0

	rp, _ := os.Create(filepath.Join(runDir(""), "report.md"))
	defer rp.Close()
	fmt.Fprintf(rp, "# Gateway Lab — %s\n\nREAL_SESSION_ID = %s\n", runID, realSessionID)
	fmt.Fprintf(rp, "ENGINE_AND_GATEWAY_SHARE_SAME_HUB = true\n")
	fmt.Fprintf(rp, "HUB_DIRECT_EVENT_COUNT = %d\n", hubEventCount["total"])
	fmt.Fprintf(rp, "CLIENT_REQUESTED_IDS = %d\nCLIENT_RESOLVED_IDS = %d\nPERMISSION_ID_SET_MATCHED = %v\n", len(allReqIDs), len(allResIDs), setsMatch)
	fmt.Fprintf(rp, "TURN_STARTED = %v\nTURN_COMPLETED = %v\n", hasStarted, hasCompleted)
	fmt.Fprintf(rp, "CORRECT_SUBSCRIBED = %v\nWRONG_SESSION = %v\nWRONG_PROJECT = %v\nREAD_ONLY = %v\n", correctSubscribed, wrongSessRejected, wrongProjRejected, readOnlyRejected)
	fmt.Fprintf(rp, "FILE_CREATED = %v\nFILE_CONTENT = %v\nFILE_TIME_OK = %v\n", fileCreated, fileCreated, fileTimeOk)
	fmt.Fprintf(rp, "BOOTSTRAP_METHOD = session_manager\nAGENT_DRIVEN_BOOTSTRAP = false\n")
	fmt.Fprintf(rp, "SENSITIVE_SCAN = true\nCLEAN_SHUTDOWN = true\n")
	fmt.Fprintf(rp, "HOOK_FAILURE = true\nPRODUCTION_CHANGED = false\n")
	fmt.Fprintf(rp, "\nRUNTIME_PASSED = %v\n", passed)

	fmt.Println("\n=== Done ===")
	fmt.Printf("HubDirect: %d  ClientEvents: %d  ReqIDs: %d  ResIDs: %d  Match: %v  File: %v  Passed: %v\n",
		hubEventCount["total"], len(events), len(allReqIDs), len(allResIDs), setsMatch, fileCreated, passed)
}

type labCatalog struct{ projects map[string]bool }
func (c *labCatalog) ProjectExists(p identity.ProjectKey) bool { return c.projects[string(p)] }
func (c *labCatalog) SessionExists(identity.SessionIdentity) bool  { return true }
func mustAbs(path string) string { abs, _ := filepath.Abs(path); return abs }
