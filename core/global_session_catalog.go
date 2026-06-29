package core

import (
	"fmt"
	"sort"
	"sync"
)

// GlobalSessionEntry is an aggregated view of a session for cross-project listing.
type GlobalSessionEntry struct {
	Index       int                  `json:"index"`
	SessionID   string               `json:"session_id"`
	ProjectID   string               `json:"project_id"`
	DisplayName string               `json:"display_name,omitempty"`
	AgentType   string               `json:"agent_type"`
	WorkDir     string               `json:"work_dir"`
	Status      ManagedSessionState  `json:"status"`
	AttachedFrontendCount int        `json:"attached_frontend_count"`
	PendingPermission *PendingPermission `json:"pending_permission,omitempty"`
}

// GlobalSessionCatalog provides cross-project session listing with sorting.
// It pulls data from SessionSupervisor and ProjectCatalog to build a
// unified view suitable for display in terminals and WeChat.
type GlobalSessionCatalog struct {
	mu         sync.RWMutex
	supervisor *SessionSupervisor
	catalog    *ProjectCatalog
}

// NewGlobalSessionCatalog creates a new catalog backed by the supervisor.
func NewGlobalSessionCatalog(supervisor *SessionSupervisor, catalog *ProjectCatalog) *GlobalSessionCatalog {
	return &GlobalSessionCatalog{
		supervisor: supervisor,
		catalog:    catalog,
	}
}

// statusPriority returns a sort key for status-based ordering.
// waiting_permission (0) > running (1) > idle (2) > starting (3) > everything else (9)
func statusPriority(status ManagedSessionState) int {
	switch status {
	case SessionStateWaitingPermission:
		return 0
	case SessionStateRunning:
		return 1
	case SessionStateIdle:
		return 2
	case SessionStateStarting:
		return 3
	default:
		return 9
	}
}

// List returns all sessions across all projects, sorted by status priority
// then by LastActivityAt descending. Supports optional filters.
func (gsc *GlobalSessionCatalog) List(projectFilter, statusFilter, agentFilter string) []GlobalSessionEntry {
	gsc.mu.RLock()
	defer gsc.mu.RUnlock()

	sessions := gsc.supervisor.List(projectFilter, statusFilter)
	result := make([]GlobalSessionEntry, 0, len(sessions))

	for _, s := range sessions {
		if agentFilter != "" && s.AgentType != agentFilter {
			continue
		}
		entry := GlobalSessionEntry{
			SessionID:            s.SessionID,
			ProjectID:            s.ProjectID,
			AgentType:            s.AgentType,
			WorkDir:              s.WorkDir,
			Status:               s.Status,
			AttachedFrontendCount: s.AttachedFrontendCount,
			PendingPermission:    s.PendingPermission,
		}
		// Look up display name from project catalog
		if gsc.catalog != nil {
			if proj := gsc.catalog.Get(s.ProjectID); proj != nil {
				entry.DisplayName = proj.DisplayName
			}
		}
		result = append(result, entry)
	}

	// Sort: status priority first, then LastActivityAt descending
	sort.SliceStable(result, func(i, j int) bool {
		pi := statusPriority(result[i].Status)
		pj := statusPriority(result[j].Status)
		if pi != pj {
			return pi < pj
		}
		return result[i].SessionID > result[j].SessionID // newer sessions have higher IDs
	})

	// Assign display indices
	for i := range result {
		result[i].Index = i + 1
	}

	return result
}

// LookupByIndex finds a session by its 1-based display index.
// Returns an error if the index is out of range or ambiguous.
func (gsc *GlobalSessionCatalog) LookupByIndex(index int, projectFilter, statusFilter, agentFilter string) (*GlobalSessionEntry, error) {
	sessions := gsc.List(projectFilter, statusFilter, agentFilter)
	if index < 1 || index > len(sessions) {
		return nil, fmt.Errorf("index %d out of range (1-%d)", index, len(sessions))
	}
	return &sessions[index-1], nil
}

// LookupByShortID finds a session by prefix match on SessionID.
// Returns an error if no match or multiple matches.
func (gsc *GlobalSessionCatalog) LookupByShortID(shortID string) (*GlobalSessionEntry, error) {
	sessions := gsc.List("", "", "")
	var matches []*GlobalSessionEntry
	for i := range sessions {
		if len(sessions[i].SessionID) >= len(shortID) &&
			sessions[i].SessionID[:len(shortID)] == shortID {
			matches = append(matches, &sessions[i])
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("no session matching %q", shortID)
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("ambiguous: %d sessions match %q", len(matches), shortID)
	}
	return matches[0], nil
}

// ResolveSession resolves a session reference that could be an index, short ID, or full ID.
func (gsc *GlobalSessionCatalog) ResolveSession(ref string) (*GlobalSessionEntry, error) {
	// Try exact match first
	sessions := gsc.List("", "", "")
	for i := range sessions {
		if sessions[i].SessionID == ref {
			return &sessions[i], nil
		}
	}

	// Try index
	var idx int
	if _, err := fmt.Sscanf(ref, "%d", &idx); err == nil && idx > 0 {
		return gsc.LookupByIndex(idx, "", "", "")
	}

	// Try short ID prefix
	return gsc.LookupByShortID(ref)
}
