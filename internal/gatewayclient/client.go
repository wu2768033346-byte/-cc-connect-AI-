// Package gatewayclient provides a minimal read-only WebSocket client
// for the Session Gateway protocol.
package gatewayclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

// Client is a read-only Session Gateway WebSocket client.
type Client struct {
	ws  *websocket.Conn
	url string
}

const (
	// readTimeout is the read deadline for the watch loop.
	// The Gateway sends pings every 10s; PingHandler refreshes this deadline.
	// If no ping/data arrives within readTimeout, the connection is truly dead.
	readTimeout = 300 * time.Second

	// handshakeTimeout is the shorter deadline for hello/subscribe.
	handshakeTimeout = 60 * time.Second

	// writeTimeout is for sending messages.
	writeTimeout = 10 * time.Second
)

// New creates a new client and connects to the gateway.
func New(url, token string) (*Client, error) {
	if token == "" {
		return nil, errors.New("gatewayclient: token must not be empty")
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	ws, resp, err := websocket.DefaultDialer.Dial(url, h)
	if err != nil {
		status := "unknown"
		if resp != nil {
			status = fmt.Sprintf("%d %s", resp.StatusCode, resp.Status)
		}
		return nil, fmt.Errorf("dial %s: HTTP %s: %w", url, status, err)
	}
	ws.SetReadDeadline(time.Now().Add(readTimeout))

	// PongHandler: refreshes deadline when server replies to our ping.
	ws.SetPongHandler(func(string) error {
		ws.SetReadDeadline(time.Now().Add(readTimeout))
		return nil
	})
	// PingHandler: refreshes deadline when server sends keepalive ping.
	// The Gateway sends pings every 10s from writePump. Without this handler,
	// the read deadline set by readJSON (60s) would expire before any events arrive.
	ws.SetPingHandler(func(appData string) error {
		ws.SetReadDeadline(time.Now().Add(readTimeout))
		// Gorilla permits WriteControl concurrently with the normal data writer.
		return ws.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(writeTimeout))
	})
	return &Client{ws: ws, url: url}, nil
}

// Hello reads and validates the hello message from the server.
func (c *Client) Hello() error {
	var m rawMsg
	if err := c.readJSON(&m); err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	if m["type"] != "hello" {
		return fmt.Errorf("expected hello, got %v", m["type"])
	}
	ver, _ := m["protocol_version"].(float64)
	ro, _ := m["read_only"].(bool)
	if ver < 1 {
		return fmt.Errorf("unsupported protocol version: %v", ver)
	}
	if !ro {
		return errors.New("gateway is not read-only")
	}
	return nil
}

// Subscribe sends a subscribe message and validates the response.
func (c *Client) Subscribe(project, sessionID string) error {
	if err := c.writeJSON(rawMsg{"type": "subscribe", "project": project, "session_id": sessionID}); err != nil {
		return err
	}
	var m rawMsg
	if err := c.readJSON(&m); err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}
	if m["type"] != "subscribed" {
		code, _ := m["code"].(string)
		if code == "session_not_found" {
			return ErrSessionNotFound
		}
		return fmt.Errorf("subscription failed: %v", m["code"])
	}
	return nil
}

// ReadEvent reads one session_event from the server.
// Blocks until an event arrives, the connection is closed, or a read timeout.
func (c *Client) ReadEvent() (Event, error) {
	for {
		var m rawMsg
		if err := c.readJSON(&m); err != nil {
			return Event{}, err
		}
		if m["type"] == "session_event" {
			return parseEvent(m), nil
		}
		// skip non-session-event messages
	}
}

// Close closes the connection.
func (c *Client) Close() error { return c.ws.Close() }

// URL returns the connection URL.
func (c *Client) URL() string { return c.url }

// Reconnect creates a new connection using the same token and URL.
func (c *Client) Reconnect(token string) error {
	c.ws.Close()
	cl, err := New(c.url, token)
	if err != nil {
		return err
	}
	c.ws = cl.ws
	return nil
}

func (c *Client) writeJSON(v interface{}) error {
	data, _ := json.Marshal(v)
	c.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	return c.ws.WriteMessage(websocket.TextMessage, data)
}

// readJSON reads and unmarshals one JSON message.
// Uses readTimeout so keepalive pings refresh the deadline between events.
func (c *Client) readJSON(v interface{}) error {
	c.ws.SetReadDeadline(time.Now().Add(readTimeout))
	_, raw, err := c.ws.ReadMessage()
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// ── Types ────────────────────────────────────────────────────────

type rawMsg map[string]interface{}

// Event is a parsed session_event.
type Event struct {
	Seq       uint64
	Type      string
	ProjectID string
	SessionID string
	Timestamp string
	Payload   map[string]interface{}
}

func parseEvent(m rawMsg) Event {
	evt, _ := m["event"].(map[string]interface{})
	e := Event{}
	if evt != nil {
		if v, ok := evt["seq"].(float64); ok {
			e.Seq = uint64(v)
		}
		if v, ok := evt["event_type"].(string); ok {
			e.Type = v
		}
		if v, ok := evt["project_id"].(string); ok {
			e.ProjectID = v
		}
		if v, ok := evt["session_id"].(string); ok {
			e.SessionID = v
		}
		p, _ := evt["payload"].(map[string]interface{})
		e.Payload = p
	}
	if v, ok := m["timestamp"].(string); ok {
		e.Timestamp = v
	}
	return e
}

// ErrSessionNotFound is returned when the session does not exist.
var ErrSessionNotFound = errors.New("session not found")
