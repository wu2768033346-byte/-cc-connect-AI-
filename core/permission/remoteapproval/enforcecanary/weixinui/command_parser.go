// Package weixinui provides synthetic WeChat enforcement UI components.
// NEVER imports RemotePermissionBridge, AgentSession, core.Engine, or pending.
package weixinui

import (
	"strings"
	"unicode"

	"github.com/chenhg5/cc-connect/core/permission/remoteapproval"
	"github.com/chenhg5/cc-connect/core/permission/remoteapproval/enforcecanary"
)

// ParseEnforceCommand parses a strict enforcement command.
// Only "执行允许 <6-8 char code>" or "执行拒绝 <6-8 char code>" are accepted.
// Shadow commands ("允许 CODE") are explicitly rejected.
func ParseEnforceCommand(raw string) (enforcecanary.EnforceAction, remoteapproval.DisplayCode, error) {
	// Reject input with dangerous control characters
	for _, r := range raw {
		if isDangerousControl(r) {
			return "", "", ErrInvalidCommand
		}
	}
	normalized := normalizeWhitespace(raw)
	parts := strings.SplitN(normalized, " ", 3)
	if len(parts) != 3 {
		return "", "", ErrInvalidCommand
	}

	actionStr := parts[0] + " " + parts[1] // "执行允许" or "执行拒绝"
	code := strings.TrimSpace(parts[2])

	if code == "" || len(code) < 6 || len(code) > 8 {
		return "", "", ErrInvalidCommand
	}
	if !isValidDisplayCode(code) {
		return "", "", ErrInvalidCommand
	}

	var action enforcecanary.EnforceAction
	switch actionStr {
	case "执行允许":
		action = enforcecanary.ActionAllowOnce
	case "执行拒绝":
		action = enforcecanary.ActionDeny
	default:
		return "", "", ErrInvalidCommand
	}

	return action, remoteapproval.DisplayCode(code), nil
}

// RejectShadowCommand returns true if the input looks like a Shadow command
// that should NOT be interpreted as Enforce.
func RejectShadowCommand(raw string) bool {
	normalized := normalizeWhitespace(raw)
	return strings.HasPrefix(normalized, "允许 ") || strings.HasPrefix(normalized, "拒绝 ")
}

// RejectAmbiguousEnforce returns true for malformed enforce-like attempts.
func RejectAmbiguousEnforce(raw string) bool {
	normalized := normalizeWhitespace(raw)
	lower := strings.ToLower(normalized)
	ambiguous := []string{"执行允许", "执行拒绝", "执行允许全部", "执行允许所有", "执行永久允许"}
	for _, a := range ambiguous {
		if lower == a {
			return true
		}
	}
	return false
}

func normalizeWhitespace(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if isDangerousControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		} else {
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

func isDangerousControl(r rune) bool {
	if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
		return true
	}
	switch r {
	case 0x200B, 0x200C, 0x200D, 0x200E, 0x200F, 0x202A, 0x202B, 0x202C, 0x202D, 0x202E, 0xFEFF:
		return true
	}
	return false
}

func isValidDisplayCode(code string) bool {
	if len(code) < 6 || len(code) > 8 {
		return false
	}
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	upper := strings.ToUpper(code)
	for _, r := range upper {
		if !strings.ContainsRune(chars, r) {
			return false
		}
	}
	return true
}

// ErrInvalidCommand is returned for malformed enforce commands.
var ErrInvalidCommand = errInvalidCommand{}

type errInvalidCommand struct{}

func (e errInvalidCommand) Error() string { return "enforcecanary/weixinui: invalid enforce command format" }
