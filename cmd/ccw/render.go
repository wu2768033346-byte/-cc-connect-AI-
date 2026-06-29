package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chenhg5/cc-connect/internal/gatewayclient"
	"golang.org/x/term"
)

// sensitiveFields are payload keys that must NEVER be displayed.
var sensitiveFields = map[string]bool{
	"toolinputraw": true, "command": true, "prompt": true,
	"api_key": true, "token": true, "authorization": true,
	"reply_ctx": true, "context_token": true, "file_content": true,
	"user_id": true,
}

type renderer struct {
	noColor  bool
	verbose  bool
	seq      uint64
	termWidth int
}

func newRenderer(noColor, verbose bool) *renderer {
	w := 80
	if term.IsTerminal(int(os.Stdout.Fd())) {
		if tw, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && tw > 0 {
			w = tw
		}
	} else {
		noColor = true // auto-disable colors when piped
	}
	return &renderer{noColor: noColor, verbose: verbose, termWidth: w}
}

func (r *renderer) render(evt gatewayclient.Event) {
	r.seq++
	ts := time.Now().Format("15:04:05")
	label, style := r.eventLabel(evt.Type)
	detail := r.eventDetail(evt, style)

	if r.verbose {
		fmt.Printf("[%s] #%d %-12s %s %s  proj=%s sess=%s\n",
			ts, evt.Seq, label, detail,
			r.color(style, "●"), evt.ProjectID, evt.SessionID)
	} else {
		fmt.Printf("[%s] %s %s\n", ts, r.color(style, r.fixedWidth(label, 12)), detail)
	}
}

func (r *renderer) eventLabel(typ string) (string, string) {
	switch typ {
	case "turn.started": return "TURN", "cyan"
	case "turn.completed": return "TURN", "green"
	case "text.started": return "TEXT", "white"
	case "text.delta": return "TEXT", "white"
	case "text.completed": return "TEXT", "green"
	case "tool.started": return "TOOL", "yellow"
	case "tool.progress": return "TOOL", "yellow"
	case "tool.finished": return "TOOL", "green"
	case "permission.requested": return "APPROVAL", "magenta"
	case "permission.resolved": return "APPROVAL", "blue"
	case "error": return "ERROR", "red"
	default: return "UNKNOWN", "white"
	}
}

func (r *renderer) eventDetail(evt gatewayclient.Event, style string) string {
	switch evt.Type {
	case "turn.started":
		fmt.Fprintf(os.Stderr, "CCW_EVENT_TURN_STARTED=true\n")
		return "started"
	case "turn.completed":
		fmt.Fprintf(os.Stderr, "CCW_EVENT_TURN_COMPLETED=true\n")
		outcome := "completed"
		if evt.Payload != nil {
			if o, ok := evt.Payload["outcome"].(string); ok { outcome = o }
		}
		return outcome
	case "tool.started":
		name := ""
		if evt.Payload != nil {
			if n, ok := evt.Payload["tool_name"].(string); ok { name = n }
		}
		return name + " started"
	case "tool.finished":
		return "finished"
	case "permission.requested":
		pid := r.shortID(evt)
		tool := ""
		if evt.Payload != nil {
			if n, ok := evt.Payload["tool_name"].(string); ok { tool = n }
		}
		// Machine-readable marker to stderr
		fmt.Fprintf(os.Stderr, "CCW_EVENT_PERMISSION_REQUESTED=true\n")
		fmt.Fprintf(os.Stderr, "CCW_PERMISSION_ID_SHORT=%s\n", pid)
		return fmt.Sprintf("requested %s %s", tool, pid)
	case "permission.resolved":
		pid := r.shortID(evt)
		dec := ""
		if evt.Payload != nil {
			if d, ok := evt.Payload["decision"].(string); ok { dec = d }
		}
		// Machine-readable marker to stderr
		fmt.Fprintf(os.Stderr, "CCW_EVENT_PERMISSION_RESOLVED=true\n")
		fmt.Fprintf(os.Stderr, "CCW_PERMISSION_ACTION=%s\n", dec)
		fmt.Fprintf(os.Stderr, "CCW_PERMISSION_ID_SHORT=%s\n", pid)
		// Normalize decision display: "allow" → "allowed", "deny" → "denied"
		displayDec := dec
		if dec == "allow" { displayDec = "allowed" }
		if dec == "deny" { displayDec = "denied" }
		return fmt.Sprintf("%-7s %s", displayDec, pid)
	case "error":
		return r.color("red", "error")
	default:
		if r.verbose && evt.Payload != nil {
			return fmt.Sprintf("%v", sanitizePayload(evt.Payload))
		}
		return ""
	}
}

func (r *renderer) shortID(evt gatewayclient.Event) string {
	if evt.Payload != nil {
		if pid, ok := evt.Payload["permission_id"].(string); ok && len(pid) >= 8 {
			return pid[:8] + "..."
		}
	}
	return ""
}

func sanitizePayload(p map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{})
	for k, v := range p {
		if sensitiveFields[strings.ToLower(k)] {
			continue
		}
		out[k] = v
	}
	return out
}

func (r *renderer) color(code, s string) string {
	if r.noColor { return s }
	codes := map[string]string{
		"red": "\033[31m", "green": "\033[32m", "yellow": "\033[33m",
		"blue": "\033[34m", "magenta": "\033[35m", "cyan": "\033[36m", "white": "\033[37m",
	}
	if c, ok := codes[code]; ok { return c + s + "\033[0m" }
	return s
}

func (r *renderer) fixedWidth(s string, w int) string {
	if len(s) < w { return s + strings.Repeat(" ", w-len(s)) }
	return s[:w]
}

func (r *renderer) printError(msg string) {
	fmt.Fprintf(os.Stderr, "%s\n", r.color("red", msg))
}

func (r *renderer) printStatus(msg string) {
	fmt.Fprintf(os.Stderr, "%s\n", msg)
}
