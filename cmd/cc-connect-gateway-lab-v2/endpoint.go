package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// endpointInfo is the machine-readable readiness signal.
//
// OWNERSHIP: The Gateway writes this file ONCE and NEVER deletes it.
// The orchestration script (PowerShell) is the sole cleanup owner.
// Gateway code contains ZERO endpoint deletion logic.
type endpointInfo struct {
	Ready            bool   `json:"ready"`
	ListenerReady    bool   `json:"listener_ready"`
	ClientSubscribed bool   `json:"client_subscribed"`
	URL              string `json:"url"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Project          string `json:"project"`
	SessionID        string `json:"session_id"`
	RunID            string `json:"run_id"`
}

// endpointAudit records lifecycle events.
type endpointAudit struct {
	path       string
	created    time.Time
	writeSize  int64
}

var endpointAuditLog *endpointAudit

// writeEndpointFile atomically writes the endpoint JSON to path.
// Returns nil on success. Does NOT register any cleanup — the file
// persists until the orchestration script deletes it.
func writeEndpointFile(path string, comp *composition) error {
	addr := comp.Gateway.Addr()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("endpoint: bad gateway address %q: %w", addr, err)
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		return fmt.Errorf("endpoint: bad port %q: %w", portStr, err)
	}
	if port <= 0 || port > 65535 {
		return fmt.Errorf("endpoint: port out of range: %d", port)
	}
	if host != "127.0.0.1" {
		return fmt.Errorf("endpoint: host is not loopback: %s", host)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("endpoint: create parent dir %s: %w", dir, err)
	}

	info := endpointInfo{
		Ready:            true,
		ListenerReady:    true,
		ClientSubscribed: false,
		URL:              "ws://" + addr + "/ws",
		Host:             host,
		Port:             port,
		Project:          "shadow-lab",
		SessionID:        comp.SessionID,
		RunID:            comp.RunID,
	}

	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("endpoint: marshal: %w", err)
	}

	// Atomic write
	tmp, err := os.CreateTemp(dir, ".endpoint-*.tmp")
	if err != nil {
		return fmt.Errorf("endpoint: temp file: %w", err)
	}
	tmpName := tmp.Name()

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("endpoint: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("endpoint: close: %w", err)
	}

	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("endpoint: rename: %w", err)
	}

	// Record creation
	now := time.Now()
	endpointAuditLog = &endpointAudit{path: path, created: now}
	fmt.Fprintf(os.Stderr, "ENDPOINT_CREATED_AT=%s\n", now.Format(time.RFC3339))
	fmt.Fprintf(os.Stderr, "[endpoint] written: %s (port=%d, listener_ready=true, client_subscribed=false)\n", path, port)
	return nil
}

// verifyEndpointExists checks that the endpoint file exists immediately
// after writing. Outputs diagnostic to stderr.
func verifyEndpointExists(path string) {
	info, err := os.Stat(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ENDPOINT_EXISTS_IMMEDIATELY_AFTER_WRITE=false\n")
		fmt.Fprintf(os.Stderr, "ENDPOINT_VERIFY_ERROR=%v\n", err)
		fmt.Fprintf(os.Stderr, "FATAL: endpoint_removed_immediately_after_write\n")
		os.Exit(1)
	}
	endpointAuditLog.writeSize = info.Size()
	fmt.Fprintf(os.Stderr, "ENDPOINT_EXISTS_IMMEDIATELY_AFTER_WRITE=true\n")
	fmt.Fprintf(os.Stderr, "ENDPOINT_SIZE_AFTER_WRITE=%d\n", info.Size())
}

// checkEndpointStillExists is called periodically while the Gateway is
// waiting for the external client. If the file disappears while the
// process is still running, it logs and exits immediately.
func checkEndpointStillExists(path string) bool {
	if _, err := os.Stat(path); err != nil {
		fmt.Fprintf(os.Stderr, "ENDPOINT_EXISTS_WHILE_WAITING=false\n")
		fmt.Fprintf(os.Stderr, "FATAL: endpoint_removed_while_gateway_running\n")
		fmt.Fprintf(os.Stderr, "ENDPOINT_VERIFY_ERROR=%v\n", err)
		os.Exit(1)
	}
	return true
}
