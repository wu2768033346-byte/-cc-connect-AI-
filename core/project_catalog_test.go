package core

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjectCatalog_Register(t *testing.T) {
	dir := t.TempDir()
	pc := NewProjectCatalog(dir, nil)

	id, err := pc.Register("/tmp/my-project", "My Project")
	require.NoError(t, err)
	assert.NotEmpty(t, id)

	// Same workDir should return same project ID
	id2, err := pc.Register("/tmp/my-project", "Other Name")
	require.NoError(t, err)
	assert.Equal(t, id, id2)

	// Different workDir should return different ID
	id3, err := pc.Register("/tmp/other-project", "")
	require.NoError(t, err)
	assert.NotEqual(t, id, id3)
}

func TestProjectCatalog_List(t *testing.T) {
	dir := t.TempDir()
	pc := NewProjectCatalog(dir, nil)

	pc.Register("/tmp/proj-a", "A")
	pc.Register("/tmp/proj-b", "B")
	pc.Register("/tmp/proj-c", "C")

	list := pc.List()
	require.Len(t, list, 3)

	// Should have display names set
	names := make(map[string]bool)
	for _, p := range list {
		names[p.DisplayName] = true
	}
	assert.True(t, names["A"])
	assert.True(t, names["B"])
	assert.True(t, names["C"])
}

func TestProjectCatalog_Persistence(t *testing.T) {
	dir := t.TempDir()
	pc := NewProjectCatalog(dir, nil)
	pc.Register("/tmp/persist-test", "Test Project")

	// Create a new catalog from same dir — should load from disk
	pc2 := NewProjectCatalog(dir, nil)
	list := pc2.List()
	require.Len(t, list, 1)
	assert.Equal(t, "Test Project", list[0].DisplayName)
}

func TestProjectCatalog_Rename(t *testing.T) {
	dir := t.TempDir()
	pc := NewProjectCatalog(dir, nil)
	id, _ := pc.Register("/tmp/original", "Original")

	err := pc.Rename(id, "Renamed")
	require.NoError(t, err)

	info := pc.Get(id)
	require.NotNil(t, info)
	assert.Equal(t, "Renamed", info.DisplayName)
}

func TestProjectCatalog_CaseInsensitive(t *testing.T) {
	dir := t.TempDir()
	pc := NewProjectCatalog(dir, nil)

	id1, _ := pc.Register("/tmp/MY-PROJECT", "")
	id2, _ := pc.Register(filepath.FromSlash("/tmp/my-project"), "")

	assert.Equal(t, id1, id2, "different case should produce same project ID")

	list := pc.List()
	assert.Len(t, list, 1, "should only have one project")
}

func TestGlobalSessionCatalog_List(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()

	pc := NewProjectCatalog(t.TempDir(), supervisor)
	gsc := NewGlobalSessionCatalog(supervisor, pc)

	agent := &fakeAgent{name: "fake"}
	_, _ = supervisor.Start(t.Context(), "fake", "/tmp/proj1", "proj1-id", agent)
	agent2 := &fakeAgent{name: "fake2"}
	_, _ = supervisor.Start(t.Context(), "fake2", "/tmp/proj2", "proj2-id", agent2)

	sessions := gsc.List("", "", "")
	assert.GreaterOrEqual(t, len(sessions), 2)
}

func TestGlobalSessionCatalog_LookupByIndex(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()
	gsc := NewGlobalSessionCatalog(supervisor, nil)

	agent := &fakeAgent{name: "fake"}
	_, _ = supervisor.Start(t.Context(), "fake", "/tmp/proj1", "proj1", agent)

	s, err := gsc.LookupByIndex(1, "", "", "")
	require.NoError(t, err)
	assert.NotNil(t, s)

	_, err = gsc.LookupByIndex(999, "", "", "")
	assert.Error(t, err)
}

func TestGlobalSessionCatalog_ResolveSession(t *testing.T) {
	supervisor := NewSessionSupervisor("", NewSessionEventHub())
	defer supervisor.Shutdown()
	gsc := NewGlobalSessionCatalog(supervisor, nil)

	agent := &fakeAgent{name: "fake"}
	ms, _ := supervisor.Start(t.Context(), "fake", "/tmp/proj1", "proj1", agent)

	// Resolve by full ID
	s, err := gsc.ResolveSession(ms.SessionID)
	require.NoError(t, err)
	assert.Equal(t, ms.SessionID, s.SessionID)

	// Resolve by short prefix
	s, err = gsc.ResolveSession(ms.SessionID[:8])
	require.NoError(t, err)
	assert.Equal(t, ms.SessionID, s.SessionID)

	// Resolve by index
	s, err = gsc.ResolveSession("1")
	require.NoError(t, err)
	assert.NotNil(t, s)
}

func TestFrontendAttachmentRegistry_AttachDetach(t *testing.T) {
	r := NewFrontendAttachmentRegistry()

	att := r.Attach("frontend-1", FrontendTypeTerminal, "proj1", "sess-1", false)
	require.NotNil(t, att)
	assert.Equal(t, "sess-1", att.SessionID)

	cur := r.Current("frontend-1")
	require.NotNil(t, cur)
	assert.Equal(t, "sess-1", cur.SessionID)

	detached := r.Detach("frontend-1")
	require.NotNil(t, detached)

	assert.Nil(t, r.Current("frontend-1"))
}

func TestFrontendAttachmentRegistry_ListBySession(t *testing.T) {
	r := NewFrontendAttachmentRegistry()

	r.Attach("fe-1", FrontendTypeTerminal, "proj1", "sess-A", false)
	r.Attach("fe-2", FrontendTypeWeChat, "proj1", "sess-A", false)
	r.Attach("fe-3", FrontendTypeTerminal, "proj2", "sess-B", false)

	list := r.ListBySession("sess-A")
	assert.Len(t, list, 2)

	assert.Equal(t, 3, r.Count())
}

func TestFrontendAttachmentRegistry_RemoveSession(t *testing.T) {
	r := NewFrontendAttachmentRegistry()

	r.Attach("fe-1", FrontendTypeTerminal, "proj1", "sess-A", false)
	r.Attach("fe-2", FrontendTypeWeChat, "proj1", "sess-A", false)
	r.Attach("fe-3", FrontendTypeTerminal, "proj2", "sess-B", false)

	count := r.RemoveSession("sess-A")
	assert.Equal(t, 2, count)
	assert.Equal(t, 1, r.Count())

	// Verify remaining attachment is for sess-B
	cur := r.Current("fe-3")
	require.NotNil(t, cur)
	assert.Equal(t, "sess-B", cur.SessionID)
}

func TestFrontendAttachmentRegistry_ValidateAttachment(t *testing.T) {
	r := NewFrontendAttachmentRegistry()

	r.Attach("fe-1", FrontendTypeTerminal, "proj1", "sess-A", false)

	err := r.ValidateAttachment("fe-1", "sess-A")
	assert.NoError(t, err)

	err = r.ValidateAttachment("fe-1", "sess-B")
	assert.Error(t, err)

	err = r.ValidateAttachment("nonexistent", "sess-A")
	assert.Error(t, err)
}

func TestNormalizeProjectID(t *testing.T) {
	// Windows: should handle both slash types and case
	abs, _ := filepath.Abs("/tmp/My-Project")
	id1 := normalizeProjectID(abs)
	id2 := normalizeProjectID("/tmp/my-project")
	assert.Equal(t, id1, id2)
	assert.NotEmpty(t, id1)

	// Empty input
	assert.Equal(t, "", normalizeProjectID(""))
}

