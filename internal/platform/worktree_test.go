package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorktreeExcludes(t *testing.T) {
	for _, existingRule := range []bool{false, true} {
		name := "linked checkout uses common exclude"
		if existingRule {
			name = "existing gitignore covers the directory"
		}
		t.Run(name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			main, linked := filepath.Join(dir, "main"), filepath.Join(dir, "linked")
			git := func(root string, args ...string) {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", root}, args...)...)
				cmd.Env = repositoryEnv(cmd.Environ())
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v (%s)", args, err, out)
				}
			}
			write := func(path, data string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			assertFile := func(path, want string) {
				t.Helper()
				if data, err := os.ReadFile(path); err != nil || string(data) != want {
					t.Fatalf("%s = %q, want %q (%v)", path, data, want, err)
				}
			}
			git(dir, "init", "-b", "main", main)
			git(main, "-c", "user.name=ccdr test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false",
				"-c", "core.hooksPath=/dev/null", "commit", "--allow-empty", "-m", "fixture")
			git(main, "worktree", "add", "--detach", linked)
			nested := filepath.Join(linked, "nested")
			if err := os.Mkdir(nested, 0o700); err != nil {
				t.Fatal(err)
			}
			exclude := filepath.Join(main, ".git", "info", "exclude")
			write(exclude, "# existing\n")
			userIgnore := filepath.Join(linked, ".gitignore")
			rule := "# user's rules\n"
			if existingRule {
				rule += "/.claude/\n"
			}
			write(userIgnore, rule)
			repo, err := OpenCLIRepository(t.Context(), Current(), nested)
			if err != nil {
				t.Fatal(err)
			}
			for _, branch := range []string{"first-ccdr", "second-ccdr"} {
				w, err := repo.CreateWorktree(t.Context(), branch, "")
				if err != nil {
					t.Fatal(err)
				}
				git(linked, "check-ignore", "--", w.Path)
			}
			want := "# existing\n"
			if !existingRule {
				want += claudeWorktreeExclude + "\n"
			}
			assertFile(exclude, want)
			assertFile(userIgnore, rule)
		})
	}
}
