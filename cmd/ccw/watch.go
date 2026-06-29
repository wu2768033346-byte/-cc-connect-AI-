package main

import (
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/chenhg5/cc-connect/internal/gatewayclient"
)

func runWatchLegacy(args []string) int {
	cfg, err := parseConfig(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw watch: %v\n", err)
		return ExitArgError
	}
	return runWatch(cfg)
}

func runWatch(cfg *config) int {
	r := newRenderer(cfg.NoColor, cfg.Verbose)

	// Connect
	client, err := gatewayclient.New(cfg.URL, cfg.Token)
	if err != nil {
		r.printError(fmt.Sprintf("connect: %v", err))
		return 6
	}
	defer client.Close()

	// Hello
	if err := client.Hello(); err != nil {
		r.printError(fmt.Sprintf("hello: %v", err))
		return 5
	}
	// Machine-readable state markers (stderr, no secrets)
	r.printStatus("CCW_CONNECTED=true")
	if cfg.Verbose {
		r.printStatus("connected to " + cfg.URL)
	}

	// Subscribe
	if err := client.Subscribe(cfg.Project, cfg.Session); err != nil {
		if err == gatewayclient.ErrSessionNotFound {
			r.printError("session not found")
			return 4
		}
		r.printError(fmt.Sprintf("subscribe: %v", err))
		return 3
	}
	r.printStatus("CCW_HELLO_RECEIVED=true")
	r.printStatus("CCW_SUBSCRIBED=true")
	r.printStatus(fmt.Sprintf("watching %s/%s", cfg.Project, cfg.Session))

	// Signal handling
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	go func() {
		<-sigCh
		client.Close()
		os.Exit(130)
	}()

	// Read loop with reconnect
	r.printStatus("CCW_WATCH_LOOP_STARTED=true")
	reconnects := 0
	maxReconn := 3
	if cfg.NoReconn {
		maxReconn = 0
	}

	lastSeq := uint64(0)
	for {
		evt, err := client.ReadEvent()
		if err != nil {
			r.printStatus(fmt.Sprintf("CCW_CONNECTION_CLOSED_REASON=%v", err))
			if reconnects < maxReconn {
				reconnects++
				r.printError(fmt.Sprintf("disconnected, reconnecting (%d/%d)...", reconnects, maxReconn))
				r.printStatus("Gateway v1 does not support replay; events during disconnection may be missing.")
				if err := client.Reconnect(cfg.Token); err != nil {
					r.printError(fmt.Sprintf("reconnect failed: %v", err))
					return 7
				}
				if err := client.Hello(); err != nil {
					return 5
				}
				if err := client.Subscribe(cfg.Project, cfg.Session); err != nil {
					return 3
				}
				continue
			}
			r.printError(fmt.Sprintf("connection lost: %v", err))
			return 7
		}
		if evt.Seq > 0 {
			if evt.Seq <= lastSeq {
				r.printError(fmt.Sprintf("protocol error: seq regression %d→%d", lastSeq, evt.Seq))
				return 5
			}
			lastSeq = evt.Seq
		}
		r.render(evt)

		// One-turn mode: exit cleanly after receiving turn.completed
		if cfg.OneTurn && evt.Type == "turn.completed" {
			r.printStatus("CCW_EXIT_TRIGGER=turn_completed")
			// Flush any buffered output
			time.Sleep(200 * time.Millisecond)
			// Send normal WebSocket close frame (1000)
			r.printStatus("CCW_CLOSE_FRAME_SENT=true")
			client.Close()
			r.printStatus("CCW_NORMAL_CLOSE=true")
			return 0
		}
	}
}
