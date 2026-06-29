// Package core — ProjectCatalog
//
// ProjectCatalog is a global, persistent registry of all projects known
// to the cc-connect daemon. It maps normalized work directories to
// stable ProjectIDs and tracks activity metadata.
//
// Key properties:
//   - ProjectID derived from normalized workDir (case-insensitive on Windows)
//   - Auto-registered when ccw start creates a session
//   - Persisted atomically to a JSON file in dataDir
//   - Thread-safe for concurrent access
//   - Survives daemon restart

package core

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ProjectInfo represents a registered project entry.
type ProjectInfo struct {
	ProjectID          string    `json:"project_id"`
	DisplayName        string    `json:"display_name"`
	WorkDir            string    `json:"work_dir"`
	CreatedAt          time.Time `json:"created_at"`
	LastActiveAt       time.Time `json:"last_active_at"`
	ActiveSessionCount int       `json:"active_session_count"`
}

// ProjectCatalog is a global project registry with persistence.
type ProjectCatalog struct {
	mu       sync.RWMutex
	projects map[string]*ProjectInfo // ProjectID -> ProjectInfo
	storePath string                 // JSON file path
	supervisor *SessionSupervisor    // for counting active sessions
}

// NewProjectCatalog creates a new catalog with persistence to disk.
// supervisor may be nil; if set, List() queries it for live session counts.
func NewProjectCatalog(dataDir string, supervisor *SessionSupervisor) *ProjectCatalog {
	pc := &ProjectCatalog{
		projects:   make(map[string]*ProjectInfo),
		storePath:  filepath.Join(dataDir, "project_catalog.json"),
		supervisor: supervisor,
	}
	pc.load()
	return pc
}

// Register adds or updates a project entry. If the project already exists
// (by ProjectID), it updates LastActiveAt. Returns the ProjectID.
// workDir is normalized for cross-platform consistency.
func (pc *ProjectCatalog) Register(workDir, displayName string) (string, error) {
	projectID := normalizeProjectID(workDir)
	if projectID == "" {
		return "", fmt.Errorf("project_catalog: cannot derive project ID from empty workDir")
	}

	pc.mu.Lock()
	defer pc.mu.Unlock()

	existing, ok := pc.projects[projectID]
	if ok {
		existing.LastActiveAt = time.Now()
		if displayName != "" {
			existing.DisplayName = displayName
		}
		pc.saveLocked()
		return projectID, nil
	}

	if displayName == "" {
		displayName = filepath.Base(workDir)
	}

	info := &ProjectInfo{
		ProjectID:    projectID,
		DisplayName:  displayName,
		WorkDir:      workDir,
		CreatedAt:    time.Now(),
		LastActiveAt: time.Now(),
	}
	pc.projects[projectID] = info
	pc.saveLocked()

	slog.Info("project_catalog: registered project", "project_id", projectID, "work_dir", workDir)
	return projectID, nil
}

// Get returns a project by ID, or nil if not found.
func (pc *ProjectCatalog) Get(projectID string) *ProjectInfo {
	pc.mu.RLock()
	defer pc.mu.RUnlock()
	info, ok := pc.projects[projectID]
	if !ok {
		return nil
	}
	cp := *info
	return &cp
}

// List returns all registered projects sorted by LastActiveAt descending.
func (pc *ProjectCatalog) List() []ProjectInfo {
	pc.mu.RLock()
	defer pc.mu.RUnlock()

	result := make([]ProjectInfo, 0, len(pc.projects))
	for _, info := range pc.projects {
		cp := *info
		// Update live session count from supervisor if available
		if pc.supervisor != nil {
			sessions := pc.supervisor.List(cp.ProjectID, "")
			active := 0
			for _, s := range sessions {
				if s.Status != SessionStateExited && s.Status != SessionStateFailed {
					active++
				}
			}
			cp.ActiveSessionCount = active
		}
		result = append(result, cp)
	}

	// Sort by LastActiveAt descending
	sortProjectsByActivity(result)
	return result
}

// Rename updates the display name of a project.
func (pc *ProjectCatalog) Rename(projectID, newName string) error {
	pc.mu.Lock()
	defer pc.mu.Unlock()

	info, ok := pc.projects[projectID]
	if !ok {
		return fmt.Errorf("project_catalog: project %q not found", projectID)
	}
	info.DisplayName = newName
	pc.saveLocked()
	return nil
}

// ── Persistence ─────────────────────────────────────────────────────

func (pc *ProjectCatalog) saveLocked() {
	if pc.storePath == "" {
		return
	}
	// Build snapshot
	snap := make(map[string]*ProjectInfo, len(pc.projects))
	for k, v := range pc.projects {
		cp := *v
		snap[k] = &cp
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		slog.Error("project_catalog: marshal failed", "error", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(pc.storePath), 0o755); err != nil {
		slog.Error("project_catalog: mkdir failed", "error", err)
		return
	}
	if err := AtomicWriteFile(pc.storePath, data, 0o644); err != nil {
		slog.Error("project_catalog: write failed", "error", err)
	}
}

func (pc *ProjectCatalog) load() {
	data, err := os.ReadFile(pc.storePath)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Error("project_catalog: read failed", "path", pc.storePath, "error", err)
		}
		return
	}
	var snap map[string]*ProjectInfo
	if err := json.Unmarshal(data, &snap); err != nil {
		slog.Error("project_catalog: unmarshal failed", "error", err)
		return
	}
	pc.projects = snap
	slog.Info("project_catalog: loaded", "path", pc.storePath, "projects", len(pc.projects))
}

// ── Helpers ─────────────────────────────────────────────────────────

// normalizeProjectID creates a stable project ID from a work directory path.
// On all platforms: lowercases, uses forward slashes, strips trailing separators.
func normalizeProjectID(workDir string) string {
	if workDir == "" {
		return ""
	}
	// Clean and make absolute
	abs, err := filepath.Abs(workDir)
	if err != nil {
		abs = workDir
	}
	// Normalize: lowercase, forward slashes
	normalized := strings.ToLower(filepath.ToSlash(filepath.Clean(abs)))
	return normalized
}

// sortProjectsByActivity sorts projects by LastActiveAt descending.
func sortProjectsByActivity(projects []ProjectInfo) {
	for i := 0; i < len(projects); i++ {
		for j := i + 1; j < len(projects); j++ {
			if projects[i].LastActiveAt.Before(projects[j].LastActiveAt) {
				projects[i], projects[j] = projects[j], projects[i]
			}
		}
	}
}
