package logfile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOffWritesNothing(t *testing.T) {
	w := New(filepath.Join(t.TempDir(), "logs"))
	if n, err := w.Write([]byte("hello\n")); n != 6 || err != nil {
		t.Fatalf("write = %d, %v", n, err)
	}
	if _, err := os.Stat(w.Dir()); !os.IsNotExist(err) {
		t.Fatalf("folder made while off: %v", err)
	}
}

func TestOnAppendsAcrossOpenings(t *testing.T) {
	w := New(filepath.Join(t.TempDir(), "logs"))
	if err := w.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(w, "first")
	w.SetEnabled(false)
	fmt.Fprintln(w, "dropped")
	w.SetEnabled(true)
	fmt.Fprintln(w, "second")
	w.Close()
	if got := read(t, w.Path()); got != "first\nsecond\n" {
		t.Fatalf("file = %q", got)
	}
	info, err := os.Stat(w.Path())
	if err != nil {
		t.Fatal(err)
	}
	// Windows uses ACLs, not POSIX owner/group/other permission bits.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v", info.Mode().Perm())
	}
}

func TestRedactsPairingPathsAndQueries(t *testing.T) {
	w := New(t.TempDir())
	w.SetEnabled(true)
	fmt.Fprintln(w, "GET /p/secret-code and /api/x?token=abc")
	w.Close()
	got := read(t, w.Path())
	if strings.Contains(got, "secret-code") || strings.Contains(got, "abc") {
		t.Fatalf("not redacted: %q", got)
	}
}

func TestRotatesAndKeepsAFew(t *testing.T) {
	w := New(t.TempDir())
	w.max = 10
	w.SetEnabled(true)
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(w, "line %d..\n", i) // 9 bytes: one line per file
	}
	w.Close()
	if got := read(t, w.Path()); got != "line 6..\n" {
		t.Fatalf("current = %q", got)
	}
	for n, want := range map[int]string{1: "line 5..\n", 2: "line 4..\n", 3: "line 3..\n"} {
		if got := read(t, w.old(n)); got != want {
			t.Fatalf("ccdr.%d.log = %q, want %q", n, got, want)
		}
	}
	if _, err := os.Stat(w.old(Keep + 1)); !os.IsNotExist(err) {
		t.Fatalf("kept more than %d old files", Keep)
	}
}

func TestUnwritableFolderFailsToTurnOn(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-folder")
	os.WriteFile(file, nil, 0o600)
	w := New(filepath.Join(file, "logs"))
	if err := w.SetEnabled(true); err == nil {
		t.Fatal("turned on in a folder that cannot exist")
	}
	if w.Enabled() {
		t.Fatal("reports on after failing")
	}
}
