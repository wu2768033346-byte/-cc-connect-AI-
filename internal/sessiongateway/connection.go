package sessiongateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
	"github.com/gorilla/websocket"
)

// sensitiveFields are payload keys that must NEVER be sent to clients.
var sensitiveFields = map[string]bool{
	"toolinputraw":   true,
	"command":        true,
	"prompt":         true,
	"api_key":        true,
	"token":          true,
	"authorization":  true,
	"reply_ctx":      true,
	"context_token":  true,
	"file_content":   true,
	"user_id":        true,
}

type connState struct {
	ws        *websocket.Conn
	sub       *Subscription
	identity  identity.SessionIdentity
	writeCh   chan []byte
	ctx       context.Context
	cancel    context.CancelFunc
	closed    bool
	mu        sync.Mutex
	dropped   uint64
	gateway   *Gateway
}

func newConnState(ws *websocket.Conn, gw *Gateway) *connState {
	ctx, cancel := context.WithCancel(gw.ctx)
	return &connState{
		ws:      ws,
		writeCh: make(chan []byte, 256),
		ctx:     ctx,
		cancel:  cancel,
		gateway: gw,
	}
}

func (c *connState) sendJSON(v interface{}) {
	select {
	case c.writeCh <- marshalMsg(v):
	default:
		c.mu.Lock()
		c.dropped++
		c.mu.Unlock()
	}
}

func (c *connState) sendEvent(evt GatewayEvent) {
	if c.sub == nil {
		return
	}
	// Validate event belongs to this subscription
	if evt.ProjectID != string(c.identity.Project) || evt.SessionID != string(c.identity.Session) {
		return
	}
	// Strip sensitive fields
	evt.Payload = sanitizePayload(evt.Payload)
	select {
	case c.writeCh <- marshalMsg(sessionEventMsg{Type: "session_event", Event: evt}):
	default:
		c.mu.Lock()
		c.dropped++
		c.mu.Unlock()
		// For critical events, close the slow client
		switch evt.Type {
		case "permission.requested", "permission.resolved", "error", "turn.completed":
			c.closeWithError(errClientTooSlow, "client too slow for critical events")
		}
	}
}

func (c *connState) closeWithError(code, msg string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()
	c.sendJSON(errorMsg{Type: "error", Code: code, Message: msg})
	time.Sleep(100 * time.Millisecond)
	c.ws.Close()
}

// ── Write pump ───────────────────────────────────────────────────

func (c *connState) writePump() {
	defer c.cancel()
	ticker := time.NewTicker(10 * time.Second) // shorter ping for lab
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			return
		case data, ok := <-c.writeCh:
			if !ok {
				return
			}
			c.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if err := c.ws.WriteMessage(websocket.TextMessage, data); err != nil {
				slog.Warn("sessiongateway: write error", "err", err)
				return
			}
		case <-ticker.C:
			c.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if err := c.ws.WriteMessage(websocket.PingMessage, nil); err != nil {
				slog.Warn("sessiongateway: ping error", "err", err)
				return
			}
		}
	}
}

// ── Read pump ────────────────────────────────────────────────────

func (c *connState) readPump() {
	defer c.cancel()
	c.ws.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.ws.SetPongHandler(func(string) error {
		c.ws.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, raw, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		c.ws.SetReadDeadline(time.Now().Add(60 * time.Second))

		var msg clientMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			c.sendJSON(errorMsg{Type: "error", Code: errProtocolViolation, Message: "invalid JSON"})
			continue
		}

		switch msg.Type {
		case "subscribe":
			c.handleSubscribe(msg)
		case "ping":
			c.sendJSON(map[string]string{"type": "pong"})
		default:
			if readOnlyCommands[msg.Type] {
				c.sendJSON(readOnlyDenied)
			} else {
				c.sendJSON(errorMsg{Type: "error", Code: errProtocolViolation, Message: "unknown message type: " + msg.Type})
			}
		}
	}
}

func (c *connState) handleSubscribe(msg clientMsg) {
	c.mu.Lock()
	if c.sub != nil {
		c.mu.Unlock()
		c.sendJSON(errorMsg{Type: "error", Code: errAlreadySubscribed, Message: "already subscribed"})
		return
	}
	c.mu.Unlock()

	if msg.Project == "" || msg.Project == "*" {
		c.sendJSON(errorMsg{Type: "error", Code: errInvalidProject, Message: "project is required and must not be a wildcard"})
		return
	}
	if msg.SessionID == "" || msg.SessionID == "*" {
		c.sendJSON(errorMsg{Type: "error", Code: errInvalidSession, Message: "session_id is required and must not be a wildcard"})
		return
	}

	ident := identity.SessionIdentity{
		Project: identity.ProjectKey(msg.Project),
		Session: identity.SessionID(msg.SessionID),
	}

	if c.gateway.validator != nil && !c.gateway.validator.SessionExists(ident) {
		c.sendJSON(errorMsg{Type: "error", Code: errSessionNotFound, Message: "session not found"})
		return
	}

	sub, err := c.gateway.subscriber.Subscribe(msg.Project, msg.SessionID, &SubscribeOptions{BufferSize: 256})
	if err != nil {
		slog.Warn("sessiongateway: subscribe failed", "project", msg.Project, "session", msg.SessionID, "error", err)
		c.sendJSON(errorMsg{Type: "error", Code: errInternal, Message: "subscription failed"})
		return
	}

	c.sub = sub
	c.identity = ident

	c.sendJSON(subscribedMsg{
		Type:            "subscribed",
		Project:         msg.Project,
		SessionID:       msg.SessionID,
		ResumeSupported: false,
	})

	// Forward events to the write pump
	go c.eventForwarder()
}

func (c *connState) eventForwarder() {
	for evt := range c.sub.C {
		if c.ctx.Err() != nil {
			return
		}
		gwEvt := GatewayEvent{
			Version:   evt.Version,
			ProjectID: evt.ProjectID,
			SessionID: evt.SessionID,
			Seq:       evt.Seq,
			Type:      string(evt.Type),
			Payload:   safePayload(evt.Payload),
		}
		c.sendEvent(gwEvt)
	}
}

// ── Payload safety ───────────────────────────────────────────────

func sanitizePayload(payload map[string]interface{}) map[string]interface{} {
	if payload == nil {
		return nil
	}
	out := make(map[string]interface{})
	for k, v := range payload {
		lower := toLower(k)
		if sensitiveFields[lower] {
			slog.Warn("sessiongateway: redacted sensitive field", "field", k)
			continue
		}
		out[k] = v
	}
	return out
}

func safePayload(p interface{}) map[string]interface{} {
	if p == nil {
		return nil
	}
	// Try to convert known payload types to map
	data, _ := json.Marshal(p)
	var result map[string]interface{}
	json.Unmarshal(data, &result)
	return sanitizePayload(result)
}

func toLower(s string) string {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		b[i] = c
	}
	return string(b)
}

// ── Gateway ──────────────────────────────────────────────────────

// Gateway is a read-only WebSocket gateway for session events.
type Gateway struct {
	auth       *Authenticator
	subscriber EventSubscriber
	validator  SessionValidator
	upgrader   websocket.Upgrader
	server     *http.Server
	listener   net.Listener
	ctx        context.Context
	cancel     context.CancelFunc
}

// NewGateway creates a new Gateway. addr must be loopback (127.0.0.1:port).
// token must be non-empty.
func NewGateway(addr, token string, subscriber EventSubscriber, validator SessionValidator) (*Gateway, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host != "127.0.0.1" && host != "localhost" {
		return nil, errors.New("sessiongateway: only loopback addresses are allowed")
	}

	auth, err := NewAuthenticator(token)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	gw := &Gateway{
		auth:       auth,
		subscriber: subscriber,
		validator:  validator,
		ctx:        ctx,
		cancel:     cancel,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", gw.handleWS)
	gw.server = &http.Server{Addr: addr, Handler: mux}

	return gw, nil
}

func (g *Gateway) handleWS(w http.ResponseWriter, r *http.Request) {
	if !g.auth.AuthenticateRequest(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	ws, err := g.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	conn := newConnState(ws, g)
	conn.sendJSON(helloHello)

	go conn.writePump()
	go conn.readPump()
}

// Start begins listening. Non-blocking (starts in background).
func (g *Gateway) Start() error {
	ln, err := net.Listen("tcp", g.server.Addr)
	if err != nil {
		return err
	}
	g.listener = ln
	go g.server.Serve(ln)
	return nil
}

// Addr returns the address the gateway is listening on.
func (g *Gateway) Addr() string {
	if g.listener != nil {
		return g.listener.Addr().String()
	}
	return g.server.Addr
}

// Close shuts down the gateway and all connections.
func (g *Gateway) Close() error {
	g.cancel()
	if g.server != nil {
		return g.server.Close()
	}
	return nil
}

