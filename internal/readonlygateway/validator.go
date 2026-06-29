package readonlygateway

import (
	"fmt"
	"sync"

	"github.com/chenhg5/cc-connect/core/identity"
)

// projectEntry maps a project key to its live session catalog.
// The catalog is consulted in real time for every SessionExists check —
// no session state is cached or duplicated by the gateway.
type projectEntry struct {
	catalog identity.SessionCatalog
}

// multiProjectCatalog implements identity.SessionCatalog across multiple
// registered projects. It dispatches to the correct per-project catalog.
type multiProjectCatalog struct {
	mu       sync.RWMutex
	projects map[string]*projectEntry
}

func newMultiProjectCatalog() *multiProjectCatalog {
	return &multiProjectCatalog{
		projects: make(map[string]*projectEntry),
	}
}

// registerProject adds or replaces a project entry.  Registering the same
// project key with the same catalog pointer is idempotent.  Registering a
// different catalog for an existing project returns an error to prevent
// silent misconfiguration.
func (m *multiProjectCatalog) registerProject(key identity.ProjectKey, catalog identity.SessionCatalog) error {
	if err := identity.ValidProjectKey(key); err != nil {
		return fmt.Errorf("readonlygateway: invalid project key: %w", err)
	}
	if catalog == nil {
		return fmt.Errorf("readonlygateway: catalog must not be nil for project %q", key)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	k := string(key)
	if existing, ok := m.projects[k]; ok {
		// Same catalog pointer → idempotent.
		if existing.catalog == interfacePtr(catalog) {
			return nil
		}
		return fmt.Errorf("readonlygateway: project %q is already registered with a different catalog", key)
	}
	m.projects[k] = &projectEntry{catalog: catalog}
	return nil
}

func (m *multiProjectCatalog) getEntry(key identity.ProjectKey) *projectEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.projects[string(key)]
}

// allProjectKeys returns a snapshot of currently registered project keys.
func (m *multiProjectCatalog) allProjectKeys() []identity.ProjectKey {
	m.mu.RLock()
	defer m.mu.RUnlock()
	keys := make([]identity.ProjectKey, 0, len(m.projects))
	for k := range m.projects {
		keys = append(keys, identity.ProjectKey(k))
	}
	return keys
}

// ProjectExists returns true if the project is registered.
func (m *multiProjectCatalog) ProjectExists(project identity.ProjectKey) bool {
	return m.getEntry(project) != nil
}

// SessionExists delegates to the per-project catalog for live lookup.
// Returns false for unknown projects, unknown sessions, or deleted sessions.
// Does NOT cache the result — every call queries the real SessionManager.
func (m *multiProjectCatalog) SessionExists(ident identity.SessionIdentity) bool {
	entry := m.getEntry(ident.Project)
	if entry == nil {
		return false
	}
	return entry.catalog.SessionExists(ident)
}

// catalogValidator adapts multiProjectCatalog to sessiongateway.SessionValidator.
type catalogValidator struct {
	catalog *multiProjectCatalog
}

func (v *catalogValidator) SessionExists(ident identity.SessionIdentity) bool {
	if v.catalog == nil {
		return false
	}
	return v.catalog.SessionExists(ident)
}

// interfacePtr returns a comparable identity for an interface value.
// Two interface values with the same dynamic type and pointer are equal.
func interfacePtr(v interface{}) interface{} {
	return v
}
