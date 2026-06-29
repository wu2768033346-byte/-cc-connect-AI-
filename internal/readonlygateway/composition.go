// Package readonlygateway provides a production composition helper that
// wraps the internal/sessiongateway read-only WebSocket server and a shared
// core.SessionEventHub so that external ccw clients can subscribe to session
// events without modifying agent or engine logic.
//
// The Composition is safe-by-default: when GatewayConfig.Enabled is false,
// all methods are no-ops and no listener, hub, or goroutine is created.
package readonlygateway

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync"

	"github.com/chenhg5/cc-connect/config"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/internal/sessiongateway"
)

// Composition owns the read-only gateway lifecycle.  It is created via New()
// and must be started with Start().  When the gateway is disabled (Enabled =
// false in config), all methods are safe no-ops.
type Composition struct {
	cfg    config.GatewayConfig
	getenv func(string) string

	mu      sync.Mutex
	started bool
	closed  bool

	hub     *core.SessionEventHub
	gateway *sessiongateway.Gateway

	// catalog maps project keys to live session catalogs.
	// Every SessionExists check queries the real SessionManager
	// in real time — no shadow registry, no caching.
	catalog *multiProjectCatalog
}

// New creates a new Composition from the validated gateway configuration.
// The getenv function reads environment variables (typically os.Getenv).
// No listener is bound until Start() is called.
func New(cfg config.GatewayConfig, getenv func(string) string) (*Composition, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	c := &Composition{
		cfg:    cfg,
		getenv: getenv,
	}

	if !cfg.Enabled {
		return c, nil
	}

	// When read_only is false, the read-only gateway is not needed.
	// The write-capable gateway is provided by SessionSupervisor +
	// GatewayWriteHandler, which run independently.
	if !cfg.ReadOnly {
		return c, nil // return no-op composition
	}

	// Token from environment only.
	tokenEnv := cfg.TokenEnv
	if tokenEnv == "" {
		tokenEnv = "CC_CONNECT_GATEWAY_TOKEN"
	}
	token := getenv(tokenEnv)
	if token == "" {
		return nil, fmt.Errorf("readonlygateway: %s environment variable is required when gateway is enabled", tokenEnv)
	}

	c.hub = core.NewSessionEventHub()
	c.catalog = newMultiProjectCatalog()

	return c, nil
}

// Enabled reports whether the gateway is configured to run.
func (c *Composition) Enabled() bool {
	return c.cfg.Enabled
}

// Hub returns the shared SessionEventHub.  When the gateway is disabled this
// returns nil.  Callers must not close the hub — Composition owns its
// lifecycle.
func (c *Composition) Hub() *core.SessionEventHub {
	return c.hub
}

// EngineIntegrations returns the EngineIntegrations that should be passed
// to every core.NewEngineWithIntegrations call.  The returned struct shares
// the same *SessionEventHub pointer across all calls.
//
// When the gateway is disabled, EngineIntegrations are all nil.
func (c *Composition) EngineIntegrations() core.EngineIntegrations {
	if c.hub == nil {
		return core.EngineIntegrations{}
	}
	return core.EngineIntegrations{
		EventHub:         c.hub,
		IdentityResolver: identity.NewIdentityResolver(c.catalog),
		TurnIDGenerator:  identity.NewDeterministicGenerator(),
	}
}

// RegisterProject registers a project with a live session catalog.  The
// catalog is consulted in real time for every session validation — no
// session state is cached.  Use core.NewSessionManagerCatalogAdapter to
// create a catalog backed by a SessionManager.
//
// Registering the same project with the same catalog pointer is idempotent.
// Registering a different catalog for an existing project returns an error.
func (c *Composition) RegisterProject(key identity.ProjectKey, catalog identity.SessionCatalog) error {
	if c.catalog == nil {
		return fmt.Errorf("readonlygateway: gateway is disabled")
	}
	return c.catalog.registerProject(key, catalog)
}

// Start binds the loopback listener and begins accepting WebSocket
// connections.  At least one project must be registered before Start.
// It is a no-op when the gateway is disabled.
func (c *Composition) Start(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.cfg.Enabled {
		return nil
	}
	if c.started {
		return fmt.Errorf("readonlygateway: already started")
	}

	// Require at least one registered project.
	if len(c.catalog.allProjectKeys()) == 0 {
		return fmt.Errorf("readonlygateway: at least one project must be registered before Start")
	}

	// Token
	tokenEnv := c.cfg.TokenEnv
	if tokenEnv == "" {
		tokenEnv = "CC_CONNECT_GATEWAY_TOKEN"
	}
	token := c.getenv(tokenEnv)
	if token == "" {
		return fmt.Errorf("readonlygateway: %s is not set", tokenEnv)
	}

	// Build subscriber adapter around the shared hub.
	sub := newHubSubscriber(c.hub)

	// Build session validator from the multi-project catalog.
	val := &catalogValidator{catalog: c.catalog}

	listenAddr := c.cfg.Listen
	if listenAddr == "" {
		listenAddr = "127.0.0.1:0"
	}

	gw, err := sessiongateway.NewGateway(listenAddr, token, sub, val)
	if err != nil {
		return fmt.Errorf("readonlygateway: create gateway: %w", err)
	}

	if err := gw.Start(); err != nil {
		gw.Close()
		return fmt.Errorf("readonlygateway: start gateway: %w", err)
	}

	c.gateway = gw
	c.started = true
	return nil
}

// Addr returns the address the gateway is listening on, or nil when
// disabled or not yet started.
func (c *Composition) Addr() net.Addr {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gateway == nil {
		return nil
	}
	addrStr := c.gateway.Addr()
	if addrStr == "" {
		return nil
	}
	tcpAddr, err := net.ResolveTCPAddr("tcp", addrStr)
	if err != nil {
		return nil
	}
	return tcpAddr
}

// Close shuts down the gateway and releases resources.  Idempotent.
// Does NOT close the shared Hub — the process composition root owns Hub
// shutdown.
func (c *Composition) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil
	}
	c.closed = true

	if c.gateway != nil {
		_ = c.gateway.Close()
		c.gateway = nil
	}
	return nil
}
