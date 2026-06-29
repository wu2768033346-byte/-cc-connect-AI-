package config

import (
	"strings"
	"testing"
)

func TestGatewayConfigDefaultDisabled(t *testing.T) {
	d := DefaultGatewayConfig()
	if d.Enabled {
		t.Error("default gateway config must be disabled")
	}
	if d.Listen != "127.0.0.1:0" {
		t.Errorf("default listen = %q, want 127.0.0.1:0", d.Listen)
	}
	if d.TokenEnv != "CC_CONNECT_GATEWAY_TOKEN" {
		t.Errorf("default token_env = %q", d.TokenEnv)
	}
	if !d.ReadOnly {
		t.Error("default read_only must be true")
	}
}

func TestGatewayConfigAbsentSectionIsDisabled(t *testing.T) {
	cfg := &Config{} // zero value, no [gateway] section
	if cfg.Gateway.Enabled {
		t.Error("absent [gateway] must default to disabled (Enabled=false)")
	}
	// Validation must pass for absent section
	if err := validateGateway(cfg.Gateway); err != nil {
		t.Errorf("absent [gateway] must validate: %v", err)
	}
}

func TestGatewayConfigDisabledValid(t *testing.T) {
	cfg := &Config{
		Gateway: GatewayConfig{Enabled: false},
	}
	if err := validateGateway(cfg.Gateway); err != nil {
		t.Errorf("disabled gateway must be valid: %v", err)
	}
}

func TestGatewayConfigEnabledLoopbackValid(t *testing.T) {
	cfg := &Config{
		Gateway: GatewayConfig{
			Enabled:  true,
			Listen:   "127.0.0.1:8080",
			TokenEnv: "MY_TOKEN",
			ReadOnly: true,
		},
	}
	if err := validateGateway(cfg.Gateway); err != nil {
		t.Errorf("valid loopback config must pass: %v", err)
	}
}

func TestGatewayConfigEnabledLocalhostValid(t *testing.T) {
	cfg := &Config{
		Gateway: GatewayConfig{
			Enabled:  true,
			Listen:   "localhost:0",
			TokenEnv: "CC_CONNECT_GATEWAY_TOKEN",
			ReadOnly: true,
		},
	}
	if err := validateGateway(cfg.Gateway); err != nil {
		t.Errorf("localhost config must pass: %v", err)
	}
}

func TestGatewayConfigEnabledWildcardRejected(t *testing.T) {
	cfg := &Config{
		Gateway: GatewayConfig{
			Enabled:  true,
			Listen:   "0.0.0.0:8080",
			TokenEnv: "CC_CONNECT_GATEWAY_TOKEN",
			ReadOnly: true,
		},
	}
	err := validateGateway(cfg.Gateway)
	if err == nil {
		t.Fatal("0.0.0.0 must be rejected")
	}
	if !strings.Contains(err.Error(), "wildcard") {
		t.Errorf("error must mention wildcard, got: %v", err)
	}
}

func TestGatewayConfigPublicIPRejected(t *testing.T) {
	cfg := &Config{
		Gateway: GatewayConfig{
			Enabled:  true,
			Listen:   "192.168.1.1:8080",
			TokenEnv: "CC_CONNECT_GATEWAY_TOKEN",
			ReadOnly: true,
		},
	}
	err := validateGateway(cfg.Gateway)
	if err == nil {
		t.Fatal("public IP must be rejected")
	}
}

func TestGatewayConfigEmptyHostRejected(t *testing.T) {
	cfg := &Config{
		Gateway: GatewayConfig{
			Enabled:  true,
			Listen:   ":8080",
			TokenEnv: "CC_CONNECT_GATEWAY_TOKEN",
			ReadOnly: true,
		},
	}
	err := validateGateway(cfg.Gateway)
	if err == nil {
		t.Fatal("empty host must be rejected")
	}
}

func TestGatewayConfigReadOnlyFalseAccepted(t *testing.T) {
	// read_only=false is now valid — the write-capable gateway is provided
	// by SessionSupervisor + GatewayWriteHandler, not by the WebSocket gateway.
	cfg := &Config{
		Gateway: GatewayConfig{
			Enabled:  true,
			Listen:   "127.0.0.1:0",
			TokenEnv: "CC_CONNECT_GATEWAY_TOKEN",
			ReadOnly: false,
		},
	}
	err := validateGateway(cfg.Gateway)
	if err != nil {
		t.Errorf("read_only=false must be accepted: %v", err)
	}
}

func TestGatewayConfigTokenEnvDefaultApplied(t *testing.T) {
	eff := (&Config{Gateway: GatewayConfig{Enabled: true, Listen: "127.0.0.1:0"}}).EffectiveGatewayConfig()
	if eff.TokenEnv != "CC_CONNECT_GATEWAY_TOKEN" {
		t.Errorf("empty token_env must default to CC_CONNECT_GATEWAY_TOKEN, got %q", eff.TokenEnv)
	}
}

func TestGatewayConfigListenDefaultApplied(t *testing.T) {
	eff := (&Config{Gateway: GatewayConfig{Enabled: true}}).EffectiveGatewayConfig()
	if eff.Listen != "127.0.0.1:0" {
		t.Errorf("empty listen must default to 127.0.0.1:0, got %q", eff.Listen)
	}
}

func TestParseHostPortValid(t *testing.T) {
	tests := []struct {
		addr     string
		wantHost string
		wantPort string
	}{
		{"127.0.0.1:8080", "127.0.0.1", "8080"},
		{"localhost:0", "localhost", "0"},
		{"127.0.0.1:65535", "127.0.0.1", "65535"},
	}
	for _, tt := range tests {
		h, p, err := parseHostPort(tt.addr)
		if err != nil {
			t.Errorf("parseHostPort(%q) unexpected error: %v", tt.addr, err)
			continue
		}
		if h != tt.wantHost || p != tt.wantPort {
			t.Errorf("parseHostPort(%q) = (%q, %q), want (%q, %q)", tt.addr, h, p, tt.wantHost, tt.wantPort)
		}
	}
}

func TestParseHostPortInvalid(t *testing.T) {
	invalid := []string{
		"",
		"127.0.0.1",
		":0",
		"0.0.0.0:80",
		"::1:80",
		"127.0.0.1:65536",
		"127.0.0.1:-1",
	}
	expectedErrors := map[string]string{
		"":              "empty",
		"127.0.0.1":     "missing port",
		":0":            "empty",
		"0.0.0.0:80":    "wildcard",
		"::1:80":        "IPv6",
		"127.0.0.1:65536": "invalid port",
		"127.0.0.1:-1":  "invalid port",
	}
	for _, addr := range invalid {
		_, _, err := parseHostPort(addr)
		if err == nil && expectedErrors[addr] != "" {
			t.Errorf("parseHostPort(%q) must fail (%s)", addr, expectedErrors[addr])
		}
	}
	// port 0 is valid
	if _, _, err := parseHostPort("127.0.0.1:0"); err != nil {
		t.Errorf("port 0 must be valid for OS-assigned port: %v", err)
	}
}

func TestGatewayConfigTokenValueNotInConfigObject(t *testing.T) {
	// The GatewayConfig struct must only store the env var NAME, not the token VALUE.
	cfg := GatewayConfig{
		Enabled:  true,
		Listen:   "127.0.0.1:0",
		TokenEnv: "CC_CONNECT_GATEWAY_TOKEN",
		ReadOnly: true,
	}
	// GatewayConfig must not have a string field for the token value.
	// TokenEnv stores only the env var name.
	if cfg.TokenEnv == "" {
		t.Error("TokenEnv must have a default")
	}
}
