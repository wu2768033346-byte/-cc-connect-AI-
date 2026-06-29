package sessiongateway

import "encoding/json"

// ── Server → Client ──────────────────────────────────────────────

type helloMsg struct {
	Type            string `json:"type"`
	ProtocolVersion int    `json:"protocol_version"`
	ReadOnly        bool   `json:"read_only"`
	ResumeSupported bool   `json:"resume_supported"`
}

type subscribedMsg struct {
	Type            string `json:"type"`
	Project         string `json:"project"`
	SessionID       string `json:"session_id"`
	ResumeSupported bool   `json:"resume_supported"`
}

type sessionEventMsg struct {
	Type  string       `json:"type"`
	Event GatewayEvent `json:"event"`
}

type errorMsg struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ── Client → Server ──────────────────────────────────────────────

type clientMsg struct {
	Type          string `json:"type"`
	ProtocolVersion int  `json:"protocol_version,omitempty"`
	Project       string `json:"project,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
}

// ── Error codes ──────────────────────────────────────────────────

const (
	errReadOnly        = "read_only_gateway"
	errSessionNotFound = "session_not_found"
	errAlreadySubscribed = "already_subscribed"
	errInvalidProject  = "invalid_project"
	errInvalidSession  = "invalid_session_id"
	errAuthRequired    = "auth_required"
	errClientTooSlow   = "client_too_slow"
	errProtocolViolation = "protocol_violation"
	errInternal        = "internal_error"
	errResumeNotSupported = "resume_not_supported"
)

var (
	helloHello = helloMsg{
		Type:            "hello",
		ProtocolVersion: 1,
		ReadOnly:        true,
		ResumeSupported: false,
	}
	resumeNotSupported = errorMsg{
		Type:    "error",
		Code:    errResumeNotSupported,
		Message: "Event replay / resume is not supported.",
	}
	readOnlyDenied = errorMsg{
		Type:    "error",
		Code:    errReadOnly,
		Message: "This gateway is read-only.",
	}
)

var readOnlyCommands = map[string]bool{
	"send_message":        true,
	"resolve_permission":  true,
	"allow":               true,
	"deny":                true,
	"cancel_turn":         true,
	"switch_session":      true,
	"create_session":      true,
	"delete_session":      true,
}

func marshalMsg(v interface{}) []byte {
	data, _ := json.Marshal(v)
	return append(data, '\n')
}
