package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rows a parent conversation wrote before a side chat was forked off it.
const (
	promptRow = `{"type":"user","uuid":"u1","timestamp":"2026-12-25T12:20:00.000Z","message":{"role":"user","content":"hello"}}`
	replyRow  = `{"type":"assistant","uuid":"a1","timestamp":"2026-12-25T12:20:05.000Z","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}`
)

func writeTranscriptRows(t *testing.T, home string, row Session, lines ...string) {
	t.Helper()
	dir := filepath.Join(home, "projects", row.CWD)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, row.CLIID+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
