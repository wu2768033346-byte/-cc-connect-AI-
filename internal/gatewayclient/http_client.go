package gatewayclient

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// HTTPClient is a client for the cc-connect Gateway HTTP write API + SSE subscription.
// It handles both JSON-RPC-style commands (POST /api) and event streaming (GET /subscribe).
type HTTPClient struct {
	baseURL  string
	token    string
	client   *http.Client // short-timeout client for RPC calls
	sseClient *http.Client // no-timeout client for long-lived SSE streams
}

// NewHTTPClient creates a new HTTP client targeting the gateway.
// baseURL should be like "http://127.0.0.1:9821".
func NewHTTPClient(baseURL, token string) (*HTTPClient, error) {
	if baseURL == "" {
		return nil, errors.New("gatewayclient: baseURL must not be empty")
	}
	// token is optional for localhost-only write gateway
	return &HTTPClient{
		baseURL:  strings.TrimRight(baseURL, "/"),
		token:    token,
		client:   &http.Client{Timeout: 30 * time.Second},
		sseClient: &http.Client{}, // no timeout — SSE is long-lived
	}, nil
}

// GatewayRequest is the JSON-RPC-style request envelope.
type GatewayRequest struct {
	ID     string         `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

// GatewayResponse is the JSON-RPC-style response envelope.
type GatewayResponse struct {
	ID        string `json:"id"`
	OK        bool   `json:"ok"`
	Data      any    `json:"data,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Message   string `json:"message,omitempty"`
}

// Call sends a command to the gateway and returns the response.
func (c *HTTPClient) Call(method string, params map[string]any) (*GatewayResponse, error) {
	req := GatewayRequest{
		ID:     fmt.Sprintf("ccw-%d", time.Now().UnixNano()),
		Method: method,
		Params: params,
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequest(http.MethodPost, c.baseURL+"/api", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("gateway request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	var gwResp GatewayResponse
	if err := json.Unmarshal(respBody, &gwResp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}
	return &gwResp, nil
}

// SSEEvent represents a single Server-Sent Event.
type SSEEvent struct {
	Event string // event type
	Data  string // event data (JSON)
}

// Subscribe opens an SSE connection and returns a channel of events.
// The caller must read from the channel and call cancel when done.
func (c *HTTPClient) Subscribe(sessionID, frontendID string) (<-chan SSEEvent, func(), error) {
	url := fmt.Sprintf("%s/subscribe?session_id=%s&frontend_id=%s", c.baseURL, sessionID, frontendID)
	httpReq, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("create subscribe request: %w", err)
	}
	if c.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.sseClient.Do(httpReq)
	if err != nil {
		return nil, nil, fmt.Errorf("subscribe request: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, nil, fmt.Errorf("subscribe failed: HTTP %d", resp.StatusCode)
	}

	ch := make(chan SSEEvent, 64)
	cancel := func() {
		resp.Body.Close()
	}

	go func() {
		defer close(ch)
		defer resp.Body.Close()
		reader := bufio.NewReader(resp.Body)
		var current SSEEvent
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				// Empty line = dispatch event
				if current.Event != "" || current.Data != "" {
					select {
					case ch <- current:
					default:
						// drop if channel full
					}
				}
				current = SSEEvent{}
				continue
			}
			if strings.HasPrefix(line, "event: ") {
				current.Event = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				current.Data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()

	return ch, cancel, nil
}

// Health checks if the gateway is reachable.
func (c *HTTPClient) Health() error {
	resp, err := c.client.Get(c.baseURL + "/health")
	if err != nil {
		return fmt.Errorf("health check failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check: HTTP %d", resp.StatusCode)
	}
	return nil
}

// StartSession starts a new session via the gateway.
func (c *HTTPClient) StartSession(agentType, workDir, projectID string) (*GatewayResponse, error) {
	return c.Call("session.start", map[string]any{
		"agent_type": agentType,
		"work_dir":   workDir,
		"project_id": projectID,
	})
}

// ResumeSession resumes a legacy session.
func (c *HTTPClient) ResumeSession(agentType, workDir, projectID, resumeSessionID string) (*GatewayResponse, error) {
	return c.Call("session.start", map[string]any{
		"agent_type":         agentType,
		"work_dir":           workDir,
		"project_id":         projectID,
		"resume_session_id":  resumeSessionID,
	})
}

// ListSessions lists sessions, optionally filtered.
func (c *HTTPClient) ListSessions(projectID, statusFilter string) (*GatewayResponse, error) {
	params := map[string]any{}
	if projectID != "" {
		params["project_id"] = projectID
	}
	if statusFilter != "" {
		params["status"] = statusFilter
	}
	return c.Call("session.list", params)
}

// SessionStatus gets a single session's status.
func (c *HTTPClient) SessionStatus(sessionID string) (*GatewayResponse, error) {
	return c.Call("session.status", map[string]any{
		"session_id": sessionID,
	})
}

// SendMessage sends text to a session.
func (c *HTTPClient) SendMessage(sessionID, text string) (*GatewayResponse, error) {
	return c.Call("session.send", map[string]any{
		"session_id": sessionID,
		"text":       text,
	})
}

// StopSession stops a session.
func (c *HTTPClient) StopSession(sessionID string) (*GatewayResponse, error) {
	return c.Call("session.stop", map[string]any{
		"session_id": sessionID,
	})
}

// ListProjects lists all projects.
func (c *HTTPClient) ListProjects() (*GatewayResponse, error) {
	return c.Call("project.list", map[string]any{})
}

// Ping checks if the gateway is alive.
func (c *HTTPClient) Ping() (*GatewayResponse, error) {
	return c.Call("ping", map[string]any{})
}

// NotifyWeChat sends a notification to WeChat users via the daemon's WeChat platform.
// This is a best-effort call — failures are silent (the notification is non-critical).
func (c *HTTPClient) NotifyWeChat(projectID, text string) {
	c.Call("notify.wechat", map[string]any{
		"project_id": projectID,
		"text":       text,
	})
}

// ParseSessionInfo extracts session info from a GatewayResponse data.
// The data field is expected to be the session info map.
func ParseSessionInfo(data any) (map[string]any, bool) {
	if data == nil {
		return nil, false
	}
	m, ok := data.(map[string]any)
	return m, ok
}

// ParseSessionList extracts session list from a GatewayResponse.
func ParseSessionList(data any) ([]any, bool) {
	if data == nil {
		return nil, false
	}
	m, ok := data.(map[string]any)
	if !ok {
		return nil, false
	}
	sessions, ok := m["sessions"].([]any)
	return sessions, ok
}
