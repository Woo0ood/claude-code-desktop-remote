package clihost

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ccdr/internal/sessions"
)

func TestRecords(t *testing.T) {
	app := t.TempDir()
	dir := recordsDir(app)
	logger := log.New(io.Discard, "", 0)
	if _, err := loadRecords(dir, logger); err != nil {
		t.Fatal(err)
	}
	id := "12345678-1234-1234-1234-123456789abc"
	title := strings.Repeat("字", 60)
	r := record{
		SessionID: "local_" + id, CLISessionID: id, CWD: app, TitleSource: "prompt",
		Title: promptTitle("\n  \n " + title + "余\n next"), CompletedTurns: 2,
	}
	if err := r.save(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, r.SessionID+".json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record permissions = %v, %v", info, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, err := loadRecords(dir, logger)
	if err != nil || len(rows) != 1 || rows[0].Title != title {
		t.Fatalf("loaded records = %+v, %v", rows, err)
	}
	row, found, err := sessions.New(app, app).Get(t.Context(), r.SessionID)
	if err != nil || !found || row.Title != title || row.CLIID != id || row.Turns != 2 {
		t.Fatalf("session store read = %+v, %v, %v", row, found, err)
	}
}
