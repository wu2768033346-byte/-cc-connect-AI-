package identity

import (
	"errors"
	"fmt"
	"strings"
)

// ErrEmptyProjectKey is returned when a project name is empty.
var ErrEmptyProjectKey = errors.New("project key must not be empty")

// ErrDuplicateProjectKey is returned when duplicate project names are detected.
type ErrDuplicateProjectKey struct {
	Name string
}

func (e *ErrDuplicateProjectKey) Error() string {
	return fmt.Sprintf("duplicate project key: %q", e.Name)
}

// ValidateUniqueProjectKeys checks that all project names are non-empty
// and unique. Comparison is case-sensitive (matching cc-connect's TOML
// config behavior, where "Qlib-ETF" and "qlib-etf" are distinct entries).
//
// An empty slice is valid (returns nil).
func ValidateUniqueProjectKeys(names []string) error {
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			return ErrEmptyProjectKey
		}
		if seen[name] {
			return &ErrDuplicateProjectKey{Name: name}
		}
		seen[name] = true
	}
	return nil
}

// ValidProjectKey checks a single key is non-empty and has no leading/trailing whitespace.
func ValidProjectKey(key ProjectKey) error {
	s := strings.TrimSpace(string(key))
	if s == "" {
		return ErrEmptyProjectKey
	}
	if s != string(key) {
		return fmt.Errorf("project key has leading or trailing whitespace: %q", string(key))
	}
	return nil
}
