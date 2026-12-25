package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

type changesTestReader struct{ cwd string }

func (r changesTestReader) Read(_ context.Context, _, _ string, out any, _ ...any) error {
	*out.(**repositorySession) = &repositorySession{CWD: r.cwd}
	return nil
}

type changesFixture struct {
	root string
	api  *ChangesAPI
}

func newChangesFixture(t *testing.T, system platform.Platform) changesFixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, appDir := filepath.Join(dir, "repo"), filepath.Join(dir, "app")
	record := filepath.Join(appDir, "claude-code-sessions", "account", "org", "local_test.json")
	if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
		t.Fatal(err)
	}
	writeChangesFixture(t, record, fmt.Sprintf("{\"sessionId\":\"fixture\",\"cwd\":%q}", root))
	api := NewChangesAPI(sessions.New(appDir, dir), changesTestReader{root}, system, dir)
	api.SetCLIRepositoryOpener(platform.OpenCLIRepository)
	f := changesFixture{root, api}
	f.git(t, "init", "-b", "main", root)
	return f
}

func (f changesFixture) git(t *testing.T, args ...string) {
	t.Helper()
	dir := f.root
	if args[0] == "init" {
		dir = filepath.Dir(dir)
	}
	options := []string{"-C", dir,
		"-c", "user.name=ccdr test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false",
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
	}
	cmd := exec.CommandContext(t.Context(), "git", append(options, args...)...)
	cmd.Env = append(cmd.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, output)
	}
}

func writeChangesFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f changesFixture) write(t *testing.T, path, content string) {
	t.Helper()
	writeChangesFixture(t, filepath.Join(f.root, path), content)
}

func (f changesFixture) request(t *testing.T, path string, params url.Values, wantStatus int, out any) {
	t.Helper()
	params.Set("id", "fixture")
	response := httptest.NewRecorder()
	f.api.Routes()["GET "+path](response, httptest.NewRequest(http.MethodGet, path+"?"+params.Encode(), nil))
	if response.Code != wantStatus {
		t.Fatalf("GET %s %v returned %d, want %d: %s", path, params, response.Code, wantStatus, response.Body)
	}
	if err := json.Unmarshal(response.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

type changesTestSummary struct {
	Files                  []changedFile
	Totals                 changeTotals
	Truncated, Uncommitted int
}

func TestChangesSummaryCapsUntrackedReads(t *testing.T) {
	f := newChangesFixture(t, platform.Current())
	f.write(t, "z-tracked.txt", "old\n")
	f.git(t, "add", "z-tracked.txt")
	f.git(t, "commit", "-m", "base")
	f.write(t, "z-tracked.txt", "new\nanother\n")

	const untracked = 1004
	for i := range untracked {
		f.write(t, fmt.Sprintf("untracked-%04d.txt", i), "one\ntwo\nthree")
	}
	var reads []string
	f.api.readFile = func(repo *platform.Repository, path string, limit int64) ([]byte, error) {
		reads = append(reads, path)
		return repo.ReadWorktreeFile(path, limit)
	}
	var got changesTestSummary
	f.request(t, "/api/ext/changes", url.Values{}, http.StatusOK, &got)
	if len(got.Files) != 1000 || got.Truncated != 5 || got.Uncommitted != untracked+1 {
		t.Fatalf("listed = %d, truncated = %d, uncommitted = %d", len(got.Files), got.Truncated, got.Uncommitted)
	}
	if want := (changeTotals{Files: untracked + 1, Additions: 2 + 999*3, Deletions: 1, Partial: true}); got.Totals != want {
		t.Fatalf("totals = %+v, want %+v", got.Totals, want)
	}
	if got.Files[0].Path != "z-tracked.txt" || len(reads) != 999 {
		t.Fatalf("first file = %q, untracked reads = %d", got.Files[0].Path, len(reads))
	}
	for i, row := range got.Files[1:] {
		want := fmt.Sprintf("untracked-%04d.txt", i)
		if row.Path != want || reads[i] != want || row.Additions != 3 {
			t.Fatalf("row %d = %+v, read %q, want %q with 3 additions", i, row, reads[i], want)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	repo, err := platform.OpenCLIRepository(ctx, platform.Current(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	reads = nil
	_, _, _, err = workingChanges(ctx, repo, "HEAD", func(repo *platform.Repository, path string, limit int64) ([]byte, error) {
		if len(reads) == 2 {
			cancel()
		}
		return f.api.readFile(repo, path, limit)
	})
	if !errors.Is(err, context.Canceled) || len(reads) != 3 {
		t.Fatalf("cancelled summary read %d files and returned %v", len(reads), err)
	}
}

func TestChangesSummaryCountsAllTrackedFiles(t *testing.T) {
	f := newChangesFixture(t, platform.Current())
	for i := range 1002 {
		f.write(t, fmt.Sprintf("tracked-%04d.txt", i), "tracked\n")
	}
	f.git(t, "add", ".")
	var got changesTestSummary
	f.request(t, "/api/ext/changes", url.Values{}, http.StatusOK, &got)
	if len(got.Files) != 1000 || got.Truncated != 2 || got.Totals != (changeTotals{Files: 1002, Additions: 1002}) {
		t.Fatalf("listed = %d, truncated = %d, totals = %+v", len(got.Files), got.Truncated, got.Totals)
	}
}

type longChangesStatus struct {
	platform.Platform
	output string
}

func (p longChangesStatus) Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	if name == "git" && slices.Contains(args, "status") {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPrintChangesFixture$", "--", p.output)
	}
	return p.Platform.Command(ctx, name, args...)
}

// Stream the same bytes on Windows where /bin/cat is unavailable.
func TestPrintChangesFixture(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	b, err := os.ReadFile(os.Args[len(os.Args)-1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stdout.Write(b); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestChangesSummaryStreamsStatusPastOutputLimit(t *testing.T) {
	output := filepath.Join(t.TempDir(), "status")
	const count = 9000
	prefix := strings.Repeat(strings.Repeat("d", 200)+"/", 5)
	var raw strings.Builder
	for i := range count {
		fmt.Fprintf(&raw, "?? %s%05d.txt\x00", prefix, i)
	}
	writeChangesFixture(t, output, raw.String())
	system := longChangesStatus{platform.Current(), output}
	f := newChangesFixture(t, system)
	repo, err := platform.OpenCLIRepository(t.Context(), system, f.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Run(t.Context(), "git", "status"); !errors.Is(err, platform.ErrRepositoryOutput) {
		t.Fatalf("bounded status returned %v, want output limit", err)
	}
	f.api.readFile = func(*platform.Repository, string, int64) ([]byte, error) { return []byte("line\n"), nil }
	var got changesTestSummary
	f.request(t, "/api/ext/changes", url.Values{}, http.StatusOK, &got)
	if len(got.Files) != 1000 || got.Totals != (changeTotals{Files: count, Additions: 1000, Partial: true}) ||
		got.Truncated != count-1000 || got.Uncommitted != count {
		t.Fatalf("listed = %d, truncated = %d, uncommitted = %d, totals = %+v", len(got.Files), got.Truncated, got.Uncommitted, got.Totals)
	}
	if got.Files[999].Path != prefix+"00999.txt" {
		t.Fatalf("last path = %q", got.Files[999].Path)
	}
}

func TestChangesFileReadsOnlyRequestedPath(t *testing.T) {
	f := newChangesFixture(t, platform.Current())
	for path, content := range map[string]string{
		"tracked.txt": "old\n", "old-name.txt": "rename contents\n",
		"both.txt": "before\nmiddle\nlast\n", "net-zero.txt": "original\n",
		"binary.dat": "old\x00binary", "large.txt": "small\n",
		"removed-after-move.txt": "moved and deleted\n",
	} {
		f.write(t, path, content)
	}
	f.git(t, "add", ".")
	f.git(t, "commit", "-m", "base")
	f.git(t, "mv", "old-name.txt", "new-name.txt")
	f.git(t, "mv", "removed-after-move.txt", "deleted-destination.txt")
	if err := os.Remove(filepath.Join(f.root, "deleted-destination.txt")); err != nil {
		t.Fatal(err)
	}
	f.write(t, "tracked.txt", "new\n")
	f.write(t, "both.txt", "staged\nmiddle\nlast\n")
	f.write(t, "net-zero.txt", "staged\n")
	f.git(t, "add", "both.txt", "net-zero.txt")
	f.write(t, "both.txt", "staged\nmiddle\nunstaged\n")
	f.write(t, "net-zero.txt", "original\n")
	f.write(t, "binary.dat", "new\x00binary")
	f.write(t, "large.txt", strings.Repeat("x", changePatchLimit+1))
	for i := range 1010 {
		f.write(t, fmt.Sprintf("untracked-%04d.txt", i), "one\ntwo\n")
	}
	special := "special[?]*.txt"
	if filepath.Separator == '\\' {
		special = "special[abc].txt"
	}
	f.write(t, special, "literal")
	if err := os.Mkdir(filepath.Join(f.root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	f.write(t, "src/new.txt", "nested")
	f.write(t, "untracked.bin", "binary\x00")
	f.write(t, "untracked.large", strings.Repeat("x", changePatchLimit+1))

	var reads []string
	f.api.readFile = func(repo *platform.Repository, path string, limit int64) ([]byte, error) {
		reads = append(reads, path)
		return repo.ReadWorktreeFile(path, limit)
	}
	for _, tc := range []struct {
		path, prev string
		patch      []string
		read       bool
		binary     bool
		renameText bool
	}{
		{path: "tracked.txt", patch: []string{"-old\n+new\n"}},
		{path: "both.txt", patch: []string{"-before\n+staged\n", "-last\n+unstaged\n"}},
		{path: "net-zero.txt", patch: []string{"-original\n+staged\n", "-staged\n+original\n"}},
		{path: "new-name.txt", prev: "old-name.txt", patch: []string{"rename from old-name.txt\nrename to new-name.txt\n"}, read: true, renameText: true},
		{path: "new-name.txt", patch: []string{"rename from old-name.txt\nrename to new-name.txt\n"}, read: true, renameText: true},
		{path: "deleted-destination.txt", prev: "removed-after-move.txt", patch: []string{"-moved and deleted\n"}},
		{path: "deleted-destination.txt", patch: []string{"-moved and deleted\n"}},
		{path: "untracked-1009.txt", patch: []string{"@@ -0,0 +1,2 @@\n+one\n+two\n"}, read: true},
		{path: "src/new.txt", patch: []string{"+nested"}, read: true},
		{path: special, patch: []string{"+literal\n\\ No newline at end of file\n"}, read: true},
		{path: "binary.dat", patch: []string{"Binary files "}, read: true, binary: true},
		{path: "untracked.bin", read: true, binary: true},
		{path: "untracked.large", read: true},
		{path: "large.txt"},
	} {
		t.Run(tc.path+" prev="+tc.prev, func(t *testing.T) {
			reads = nil
			params := url.Values{"path": {tc.path}}
			if tc.prev != "" {
				params.Set("prev", tc.prev)
			}
			var got struct {
				Patch   *string
				Binary  bool
				Content *struct{ OldText, NewText string }
			}
			f.request(t, "/api/ext/changes/file", params, http.StatusOK, &got)
			if got.Binary != tc.binary || (got.Patch == nil) != (len(tc.patch) == 0) {
				t.Fatalf("binary = %v, patch present = %v", got.Binary, got.Patch != nil)
			}
			for _, fragment := range tc.patch {
				if !strings.Contains(*got.Patch, fragment) {
					t.Errorf("patch %q lacks %q", *got.Patch, fragment)
				}
			}
			if tc.renameText && (got.Content == nil || got.Content.OldText != "rename contents\n" || got.Content.NewText != got.Content.OldText) {
				t.Errorf("rename content = %+v", got.Content)
			}
			var wantReads []string
			if tc.read {
				wantReads = []string{tc.path}
			}
			if !reflect.DeepEqual(reads, wantReads) {
				t.Errorf("worktree reads = %v, want %v", reads, wantReads)
			}
		})
	}
	for _, params := range []url.Values{
		{"path": {"old-name.txt"}},
		{"path": {"new-name.txt"}, "prev": {"wrong.txt"}},
		{"path": {"missing.txt"}},
	} {
		var got map[string]any
		f.request(t, "/api/ext/changes/file", params, http.StatusNotFound, &got)
		if got["error"] != "CHG_FILE_GONE" {
			t.Errorf("missing file returned %v", got)
		}
	}
}

func TestChangesFileShowsTrackedConflictAndCommittedRename(t *testing.T) {
	f := newChangesFixture(t, platform.Current())
	f.write(t, "conflict.txt", "base\n")
	f.write(t, "before.txt", "renamed in a commit\n")
	f.git(t, "add", ".")
	f.git(t, "commit", "-m", "base")
	f.git(t, "checkout", "-b", "feature")
	f.git(t, "mv", "before.txt", "after.txt")
	f.write(t, "conflict.txt", "feature\n")
	f.git(t, "add", "conflict.txt")
	f.git(t, "commit", "-m", "feature")
	f.git(t, "checkout", "main")
	f.write(t, "conflict.txt", "main\n")
	f.git(t, "commit", "-am", "main")
	merge := exec.CommandContext(t.Context(), "git", "-C", f.root, "-c", "core.hooksPath=/dev/null",
		"-c", "user.name=ccdr test", "-c", "user.email=test@example.invalid", "merge", "feature")
	merge.Env = append(merge.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := merge.CombinedOutput(); !platform.RepositoryExitCode(err, 1) {
		t.Fatalf("merge = %v (%s), want conflict", err, out)
	}

	var summary changesTestSummary
	f.request(t, "/api/ext/changes", url.Values{}, http.StatusOK, &summary)
	if summary.Truncated != 0 || summary.Totals.Partial || !fileAtPath(summary.Files, "conflict.txt").Conflicted {
		t.Fatalf("conflict summary = %+v", summary)
	}
	var got struct{ Patch string }
	f.request(t, "/api/ext/changes/file", url.Values{"path": {"conflict.txt"}}, http.StatusOK, &got)
	if !strings.Contains(got.Patch, "+<<<<<<< HEAD\n") || !strings.Contains(got.Patch, "+>>>>>>> feature\n") {
		t.Fatalf("conflict patch = %q", got.Patch)
	}
	f.git(t, "merge", "--abort")
	f.git(t, "checkout", "feature")
	f.request(t, "/api/ext/changes/file", url.Values{"path": {"after.txt"}}, http.StatusOK, &got)
	if !strings.Contains(got.Patch, "rename from before.txt\nrename to after.txt\n") {
		t.Fatalf("committed rename patch = %q", got.Patch)
	}
}
