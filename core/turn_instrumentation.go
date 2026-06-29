package core

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// ── Payload types ──────────────────────────────────────────────

// TurnOutcome classifies how a turn ended.
type TurnOutcome string

const (
	TurnOutcomeCompleted TurnOutcome = "completed"
	TurnOutcomeFailed    TurnOutcome = "failed"
	TurnOutcomeCancelled TurnOutcome = "cancelled"
)

// TurnErrorClass categorises turn-level errors without exposing raw
// error text (which may contain file paths, command text, etc.).
type TurnErrorClass string

const (
	TurnErrorAgentStartFailed TurnErrorClass = "agent_start_failed"
	TurnErrorAgentSendFailed  TurnErrorClass = "agent_send_failed"
	TurnErrorAgentEventFailed TurnErrorClass = "agent_event_failed"
	TurnErrorAgentTerminated  TurnErrorClass = "agent_terminated"
	TurnErrorContextCancelled TurnErrorClass = "context_cancelled"
	TurnErrorUnknown          TurnErrorClass = "unknown"
)

// TurnStartedPayload is published with turn.started events.
type TurnStartedPayload struct {
	StartedAt time.Time `json:"started_at"`
}

// TurnErrorPayload is published with error events. It carries a
// classification string and an optional stage hint. It MUST NOT
// carry raw error text, command text, file content, or prompts.
type TurnErrorPayload struct {
	Class TurnErrorClass `json:"class"`
	Stage string         `json:"stage,omitempty"`
}

// TurnCompletedPayload is published with turn.completed events.
type TurnCompletedPayload struct {
	Outcome    TurnOutcome `json:"outcome"`
	DurationMS int64       `json:"duration_ms"`
}

// ── Agent event payloads ────────────────────────────────────────

// TextDeltaPayload is published with text.delta events. It carries
// metadata about the streaming text chunk but NOT the text itself.
type TextDeltaPayload struct {
	Sequence uint64 `json:"seq"`  // per-turn text chunk sequence
	Bytes    int    `json:"bytes"` // byte count of this chunk
}

// TextCompletedPayload is published with text.completed events.
// Published at most once per turn.
type TextCompletedPayload struct {
	TotalBytes int `json:"total_bytes"` // total text bytes accumulated
}

// ToolStartedPayload is published with tool.started events.
// ToolCallID is a turn-scoped identifier. ToolName is the agent-reported
// tool name (e.g. "Bash", "Read"). No command text, file paths, or
// arguments are included.
type ToolStartedPayload struct {
	ToolCallID string `json:"tool_call_id"`
	ToolName   string `json:"tool_name"`
}

// ToolProgressPayload is published with tool.progress events.
type ToolProgressPayload struct {
	ToolCallID string `json:"tool_call_id"`
	ChunkBytes int    `json:"chunk_bytes"`
}

// ToolFinishedPayload is published with tool.finished events.
// ExitCode and Success may be nil if the agent did not report them.
type ToolFinishedPayload struct {
	ToolCallID  string `json:"tool_call_id"`
	Success     bool   `json:"success"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	TotalBytes  int    `json:"total_bytes"`
}

// ── Instrumentation helper ──────────────────────────────────────

// turnInstrumentation manages the event lifecycle for a single turn.
// It ensures exactly-once delivery of turn.completed via sync.Once.
// Zero value is an inert, disabled instrumentation. Call begin() to
// enable it; if begin() detects missing integrations or fails to
// resolve identity / generate a TurnID, it remains inert.
type turnInstrumentation struct {
	enabled  bool
	hub      *SessionEventHub
	identity identity.SessionIdentity
	turnID   identity.TurnID
	started  time.Time
	once     sync.Once

	mu             sync.Mutex
	textSeq        uint64
	textTotalBytes int
	textCompleted  bool
	toolCount      int
	toolCallIDs    map[string]string // agent tool name → turn-scoped toolCallID
}

// beginTurnInstrumentation creates a turnInstrumentation for the
// current Engine and session. If any required integration is nil,
// identity resolution fails, or TurnID generation fails, the
// returned instrumentation is disabled (enabled=false) and the
// caller's Agent task continues unaffected.
func (e *Engine) beginTurnInstrumentation(session *Session) *turnInstrumentation {
	ti := &turnInstrumentation{}

	// Gate: all three integrations must be present
	if e.integrations.EventHub == nil ||
		e.integrations.IdentityResolver == nil ||
		e.integrations.TurnIDGenerator == nil {
		return ti // inert
	}

	// Resolve canonical identity
	ident := identity.SessionIdentity{
		Project: identity.ProjectKey(e.name),
		Session: identity.SessionID(session.ID),
	}
	resolved, err := e.integrations.IdentityResolver.ResolveSession(ident)
	if err != nil {
		// identity resolution failure → log, return inert
		slog.Warn("turn_instrumentation: identity resolution failed",
			"project", e.name, "session_id", session.ID, "error", err.Error())
		return ti
	}

	// Generate TurnID
	turnID, err := e.integrations.TurnIDGenerator.NewTurnID()
	if err != nil {
		slog.Warn("turn_instrumentation: TurnID generation failed",
			"project", e.name, "session_id", session.ID, "error", err.Error())
		return ti
	}

	ti.enabled = true
	ti.hub = e.integrations.EventHub
	ti.identity = resolved
	ti.turnID = turnID
	ti.started = time.Now()

	// Publish turn.started
	startedPayload := TurnStartedPayload{StartedAt: ti.started}
	if err := ti.hub.Publish(ti.event(HubEventTurnStarted, startedPayload)); err != nil {
		// started publish failed → disable further events for this turn
		slog.Warn("turn_instrumentation: failed to publish turn.started",
			"project", e.name, "session_id", session.ID, "turn_id", string(ti.turnID), "error", err.Error())
		ti.enabled = false
		return ti
	}

	return ti
}

// TurnID returns the turn's ID, or an empty string if instrumentation is disabled.
func (ti *turnInstrumentation) TurnID() identity.TurnID {
	if ti == nil || !ti.enabled {
		return ""
	}
	return ti.turnID
}

// Error publishes an error event. Safe to call on nil/inert instrumentation.
func (ti *turnInstrumentation) Error(class TurnErrorClass, stage string) {
	if ti == nil || !ti.enabled {
		return
	}
	payload := TurnErrorPayload{Class: class, Stage: stage}
	if err := ti.hub.Publish(ti.event(HubEventError, payload)); err != nil {
		slog.Warn("turn_instrumentation: failed to publish error",
			"class", string(class), "turn_id", string(ti.turnID), "error", err.Error())
	}
}

// Complete publishes turn.completed exactly once. Outcome must be one
// of completed, failed, or cancelled. Safe to call on nil/inert
// instrumentation. Subsequent calls are no-ops.
func (ti *turnInstrumentation) Complete(outcome TurnOutcome) {
	ti.completeInternal(outcome, nil)
}

// CompleteSilent publishes turn.completed but suppresses the event if
// the hub publish fails (used when the turn itself already failed and
// we don't want a secondary log storm).
func (ti *turnInstrumentation) completeInternal(outcome TurnOutcome, _ any) {
	if ti == nil || !ti.enabled {
		return
	}
	ti.once.Do(func() {
		dur := time.Since(ti.started).Milliseconds()
		if dur < 0 {
			dur = 0
		}
		payload := TurnCompletedPayload{Outcome: outcome, DurationMS: dur}
		if err := ti.hub.Publish(ti.event(HubEventTurnCompleted, payload)); err != nil {
			slog.Warn("turn_instrumentation: failed to publish turn.completed",
				"outcome", string(outcome), "turn_id", string(ti.turnID), "error", err.Error())
		}
	})
}

// event builds a SessionEvent from the instrumentation's identity and turn ID.
func (ti *turnInstrumentation) event(typ HubEventType, payload any) SessionEvent {
	return SessionEvent{
		Version:   1,
		ProjectID: string(ti.identity.Project),
		SessionID: string(ti.identity.Session),
		Type:      typ,
		Timestamp: time.Now(),
		Payload:   payload,
	}
}

// ── Agent event methods ─────────────────────────────────────────

// TextDelta publishes a text.delta event. chunkLen is the byte count
// of this text chunk (NOT the text itself). Safe on nil/inert.
func (ti *turnInstrumentation) TextDelta(chunkLen int) {
	if ti == nil || !ti.enabled {
		return
	}
	ti.mu.Lock()
	seq := ti.textSeq
	ti.textSeq++
	ti.textTotalBytes += chunkLen
	ti.mu.Unlock()

	payload := TextDeltaPayload{Sequence: seq, Bytes: chunkLen}
	ti.hub.Publish(ti.event(HubEventTextDelta, payload))
	// normal event — drop silently on failure
}

// TextCompleted publishes a text.completed event. At most once per turn.
func (ti *turnInstrumentation) TextCompleted() {
	if ti == nil || !ti.enabled {
		return
	}
	ti.mu.Lock()
	if ti.textCompleted {
		ti.mu.Unlock()
		return
	}
	ti.textCompleted = true
	total := ti.textTotalBytes
	ti.mu.Unlock()

	payload := TextCompletedPayload{TotalBytes: total}
	if err := ti.hub.Publish(ti.event(HubEventTextCompleted, payload)); err != nil {
		slog.Warn("turn_instrumentation: failed to publish text.completed",
			"turn_id", string(ti.turnID), "error", err.Error())
	}
}

// ToolStarted publishes a tool.started event. Returns a turn-scoped
// toolCallID (e.g., "tool-1"). toolName is agent-reported. Safe on nil/inert.
func (ti *turnInstrumentation) ToolStarted(toolName string) string {
	if ti == nil || !ti.enabled {
		return ""
	}
	ti.mu.Lock()
	ti.toolCount++
	id := fmt.Sprintf("tool-%d", ti.toolCount)
	if ti.toolCallIDs == nil {
		ti.toolCallIDs = make(map[string]string)
	}
	ti.toolCallIDs[toolName] = id
	ti.mu.Unlock()

	payload := ToolStartedPayload{ToolCallID: id, ToolName: toolName}
	if err := ti.hub.Publish(ti.event(HubEventToolStarted, payload)); err != nil {
		slog.Warn("turn_instrumentation: failed to publish tool.started",
			"tool", toolName, "turn_id", string(ti.turnID), "error", err.Error())
	}
	return id
}

// ToolProgress publishes a tool.progress event. chunkLen is byte count
// of this result chunk (NOT the result text). Safe on nil/inert.
func (ti *turnInstrumentation) ToolProgress(callID string, chunkLen int) {
	if ti == nil || !ti.enabled || callID == "" {
		return
	}
	payload := ToolProgressPayload{ToolCallID: callID, ChunkBytes: chunkLen}
	ti.hub.Publish(ti.event(HubEventToolProgress, payload))
	// normal event — drop silently
}

// ToolFinished publishes a tool.finished event. exitCode/success may be
// nil if agent didn't report them. totalBytes is output byte count.
func (ti *turnInstrumentation) ToolFinished(callID string, success bool, exitCode *int, totalBytes int) {
	if ti == nil || !ti.enabled || callID == "" {
		return
	}
	payload := ToolFinishedPayload{
		ToolCallID: callID,
		Success:    success,
		ExitCode:   exitCode,
		TotalBytes: totalBytes,
	}
	if err := ti.hub.Publish(ti.event(HubEventToolFinished, payload)); err != nil {
		slog.Warn("turn_instrumentation: failed to publish tool.finished",
			"tool_call_id", callID, "turn_id", string(ti.turnID), "error", err.Error())
	}
}
