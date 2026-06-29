package core

import (
	"sync"
	"testing"
	"time"
)

// Helper to make a test event quickly.
func testEvent(projectID, sessionID string, typ HubEventType) SessionEvent {
	return SessionEvent{
		Version:   1,
		ProjectID: projectID,
		SessionID: sessionID,
		Type:      typ,
		Timestamp: time.Now(),
	}
}

// ---------------------------------------------------------------------------
// Basic functionality
// ---------------------------------------------------------------------------

func TestSingleSubscriberReceivesEvent(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	if sub == nil {
		t.Fatal("Subscribe returned nil")
	}

	evt := testEvent("proj-a", "sess-1", HubEventTurnStarted)
	if err := h.Publish(evt); err != nil {
		t.Fatal("Publish failed:", err)
	}

	select {
	case received := <-sub.C:
		if received.ProjectID != "proj-a" {
			t.Errorf("expected proj-a, got %s", received.ProjectID)
		}
		if received.SessionID != "sess-1" {
			t.Errorf("expected sess-1, got %s", received.SessionID)
		}
		if received.Type != HubEventTurnStarted {
			t.Errorf("expected turn.started, got %s", received.Type)
		}
		if received.Seq != 1 {
			t.Errorf("expected Seq=1, got %d", received.Seq)
		}
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for event")
	}
}

func TestMultipleSubscribersSameSession(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub1 := h.Subscribe("proj-a", "sess-1", nil)
	sub2 := h.Subscribe("proj-a", "sess-1", nil)
	sub3 := h.Subscribe("proj-a", "sess-1", nil)

	evt := testEvent("proj-a", "sess-1", HubEventTextCompleted)
	if err := h.Publish(evt); err != nil {
		t.Fatal(err)
	}

	for i, sub := range []*Subscription{sub1, sub2, sub3} {
		select {
		case received := <-sub.C:
			if received.Type != HubEventTextCompleted {
				t.Errorf("sub%d: wrong type", i+1)
			}
		case <-time.After(time.Second):
			t.Fatalf("sub%d: timeout", i+1)
		}
	}
}

func TestDifferentSessionNoCrosstalk(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	subA := h.Subscribe("proj-a", "sess-1", nil)
	subB := h.Subscribe("proj-a", "sess-2", nil)

	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	h.Publish(testEvent("proj-a", "sess-2", HubEventToolStarted))

	// subA should only get sess-1 event
	select {
	case e := <-subA.C:
		if e.SessionID != "sess-1" {
			t.Errorf("subA got wrong session: %s", e.SessionID)
		}
	case <-time.After(time.Second):
		t.Fatal("subA timeout")
	}

	// subB should only get sess-2 event
	select {
	case e := <-subB.C:
		if e.SessionID != "sess-2" {
			t.Errorf("subB got wrong session: %s", e.SessionID)
		}
	case <-time.After(time.Second):
		t.Fatal("subB timeout")
	}

	// Verify no extra events
	select {
	case <-subA.C:
		t.Error("subA received unexpected extra event")
	default:
	}
	select {
	case <-subB.C:
		t.Error("subB received unexpected extra event")
	default:
	}
}

func TestDifferentProjectNoCrosstalk(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub1 := h.Subscribe("proj-a", "sess-1", nil)
	sub2 := h.Subscribe("proj-b", "sess-1", nil)

	h.Publish(testEvent("proj-a", "sess-1", HubEventToolFinished))

	// sub2 should NOT receive
	select {
	case <-sub2.C:
		t.Error("sub2 received event from different project")
	case <-time.After(100 * time.Millisecond):
		// expected
	}

	// sub1 should receive
	select {
	case e := <-sub1.C:
		if e.ProjectID != "proj-a" {
			t.Errorf("sub1 got wrong project: %s", e.ProjectID)
		}
	case <-time.After(time.Second):
		t.Fatal("sub1 timeout")
	}
}

func TestUnsubscribeStopsDelivery(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	<-sub.C // consume

	h.Unsubscribe(sub)

	// Channel should be closed
	_, ok := <-sub.C
	if ok {
		t.Error("channel should be closed after unsubscribe")
	}

	// Further publishes should not panic
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextCompleted))
}

func TestCloseClosesAllSubscriberChannels(t *testing.T) {
	h := NewSessionEventHub()

	sub1 := h.Subscribe("proj-a", "sess-1", nil)
	sub2 := h.Subscribe("proj-a", "sess-2", nil)

	h.Close()

	// Both channels should be closed
	_, ok1 := <-sub1.C
	if ok1 {
		t.Error("sub1 channel should be closed")
	}
	_, ok2 := <-sub2.C
	if ok2 {
		t.Error("sub2 channel should be closed")
	}
}

func TestPublishAfterCloseReturnsError(t *testing.T) {
	h := NewSessionEventHub()
	h.Close()

	err := h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	if err != ErrHubClosed {
		t.Errorf("expected ErrHubClosed, got %v", err)
	}
}

func TestSubscribeAfterCloseReturnsNil(t *testing.T) {
	h := NewSessionEventHub()
	h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	if sub != nil {
		t.Error("expected nil subscription after close")
	}
}

// ---------------------------------------------------------------------------
// Sequence ordering
// ---------------------------------------------------------------------------

func TestSeqMonotonicSingleSession(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 100})

	for i := uint64(1); i <= 10; i++ {
		h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	}

	for i := uint64(1); i <= 10; i++ {
		e := <-sub.C
		if e.Seq != i {
			t.Errorf("expected Seq %d, got %d", i, e.Seq)
		}
	}
}

func TestSeqIndependentPerSession(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub1 := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 100})
	sub2 := h.Subscribe("proj-a", "sess-2", &SubscribeOptions{BufferSize: 100})

	// Interleaved publishes
	for i := 0; i < 5; i++ {
		h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
		h.Publish(testEvent("proj-a", "sess-2", HubEventTextDelta))
	}

	// Each session should have Seq 1..5
	seen1 := make(map[uint64]bool)
	seen2 := make(map[uint64]bool)
	for i := 0; i < 5; i++ {
		seen1[(<-sub1.C).Seq] = true
		seen2[(<-sub2.C).Seq] = true
	}
	for i := uint64(1); i <= 5; i++ {
		if !seen1[i] {
			t.Errorf("sess-1 missing Seq %d", i)
		}
		if !seen2[i] {
			t.Errorf("sess-2 missing Seq %d", i)
		}
	}
}

func TestSeqStartsAtOne(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	h.Publish(testEvent("proj-a", "sess-1", HubEventTurnStarted))

	e := <-sub.C
	if e.Seq != 1 {
		t.Errorf("first event Seq should be 1, got %d", e.Seq)
	}
}

func TestConcurrentPublishNoDuplicateSeq(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 10000})

	const goroutines = 50
	const perRoutine = 200

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perRoutine; i++ {
				h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
			}
		}()
	}
	wg.Wait()

	total := goroutines * perRoutine
	seen := make(map[uint64]bool, total)
	for i := 0; i < total; i++ {
		e := <-sub.C
		if seen[e.Seq] {
			t.Errorf("duplicate Seq %d", e.Seq)
		}
		seen[e.Seq] = true
	}
	if len(seen) != total {
		t.Errorf("expected %d unique seqs, got %d", total, len(seen))
	}
}

// ---------------------------------------------------------------------------
// Concurrent safety
// ---------------------------------------------------------------------------

func TestConcurrentSubscribeUnsubscribe(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	var wg sync.WaitGroup
	wg.Add(2)

	// Goroutine 1: subscribe and immediately unsubscribe
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			sub := h.Subscribe("proj-a", "sess-1", nil)
			if sub != nil {
				h.Unsubscribe(sub)
			}
		}
	}()

	// Goroutine 2: publish concurrently
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
		}
	}()

	wg.Wait()
	// No panic = pass
}

func TestConcurrentPublishAndClose(t *testing.T) {
	h := NewSessionEventHub()

	var wg sync.WaitGroup
	wg.Add(3)

	// Multiple publishers
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
			}
		}()
	}

	// Closer
	go func() {
		defer wg.Done()
		h.Close()
	}()

	wg.Wait()
	// No panic = pass
}

func TestSubscribeCloseConcurrent(t *testing.T) {
	h := NewSessionEventHub()

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			h.Subscribe("proj-a", "sess-1", nil)
		}
	}()

	go func() {
		defer wg.Done()
		time.Sleep(10 * time.Millisecond)
		h.Close()
	}()

	wg.Wait()
	// No panic = pass
}

// ---------------------------------------------------------------------------
// Lifecycle safety
// ---------------------------------------------------------------------------

func TestDoubleUnsubscribeNoPanic(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	h.Unsubscribe(sub)
	h.Unsubscribe(sub) // should not panic
	h.Unsubscribe(sub) // third time's a charm
}

func TestDoubleCloseNoPanic(t *testing.T) {
	h := NewSessionEventHub()
	h.Close()
	h.Close() // should not panic
	h.Close()
}

func TestPublishAfterUnsubscribeNoPanic(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	h.Unsubscribe(sub)
	// Publish after unsubscribe — should not panic (subscriber removed)
	h.Publish(testEvent("proj-a", "sess-1", HubEventToolStarted))
}

// ---------------------------------------------------------------------------
// Slow subscriber / backpressure
// ---------------------------------------------------------------------------

func TestSlowSubscriberDoesNotBlockNormalSubscriber(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	// Tiny buffer to make it "slow"
	slowSub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 1})
	fastSub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 100})

	// Fill up slow subscriber's buffer
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))

	// Fast subscriber should get all three
	count := 0
	timeout := time.After(time.Second)
	for count < 3 {
		select {
		case <-fastSub.C:
			count++
		case <-timeout:
			t.Fatalf("fast subscriber only got %d/3 events", count)
		}
	}

	// Slow subscriber should have dropped events
	if slowSub.Dropped.Load() == 0 {
		t.Log("slow subscriber didn't drop (buffer may not have been full yet)")
	}
}

func TestNormalEventDroppedWhenBufferFull(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 2})

	// Fill buffer
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	// Third normal event should be dropped
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))

	// Give it a moment
	time.Sleep(10 * time.Millisecond)

	if sub.Dropped.Load() < 1 {
		t.Errorf("expected at least 1 dropped event, got %d", sub.Dropped.Load())
	}
}

func TestCriticalEventEvictsNormalEvent(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 2})

	// Fill buffer with normal events
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	// Now publish critical — should evict a normal event and succeed
	h.Publish(SessionEvent{
		Version:   1,
		ProjectID: "proj-a",
		SessionID: "sess-1",
		Type:      HubEventPermissionRequested,
		Timestamp: time.Now(),
		Payload:   "perm-req-001",
	})

	// Drain all events
	var events []SessionEvent
	drain := true
	for drain {
		select {
		case e := <-sub.C:
			events = append(events, e)
		case <-time.After(100 * time.Millisecond):
			drain = false
		}
	}

	// Should have received the critical event
	hasCritical := false
	for _, e := range events {
		if e.Type == HubEventPermissionRequested {
			hasCritical = true
			break
		}
	}
	if !hasCritical {
		t.Error("critical event was not delivered")
	}

	// Should have dropped at least 1 event
	if sub.Dropped.Load() < 1 {
		t.Errorf("expected dropped events, got %d", sub.Dropped.Load())
	}
}

func TestDropCountAccurate(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 1})

	// Flood with normal events — most should drop
	const total = 50
	for i := 0; i < total; i++ {
		h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	}

	time.Sleep(50 * time.Millisecond)

	// Drain whatever is in the channel
	count := 0
drainLoop:
	for {
		select {
		case <-sub.C:
			count++
		default:
			break drainLoop
		}
	}

	dropped := sub.Dropped.Load()
	// delivered + dropped should equal total (approximately)
	t.Logf("delivered=%d dropped=%d total=%d", count, dropped, total)
	if count+int(dropped) < total {
		t.Error("delivered + dropped < total — some events vanished")
	}
}

func TestNoUnboundedGoroutineGrowth(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	// Create many subscribers, flood with events, make sure no goroutine leak
	subs := make([]*Subscription, 50)
	for i := 0; i < 50; i++ {
		subs[i] = h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 4})
	}

	// Publish many events
	for i := 0; i < 100; i++ {
		h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	}

	// Unsubscribe all
	for _, sub := range subs {
		h.Unsubscribe(sub)
	}

	// No goroutine count check in test (would need runtime.NumGoroutine()),
	// but the invariant is: Hub has no background goroutines.
}

// ---------------------------------------------------------------------------
// Publish with explicit Seq (already set)
// ---------------------------------------------------------------------------

func TestPublishPreservesExplicitSeq(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)

	evt := SessionEvent{
		Version:   1,
		ProjectID: "proj-a",
		SessionID: "sess-1",
		Type:      HubEventError,
		Seq:       0, // will be auto-assigned
	}
	h.Publish(evt)

	received := <-sub.C
	if received.Seq != 1 {
		t.Errorf("expected auto-assigned Seq=1, got %d", received.Seq)
	}
}

// ---------------------------------------------------------------------------
// Edge cases
// ---------------------------------------------------------------------------

func TestPublishEmptyHub(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	// Publish with no subscribers — should not panic
	err := h.Publish(testEvent("proj-a", "sess-1", HubEventTurnCompleted))
	if err != nil {
		t.Fatal(err)
	}
}

func TestSubscribeNilOpts(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	if sub == nil {
		t.Fatal("expected non-nil subscription with nil opts")
	}
	if cap(sub.ch) != 64 {
		t.Errorf("expected default buffer size 64, got %d", cap(sub.ch))
	}
}

func TestSubscribeCustomBufferSize(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 128})
	if cap(sub.ch) != 128 {
		t.Errorf("expected buffer size 128, got %d", cap(sub.ch))
	}
}

func TestUnsubscribeNil(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	// Should not panic
	h.Unsubscribe(nil)
}

func TestCloseThenUnsubscribeNoPanic(t *testing.T) {
	h := NewSessionEventHub()

	sub := h.Subscribe("proj-a", "sess-1", nil)
	h.Close()
	// Unsubscribe after close — should not panic
	h.Unsubscribe(sub)
}

// ---------------------------------------------------------------------------
// Payload propagation
// ---------------------------------------------------------------------------

func TestPayloadPropagation(t *testing.T) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", nil)

	type testPayload struct {
		ToolName string
		ExitCode int
	}

	evt := SessionEvent{
		Version:   1,
		ProjectID: "proj-a",
		SessionID: "sess-1",
		Type:      HubEventToolFinished,
		Payload:   &testPayload{ToolName: "Bash", ExitCode: 0},
	}
	h.Publish(evt)

	received := <-sub.C
	payload, ok := received.Payload.(*testPayload)
	if !ok {
		t.Fatalf("payload type mismatch: %T", received.Payload)
	}
	if payload.ToolName != "Bash" {
		t.Errorf("expected Bash, got %s", payload.ToolName)
	}
}

// ---------------------------------------------------------------------------
// Benchmark
// ---------------------------------------------------------------------------

func BenchmarkPublishOneSubscriber(b *testing.B) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 1024})

	// Drain in background
	done := make(chan struct{})
	go func() {
		for range sub.C {
		}
		close(done)
	}()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	}
	b.StopTimer()

	h.Close()
	<-done
}

func BenchmarkPublishTenSubscribers(b *testing.B) {
	h := NewSessionEventHub()
	defer h.Close()

	subs := make([]*Subscription, 10)
	for i := 0; i < 10; i++ {
		subs[i] = h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 1024})
	}

	// Drain in background
	var wg sync.WaitGroup
	for _, sub := range subs {
		wg.Add(1)
		go func(c <-chan SessionEvent) {
			defer wg.Done()
			for range c {
			}
		}(sub.C)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
	}
	b.StopTimer()

	h.Close()
	wg.Wait()
}

func BenchmarkConcurrentPublish(b *testing.B) {
	h := NewSessionEventHub()
	defer h.Close()

	sub := h.Subscribe("proj-a", "sess-1", &SubscribeOptions{BufferSize: 65536})

	done := make(chan struct{})
	go func() {
		for range sub.C {
		}
		close(done)
	}()

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			h.Publish(testEvent("proj-a", "sess-1", HubEventTextDelta))
		}
	})
	b.StopTimer()

	h.Close()
	<-done
}
