package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ccdr/internal/sessions"
)

func TestWaitTitleRecordWaitsForTheRecordToBeSaved(t *testing.T) {
	home := t.TempDir()
	app, config := filepath.Join(home, "app"), filepath.Join(home, "config")
	records := filepath.Join(app, "claude-code-sessions", "account", "org")
	if err := os.MkdirAll(records, 0o700); err != nil {
		t.Fatal(err)
	}
	body := func(title string) []byte {
		data, err := json.Marshal(map[string]any{
			"sessionId": "local_title", "cliSessionId": "cli-title", "title": title, "cwd": "/tmp/demo", "lastActivityAt": 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	path := filepath.Join(records, "local_title.json")
	if err := os.WriteFile(path, body("Old name"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := &ReadAPI{sessions: sessions.New(app, config)}
	api := &SessionActionsAPI{jobs: NewJobs(read)}
	// Warm the list cache, as the pollers do, so only the record wait can see the new name.
	if _, err := read.sessions.List(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = os.WriteFile(path, body("New name"), 0o600)
	}()
	api.waitTitleRecord(context.Background(), "local_title", "New name")
	row, found, err := read.sessions.Get(context.Background(), "local_title")
	if err != nil || !found || row.Title != "New name" {
		t.Fatalf("row after wait = %+v found=%v err=%v", row, found, err)
	}
}
