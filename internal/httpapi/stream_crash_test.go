package httpapi

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"ccdr/internal/sessions"
)

func TestWatchedSessionPublishesProcessCrashWithoutNewTranscriptLines(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "projects", "test")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	const id, cliID = "local_test-session", "cli-session"
	a := &ReadAPI{sessions: sessions.New(home, home)}
	row := sessions.Session{ID: id, CLIID: cliID}
	meta := &SlimSession{ID: id, ProcessCrashed: true}
	withoutFile := a.readStreamTail(t.Context(), row, meta, nil)
	if withoutFile == nil || !bytes.Contains(withoutFile.frame, []byte(`"messages":[]`)) || !bytes.Contains(withoutFile.frame, []byte(`"processCrashed":true`)) {
		t.Fatalf("new session crash did not publish a notice: %+v", withoutFile)
	}
	const line = `{"type":"assistant","timestamp":"2026-12-08T10:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Still working"}]}}`
	if err := os.WriteFile(filepath.Join(project, cliID+".jsonl"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta.ProcessCrashed = false
	before := a.readStreamTail(t.Context(), row, meta, nil)
	if before == nil || !bytes.Contains(before.frame, []byte("Still working")) {
		t.Fatalf("missing watched transcript: %+v", before)
	}
	meta.ProcessCrashed = true
	crash := a.readStreamTail(t.Context(), row, meta, before)
	if crash == nil || crash == before || crash.stamp != before.stamp || !bytes.Contains(crash.frame, []byte(`"processCrashed":true`)) ||
		!bytes.Contains(crash.frame, []byte("Still working")) {
		t.Fatalf("crash did not publish fresh metadata alongside the same transcript: %+v", crash)
	}
	meta.ProcessCrashed = false
	cleared := a.readStreamTail(t.Context(), row, meta, crash)
	if cleared == nil || cleared == crash || bytes.Contains(cleared.frame, []byte(`"processCrashed"`)) {
		t.Fatalf("crash notice did not clear: %+v", cleared)
	}
}
