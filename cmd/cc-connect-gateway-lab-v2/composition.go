package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chenhg5/cc-connect/agent/claudecode"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/core/permission"
	"github.com/chenhg5/cc-connect/internal/sessiongateway"
)

// composition holds all shared components for a single run.
type composition struct {
	RunID      string
	Gateway    *sessiongateway.Gateway
	Hub        *core.SessionEventHub
	Engine     *core.Engine
	Platform   *testPlatformV2
	Token      string
	SessionID  string
	Workspace  string
	ResultsDir string
	Mode       ClientMode

	// ccwSubscribed is closed when an external client subscribes.
	// In internal mode: closed on subscription #2 (first = internal gwClient).
	// In external mode: closed on subscription #1 (external ccw only).
	ccwSubscribed chan struct{}
}

func buildComposition(mode ClientMode) (*composition, error) {
	wsDir := runDirV2("workspace")
	resultsDir := runDirV2("results")
	_ = runDirV2("logs")

	fmt.Println("=== Gateway Lab V2 ===")
	fmt.Println("RunID:", compRunID)

	os.RemoveAll(wsDir)
	os.MkdirAll(wsDir, 0755)

	// Token
	// In external mode, use the token from the orchestration script's env var
	// so ccw.exe (which reads the same env var) can authenticate.
	// In internal mode, generate a random token for the built-in gwClient.
	var gatewayToken string
	if mode == ClientModeExternal {
		gatewayToken = os.Getenv("CCW_GATEWAY_TOKEN")
		if gatewayToken == "" {
			return nil, fmt.Errorf("external client mode requires CCW_GATEWAY_TOKEN environment variable")
		}
	} else {
		tb := make([]byte, 16)
		rand.Read(tb)
		gatewayToken = hex.EncodeToString(tb)
	}

	// SINGLE shared hub
	hub := core.NewSessionEventHub()

	// ccw subscription barrier
	// In internal mode: threshold = 2 (subscription #1 = internal gwClient, #2 = ccw)
	// In external mode: threshold = 1 (subscription #1 = ccw, no internal client)
	ccwSubscribed := make(chan struct{})

	sessionStorePath := filepath.Join(runDirV2("sessions"), "sessions.json")

	// Bootstrap: Agent-free session
	bootstrapSM := core.NewSessionManager(sessionStorePath)
	bootstrapSession := bootstrapSM.NewSession("shadow-lab:test:user", "gateway-lab-v2")
	realSessionID := bootstrapSession.ID
	bootstrapSM.Save()
	if bootstrapSession.Busy() {
		return nil, fmt.Errorf("bootstrap session is busy")
	}
	bootstrapSM.Save()

	// Validator
	loadedSM := core.NewSessionManager(sessionStorePath)
	sa, err := core.NewSessionManagerCatalogAdapter("shadow-lab", loadedSM)
	if err != nil {
		return nil, err
	}
	validator := &realValidatorV2{a: sa}

	// Integrations (all share hub)
	resolver := identity.NewIdentityResolver(&labCatalogV2{projects: map[string]bool{"shadow-lab": true}})
	pub, _ := core.NewHubPermissionPublisher(hub)
	shadowTracker := permission.NewPermissionShadowTracker(permission.NewPermissionRegistry(), permission.NewDetailsStore(), pub)

	plat := &testPlatformV2{name: "gw-lab-v2", permPrompt: make(chan string, 10)}

	realAgent, err := claudecode.New(map[string]any{
		"work_dir": mustAbsV2(wsDir), "cli_path": "claude --bare",
	})
	if err != nil {
		return nil, err
	}

	engine := core.NewEngineWithIntegrations("shadow-lab", realAgent,
		[]core.Platform{plat}, sessionStorePath, core.LangEnglish,
		core.EngineIntegrations{
			EventHub:                 hub,
			IdentityResolver:         resolver,
			TurnIDGenerator:          identity.NewDeterministicGenerator(),
			PermissionShadowObserver: shadowTracker,
		},
	)
	if err := engine.Start(); err != nil {
		return nil, err
	}

	// Determine barrier threshold based on mode
	barrierThreshold := int32(2) // internal: subscription #2 = ccw
	if mode == ClientModeExternal {
		barrierThreshold = 1 // external: subscription #1 = ccw
	}

	// Gateway (uses same hub)
	hubAdapt := &hubAdapterV2{
		hub:              hub,
		subscribeCount:   new(atomic.Int32),
		ccwSubscribed:    ccwSubscribed,
		barrierThreshold: barrierThreshold,
	}
	gw, err := sessiongateway.NewGateway("127.0.0.1:0", gatewayToken, hubAdapt, validator)
	if err != nil {
		return nil, err
	}
	if err := gw.Start(); err != nil {
		return nil, err
	}

	c := &composition{
		RunID:         compRunID,
		Gateway:       gw,
		Hub:           hub,
		Engine:        engine,
		Platform:      plat,
		Token:         gatewayToken,
		SessionID:     realSessionID,
		Workspace:     wsDir,
		ResultsDir:    resultsDir,
		Mode:          mode,
		ccwSubscribed: ccwSubscribed,
	}
	fmt.Printf("SessionID: %s  Gateway: %s  Mode: %s\n", realSessionID, gw.Addr(), mode)
	return c, nil
}

func (c *composition) testFilePath() string {
	return filepath.Join(c.Workspace, "gateway_v2_test.txt")
}

// ── Minimal wrappers ─────────────────────────────────────────────

type hubAdapterV2 struct {
	hub              *core.SessionEventHub
	subscribeCount   *atomic.Int32
	ccwSubscribed    chan struct{} // closed when external client subscribes
	barrierThreshold int32         // subscription number that triggers barrier
}

func (a *hubAdapterV2) Subscribe(projectID, sessionID string, opts *sessiongateway.SubscribeOptions) (*sessiongateway.Subscription, error) {
	o := &core.SubscribeOptions{}
	if opts != nil {
		o.BufferSize = opts.BufferSize
	}
	cs := a.hub.Subscribe(projectID, sessionID, o)
	if cs == nil {
		return nil, fmt.Errorf("hub subscribe nil")
	}

	// Signal ccw subscription barrier when the threshold subscription arrives.
	if a.ccwSubscribed != nil {
		n := a.subscribeCount.Add(1)
		if n == a.barrierThreshold {
			close(a.ccwSubscribed)
			fmt.Printf("  [hub-adapter] external subscription barrier released (subscription #%d, threshold=%d)\n", n, a.barrierThreshold)
		}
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

type realValidatorV2 struct{ a *core.SessionManagerCatalogAdapter }

func (v *realValidatorV2) SessionExists(id identity.SessionIdentity) bool { return v.a.SessionExists(id) }

type testPlatformV2 struct {
	name       string
	h          core.MessageHandler
	permPrompt chan string
}

func (p *testPlatformV2) Name() string                          { return p.name }
func (p *testPlatformV2) Stop() error                            { return nil }
func (p *testPlatformV2) Start(h core.MessageHandler) error      { p.h = h; return nil }
func (p *testPlatformV2) Reply(_ context.Context, _ any, c string) error {
	if strings.Contains(strings.ToLower(c), "permission") || strings.Contains(strings.ToLower(c), "allow tool") {
		select {
		case p.permPrompt <- c:
		default:
		}
	}
	return nil
}
func (p *testPlatformV2) Send(_ context.Context, _ any, c string) error { return p.Reply(nil, nil, c) }

func (p *testPlatformV2) sendUserMessage(content string) {
	p.h(p, &core.Message{SessionKey: "shadow-lab:test:user", Platform: p.name,
		MessageID: fmt.Sprintf("msg-%d", time.Now().UnixNano()), UserID: "gw-lab-v2",
		UserName: "GW Lab V2", Content: content, ReplyCtx: "gw-lab-v2-ctx"})
}

func (p *testPlatformV2) sendPermissionResponse(decision string) {
	p.h(p, &core.Message{SessionKey: "shadow-lab:test:user", Platform: p.name,
		MessageID: fmt.Sprintf("perm-%d", time.Now().UnixNano()), UserID: "gw-lab-v2",
		Content: decision, IsPermissionResponse: true, ReplyCtx: "gw-lab-v2-ctx"})
}

type labCatalogV2 struct{ projects map[string]bool }

func (c *labCatalogV2) ProjectExists(p identity.ProjectKey) bool { return c.projects[string(p)] }
func (c *labCatalogV2) SessionExists(identity.SessionIdentity) bool  { return true }

func runDirV2(sub string) string {
	d := filepath.Join(".runtime-lab", "gateway-v2-runs", compRunID, sub)
	os.MkdirAll(d, 0755)
	return d
}

func mustAbsV2(path string) string { abs, _ := filepath.Abs(path); return abs }
