package core

import (
	"log/slog"
	"strings"
)

// GatewayCommandHandler is a function that processes WeChat gateway commands
// like /projects, /sessions, /attach, /detach, /status.
// It receives the WeChat user ID, the command name (without leading /),
// the argument text, and a function to reply to the user.
// Returns true if the command was handled.
type GatewayCommandHandler func(userID, cmd, args string, reply func(string)) bool

// SetGatewayCommandHandler registers a handler for gateway-level commands.
// When set, the Engine will route matching commands through this handler
// instead of sending them to the agent.
func (e *Engine) SetGatewayCommandHandler(handler GatewayCommandHandler) {
	e.gatewayCmdHandler = handler
}

// SetWeChatMessageForwarder sets a callback that intercepts regular messages
// from WeChat users attached to a gateway session. The message is forwarded
// to the gateway session instead of the engine's own agent.
// The callback receives the WeChat user ID and message text. It returns
// handled=true if engine processing should stop, plus an optional response
// to send back to the WeChat user.
func (e *Engine) SetWeChatMessageForwarder(f func(userID, text string, reply func(string)) bool) {
	e.wechatMsgForwarder = f
}

// gatewayWeChatCommands are the command prefixes that should be intercepted
// before being sent to the agent.
var gatewayWeChatCommands = map[string]bool{
	"projects":    true,
	"sessions":    true,
	"attach":      true,
	"detach":      true,
	"wstatus":     true,
	"history":     true,
	"approve":     true,
	"deny":        true,
	"permissions": true,
	"switch":      false, // handled by existing command
}

// tryGatewayCommand checks if a message is a gateway command and handles it.
// Returns true if the command was handled (and should not be sent to the agent).
func (e *Engine) tryGatewayCommand(text string, reply func(string)) bool {
	if e.gatewayCmdHandler == nil {
		return false
	}

	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return false
	}

	// Skip // (double-slash, often used for comments)
	if strings.HasPrefix(text, "//") {
		return false
	}

	parts := strings.SplitN(text[1:], " ", 2)
	cmd := strings.ToLower(parts[0])
	args := ""
	if len(parts) > 1 {
		args = strings.TrimSpace(parts[1])
	}

	// Only intercept known gateway command prefixes
	if !gatewayWeChatCommands[cmd] {
		return false
	}

	slog.Info("engine: gateway command intercepted", "cmd", cmd, "args", args)
	return e.gatewayCmdHandler("", cmd, args, reply)
}
