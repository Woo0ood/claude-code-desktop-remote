package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestActiveClaudeAppDirPrefersNewestProfile(t *testing.T) {
	base := t.TempDir()
	official := filepath.Join(base, "Claude")
	thirdParty := filepath.Join(base, "Claude-3p")
	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-time.Hour)
	// Neither exists: the official profile stays the default.
	if got := activeClaudeAppDir([]string{official, thirdParty}); got != official {
		t.Fatalf("missing profiles: got %q, want %q", got, official)
	}
	for _, dir := range []string{official, thirdParty} {
		sessions := filepath.Join(dir, "claude-code-sessions")
		if err := os.MkdirAll(sessions, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stamp := func(dir string, when time.Time) {
		t.Helper()
		org := filepath.Join(dir, "claude-code-sessions", "account", "org")
		if err := os.MkdirAll(org, 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(org, "local_example.json")
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, when, when); err != nil {
			t.Fatal(err)
		}
	}
	stamp(official, old)
	if got := activeClaudeAppDir([]string{official, thirdParty}); got != official {
		t.Fatalf("empty newer profile beat a real session: %q", got)
	}
	stamp(thirdParty, recent)
	if got := activeClaudeAppDir([]string{official, thirdParty}); got != thirdParty {
		t.Fatalf("third-party newest: got %q, want %q", got, thirdParty)
	}
	// Once official is active again, it wins.
	stamp(official, time.Now())
	if got := activeClaudeAppDir([]string{official, thirdParty}); got != official {
		t.Fatalf("official newest: got %q, want %q", got, official)
	}
	// Only the third-party profile exists.
	if err := os.RemoveAll(official); err != nil {
		t.Fatal(err)
	}
	if got := activeClaudeAppDir([]string{official, thirdParty}); got != thirdParty {
		t.Fatalf("official missing: got %q, want %q", got, thirdParty)
	}
}

func TestFileIdentityStableAcrossAppends(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(path, []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	identity := func() string {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		return FileIdentity(f, info)
	}
	id1 := identity()
	if id1 == "" {
		t.Fatal("FileIdentity returned empty")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("second line\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if id2 := identity(); id2 != id1 {
		t.Fatalf("identity changed after append: %q -> %q", id1, id2)
	}
	replacement := filepath.Join(dir, "next")
	if err := os.WriteFile(replacement, []byte("second line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if id3 := identity(); id3 == "" || id3 == id1 {
		t.Fatalf("replacement reused %q", id3)
	}
}
