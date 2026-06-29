package gatewayclient

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{}

func testServer(t *testing.T, handler func(*websocket.Conn)) (*httptest.Server, string) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()
		handler(ws)
	}))
	return s, "ws" + strings.TrimPrefix(s.URL, "http")
}

func TestClientHello(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		// Read subscribe
		_, _, _ = ws.ReadMessage()
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed","project":"p","session_id":"s"}`+"\n"))
		// Wait for close
		ws.ReadMessage()
	})
	defer s.Close()

	c, err := New(url, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if err := c.Hello(); err != nil {
		t.Fatal(err)
	}
}

func TestClientHelloReadOnlyFalse(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":false}`+"\n"))
	})
	defer s.Close()

	c, _ := New(url, "test-token")
	defer c.Close()
	if c.Hello() == nil {
		t.Fatal("expected error for read_only=false")
	}
}

func TestClientHelloBadVersion(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":0,"read_only":true}`+"\n"))
	})
	defer s.Close()

	c, _ := New(url, "test-token")
	defer c.Close()
	if c.Hello() == nil {
		t.Fatal("expected error for bad version")
	}
}

func TestClientAuthFail(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {})
	defer s.Close()

	_, err := New(url, "wrong-token")
	if err == nil {
		t.Fatal("expected auth error")
	}
}

func TestClientSubscribe(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		// hello
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		// subscribe
		_, raw, _ := ws.ReadMessage()
		var m map[string]interface{}
		json.Unmarshal(raw, &m)
		if m["type"] != "subscribe" || m["project"] != "p" || m["session_id"] != "s" {
			ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","code":"session_not_found"}`+"\n"))
			return
		}
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed","project":"p","session_id":"s"}`+"\n"))
		ws.ReadMessage()
	})
	defer s.Close()

	c, _ := New(url, "test-token")
	defer c.Close()
	c.Hello()
	if err := c.Subscribe("p", "s"); err != nil {
		t.Fatal(err)
	}
}

func TestClientSubscribeSessionNotFound(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		ws.ReadMessage()
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","code":"session_not_found"}`+"\n"))
	})
	defer s.Close()

	c, _ := New(url, "test-token")
	defer c.Close()
	c.Hello()
	err := c.Subscribe("p", "bad-session")
	if err != ErrSessionNotFound {
		t.Fatalf("expected ErrSessionNotFound, got %v", err)
	}
}

func TestClientReadEvent(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		// hello
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		ws.ReadMessage()
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed"}`+"\n"))
		// event
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"session_event","event":{"seq":1,"event_type":"turn.started","project_id":"p","session_id":"s","payload":{"started_at":""}}}`+"\n"))
		ws.ReadMessage()
	})
	defer s.Close()

	c, _ := New(url, "test-token")
	defer c.Close()
	c.Hello()
	c.Subscribe("p", "s")
	evt, err := c.ReadEvent()
	if err != nil {
		t.Fatal(err)
	}
	if evt.Type != "turn.started" {
		t.Errorf("expected turn.started, got %s", evt.Type)
	}
}

func TestReconnect(t *testing.T) {
	var mu sync.Mutex
	connects := 0
	s, url := testServer(t, func(ws *websocket.Conn) {
		mu.Lock()
		connects++
		c := connects
		mu.Unlock()
		_ = c
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		ws.ReadMessage()
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed"}`+"\n"))
	})
	defer s.Close()

	c, _ := New(url, "test-token")
	defer c.Close()
	c.Hello()
	c.Subscribe("p", "s")
	if err := c.Reconnect("test-token"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if connects != 2 {
		t.Errorf("expected 2 connections, got %d", connects)
	}
	mu.Unlock()
}

func TestClientRepliesToServerPingWithPong(t *testing.T) {
	payload := "heartbeat-payload"
	var pongCount atomic.Int32
	pongSeen := make(chan string, 1)
	eventSent := make(chan struct{})

	s, url := testServer(t, func(ws *websocket.Conn) {
		ws.SetPongHandler(func(appData string) error {
			pongCount.Add(1)
			pongSeen <- appData
			return nil
		})
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		ws.ReadMessage()
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed","project":"p","session_id":"s"}`+"\n"))

		if err := ws.WriteControl(websocket.PingMessage, []byte(payload), time.Now().Add(time.Second)); err != nil {
			t.Errorf("write ping: %v", err)
			return
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && pongCount.Load() == 0 {
			ws.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			_, _, err := ws.ReadMessage()
			if err != nil {
				if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
					continue
				}
				return
			}
		}
		ws.SetReadDeadline(time.Time{})
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"session_event","event":{"seq":1,"event_type":"turn.completed","project_id":"p","session_id":"s"}}`+"\n"))
		close(eventSent)
	})
	defer s.Close()

	c, err := New(url, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Hello(); err != nil {
		t.Fatal(err)
	}
	if err := c.Subscribe("p", "s"); err != nil {
		t.Fatal(err)
	}
	evt, err := c.ReadEvent()
	if err != nil {
		t.Fatal(err)
	}
	if evt.Type != "turn.completed" {
		t.Fatalf("event type = %q, want turn.completed", evt.Type)
	}
	select {
	case got := <-pongSeen:
		if got != payload {
			t.Fatalf("pong payload = %q, want %q", got, payload)
		}
	default:
		t.Fatal("server did not observe pong")
	}
	if pongCount.Load() != 1 {
		t.Fatalf("pong count = %d, want 1", pongCount.Load())
	}
	select {
	case <-eventSent:
	default:
		t.Fatal("server did not send event after ping")
	}
}

func TestClientIdleConnectionSurvivesRepeatedServerPings(t *testing.T) {
	var pingSent atomic.Int32
	var pongReceived atomic.Int32
	var eventWritten atomic.Bool
	errCh := make(chan error, 1)

	s, url := testServer(t, func(ws *websocket.Conn) {
		var writeMu sync.Mutex
		ws.SetReadDeadline(time.Now().Add(90 * time.Millisecond))
		ws.SetPongHandler(func(appData string) error {
			pongReceived.Add(1)
			ws.SetReadDeadline(time.Now().Add(90 * time.Millisecond))
			return nil
		})
		writeMu.Lock()
		err := ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		writeMu.Unlock()
		if err != nil {
			t.Errorf("write hello: %v", err)
			return
		}
		ws.ReadMessage()
		writeMu.Lock()
		err = ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed","project":"p","session_id":"s"}`+"\n"))
		writeMu.Unlock()
		if err != nil {
			t.Errorf("write subscribed: %v", err)
			return
		}
		go func() {
			for {
				_, _, err := ws.ReadMessage()
				if err != nil {
					if !eventWritten.Load() {
						errCh <- err
					}
					return
				}
			}
		}()

		for i := 0; i < 5; i++ {
			time.Sleep(35 * time.Millisecond)
			writeMu.Lock()
			err := ws.WriteControl(websocket.PingMessage, []byte("idle"), time.Now().Add(time.Second))
			writeMu.Unlock()
			if err != nil {
				t.Errorf("write ping: %v", err)
				return
			}
			pingSent.Add(1)
		}
		time.Sleep(40 * time.Millisecond)
		writeMu.Lock()
		err = ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"session_event","event":{"seq":1,"event_type":"turn.started","project_id":"p","session_id":"s"}}`+"\n"))
		eventWritten.Store(true)
		writeMu.Unlock()
		if err != nil {
			t.Errorf("write event after idle: %v", err)
		}
	})
	defer s.Close()

	c, err := New(url, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Hello(); err != nil {
		t.Fatal(err)
	}
	if err := c.Subscribe("p", "s"); err != nil {
		t.Fatal(err)
	}
	evt, err := c.ReadEvent()
	if err != nil {
		t.Fatal(err)
	}
	if evt.Type != "turn.started" {
		t.Fatalf("event type = %q, want turn.started", evt.Type)
	}
	if pingSent.Load() < 5 {
		t.Fatalf("ping sent = %d, want at least 5", pingSent.Load())
	}
	if pongReceived.Load() < 5 {
		t.Fatalf("pong received = %d, want at least 5", pongReceived.Load())
	}
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, websocket.ErrCloseSent) {
			t.Fatalf("server read loop ended before event: %v", err)
		}
	default:
	}
}

func TestClientReadEventNormalCloseClassification(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		ws.ReadMessage()
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed","project":"p","session_id":"s"}`+"\n"))
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"), time.Now().Add(time.Second))
	})
	defer s.Close()

	c, err := New(url, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Hello(); err != nil {
		t.Fatal(err)
	}
	if err := c.Subscribe("p", "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadEvent(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("ReadEvent error = %v, want normal close", err)
	}
}

func TestClientReadEventAbnormalCloseClassification(t *testing.T) {
	s, url := testServer(t, func(ws *websocket.Conn) {
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","protocol_version":1,"read_only":true}`+"\n"))
		ws.ReadMessage()
		ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"subscribed","project":"p","session_id":"s"}`+"\n"))
		_ = ws.UnderlyingConn().Close()
	})
	defer s.Close()

	c, err := New(url, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Hello(); err != nil {
		t.Fatal(err)
	}
	if err := c.Subscribe("p", "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadEvent(); err == nil || !websocket.IsUnexpectedCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("ReadEvent error = %v, want abnormal close", err)
	}
}
