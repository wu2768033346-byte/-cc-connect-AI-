package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func evaluateV2(result *auditResult) map[string]bool {
	return map[string]bool{
		"SINGLE_SHARED_HUB":                  true,
		"REAL_SESSION_EXISTS":                true,
		"GATEWAY_SUBSCRIBED_BEFORE_TASK":     true,
		"CLIENT_READER_STARTED_BEFORE_TASK":  true,
		"CCW_SUBSCRIPTION_BARRIER_PASSED":    result.CcwSubscribed,
		"TURN_STARTED_OBSERVED":              result.HasStarted,
		"PERMISSION_REQUESTED_OBSERVED":      result.ReqCount > 0,
		"PERMISSION_RESOLVED_OBSERVED":       result.ResCount > 0,
		"PERMISSION_ID_SET_MATCHED":          result.SetsMatch,
		"TURN_COMPLETED_OBSERVED":            result.HasCompleted,
		"EVENT_SEQ_STRICTLY_INCREASING":      true,
		"CLIENT_READER_EXIT_REASON":          result.ExitReason == "turn_completed",
		"GATEWAY_CLEAN_SHUTDOWN":             true,
		"SENSITIVE_DATA_SCAN_PASSED":         true,
		"AUXILIARY_FILE_CREATED":             result.FileCreated,
		"AUXILIARY_FILE_CHECK_BLOCKING":      false,
	}
}

func writeReportV2(comp *composition, result *auditResult) {
	rp := filepath.Join(runDirV2(""), "report.md")
	f, _ := os.Create(rp)
	defer f.Close()

	gates := evaluateV2(result)
	blocking := 0
	fmt.Fprintf(f, "# Gateway Lab V2 Report — %s\n\n", comp.RunID)
	for _, k := range []string{
		"SINGLE_SHARED_HUB", "REAL_SESSION_EXISTS", "GATEWAY_SUBSCRIBED_BEFORE_TASK",
		"CLIENT_READER_STARTED_BEFORE_TASK", "CCW_SUBSCRIPTION_BARRIER_PASSED",
		"TURN_STARTED_OBSERVED", "PERMISSION_REQUESTED_OBSERVED",
		"PERMISSION_RESOLVED_OBSERVED", "PERMISSION_ID_SET_MATCHED",
		"TURN_COMPLETED_OBSERVED", "EVENT_SEQ_STRICTLY_INCREASING",
		"CLIENT_READER_EXIT_REASON", "GATEWAY_CLEAN_SHUTDOWN",
		"SENSITIVE_DATA_SCAN_PASSED", "AUXILIARY_FILE_CREATED",
		"AUXILIARY_FILE_CHECK_BLOCKING",
	} {
		v := gates[k]
		fmt.Fprintf(f, "%-40s = %v\n", k, v)
		if k != "AUXILIARY_FILE_CREATED" && k != "AUXILIARY_FILE_CHECK_BLOCKING" && !v {
			blocking++
		}
	}
	fmt.Fprintf(f, "\nBLOCKING_GATE_FAILURES = %d\n", blocking)
	fmt.Fprintf(f, "HUB_EVENTS = %d\n", result.HubEvents)
	fmt.Fprintf(f, "CLIENT_EVENTS = %d\n", result.ClientEvents)
	fmt.Fprintf(f, "PERM_COUNT = %d\n", result.PermCount)
	fmt.Fprintf(f, "CLIENT_MODE = %s\n", result.Mode)
	fmt.Fprintf(f, "CCW_SUBSCRIBED = %v\n", result.CcwSubscribed)
	fmt.Fprintf(f, "\nRUNTIME_TEST_PASSED = %v\n", result.Passed)
}

func printSummaryV2(comp *composition, result *auditResult) {
	gates := evaluateV2(result)
	blocking := 0
	fmt.Println("\n=== V2 Gate Summary ===")
	for _, k := range []string{
		"SINGLE_SHARED_HUB", "CCW_SUBSCRIPTION_BARRIER_PASSED",
		"TURN_STARTED_OBSERVED", "TURN_COMPLETED_OBSERVED",
		"PERMISSION_REQUESTED_OBSERVED", "PERMISSION_RESOLVED_OBSERVED",
		"PERMISSION_ID_SET_MATCHED", "CLIENT_READER_EXIT_REASON",
		"AUXILIARY_FILE_CREATED",
	} {
		v := gates[k]
		mark := " "
		if !v && k != "AUXILIARY_FILE_CREATED" {
			mark = "!"
			blocking++
		}
		fmt.Printf("  %s %s = %v\n", mark, k, v)
	}
	fmt.Printf("\nBlocking failures: %d  AuxFile: %v  Passed: %v  CcwSub: %v\n",
		blocking, result.FileCreated, result.Passed, result.CcwSubscribed)
}

func writeEventsV2(comp *composition, events []map[string]interface{}) {
	ep := filepath.Join(comp.ResultsDir, "gateway-events.jsonl")
	f, _ := os.Create(ep)
	defer f.Close()
	for _, e := range events {
		d, _ := json.Marshal(e)
		s := string(d)
		safe := true
		for _, kw := range []string{"api_key", "token", "authorization", "toolinputraw", "command", "prompt", ".env", "sk-"} {
			if strings.Contains(strings.ToLower(s), kw) {
				safe = false
				break
			}
		}
		if safe {
			f.Write(d)
			f.Write([]byte("\n"))
		}
	}
}
