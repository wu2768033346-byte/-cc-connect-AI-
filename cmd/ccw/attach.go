package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chenhg5/cc-connect/internal/gatewayclient"
)

func runAttach(args []string) int {
	fs := flag.NewFlagSet("attach", flag.ExitOnError)
	readOnly := fs.Bool("read-only", false, "Read-only mode (no stdin forwarding)")
	fs.Parse(args)

	if fs.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Usage: ccw attach <session-id> [--read-only]\n")
		return ExitArgError
	}
	sessionID := fs.Arg(0)

	client, err := newClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw attach: %v\n", err)
		return ExitConnFailed
	}

	return attachSession(client, sessionID, *readOnly)
}

// attachSession is the shared interactive attach loop used by both
// `ccw attach` and `ccw claude` (which auto-attaches after start).
func attachSession(client *gatewayclient.HTTPClient, sessionID string, readOnly bool) int {
	// Validate session exists
	resp, err := client.SessionStatus(sessionID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw attach: cannot reach daemon: %v\n", err)
		return ExitConnFailed
	}
	if !resp.OK {
		fmt.Fprintf(os.Stderr, "ccw attach: session not found: %s\n", sessionID)
		return ExitNoSession
	}

	fmt.Fprintf(os.Stderr, "Attached to session %s\n", shortID(sessionID))
	if readOnly {
		fmt.Fprintf(os.Stderr, "Mode: read-only (no input)\n")
	} else {
		fmt.Fprintf(os.Stderr, "Type your message and press Enter to send. /quit to detach.\n")
	}
	fmt.Fprintf(os.Stderr, "───\n")

	// Subscribe to events
	eventCh, cancel, err := client.Subscribe(sessionID, "ccw-"+fmt.Sprint(time.Now().UnixNano()))
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccw attach: subscribe failed: %v\n", err)
		return ExitConnFailed
	}
	defer cancel()

	// Stdin reader goroutine
	inputCh := make(chan string, 8)
	if !readOnly {
		go func() {
			scanner := bufio.NewScanner(os.Stdin)
			for scanner.Scan() {
				inputCh <- scanner.Text()
			}
		}()
	}

	// Main event loop
	for {
		select {
		case event, ok := <-eventCh:
			if !ok {
				fmt.Fprintf(os.Stderr, "\n───\nEvent stream closed.\n")
				return ExitDisconnected
			}
			renderSSEEvent(event)

		case text, ok := <-inputCh:
			if !ok {
				continue
			}
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			// Typed commands for detach
			if text == "/quit" || text == "/detach" {
				fmt.Fprintf(os.Stderr, "\n───\nDetached. Session %s is still running.\n", shortID(sessionID))
				return ExitOK
			}
			sendResp, err := client.SendMessage(sessionID, text)
			if err != nil {
				fmt.Fprintf(os.Stderr, "send error: %v\n", err)
				continue
			}
			if !sendResp.OK {
				fmt.Fprintf(os.Stderr, "send failed: %s — %s\n", sendResp.ErrorCode, sendResp.Message)
				continue
			}
			fmt.Fprintf(os.Stderr, "[sent]\n")
		}
	}
}

// renderSSEEvent displays a single SSE event on stdout.
func renderSSEEvent(event gatewayclient.SSEEvent) {
	var sessionEvent struct {
		Version   int                    `json:"version"`
		ProjectID string                 `json:"project_id"`
		SessionID string                 `json:"session_id"`
		Seq       uint64                 `json:"seq"`
		Type      string                 `json:"event_type"`
		Payload   map[string]interface{} `json:"payload,omitempty"`
	}

	if err := json.Unmarshal([]byte(event.Data), &sessionEvent); err != nil {
		return // skip unparseable events
	}

	tag, color := eventTag(sessionEvent.Type)
	detail := eventSummary(sessionEvent.Type, sessionEvent.Payload)

	if detail != "" {
		fmt.Printf("[%s] %s %s\n", time.Now().Format("15:04:05"), colorize(tag, color), detail)
	} else {
		fmt.Printf("[%s] %s\n", time.Now().Format("15:04:05"), colorize(tag, color))
	}
}

func eventTag(typ string) (string, string) {
	switch {
	case strings.Contains(typ, "user"):
		return "YOU", "yellow"
	case strings.Contains(typ, "text"):
		return "AI", "white"
	case strings.Contains(typ, "tool"):
		return "TOOL", "yellow"
	case strings.Contains(typ, "permission"):
		return "PERM", "magenta"
	case strings.Contains(typ, "turn"):
		return "DONE", "cyan"
	case strings.Contains(typ, "status"):
		return "STAT", "green"
	case strings.Contains(typ, "error"):
		return "ERR", "red"
	case strings.Contains(typ, "process"):
		return "PROC", "blue"
	default:
		return typ, "white"
	}
}

func eventSummary(typ string, payload map[string]interface{}) string {
	if payload == nil {
		return ""
	}
	switch {
	case strings.Contains(typ, "user"):
		content, _ := payload["content"].(string)
		return content
	case strings.Contains(typ, "text"):
		content, _ := payload["content"].(string)
		if content == "" {
			content, _ = payload["text"].(string)
		}
		if content == "" {
			content, _ = payload["delta"].(string)
		}
		if len(content) > 500 {
			content = content[:500] + "..."
		}
		return content
	case strings.Contains(typ, "tool"):
		name, _ := payload["tool_name"].(string)
		status := ""
		if s, ok := payload["tool_status"].(string); ok {
			status = " " + s
		}
		return name + status
	case strings.Contains(typ, "permission"):
		tool, _ := payload["tool_name"].(string)
		reqID, _ := payload["request_id"].(string)
		if len(reqID) > 12 {
			reqID = reqID[:12] + "..."
		}
		return tool + " " + reqID
	case strings.Contains(typ, "status"):
		s, _ := payload["status"].(string)
		return s
	default:
		return ""
	}
}

func colorize(s, color string) string {
	codes := map[string]string{
		"red": "\033[31m", "green": "\033[32m", "yellow": "\033[33m",
		"blue": "\033[34m", "magenta": "\033[35m", "cyan": "\033[36m", "white": "\033[37m",
	}
	if c, ok := codes[color]; ok {
		return c + s + "\033[0m"
	}
	return s
}
