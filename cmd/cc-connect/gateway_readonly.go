package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/chenhg5/cc-connect/config"
	"github.com/chenhg5/cc-connect/core"
	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/internal/readonlygateway"
)

// createGatewayComposition creates a new readonly gateway Composition from
// the validated config.  When the gateway is disabled or creation fails,
// it returns nil and daemon startup continues unaffected.
func createGatewayComposition(cfg *config.Config) *readonlygateway.Composition {
	effectiveCfg := cfg.EffectiveGatewayConfig()
	if !effectiveCfg.Enabled {
		return nil
	}

	// When read_only is false, the write-capable gateway (SessionSupervisor +
	// GatewayWriteHandler) handles all operations. The read-only WebSocket
	// gateway is not needed.
	if !effectiveCfg.ReadOnly {
		slog.Info("gateway: read_only=false, read-only WebSocket gateway skipped (write gateway active)")
		return nil
	}

	comp, err := readonlygateway.New(effectiveCfg, os.Getenv)
	if err != nil {
		slog.Warn("gateway: disabled at startup",
			"reason", "composition_failed",
			"error_category", fmt.Sprintf("%T", err),
		)
		return nil
	}
	slog.Info("gateway: composition created (not yet listening)")
	return comp
}

// registerProjectForGateway registers a project's live session catalog with
// the gateway so that subscribe requests can be validated in real time.
// Returns true on success.  On failure, logs a warning and returns false —
// the project's engine still starts normally; it simply won't be reachable
// through the gateway.
func registerProjectForGateway(comp *readonlygateway.Composition, proj config.ProjectConfig, sm *core.SessionManager) bool {
	if comp == nil {
		return false
	}
	adapter, err := core.NewSessionManagerCatalogAdapter(identity.ProjectKey(proj.Name), sm)
	if err != nil {
		slog.Warn("gateway: project not registered",
			"project", proj.Name,
			"reason", "catalog_adapter_failed",
			"error_category", fmt.Sprintf("%T", err),
		)
		return false
	}
	if err := comp.RegisterProject(identity.ProjectKey(proj.Name), adapter); err != nil {
		slog.Warn("gateway: project not registered",
			"project", proj.Name,
			"reason", "registration_failed",
			"error_category", fmt.Sprintf("%T", err),
		)
		return false
	}
	return true
}

// startGatewayIfReady starts the gateway listener if at least one project
// was registered.  On failure the gateway is closed and daemon continues.
func startGatewayIfReady(comp *readonlygateway.Composition) {
	if comp == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := comp.Start(ctx); err != nil {
		slog.Warn("gateway: listener not started, continuing without gateway",
			"error_category", fmt.Sprintf("%T", err),
		)
		comp.Close()
		return
	}
	addr := comp.Addr()
	if addr != nil {
		slog.Info("gateway: readonly listener started",
			"addr", addr.String(),
		)
	} else {
		// addr String() implements fmt.Stringer
		slog.Info("gateway: readonly listener started",
			"addr", "127.0.0.1:0",
		)
	}
}

// stopGateway closes the gateway and releases its resources.  Safe to call
// when comp is nil.
func stopGateway(comp *readonlygateway.Composition) {
	if comp == nil {
		return
	}
	slog.Info("gateway: shutting down")
	if err := comp.Close(); err != nil {
		slog.Warn("gateway: close error", "error_category", fmt.Sprintf("%T", err))
	}
	slog.Info("gateway: stopped")
}
