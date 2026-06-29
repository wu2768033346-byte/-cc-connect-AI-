package remoteapproval

import (
	"strings"
	"unicode"
)

// validDisplayCodeChars defines the allowed character set for display codes.
// Uppercase ASCII letters and digits only, excluding easily confused chars (I,O,0,1).
const validDisplayCodeChars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// ParseApprovalCommand parses a strict approval command from raw user text.
// Only exact "允许 <CODE>" or "拒绝 <CODE>" are accepted.
// Input containing control/zero-width/bidi characters is rejected outright.
// Returns ErrInvalidCommand for anything else.
func ParseApprovalCommand(raw string) (ApprovalCommand, error) {
	// Reject any input with dangerous control characters before normalization
	for _, r := range raw {
		if isDangerousControl(r) {
			return ApprovalCommand{}, ErrInvalidCommand
		}
	}
	// Normalize whitespace and trim
	normalized := normalizeWhitespace(raw)

	// Must have exactly one space between action and code
	parts := strings.SplitN(normalized, " ", 2)
	if len(parts) != 2 {
		return ApprovalCommand{}, ErrInvalidCommand
	}

	actionStr := parts[0]
	code := strings.TrimSpace(parts[1])

	if code == "" {
		return ApprovalCommand{}, ErrMissingDisplayCode
	}

	// Validate code characters and length
	if !isValidDisplayCode(code) {
		return ApprovalCommand{}, ErrInvalidCommand
	}

	// Determine action
	var action RemoteAction
	switch actionStr {
	case "允许":
		action = ActionAllowOnce
	case "拒绝":
		action = ActionDeny
	default:
		return ApprovalCommand{}, ErrInvalidCommand
	}

	return ApprovalCommand{Action: action, DisplayCode: DisplayCode(code)}, nil
}

// normalizeWhitespace collapses all whitespace sequences into single spaces
// and trims leading/trailing whitespace.  Also strips zero-width and control
// characters.
func normalizeWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if isDangerousControl(r) {
			continue // strip zero-width, control chars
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

// isDangerousControl returns true for zero-width, bidirectional override,
// and other dangerous control characters.
func isDangerousControl(r rune) bool {
	if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
		return true
	}
	// Zero-width, bidi override, BOM, word joiners — all dangerous
	switch r {
	case 0x200B, 0x200C, 0x200D, 0x200E, 0x200F, // zero-width
		0x202A, 0x202B, 0x202C, 0x202D, 0x202E, // bidi override
		0x2060, 0x2061, 0x2062, 0x2063, 0x2064, // word joiner
		0xFEFF: // BOM / ZWNBSP
		return true
	}
	return false
}

// isValidDisplayCode checks that the code consists only of allowed characters
// and has a valid length (6-8 characters).
func isValidDisplayCode(code string) bool {
	if len(code) < 6 || len(code) > 8 {
		return false
	}
	upper := strings.ToUpper(code)
	for _, r := range upper {
		if !strings.ContainsRune(validDisplayCodeChars, r) {
			return false
		}
	}
	return true
}

// ValidateDisplayCodeNormalized normalizes and validates a display code.
// Codes are case-insensitive and compared after uppercasing.
func ValidateDisplayCodeNormalized(code DisplayCode) DisplayCode {
	return DisplayCode(strings.ToUpper(string(code)))
}

// RejectAmbiguousTerms checks if the input text matches any common
// ambiguous approval phrases that should NOT be treated as valid commands.
// Returns true if the text looks like an ambiguous approval attempt.
func RejectAmbiguousTerms(raw string) bool {
	normalized := normalizeWhitespace(raw)
	lower := strings.ToLower(normalized)

	ambiguous := []string{
		"是", "好", "可以", "ok", "yes", "允许", "拒绝",
		"approve", "deny", "agree", "accept",
	}
	for _, a := range ambiguous {
		if lower == a {
			return true
		}
	}

	// Reject known disallowed phrases
	disallowed := []string{
		"允许全部", "允许所有", "永久允许", "always allow", "allow all",
		"全部允许", "始终允许", "总是允许",
	}
	for _, d := range disallowed {
		if strings.Contains(lower, d) {
			return true
		}
	}

	return false
}
