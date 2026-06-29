package gatewayclient

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestServer(t *testing.T) (*httptest.Server, *HTTPClient) {
	t.Helper()

	mux := http.NewServeMux()

	// /api endpoint
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req GatewayRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		switch req.Method {
		case "session.start":
			json.NewEncoder(w).Encode(GatewayResponse{
				ID:  req.ID,
				OK:  true,
				Data: map[string]any{"session_id": "test-ms-1", "status": "idle", "agent_type": "fake", "project_id": "test-proj"},
			})
		case "session.list":
			sessions := []map[string]any{
				{"session_id": "test-ms-1", "agent_type": "claudecode", "project_id": "test-proj", "status": "idle", "worked_dir": "/tmp/test"},
				{"session_id": "test-ms-2", "agent_type": "codex", "project_id": "test-proj2", "status": "running", "worked_dir": "/tmp/test2"},
			}
			json.NewEncoder(w).Encode(GatewayResponse{
				ID:   req.ID,
				OK:   true,
				Data: map[string]any{"sessions": sessions},
			})
		case "session.status":
			sid, _ := req.Params["session_id"].(string)
			if sid == "nonexistent" {
				json.NewEncoder(w).Encode(GatewayResponse{
					ID: req.ID, OK: false, ErrorCode: "session_not_found", Message: "not found",
				})
				return
			}
			json.NewEncoder(w).Encode(GatewayResponse{
				ID:   req.ID,
				OK:   true,
				Data: map[string]any{"session_id": sid, "status": "idle", "agent_type": "fake"},
			})
		case "session.send":
			json.NewEncoder(w).Encode(GatewayResponse{
				ID:   req.ID,
				OK:   true,
				Data: map[string]string{"status": "accepted"},
			})
		case "session.stop":
			json.NewEncoder(w).Encode(GatewayResponse{
				ID:   req.ID,
				OK:   true,
				Data: map[string]string{"status": "stopped"},
			})
		case "project.list":
			json.NewEncoder(w).Encode(GatewayResponse{
				ID:   req.ID,
				OK:   true,
				Data: map[string]any{"projects": []string{"test-proj", "test-proj2"}},
			})
		case "ping":
			json.NewEncoder(w).Encode(GatewayResponse{
				ID:   req.ID,
				OK:   true,
				Data: map[string]string{"pong": "ok"},
			})
		default:
			json.NewEncoder(w).Encode(GatewayResponse{
				ID: req.ID, OK: false, ErrorCode: "unknown_method", Message: "unknown",
			})
		}
	})

	// /health endpoint
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"status": "ok", "active_sessions": 2})
	})

	// /subscribe endpoint — SSE
	mux.HandleFunc("/subscribe", func(w http.ResponseWriter, r *http.Request) {
		sessionID := r.URL.Query().Get("session_id")
		if sessionID == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		// Send a couple test events
		for i := 0; i < 3; i++ {
			evt := map[string]any{
				"version":    1,
				"project_id": "test-proj",
				"session_id": sessionID,
				"seq":        i + 1,
				"event_type": "text.completed",
				"payload":    map[string]string{"content": "hello " + string(rune('a'+i))},
			}
			data, _ := json.Marshal(evt)
			w.Write([]byte("event: text.completed\ndata: " + string(data) + "\n\n"))
			flusher.Flush()
		}
		// Simulate connection close after events
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client, err := NewHTTPClient(server.URL, "test-token")
	require.NoError(t, err)
	return server, client
}

func TestHTTPClient_Ping(t *testing.T) {
	_, client := setupTestServer(t)
	resp, err := client.Ping()
	require.NoError(t, err)
	assert.True(t, resp.OK)
}

func TestHTTPClient_StartSession(t *testing.T) {
	_, client := setupTestServer(t)
	resp, err := client.StartSession("claudecode", "/tmp/test", "test-proj")
	require.NoError(t, err)
	assert.True(t, resp.OK)
	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "test-ms-1", data["session_id"])
}

func TestHTTPClient_ListSessions(t *testing.T) {
	_, client := setupTestServer(t)
	resp, err := client.ListSessions("", "")
	require.NoError(t, err)
	assert.True(t, resp.OK)

	sessions, ok := ParseSessionList(resp.Data)
	require.True(t, ok)
	assert.Len(t, sessions, 2)
}

func TestHTTPClient_SessionStatus(t *testing.T) {
	_, client := setupTestServer(t)
	resp, err := client.SessionStatus("test-ms-1")
	require.NoError(t, err)
	assert.True(t, resp.OK)

	// Test not found
	resp, err = client.SessionStatus("nonexistent")
	require.NoError(t, err)
	assert.False(t, resp.OK)
	assert.Equal(t, "session_not_found", resp.ErrorCode)
}

func TestHTTPClient_SendMessage(t *testing.T) {
	_, client := setupTestServer(t)
	resp, err := client.SendMessage("test-ms-1", "hello")
	require.NoError(t, err)
	assert.True(t, resp.OK)
}

func TestHTTPClient_StopSession(t *testing.T) {
	_, client := setupTestServer(t)
	resp, err := client.StopSession("test-ms-1")
	require.NoError(t, err)
	assert.True(t, resp.OK)
}

func TestHTTPClient_ListProjects(t *testing.T) {
	_, client := setupTestServer(t)
	resp, err := client.ListProjects()
	require.NoError(t, err)
	assert.True(t, resp.OK)
}

func TestHTTPClient_Health(t *testing.T) {
	_, client := setupTestServer(t)
	err := client.Health()
	require.NoError(t, err)
}

func TestHTTPClient_Subscribe(t *testing.T) {
	_, client := setupTestServer(t)
	ch, cancel, err := client.Subscribe("test-ms-1", "test-frontend")
	require.NoError(t, err)
	defer cancel()

	events := make([]SSEEvent, 0)
	timeout := time.After(3 * time.Second)
	for i := 0; i < 3; i++ {
		select {
		case evt, ok := <-ch:
			if !ok {
				break
			}
			events = append(events, evt)
		case <-timeout:
			t.Fatal("timeout waiting for events")
		}
	}

	assert.Len(t, events, 3)
	for _, evt := range events {
		assert.Equal(t, "text.completed", evt.Event)
		assert.True(t, strings.Contains(evt.Data, "test-ms-1"))
	}
}

func TestHTTPClient_NewClient_Errors(t *testing.T) {
	_, err := NewHTTPClient("", "token")
	assert.Error(t, err)

	// Empty token is now allowed (localhost-only gateway)
	_, err = NewHTTPClient("http://localhost", "")
	assert.NoError(t, err)
}
