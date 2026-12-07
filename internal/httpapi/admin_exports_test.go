package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"ccdr/internal/auth"
	"ccdr/internal/sessions"
)

type fakeLister []sessions.Session

func (f fakeLister) List(context.Context, bool) ([]sessions.Session, error) { return f, nil }

func TestFolderSummariesCountsEverySession(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "proj")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(root, "gone")
	d := NewDiscoveryAPI(nil, fakeLister{
		{ID: "a", CWD: project, Project: project, LastActivityAt: 10},
		{ID: "b", CWD: project, Project: project, LastActivityAt: 20},
		{ID: "s", CWD: filepath.Join(root, "scratch"), Scratch: true},
		{ID: "x", CWD: project, Project: project, Archived: true},
		{ID: "g", CWD: gone, Project: gone},
	})
	d.FolderStatus = func(context.Context) map[string]FolderSessionStatus {
		return map[string]FolderSessionStatus{
			"a": {Running: true}, "b": {Awaiting: true, LastActivityAt: 30},
			"s": {Awaiting: true}, "x": {Running: true}, "g": {Running: true},
		}
	}
	folders, running, awaiting, err := d.FolderSummaries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if running != 2 || awaiting != 2 {
		t.Fatalf("running %d awaiting %d", running, awaiting)
	}
	if len(folders) != 2 {
		t.Fatalf("folders = %+v", folders)
	}
	p := folders[0]
	if p.Name != "proj" || p.Count != 2 || p.Running != 1 || p.Awaiting != 1 || p.LastActivityAt != 30 || p.Scratch {
		t.Fatalf("project row = %+v", p)
	}
	if s := folders[1]; !s.Scratch || s.Count != 1 || s.Awaiting != 1 {
		t.Fatalf("scratch row = %+v", s)
	}
}

func TestUpdateNotificationsPatchesAndPersists(t *testing.T) {
	home := t.TempDir()
	devices, err := auth.OpenDevices(home)
	if err != nil {
		t.Fatal(err)
	}
	push, err := OpenPushWithOrigins(home, "", devices, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := push.NotificationSettings()
	off := false
	after, err := push.UpdateNotifications(nil, nil, &off)
	if err != nil {
		t.Fatal(err)
	}
	if after.Done || after.Enabled != before.Enabled || after.Awaiting != before.Awaiting {
		t.Fatalf("before %+v after %+v", before, after)
	}
	again, err := OpenPushWithOrigins(home, "", devices, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.NotificationSettings() != after {
		t.Fatalf("not persisted: %+v", again.NotificationSettings())
	}
	if n := push.DevicePushCount("nobody"); n != 0 {
		t.Fatalf("push count %d", n)
	}
}

func TestModelsCacheResolvesAndNames(t *testing.T) {
	c := NewModelsCache(t.TempDir())
	if got := c.Names(); got == nil || len(got) != 0 {
		t.Fatalf("names of empty cache = %#v", got)
	}
	if c.Resolves("no such model !!") {
		t.Fatal("nonsense model resolved")
	}
	if err := c.Save(Models{Models: []string{"Opus 4.5"}, More: []string{"Haiku 4.5"}, IDs: map[string]string{"Opus 4.5": "claude-opus-4-5"}}); err != nil {
		t.Fatal(err)
	}
	if !c.Resolves("Opus 4.5") {
		t.Fatal("catalog model did not resolve")
	}
	if got := c.Names(); len(got) != 2 || got[0] != "Opus 4.5" || got[1] != "Haiku 4.5" {
		t.Fatalf("names = %v", got)
	}
}

type fakeCatalog []string

func (f fakeCatalog) ModelIDs(context.Context) ([]string, error) { return f, nil }

func TestControlsModelsReadsClaudeWhenCacheIsEmpty(t *testing.T) {
	view := &ReadAPI{ctx: context.Background(), modelCache: NewModelsCache(t.TempDir())}
	controls := NewControlsAPI(view, nil, fakeCatalog{"claude-opus-4-5", "claude-haiku-4-5"}, nil, nil)
	names := controls.ModelNames(context.Background())
	if len(names) == 0 {
		t.Fatal("no models read from Claude")
	}
	if !view.ModelsCache().Resolves(names[0]) {
		t.Fatalf("%q not cached", names[0])
	}
}

func TestSetPushSubjectAppliesToNotifyConfig(t *testing.T) {
	home := t.TempDir()
	devices, err := auth.OpenDevices(home)
	if err != nil {
		t.Fatal(err)
	}
	push, err := OpenPushWithOrigins(home, "", devices, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !push.pushContact().Placeholder {
		t.Fatal("empty subject should use the placeholder")
	}
	push.SetSubject("https://ccdr.example.com")
	if c := push.pushContact(); c.Placeholder || c.Subject != "https://ccdr.example.com" {
		t.Fatalf("contact = %+v", c)
	}
}
