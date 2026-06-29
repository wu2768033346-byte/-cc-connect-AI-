package main

import (
	"flag"
	"fmt"
	"os"
	"time"
)

// compRunID is the RunID for this execution.
var compRunID = time.Now().Format("20060102-150405")

// ClientMode controls whether the lab starts its own internal WebSocket client.
type ClientMode string

const (
	ClientModeInternal ClientMode = "internal"
	ClientModeExternal ClientMode = "external"
)

func main() {
	runID := flag.String("run-id", "", "Run ID from orchestration script")
	endpointFile := flag.String("endpoint-file", "", "Path to write machine-readable endpoint JSON when listener is ready")
	externalClient := flag.Bool("external-client", false, "External client mode: disable internal gwClient, wait for external ccw")
	flag.Parse()

	mode := ClientModeInternal
	if *externalClient {
		mode = ClientModeExternal
	}
	if *runID != "" && !*externalClient {
		mode = ClientModeExternal
	}

	fmt.Printf("STARTUP_RUN_ID=%s\n", *runID)
	fmt.Printf("STARTUP_ENDPOINT_FILE_PROVIDED=%v\n", *endpointFile != "")
	fmt.Printf("STARTUP_EXTERNAL_CLIENT_MODE=%v\n", mode == ClientModeExternal)
	fmt.Printf("STARTUP_CLIENT_MODE=%s\n", mode)

	if mode == ClientModeExternal && *runID != "" {
		compRunID = *runID
	}

	if mode == ClientModeExternal && *endpointFile == "" {
		fmt.Fprintf(os.Stderr, "FATAL: endpoint_file_argument_missing\n")
		os.Exit(1)
	}

	comp, err := buildComposition(mode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
	defer comp.Hub.Close()
	defer comp.Gateway.Close()

	listenerAddr := comp.Gateway.Addr()
	fmt.Printf("STARTUP_LISTENER_BOUND=%v\n", listenerAddr != "" && listenerAddr != "127.0.0.1:0")

	// ── Write endpoint file ─────────────────────────────────────
	if *endpointFile != "" {
		fmt.Printf("STARTUP_ENDPOINT_PATH=%s\n", *endpointFile)
		if err := writeEndpointFile(*endpointFile, comp); err != nil {
			fmt.Fprintf(os.Stderr, "FATAL: endpoint file: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("STARTUP_ENDPOINT_PUBLISHED=true\n")

		// ── IMMEDIATE post-write verification ─────────────────
		verifyEndpointExists(*endpointFile)
	} else {
		fmt.Printf("STARTUP_ENDPOINT_PUBLISHED=false\n")
	}

	// ── Client connection ───────────────────────────────────────
	var client *gwClient
	if mode == ClientModeInternal {
		fmt.Printf("STARTUP_INTERNAL_GATEWAY_CLIENT_STARTED=true\n")
		client, err = dialGatewayClient(comp.Token, comp.Gateway.Addr())
		if err != nil {
			fmt.Fprintf(os.Stderr, "FATAL: dial: %v\n", err)
			os.Exit(1)
		}
		defer client.Close()
		if err := client.subscribe("shadow-lab", comp.SessionID); err != nil {
			fmt.Fprintf(os.Stderr, "FATAL: subscribe: %v\n", err)
			os.Exit(1)
		}
	} else {
		fmt.Printf("STARTUP_INTERNAL_GATEWAY_CLIENT_STARTED=false\n")
	}

	// ── Run scenario ────────────────────────────────────────────
	result := runAllowScenario(comp, client, mode, *endpointFile)

	writeReportV2(comp, result)
	printSummaryV2(comp, result)

	if !result.Passed {
		os.Exit(1)
	}
	time.Sleep(1 * time.Second)
	// NOTE: Gateway NEVER deletes the endpoint file.
	// The orchestration script owns all endpoint lifecycle management.
}
