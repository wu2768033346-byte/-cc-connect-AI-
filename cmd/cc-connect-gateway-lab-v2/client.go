package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

// gwClient wraps a WebSocket connection to the read-only gateway.
type gwClient struct {
	ws *websocket.Conn
}

func dialGatewayClient(token, addr string) (*gwClient, error) {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	url := "ws://" + addr
	ws, _, err := websocket.DefaultDialer.Dial(url, h)
	if err != nil {
		return nil, err
	}
	// Long deadline + pong handler to survive full turn
	ws.SetReadDeadline(time.Now().Add(300 * time.Second))
	ws.SetPongHandler(func(string) error {
		ws.SetReadDeadline(time.Now().Add(300 * time.Second))
		return nil
	})
	return &gwClient{ws: ws}, nil
}

func (c *gwClient) Close() error { return c.ws.Close() }

// subscribe reads hello, sends subscribe, waits for subscribed.
func (c *gwClient) subscribe(project, sessionID string) error {
	// Read hello
	_, raw, err := c.ws.ReadMessage()
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	var m map[string]interface{}
	json.Unmarshal(raw, &m)
	if m["type"] != "hello" {
		return fmt.Errorf("expected hello, got %v", m["type"])
	}
	fmt.Println("  [gw-client] hello received")

	// Subscribe
	subData, _ := json.Marshal(map[string]interface{}{"type": "subscribe", "project": project, "session_id": sessionID})
	c.ws.WriteMessage(websocket.TextMessage, subData)
	_, raw, err = c.ws.ReadMessage()
	if err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}
	json.Unmarshal(raw, &m)
	if m["type"] != "subscribed" {
		return fmt.Errorf("expected subscribed, got %v", m)
	}
	fmt.Println("  [gw-client] subscribed")
	return nil
}

// readEvents reads session_event messages until turn.completed is seen.
// Returns the collected events, the set of permission IDs, and the exit reason.
func (c *gwClient) readEvents(timeout time.Duration) (events []map[string]interface{}, reqIDs, resIDs map[string]bool, exitReason string) {
	events = []map[string]interface{}{}
	reqIDs = map[string]bool{}
	resIDs = map[string]bool{}
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		c.ws.SetReadDeadline(time.Now().Add(30 * time.Second))
		_, raw, err := c.ws.ReadMessage()
		if err != nil {
			exitReason = fmt.Sprintf("websocket_error: %v", err)
			fmt.Printf("  [gw-client] reader exit: %s (received %d events)\n", exitReason, len(events))
			return
		}
		var msg map[string]interface{}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if msg["type"] != "session_event" {
			continue
		}
		events = append(events, msg)
		evt, _ := msg["event"].(map[string]interface{})
		if evt == nil {
			continue
		}
		payload, _ := evt["payload"].(map[string]interface{})
		if evt["event_type"] == "turn.completed" {
			exitReason = "turn_completed"
			// Collect remaining events in the buffer
			time.Sleep(500 * time.Millisecond)
			return
		}
		if payload != nil {
			if pid, ok := payload["permission_id"].(string); ok {
				switch evt["event_type"] {
				case "permission.requested":
					reqIDs[pid] = true
				case "permission.resolved":
					resIDs[pid] = true
				}
			}
		}
	}
	exitReason = "timeout"
	return
}
