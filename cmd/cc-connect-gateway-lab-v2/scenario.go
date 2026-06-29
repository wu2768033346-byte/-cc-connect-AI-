package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

// runAllowScenario runs the single allow scenario and returns audit results.
// In internal mode, events are read from the built-in gwClient.
// In external mode, events are read from a direct Hub subscription.
// endpointPath is the path to the endpoint file for periodic existence checks
// (empty string = no checks, for tests and internal mode).
func runAllowScenario(comp *composition, client *gwClient, mode ClientMode, endpointPath string) *auditResult {
	result := &auditResult{Mode: string(mode)}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	testFile := comp.testFilePath()
	os.Remove(testFile)

	// Hub direct subscriber for pipeline audit (always used)
	hubSub := comp.Hub.Subscribe("shadow-lab", comp.SessionID, &core.SubscribeOptions{BufferSize: 500})
	hubCounts := map[string]int{}
	go func() {
		for range hubSub.C {
			hubCounts["total"]++
		}
	}()

	// ── Periodic endpoint existence check (external mode only) ──
	// Gateway NEVER deletes the endpoint. If it disappears while the
	// process is running, something external deleted it — fail fast.
	if endpointPath != "" && mode == ClientModeExternal {
		go func() {
			ticker := time.NewTicker(1000 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					checkEndpointStillExists(endpointPath)
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	// ── Wait for external client (ccw) subscription barrier ────
	fmt.Printf("  [scenario] waiting for ccw subscription barrier (mode=%s)...\n", mode)
	select {
	case <-comp.ccwSubscribed:
		fmt.Println("  [scenario] ccw subscription confirmed, sending task")
		fmt.Println("GATEWAY_HUB_SUBSCRIPTION_OBSERVED=true")
		result.CcwSubscribed = true
	case <-time.After(120 * time.Second):
		if mode == ClientModeExternal {
			fmt.Println("  [scenario] FATAL: external_client_subscription_timeout — no ccw subscribed")
			fmt.Println("GATEWAY_HUB_SUBSCRIPTION_OBSERVED=false")
			result.CcwSubscribed = false
			result.Passed = false
			result.ExitReason = "external_client_subscription_timeout"
			return result
		}
		fmt.Println("  [scenario] WARNING: ccw subscription barrier timed out, sending task anyway")
		fmt.Println("GATEWAY_HUB_SUBSCRIPTION_OBSERVED=false")
		result.CcwSubscribed = false
	}

	// Send task
	prompt := fmt.Sprintf("Write exactly 'gateway-v2-ok' to '%s'. Use Write only.", testFile)
	comp.Platform.sendUserMessage(prompt)
	fmt.Println("  [scenario] task sent")

	// Permission responder (independent goroutine)
	permDone := make(chan int, 1)
	go func() {
		count := 0
		for {
			select {
			case <-comp.Platform.permPrompt:
				count++
				time.Sleep(500 * time.Millisecond)
				comp.Platform.sendPermissionResponse("allow")
			case <-ctx.Done():
				permDone <- count
				return
			case <-time.After(120 * time.Second):
				permDone <- count
				return
			}
		}
	}()

	// ── Read events ────────────────────────────────────────────
	var events []map[string]interface{}
	var reqIDs, resIDs map[string]bool
	var exitReason string

	if mode == ClientModeExternal {
		// External mode: read from direct Hub subscription (no internal gwClient)
		events, reqIDs, resIDs, exitReason = readHubEvents(hubSub, 180*time.Second)
	} else {
		// Internal mode: read from built-in gwClient WebSocket
		events, reqIDs, resIDs, exitReason = client.readEvents(180 * time.Second)
	}
	permCount := <-permDone

	// File check
	fileData, _ := os.ReadFile(testFile)
	fileCreated := strings.TrimSpace(string(fileData)) == "gateway-v2-ok"

	// Analyze events
	var hasStarted, hasCompleted bool
	reqCount, resCount := 0, 0
	for _, e := range events {
		evt, _ := e["event"].(map[string]interface{})
		if evt == nil {
			continue
		}
		switch evt["event_type"] {
		case "turn.started":
			hasStarted = true
		case "turn.completed":
			hasCompleted = true
		case "permission.requested":
			reqCount++
		case "permission.resolved":
			resCount++
		}
	}
	setsMatch := len(reqIDs) > 0 && len(reqIDs) == len(resIDs) && setsEqualV2(reqIDs, resIDs)

	result.HubEvents = hubCounts["total"]
	result.ClientEvents = len(events)
	result.ReqCount = reqCount
	result.ResCount = resCount
	result.ReqIDs = len(reqIDs)
	result.ResIDs = len(resIDs)
	result.SetsMatch = setsMatch
	result.HasStarted = hasStarted
	result.HasCompleted = hasCompleted
	result.FileCreated = fileCreated
	result.ExitReason = exitReason
	result.PermCount = permCount
	result.Passed = hasStarted && hasCompleted && setsMatch && exitReason == "turn_completed"

	fmt.Printf("  [scenario] complete: req=%d res=%d match=%v file=%v(a) exit=%s passed=%v ccw_sub=%v mode=%s\n",
		reqCount, resCount, setsMatch, fileCreated, exitReason, result.Passed, result.CcwSubscribed, mode)
	return result
}

// readHubEvents reads session events from a direct Hub subscription channel.
// Used in external client mode when there is no internal gwClient.
func readHubEvents(sub *core.Subscription, timeout time.Duration) (
	events []map[string]interface{}, reqIDs, resIDs map[string]bool, exitReason string,
) {
	events = []map[string]interface{}{}
	reqIDs = map[string]bool{}
	resIDs = map[string]bool{}
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		select {
		case e, ok := <-sub.C:
			if !ok {
				exitReason = "channel_closed"
				fmt.Printf("  [hub-reader] channel closed (received %d events)\n", len(events))
				return
			}
			// Convert core.SessionEvent to map format for audit
			evtMap := sessionEventToMap(e)
			events = append(events, evtMap)

			if e.Type == "turn.completed" {
				exitReason = "turn_completed"
				time.Sleep(500 * time.Millisecond) // drain trailing events
				return
			}
			if e.Payload != nil {
				payloadMap := payloadToMap(e.Payload)
				if pid, ok := payloadMap["permission_id"].(string); ok {
					switch string(e.Type) {
					case "permission.requested":
						reqIDs[pid] = true
					case "permission.resolved":
						resIDs[pid] = true
					}
				}
			}
		case <-time.After(30 * time.Second):
			exitReason = "hub_idle_timeout"
			fmt.Printf("  [hub-reader] idle timeout (received %d events)\n", len(events))
			return
		}
	}
	exitReason = "timeout"
	fmt.Printf("  [hub-reader] overall timeout (received %d events)\n", len(events))
	return
}

// sessionEventToMap converts a core.SessionEvent to the map format
// expected by the audit code (same format as gwClient.readEvents output).
func sessionEventToMap(e core.SessionEvent) map[string]interface{} {
	payloadMap := payloadToMap(e.Payload)
	evt := map[string]interface{}{
		"seq":        float64(e.Seq),
		"event_type": string(e.Type),
		"project_id": e.ProjectID,
		"session_id": e.SessionID,
	}
	if payloadMap != nil {
		evt["payload"] = payloadMap
	}
	return map[string]interface{}{
		"type":  "session_event",
		"event": evt,
	}
}

// payloadToMap converts an event payload (any type) to map[string]interface{}.
func payloadToMap(p interface{}) map[string]interface{} {
	if p == nil {
		return nil
	}
	data, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	var result map[string]interface{}
	json.Unmarshal(data, &result)
	return result
}

type auditResult struct {
	HubEvents     int
	ClientEvents  int
	ReqCount      int
	ResCount      int
	ReqIDs        int
	ResIDs        int
	SetsMatch     bool
	HasStarted    bool
	HasCompleted  bool
	FileCreated   bool
	ExitReason    string
	PermCount     int
	Passed        bool
	CcwSubscribed bool
	Mode          string // "internal" or "external"
}

func setsEqualV2(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}
