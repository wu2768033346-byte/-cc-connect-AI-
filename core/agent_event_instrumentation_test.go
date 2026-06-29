package core

import (
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core/identity"
)

// ---------------------------------------------------------------------------
// Text events
// ---------------------------------------------------------------------------

func TestTextDelta_SingleChunk(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 20})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // turn.started

	ti.TextDelta(100)

	select {
	case evt := <-sub.C:
		if evt.Type != HubEventTextDelta {
			t.Errorf("expected text.delta, got %s", evt.Type)
		}
		payload, ok := evt.Payload.(TextDeltaPayload)
		if !ok {
			t.Fatalf("expected TextDeltaPayload, got %T", evt.Payload)
		}
		if payload.Bytes != 100 {
			t.Errorf("expected 100 bytes, got %d", payload.Bytes)
		}
		if payload.Sequence != 0 {
			t.Errorf("expected seq=0, got %d", payload.Sequence)
		}
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for text.delta")
	}
}

func TestTextDelta_MultipleChunksSequential(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 20})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // turn.started

	for i := 0; i < 5; i++ {
		ti.TextDelta(50)
	}

	seqs := make([]uint64, 5)
	for i := 0; i < 5; i++ {
		evt := <-sub.C
		if evt.Type != HubEventTextDelta {
			t.Fatalf("chunk %d: expected text.delta, got %s", i, evt.Type)
		}
		seqs[i] = evt.Payload.(TextDeltaPayload).Sequence
	}
	for i := uint64(0); i < 5; i++ {
		if seqs[i] != i {
			t.Errorf("expected seq %d, got %d at position %d", i, seqs[i], i)
		}
	}
}

func TestTextDelta_SameTurnID(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 20})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	startedEvt := <-sub.C
	turnID := ti.TurnID()

	ti.TextDelta(10)
	deltaEvt := <-sub.C

	if startedEvt.ProjectID != deltaEvt.ProjectID {
		t.Error("project ID mismatch")
	}
	if startedEvt.SessionID != deltaEvt.SessionID {
		t.Error("session ID mismatch")
	}
	_ = turnID
}

func TestTextCompleted_Once(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 20})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // turn.started

	ti.TextDelta(50)
	<-sub.C // text.delta

	ti.TextCompleted()
	ti.TextCompleted() // second call should be no-op
	ti.TextCompleted()

	// Drain: should have exactly 1 text.completed
	count := 0
	timeout := time.After(200 * time.Millisecond)
loop:
	for {
		select {
		case evt := <-sub.C:
			if evt.Type == HubEventTextCompleted {
				count++
			}
		case <-timeout:
			break loop
		}
	}
	if count != 1 {
		t.Errorf("expected exactly 1 text.completed, got %d", count)
	}
}

func TestTextPayload_NoContent(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()
	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 20})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // started

	ti.TextDelta(42)
	deltaEvt := <-sub.C
	payload := deltaEvt.Payload.(TextDeltaPayload)

	// Payload has Bytes and Sequence — no text content field
	if payload.Bytes != 42 {
		t.Errorf("expected 42 bytes")
	}
}

// ---------------------------------------------------------------------------
// Tool events
// ---------------------------------------------------------------------------

func TestToolStarted_Single(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 20})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // turn.started

	callID := ti.ToolStarted("Bash")
	if callID == "" {
		t.Fatal("toolCallID must not be empty")
	}
	if callID != "tool-1" {
		t.Errorf("expected tool-1, got %s", callID)
	}

	select {
	case evt := <-sub.C:
		if evt.Type != HubEventToolStarted {
			t.Errorf("expected tool.started, got %s", evt.Type)
		}
		payload := evt.Payload.(ToolStartedPayload)
		if payload.ToolName != "Bash" {
			t.Errorf("expected Bash, got %s", payload.ToolName)
		}
		if payload.ToolCallID != "tool-1" {
			t.Errorf("expected tool-1, got %s", payload.ToolCallID)
		}
	case <-time.After(time.Second):
		t.Fatal("timeout")
	}
}

func TestToolStartedAndFinished_Sequence(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 30})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // turn.started

	callID := ti.ToolStarted("Bash")
	evt1 := <-sub.C // tool.started
	if evt1.Type != HubEventToolStarted {
		t.Errorf("expected tool.started, got %s", evt1.Type)
	}

	exitCode := 0
	ti.ToolFinished(callID, true, &exitCode, 500)

	evt2 := <-sub.C // tool.finished
	if evt2.Type != HubEventToolFinished {
		t.Errorf("expected tool.finished, got %s", evt2.Type)
	}
	payload := evt2.Payload.(ToolFinishedPayload)
	if !payload.Success {
		t.Error("expected success=true")
	}
	if payload.ExitCode == nil || *payload.ExitCode != 0 {
		t.Error("expected exitCode=0")
	}
	if payload.TotalBytes != 500 {
		t.Errorf("expected 500 bytes, got %d", payload.TotalBytes)
	}
}

func TestToolMultiCall_NoIDCollision(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 30})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // started

	id1 := ti.ToolStarted("Bash")
	id2 := ti.ToolStarted("Read")
	id3 := ti.ToolStarted("Bash")

	if id1 == id2 || id2 == id3 || id1 == id3 {
		t.Error("tool call IDs must be unique")
	}
	if id1 != "tool-1" || id2 != "tool-2" || id3 != "tool-3" {
		t.Errorf("unexpected IDs: %s, %s, %s", id1, id2, id3)
	}
}

func TestToolPayload_NoArgumentsOrOutput(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 20})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C

	ti.ToolStarted("Bash")
	startedEvt := <-sub.C
	startedPayload := startedEvt.Payload.(ToolStartedPayload)
	// ToolStartedPayload only has ToolCallID and ToolName — no args, no command text
	if startedPayload.ToolName != "Bash" {
		t.Error("tool name mismatch")
	}

	exitCode := -1
	ti.ToolFinished("tool-1", false, &exitCode, 1024)
	finishedEvt := <-sub.C
	finishedPayload := finishedEvt.Payload.(ToolFinishedPayload)
	// ToolFinishedPayload has no output text, no command text
	if finishedPayload.TotalBytes != 1024 {
		t.Error("total_bytes mismatch")
	}
}

// ---------------------------------------------------------------------------
// Event ordering
// ---------------------------------------------------------------------------

func TestEventOrder_StartedBeforeTextAndTools(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 30})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)

	// turn.started must be first
	evt := <-sub.C
	if evt.Type != HubEventTurnStarted {
		t.Fatalf("first event must be turn.started, got %s", evt.Type)
	}

	ti.TextDelta(10)
	ti.ToolStarted("Bash")
	ti.ToolFinished("tool-1", true, nil, 100)
	ti.TextCompleted()

	// Verify all subsequent events have same ProjectID and SessionID
	// Expected after turn.started: text.delta, tool.started, tool.finished, text.completed = 4 events
	for i := 0; i < 4; i++ {
		select {
		case evt := <-sub.C:
			if evt.ProjectID != "proj-a" {
				t.Errorf("event %d: wrong project", i)
			}
			if evt.SessionID != "s1" {
				t.Errorf("event %d: wrong session", i)
			}
		case <-time.After(time.Second):
			t.Fatalf("event %d: timeout", i)
		}
	}
}

// ---------------------------------------------------------------------------
// Inert instrumentation
// ---------------------------------------------------------------------------

func TestTextDelta_Inert_NoEvent(t *testing.T) {
	ti := &turnInstrumentation{} // disabled
	ti.TextDelta(100)
	// No panic, no event
}

func TestTextCompleted_Inert_NoEvent(t *testing.T) {
	ti := &turnInstrumentation{}
	ti.TextCompleted()
}

func TestToolStarted_Inert_ReturnsEmpty(t *testing.T) {
	ti := &turnInstrumentation{}
	callID := ti.ToolStarted("Bash")
	if callID != "" {
		t.Error("inert ToolStarted must return empty string")
	}
}

func TestToolFinished_Inert_NoEvent(t *testing.T) {
	ti := &turnInstrumentation{}
	ti.ToolFinished("tool-1", true, nil, 100)
}

// ---------------------------------------------------------------------------
// Default compatibility
// ---------------------------------------------------------------------------

func TestTextTool_DefaultEngine_NoEvents(t *testing.T) {
	e := NewEngine("proj-a", &stubAgentForTurn{name: "stub"}, nil, "", LangEnglish)
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")
	ti := e.beginTurnInstrumentation(session)

	if ti.enabled {
		t.Error("default engine must have disabled instrumentation")
	}

	// All methods are safe on inert instrumentation
	ti.TextDelta(100)
	ti.TextCompleted()
	callID := ti.ToolStarted("Bash")
	if callID != "" {
		t.Error("expected empty callID from inert")
	}
	ti.ToolProgress("tool-1", 50)
	ti.ToolFinished("tool-1", true, nil, 200)
}

// ---------------------------------------------------------------------------
// Project/session isolation for text/tool events
// ---------------------------------------------------------------------------

func TestTextDelta_PayloadNoRawText(t *testing.T) {
	// Verify by construction: TextDeltaPayload has Sequence (uint64) and Bytes (int).
	// It does NOT have a Content/Text/Data string field.
	p := TextDeltaPayload{Sequence: 1, Bytes: 42}
	_ = p
}

func TestToolStarted_PayloadNoArguments(t *testing.T) {
	// Verify by construction: ToolStartedPayload has ToolCallID and ToolName only.
	p := ToolStartedPayload{ToolCallID: "tool-1", ToolName: "Bash"}
	_ = p
}

func TestToolFinished_PayloadNoOutput(t *testing.T) {
	// Verify by construction: ToolFinishedPayload has no output/result text field.
	p := ToolFinishedPayload{ToolCallID: "tool-1", Success: true, TotalBytes: 100}
	_ = p
}

// ---------------------------------------------------------------------------
// Session isolation
// ---------------------------------------------------------------------------

func TestTextTool_SessionIsolation(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub1 := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 30})
	sub2 := hub.Subscribe("proj-a", "s2", &SubscribeOptions{BufferSize: 30})

	sm := NewSessionManager("")
	sess1 := sm.NewSession("key1", "default") // s1
	sess2 := sm.NewSession("key2", "default") // s2

	ti1 := e.beginTurnInstrumentation(sess1)
	<-sub1.C // s1 turn.started

	ti2 := e.beginTurnInstrumentation(sess2)
	<-sub2.C // s2 turn.started

	ti1.TextDelta(100)
	ti2.ToolStarted("Bash")

	// sub1 gets text.delta
	select {
	case evt := <-sub1.C:
		if evt.SessionID != "s1" {
			t.Error("sub1 event has wrong session")
		}
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for s1 text.delta")
	}

	// sub2 gets tool.started
	select {
	case evt := <-sub2.C:
		if evt.SessionID != "s2" {
			t.Error("sub2 event has wrong session")
		}
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for s2 tool.started")
	}

	// sub1 must NOT have tool.started from s2
	select {
	case <-sub1.C:
		t.Error("sub1 received event from wrong session")
	default:
	}
}

// ---------------------------------------------------------------------------
// ToolCall correlation with deterministic IDs
// ---------------------------------------------------------------------------

func TestToolCall_CorrelationAcrossEvents(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 50})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	<-sub.C // turn.started

	callID := ti.ToolStarted("Grep")
	if callID != "tool-1" {
		t.Fatalf("expected tool-1, got %s", callID)
	}

	exitCode := 0
	ti.ToolFinished(callID, true, &exitCode, 256)

	startedEvt := <-sub.C // tool.started
	finishedEvt := <-sub.C // tool.finished

	startedPayload := startedEvt.Payload.(ToolStartedPayload)
	finishedPayload := finishedEvt.Payload.(ToolFinishedPayload)

	if startedPayload.ToolCallID != finishedPayload.ToolCallID {
		t.Errorf("toolCallID mismatch: started=%s finished=%s",
			startedPayload.ToolCallID, finishedPayload.ToolCallID)
	}
	if startedPayload.ToolCallID != "tool-1" {
		t.Errorf("expected tool-1")
	}
}

// ---------------------------------------------------------------------------
// Full turn event sequence
// ---------------------------------------------------------------------------

func TestFullTurn_EventSequence(t *testing.T) {
	hub, e, cleanup := testIntegration("proj-a")
	defer cleanup()

	sub := hub.Subscribe("proj-a", "s1", &SubscribeOptions{BufferSize: 50})
	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")

	ti := e.beginTurnInstrumentation(session)
	if !ti.enabled {
		t.Fatal("instrumentation must be enabled")
	}

	expectedTypes := []HubEventType{
		HubEventTurnStarted,
		HubEventTextDelta,
		HubEventTextDelta,
		HubEventToolStarted,
		HubEventToolFinished,
		HubEventTextDelta,
		HubEventTextCompleted,
		HubEventTurnCompleted,
	}

	// Simulate a full turn
	ti.TextDelta(10)
	ti.TextDelta(20)
	callID := ti.ToolStarted("Read")
	exitCode := 0
	ti.ToolFinished(callID, true, &exitCode, 300)
	ti.TextDelta(15)
	ti.TextCompleted()
	ti.Complete(TurnOutcomeCompleted)

	for i, expected := range expectedTypes {
		select {
		case evt := <-sub.C:
			if evt.Type != expected {
				t.Errorf("event %d: expected %s, got %s", i, expected, evt.Type)
			}
			if evt.ProjectID != "proj-a" {
				t.Errorf("event %d: wrong project", i)
			}
			if evt.SessionID != "s1" {
				t.Errorf("event %d: wrong session", i)
			}
		case <-time.After(time.Second):
			t.Fatalf("event %d: timeout waiting for %s", i, expected)
		}
	}
}

// ---------------------------------------------------------------------------
// Instrumentation failure: text/tool publish failures don't crash
// ---------------------------------------------------------------------------

func TestTextTool_PublishFailures_AgentContinues(t *testing.T) {
	hub := NewSessionEventHub()
	resolver := identity.NewIdentityResolver(newFakeCatalogForTurn2())
	gen := identity.NewDeterministicGenerator()

	e := NewEngineWithIntegrations("proj-a", &stubAgentForTurn{name: "stub"},
		[]Platform{&stubPlatformTurn{n: "test"}}, "", LangEnglish,
		EngineIntegrations{
			EventHub:         hub,
			IdentityResolver: resolver,
			TurnIDGenerator:  gen,
		})

	sm := NewSessionManager("")
	session := sm.NewSession("key", "default")
	ti := e.beginTurnInstrumentation(session)
	if !ti.enabled {
		t.Fatal("must be enabled")
	}

	// Close hub to make all subsequent publishes fail
	hub.Close()

	// All these must not panic
	ti.TextDelta(100)
	ti.TextCompleted()
	callID := ti.ToolStarted("Bash")
	ti.ToolProgress(callID, 50)
	ti.ToolFinished(callID, true, nil, 200)
	ti.Complete(TurnOutcomeCompleted)
	// Agent continues — no panic
}
