package core

import (
	"errors"

	"github.com/chenhg5/cc-connect/core/permission"
)

// HubPermissionPublisher adapts SessionEventHub to the
// permission.PermissionEventPublisher interface.
//
// It maps permission.requested and permission.resolved events to
// SessionEventHub.Publish() calls. Events carry metadata only —
// no command text, tool arguments, file paths, or platform secrets.
type HubPermissionPublisher struct {
	hub *SessionEventHub
}

// NewHubPermissionPublisher creates a new adapter. Returns error if hub is nil.
func NewHubPermissionPublisher(hub *SessionEventHub) (*HubPermissionPublisher, error) {
	if hub == nil {
		return nil, errors.New("permission_event_publisher: hub must not be nil")
	}
	return &HubPermissionPublisher{hub: hub}, nil
}

// permission requested payload (safe for broadcast)
type permRequestedPayload struct {
	PermissionID string `json:"permission_id"`
	ProjectKey   string `json:"project_key"`
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id"`
	ToolName     string `json:"tool_name"`
	RiskClass    string `json:"risk_class"`
}

// permission resolved payload (safe for broadcast)
type permResolvedPayload struct {
	PermissionID string `json:"permission_id"`
	ProjectKey   string `json:"project_key"`
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id"`
	Decision     string `json:"decision"`
	Source       string `json:"source"`
	Status       string `json:"status"`
	FailureClass string `json:"failure_class,omitempty"`
}

// PublishPermissionRequested implements permission.PermissionEventPublisher.
func (p *HubPermissionPublisher) PublishPermissionRequested(evt permission.PermissionRequestedEvent) error {
	payload := permRequestedPayload{
		PermissionID: string(evt.PermissionID),
		ProjectKey:   string(evt.ProjectKey),
		SessionID:    string(evt.SessionID),
		TurnID:       string(evt.TurnID),
		ToolName:     evt.ToolName,
		RiskClass:    evt.RiskClass,
	}
	return p.hub.Publish(SessionEvent{
		Version:   1,
		ProjectID: string(evt.ProjectKey),
		SessionID: string(evt.SessionID),
		Type:      HubEventPermissionRequested,
		Payload:   payload,
	})
}

// PublishPermissionResolved implements permission.PermissionEventPublisher.
func (p *HubPermissionPublisher) PublishPermissionResolved(evt permission.PermissionResolvedEvent) error {
	payload := permResolvedPayload{
		PermissionID: string(evt.PermissionID),
		ProjectKey:   string(evt.ProjectKey),
		SessionID:    string(evt.SessionID),
		TurnID:       string(evt.TurnID),
		Decision:     string(evt.Decision),
		Source:       string(evt.Source),
		Status:       string(evt.Status),
		FailureClass: evt.FailureClass,
	}
	return p.hub.Publish(SessionEvent{
		Version:   1,
		ProjectID: string(evt.ProjectKey),
		SessionID: string(evt.SessionID),
		Type:      HubEventPermissionResolved,
		Payload:   payload,
	})
}
