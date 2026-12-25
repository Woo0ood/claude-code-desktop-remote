package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStampDetectsFirstReplacementWithSameSizeAndTime(t *testing.T) {
	home := t.TempDir()
	row := Session{CWD: "demo", CLIID: "test"}
	dir := filepath.Join(home, "projects", row.CWD)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(1700000000, 0)
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := write("test.jsonl", "first")
	s := New(home, home)
	before, ok := s.Stamp(row)
	if !ok {
		t.Fatal("missing initial file")
	}
	if err := os.Rename(write("new.jsonl", "other"), path); err != nil {
		t.Fatal(err)
	}
	after, ok := s.Stamp(row)
	if !ok || before == after || before.Size != after.Size || !after.Modified.Equal(before.Modified) {
		t.Fatalf("replacement not detected: %v -> %v", before, after)
	}
	if again, ok := s.Stamp(row); !ok || again != after {
		t.Fatal("stable file changed its stamp")
	}
}
