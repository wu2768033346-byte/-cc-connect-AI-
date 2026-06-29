package core

import (
	"errors"
	"fmt"

	"github.com/chenhg5/cc-connect/core/identity"
)

// ErrNilSessionManager is returned when a nil SessionManager is passed to
// the adapter constructor.
var ErrNilSessionManager = errors.New("session manager must not be nil")

// SessionManagerCatalogAdapter implements identity.SessionCatalog using a
// real SessionManager. It enforces project-scoped identity checks without
// copying, caching, or modifying session state.
//
// The adapter is read-only: it never creates, deletes, or modifies sessions.
// It is safe for concurrent use (SessionManager methods are thread-safe).
//
// Dependency direction:
//
//	core → core/identity  (no cycle)
//	core/identity ⊅ core  (identity package does not import core)
type SessionManagerCatalogAdapter struct {
	project  identity.ProjectKey
	sessions *SessionManager
}

// NewSessionManagerCatalogAdapter creates a new adapter.
// Returns an error if project is empty or sessions is nil.
func NewSessionManagerCatalogAdapter(project identity.ProjectKey, sessions *SessionManager) (*SessionManagerCatalogAdapter, error) {
	if err := identity.ValidProjectKey(project); err != nil {
		return nil, fmt.Errorf("session catalog adapter: %w", err)
	}
	if sessions == nil {
		return nil, ErrNilSessionManager
	}
	return &SessionManagerCatalogAdapter{
		project:  project,
		sessions: sessions,
	}, nil
}

// ProjectExists returns true only when project exactly matches the
// adapter's configured project. Case-sensitive. Returns false for
// empty ProjectKey.
func (a *SessionManagerCatalogAdapter) ProjectExists(project identity.ProjectKey) bool {
	return project == a.project
}

// SessionExists returns true only when all of the following hold:
//  1. identity.Project == adapter.project (cross-project isolation)
//  2. identity.Session is non-empty
//  3. A Session with that ID exists in the SessionManager
//
// It uses SessionManager.FindByID for thread-safe, lock-protected lookup.
// It does NOT use AgentSessionID, work_dir, session name, or userKey.
func (a *SessionManagerCatalogAdapter) SessionExists(identity identity.SessionIdentity) bool {
	if identity.Project != a.project {
		return false
	}
	if identity.Session == "" {
		return false
	}
	return a.sessions.FindByID(string(identity.Session)) != nil
}
