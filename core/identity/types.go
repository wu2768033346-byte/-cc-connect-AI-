// Package identity provides canonical identity types for the Session Gateway.
//
// These types separate the concerns of project identification, session
// identification, frontend attachment, turn tracking, and permission
// requests. They are independent of Engine, Platform, Agent, and network
// transports — they are pure data types with validation logic.
//
// Key design decisions (Phase 2A):
//   - ProjectKey = config [[projects]].name (not work_dir)
//   - SessionID = core.Session.ID ("s1", "s2", ...) scoped to ProjectKey
//   - AgentSessionID is NOT a canonical key (too volatile)
//   - TurnID is a crypto-random opaque identifier
//   - PermissionIdentity is a struct, not a string
//   - FrontendRef carries NO platform secrets (no tokens, no reply contexts)
package identity

import "time"

// ProjectKey is a stable project identifier. Currently corresponds to
// config [[projects]].name. It must be non-empty and unique within a
// process. Case-sensitive per cc-connect convention.
type ProjectKey string

// SessionID is a cc-connect local session identifier ("s1", "s2", ...).
// Scoped to a ProjectKey — the pair (ProjectKey, SessionID) is globally
// unique within a process.
type SessionID string

// SessionIdentity uniquely identifies a session.
type SessionIdentity struct {
	Project ProjectKey
	Session SessionID
}

// AgentSessionID is the provider/agent-level session identifier
// (e.g., Claude Code's --session-id). It may be empty. It is NOT a
// primary key — SessionID is the canonical identity.
type AgentSessionID string

// TurnID identifies a single user→agent→response lifecycle.
// Generated via crypto/rand at turn start. Opaque.
type TurnID string

// AttachmentID identifies a frontend attached to a session.
// Generated via crypto/rand. Opaque.
type AttachmentID string

// FrontendKind enumerates known frontend types.
type FrontendKind string

const (
	FrontendWeixin   FrontendKind = "weixin"
	FrontendWarp     FrontendKind = "warp"
	FrontendWebAdmin FrontendKind = "web-admin"
	FrontendBridge   FrontendKind = "bridge"
)

// FrontendRef identifies a frontend without carrying platform secrets.
// RouteKey is an opaque platform-level routing reference (e.g., a
// platform-internal channel key). It must NOT contain tokens, API keys,
// context tokens, or user IDs.
type FrontendRef struct {
	Kind       FrontendKind
	InstanceID string // unique instance identifier within the Kind
	RouteKey   string // opaque platform routing reference (no secrets)
	Label      string // human-readable label (optional)
}

// Attachment represents a frontend bound to a session.
type Attachment struct {
	ID        AttachmentID
	Session   SessionIdentity
	Frontend  FrontendRef
	CreatedAt time.Time
}

// PermissionRequestID is an opaque identifier for a single permission
// request. Generated independently of the agent's RequestID.
type PermissionRequestID string

// PermissionIdentity uniquely identifies a permission request.
// The ID is an opaque random value. AgentRequestID preserves the
// agent-provided request ID for correlation with AgentSession.RespondPermission().
type PermissionIdentity struct {
	ID             PermissionRequestID
	Session        SessionIdentity
	Turn           TurnID
	AgentRequestID string // agent-provided request ID (from Event.RequestID)
}
