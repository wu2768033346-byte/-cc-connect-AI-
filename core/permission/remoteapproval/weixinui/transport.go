package weixinui

// ApprovalTransport sends approval notifications to a remote frontend.
// Real implementations send via an authenticated platform channel (WeChat).
// Fake implementations capture messages for testing.
type ApprovalTransport interface {
	SendApprovalNotification(recipient string, text string) error
}

// InboundRouteResult classifies an inbound message.
type InboundRouteResult string

const (
	RouteHandled   InboundRouteResult = "handled"   // approval command consumed
	RouteNotHandled InboundRouteResult = "not_handled" // ordinary chat — pass through
	RouteRejected  InboundRouteResult = "rejected"   // malformed — reply with hint
)

// InboundMeta holds trusted metadata extracted from the platform's inbound
// message context.  These values come from the platform adapter, NOT from
// the message body or callback payload.
type InboundMeta struct {
	Channel           string
	PlatformAccountKey string
	ConversationKey   string
	ActorKey          string
	ChatKind          string
	MessageBody       string // raw text
}
