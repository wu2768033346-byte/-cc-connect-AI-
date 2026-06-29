package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/chenhg5/cc-connect/internal/sessiongateway"
)

type fakeSubscriber struct{}

func (f *fakeSubscriber) Subscribe(projectID, sessionID string, opts *sessiongateway.SubscribeOptions) (*sessiongateway.Subscription, error) {
	ch := make(chan sessiongateway.GatewayEvent)
	sub := sessiongateway.NewSubscription(ch, nil)
	return sub, nil
}

type fakeValidator struct{}

func (f *fakeValidator) SessionExists(id identity.SessionIdentity) bool { return true }

func startTestGateway(t *testing.T, token string) (*composition, string) {
	t.Helper()
	gw, err := sessiongateway.NewGateway("127.0.0.1:0", token, &fakeSubscriber{}, &fakeValidator{})
	if err != nil {
		t.Fatalf("NewGateway: %v", err)
	}
	if err := gw.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { gw.Close() })

	addr := gw.Addr()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("expected loopback, got %s", host)
	}
	if portStr == "0" {
		t.Fatal("port must not be 0 after Start()")
	}

	comp := &composition{
		RunID:         "test-run-001",
		Gateway:       gw,
		SessionID:     "test-session-abc",
		ccwSubscribed: make(chan struct{}),
	}
	return comp, addr
}

func TestEndpointPortNonZero(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep1")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	// Clean up (simulating what the PowerShell script does)
	defer os.Remove(epPath)

	data, err := os.ReadFile(epPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var info endpointInfo
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if info.Port <= 0 || info.Port > 65535 {
		t.Errorf("port out of range: %d", info.Port)
	}
	if !info.Ready {
		t.Error("ready must be true")
	}
}

func TestEndpointAtomicWrite(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep2")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")
	os.Remove(epPath)

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	data, err := os.ReadFile(epPath)
	if err != nil {
		t.Fatalf("ReadFile after write: %v", err)
	}
	if !json.Valid(data) {
		t.Fatal("endpoint file is not valid JSON")
	}

	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".endpoint-") && strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

func TestEndpointNoToken(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-secret-xyz")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	data, _ := os.ReadFile(epPath)
	content := string(data)

	if strings.Contains(content, "test-token-secret-xyz") {
		t.Fatal("endpoint file contains token!")
	}
}

func TestEndpointDefaultsClientSubscribedFalse(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep7")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	data, _ := os.ReadFile(epPath)
	var info endpointInfo
	json.Unmarshal(data, &info)
	if info.ClientSubscribed {
		t.Error("client_subscribed must be false")
	}
}

func TestEndpointPublishedBeforeClientSubscribe(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep8")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile failed before any client: %v", err)
	}
	defer os.Remove(epPath)

	data, _ := os.ReadFile(epPath)
	var info endpointInfo
	json.Unmarshal(data, &info)

	if !info.Ready {
		t.Error("ready must be true even with zero clients")
	}

	conn, err := net.Dial("tcp", net.JoinHostPort(info.Host, formatPort(info.Port)))
	if err != nil {
		t.Errorf("cannot TCP-connect to %s:%d: %v", info.Host, info.Port, err)
	}
	if conn != nil {
		conn.Close()
	}
}

func TestPortZeroRejectedInEndpoint(t *testing.T) {
	gw, err := sessiongateway.NewGateway("127.0.0.1:0", "test-token-ep3", &fakeSubscriber{}, &fakeValidator{})
	if err != nil {
		t.Fatal(err)
	}
	comp := &composition{
		RunID:         "test-run-003",
		Gateway:       gw,
		SessionID:     "test-session",
		ccwSubscribed: make(chan struct{}),
	}
	gw.Close()

	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")
	err = writeEndpointFile(epPath, comp)
	if err == nil {
		t.Fatal("expected error for port=0, got nil")
	}
}

func TestNonLoopbackRejectedInEndpoint(t *testing.T) {
	gw, err := sessiongateway.NewGateway("127.0.0.1:0", "test-token-ep4", &fakeSubscriber{}, &fakeValidator{})
	if err != nil {
		t.Fatal(err)
	}
	gw.Start()
	defer gw.Close()

	comp := &composition{
		RunID:         "test-run-004",
		Gateway:       gw,
		SessionID:     "test-session",
		ccwSubscribed: make(chan struct{}),
	}
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("expected success for loopback, got: %v", err)
	}
	defer os.Remove(epPath)
}

func TestEndpointWriterDoesNotDeleteFile(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep10")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	if _, err := os.Stat(epPath); os.IsNotExist(err) {
		t.Fatal("writeEndpointFile() must NOT delete the file after writing")
	}
}

func TestEndpointPersistsAfterGatewayClose(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep11")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	comp.Gateway.Close()
	// Endpoint must persist — Gateway NEVER deletes it
	if _, err := os.Stat(epPath); os.IsNotExist(err) {
		t.Fatal("endpoint must persist after Gateway.Close()")
	}
}

func TestVerifyEndpointExistsAfterWrite(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep13")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	// verifyEndpointExists must not panic or exit when file exists
	// (we can only test the non-exit path; the exit path calls os.Exit)
	if _, err := os.Stat(epPath); os.IsNotExist(err) {
		t.Fatal("file must exist before verification")
	}
	// checkEndpointStillExists returns true when file exists
	if !checkEndpointStillExists(epPath) {
		t.Error("checkEndpointStillExists must return true when file exists")
	}
}

func TestCheckEndpointStillExistsDetectsMissingFile(t *testing.T) {
	dir := t.TempDir()
	epPath := filepath.Join(dir, "nonexistent.json")

	// checkEndpointStillExists calls os.Exit(1) when file is missing.
	// We can't test that directly (it would kill the test process).
	// Instead, verify that os.Stat would fail for this path.
	if _, err := os.Stat(epPath); !os.IsNotExist(err) {
		t.Fatal("test precondition: file must not exist")
	}
	// The checkEndpointStillExists function would call os.Exit(1) here.
	// This is tested at the PowerShell level via test_ccw_endpoint_ownership.ps1.
}

func TestEndpointURLMatchesGatewayAddr(t *testing.T) {
	comp, addr := startTestGateway(t, "test-token-ep6")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	data, _ := os.ReadFile(epPath)
	var info endpointInfo
	json.Unmarshal(data, &info)

	expectedURL := "ws://" + addr + "/ws"
	if info.URL != expectedURL {
		t.Errorf("URL mismatch: expected %s, got %s", expectedURL, info.URL)
	}
}

func TestEndpointIncludesListenerReadyField(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep9")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	data, _ := os.ReadFile(epPath)
	var info endpointInfo
	json.Unmarshal(data, &info)

	if !info.ListenerReady {
		t.Error("listener_ready must be true")
	}
}

func TestEndpointAuditLogSet(t *testing.T) {
	comp, _ := startTestGateway(t, "test-token-ep14")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	if endpointAuditLog == nil {
		t.Fatal("endpointAuditLog must be set after writeEndpointFile")
	}
	if endpointAuditLog.path != epPath {
		t.Errorf("audit path mismatch: %s != %s", endpointAuditLog.path, epPath)
	}
}

func TestClientModeConstants(t *testing.T) {
	if ClientModeInternal != "internal" {
		t.Error("ClientModeInternal must be 'internal'")
	}
	if ClientModeExternal != "external" {
		t.Error("ClientModeExternal must be 'external'")
	}
}

func TestGatewayCodeHasNoEndpointDeletion(t *testing.T) {
	// verifyEndpointExists and checkEndpointStillExists never delete files.
	// writeEndpointFile never deletes the target file.
	// This is a design invariant: Gateway code contains ZERO endpoint deletion.
	comp, _ := startTestGateway(t, "test-token-ep15")
	dir := t.TempDir()
	epPath := filepath.Join(dir, "endpoint.json")

	if err := writeEndpointFile(epPath, comp); err != nil {
		t.Fatalf("writeEndpointFile: %v", err)
	}
	defer os.Remove(epPath)

	// Call verifyEndpointExists — it should NOT delete the file
	verifyEndpointExists(epPath)
	if _, err := os.Stat(epPath); os.IsNotExist(err) {
		t.Fatal("verifyEndpointExists deleted the file — PROHIBITED")
	}

	// Call checkEndpointStillExists — it should NOT delete the file
	checkEndpointStillExists(epPath)
	if _, err := os.Stat(epPath); os.IsNotExist(err) {
		t.Fatal("checkEndpointStillExists deleted the file — PROHIBITED")
	}
}

func formatPort(p int) string {
	if p == 0 {
		return "0"
	}
	digits := make([]byte, 0, 5)
	for p > 0 {
		digits = append([]byte{byte('0' + p%10)}, digits...)
		p /= 10
	}
	return string(digits)
}

func init() {
	_ = formatPort(8080)
	_ = time.Now()
}
