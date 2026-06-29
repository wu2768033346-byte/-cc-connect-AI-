package remoteapproval

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

// Channel is the platform channel through which approval is requested.
type Channel string

const (
	ChannelWeixin Channel = "weixin"
)

// ChatKind distinguishes private chats from group chats.
type ChatKind string

const (
	ChatPrivate ChatKind = "private"
	ChatGroup   ChatKind = "group"
)

// ControllerIdentity uniquely identifies a remote controller (e.g., a WeChat
// user in a specific conversation).  Raw IDs are hashed for audit; the
// identity itself is used for equality and binding checks.
type ControllerIdentity struct {
	Channel           Channel
	PlatformAccountKey string // e.g., platform account identifier
	ConversationKey   string // e.g., chat/conversation ID
	ActorKey          string // e.g., user ID within that conversation
	ChatKind          ChatKind
}

// Validate returns an error if the identity is incomplete or unsupported.
// MVP: only private WeChat chats are allowed.
func (c ControllerIdentity) Validate() error {
	if c.Channel != ChannelWeixin {
		return fmt.Errorf("remoteapproval: unsupported channel %q (MVP: weixin only)", c.Channel)
	}
	if c.PlatformAccountKey == "" {
		return fmt.Errorf("remoteapproval: PlatformAccountKey must not be empty")
	}
	if c.ConversationKey == "" {
		return fmt.Errorf("remoteapproval: ConversationKey must not be empty")
	}
	if c.ActorKey == "" {
		return fmt.Errorf("remoteapproval: ActorKey must not be empty")
	}
	if c.ChatKind == "" {
		return fmt.Errorf("remoteapproval: ChatKind must not be empty")
	}
	if c.ChatKind == ChatGroup {
		return fmt.Errorf("remoteapproval: group chat approval is not allowed (MVP: private only)")
	}
	if c.ChatKind != ChatPrivate {
		return fmt.Errorf("remoteapproval: unsupported ChatKind %q (MVP: private only)", c.ChatKind)
	}
	return nil
}

// Equal returns true if both identities have identical fields.
func (c ControllerIdentity) Equal(other ControllerIdentity) bool {
	return c.Channel == other.Channel &&
		c.PlatformAccountKey == other.PlatformAccountKey &&
		c.ConversationKey == other.ConversationKey &&
		c.ActorKey == other.ActorKey &&
		c.ChatKind == other.ChatKind
}

// AuditHash returns a SHA-256-based non-reversible short hash of the
// controller identity.  This is safe to log.  It is NOT an authorization
// credential — use Equal() for identity comparison.
func (c ControllerIdentity) AuditHash() string {
	h := sha256.New()
	h.Write([]byte(c.Channel))
	h.Write([]byte(c.PlatformAccountKey))
	h.Write([]byte(c.ConversationKey))
	h.Write([]byte(c.ActorKey))
	h.Write([]byte(c.ChatKind))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))[:12]
}
