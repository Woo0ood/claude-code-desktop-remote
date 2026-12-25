package platform

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowsFileScopeAndSessionDirectories(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	uploads := filepath.Join(home, ".ccdr", "uploads")
	scope := NewFileScope(uploads, filepath.Join(home, ".claude"))
	scope.Home = FilePathForms(home)
	for _, name := range []string{".env", "src/.env.local", "api/credentials.json", "keys/id_rsa", ".SSH/config", ".aws/config", ".ccdr/state/file", ".claude/settings.json", ".ccdr-local/file", ".env:alternate", ".ssh./config"} {
		path := filepath.Join(home, name)
		for _, p := range []string{path, filepath.ToSlash(path), strings.ToUpper(path)} {
			if scope.Denial(p) == nil {
				t.Errorf("not private: %s", p)
			}
		}
	}
	for _, name := range []string{"src/main.go", ".ccdr/uploads/example.txt", ".claude/projects/demo/notes.txt"} {
		if err := scope.Denial(filepath.Join(home, name)); err != nil {
			t.Error(err)
		}
	}
	for _, sub := range []string{"a/b", "a\\b", filepath.Join(home, "a", "b"), filepath.ToSlash(filepath.Join(home, "a", "b"))} {
		if base, rel, ok := SessionDirectory(home, nil, sub); !ok || base != home || rel != filepath.Join("a", "b") {
			t.Errorf("not resolved: %q -> %q %q", sub, base, rel)
		}
	}
	for _, bad := range []string{"a\\..\\b", "a/../b", "C:relative", filepath.Join(root, "outside")} {
		if _, _, ok := SessionDirectory(home, nil, bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	if validRootName("a\\..\\b") {
		t.Fatal("accepted parent component")
	}
}

func TestWindowsReadWorktreeFile(t *testing.T) {
	// The checked Repository stores the canonical path returned by FilePath.
	// Windows runners may expose TEMP using an 8.3 alias (e.g. RUNNER~1).
	dir, err := CLIRepositoryFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "src", "one.txt")
	if err := os.WriteFile(name, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	repo := Repository{root: dir}
	for _, path := range []string{"src/one.txt", "src\\one.txt", "SRC/one.txt"} {
		if data, err := repo.ReadWorktreeFile(path, 8); err != nil || string(data) != "one" {
			t.Errorf("read %q: %q, %v", path, data, err)
		}
	}
	for _, path := range []string{".Git/config", "src\\.git\\config", "src/../x", "src\\..\\x", "src//x", "src/x:alternate", "C:/external", "src/CON"} {
		if ValidWorktreePath(path) {
			t.Errorf("accepted %q", path)
		}
	}
	if err := os.Link(name, filepath.Join(dir, "second")); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReadWorktreeFile("src/one.txt", 8); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("hard link: %v", err)
	}
}

// Directory junctions do not require the symbolic-link privilege.
func TestWindowsJunction(t *testing.T) {
	dir, err := CLIRepositoryFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "real"), 0700); err != nil {
		t.Fatal(err)
	}
	mk := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", "alias", "real")
	mk.Dir = dir
	if out, err := mk.CombinedOutput(); err != nil {
		t.Fatalf("junction: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "file"), []byte("target"), 0600); err != nil {
		t.Fatal(err)
	}
	repo := Repository{root: dir}
	if data, err := repo.ReadWorktreeFile("real/file", 20); err != nil || string(data) != "target" {
		t.Fatalf("regular file control: %q, %v", data, err)
	}
	if _, err := repo.ReadWorktreeFile("alias/file", 20); err == nil {
		t.Fatal("junction redirected worktree read")
	}
	f, err := os.OpenFile(filepath.Join(dir, "alias"), os.O_RDONLY|OpenNoFollowFlags, 0)
	if err == nil {
		defer f.Close()
		if info, err := f.Stat(); err == nil && SingleLink(f, info) {
			t.Fatal("accepted a reparse point")
		}
	}
}

func TestWindowsNoFollow(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "source")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("source", filepath.Join(dir, "alias")); err != nil {
		t.Skipf("symlink privilege: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, open := range []func() (*os.File, error){
		func() (*os.File, error) {
			return os.OpenFile(filepath.Join(dir, "alias"), os.O_RDONLY|OpenNoFollowFlags, 0)
		},
		func() (*os.File, error) {
			return root.OpenFile("alias", os.O_RDWR|os.O_APPEND|os.O_CREATE|OpenNoFollowFlags, 0600)
		},
	} {
		file, err := open()
		if err != nil {
			continue
		}
		info, err := file.Stat()
		if err == nil && (info.Mode().IsRegular() || SingleLink(file, info)) {
			t.Error("followed or accepted reparse point")
		}
		file.Close()
	}
}

func TestWindowsProcessTreeRejectsReusedIDs(t *testing.T) {
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer self.Release()
	if got := NewProcessTree(self).started; got == 0 || got != processStartTime(uint32(self.Pid)) {
		t.Fatal("root identity was not captured from its process handle")
	}
	p := &ProcessTree{root: &os.Process{Pid: 10}, started: 100}
	now := time.Now()
	snap := ProcessSnapshot{at: now, processes: map[int]processInfo{
		10: {started: 100}, 11: {started: 101}, 12: {started: 99}, 13: {started: 0}, 14: {started: 102},
	}, children: map[int][]int{10: {11, 12, 13}, 11: {14}}}
	p.Observe(snap)
	if len(p.known) != 3 || p.known[14].started != 102 {
		t.Fatalf("wrong descendants: %v", p.known)
	}
	snap.at = now.Add(time.Second)
	snap.processes[10] = processInfo{started: 200}
	snap.processes[11] = processInfo{started: 201}
	snap.processes[15] = processInfo{started: 202}
	snap.children[10] = []int{11, 15}
	p.Observe(snap)
	if len(p.known) != 1 || p.known[14].started != 102 {
		t.Fatalf("reused PID adopted: %v", p.known)
	}
	p.started = 0
	snap.at = now.Add(2 * time.Second)
	p.Observe(snap)
	if len(p.known) != 1 {
		t.Fatal("unknown root identity accepted")
	}
}

func TestWindowsIdleDurationAcrossWrap(t *testing.T) {
	if got := idleDuration(5, ^uint32(0)-4); got != 10*time.Millisecond {
		t.Fatal(got)
	}
}
