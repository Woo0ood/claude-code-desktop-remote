package clihost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/platform"
)

func fixtureRecord(t *testing.T, m *Manager, cwd string, at int64, archived bool) record {
	t.Helper()
	id := uuid()
	r := record{
		SessionID: "local_" + id, CLISessionID: id, CWD: cwd, OriginCWD: cwd,
		Title: "Fixture", LastActivityAt: at, IsArchived: archived,
	}
	if err := r.save(m.dir); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.records[r.SessionID] = &liveSession{record: r}
	m.mu.Unlock()
	return r
}

func assertGET(t *testing.T, handler http.HandlerFunc, path string, status int, out any) {
	t.Helper()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	if w.Code != status {
		t.Fatalf("%s: HTTP %d, want %d: %s", path, w.Code, status, w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}

func writeFixture(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

type cliDirectoryReader struct {
	*Manager
	reader *desktop.Reader
}

func (r cliDirectoryReader) ListSessionDirectory(ctx context.Context, id, dir string) ([]httpapi.DirEntry, error) {
	var entries []httpapi.DirEntry
	err := r.reader.ReadJSON(ctx, "listSessionDirectory", "list_session_directory", &entries, id, dir)
	return entries, err
}

func TestCLIProjectDirectory(t *testing.T) {
	m := fakeManager(t)
	cwd, extra, outside := t.TempDir(), t.TempDir(), t.TempDir()
	r := fixtureRecord(t, m, cwd, 1, false)
	if got := script(t, m, "add_directories", r.SessionID, []string{extra}); got != `{"ok":true}` {
		t.Fatal(got)
	}
	for _, name := range []string{"a.txt", ".env.local"} {
		writeFixture(t, filepath.Join(cwd, name), "fixture")
	}
	writeFixture(t, filepath.Join(extra, "extra.txt"), "extra")
	writeFixture(t, filepath.Join(outside, "outside.txt"), "outside")
	if err := os.Mkdir(filepath.Join(cwd, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"escape": outside, "other-root": extra, "inside": filepath.Join(cwd, "sub"), "private": ".env.local",
	} {
		if err := os.Symlink(target, filepath.Join(cwd, name)); err != nil {
			t.Fatal(err)
		}
	}

	reader := desktop.NewHostReader(m, nil)
	api := httpapi.NewFileAPI(m.transcripts, cliDirectoryReader{m, reader}, filepath.Join(m.home, "uploads"), m.configDir)
	handler := api.Routes()["GET /api/ext/files"]
	list := func(path string, status int) []string {
		t.Helper()
		var response struct {
			Entries []struct{ Name string }
		}
		assertGET(t, handler, "/api/ext/files?"+url.Values{"id": {r.SessionID}, "path": {path}}.Encode(), status, &response)
		var names []string
		for _, entry := range response.Entries {
			names = append(names, entry.Name)
		}
		return names
	}
	if names := list("", 200); !slices.Equal(names, []string{"a.txt", "inside", "sub"}) {
		t.Fatalf("entries = %v", names)
	}
	if names := list(extra, 200); !slices.Equal(names, []string{"extra.txt"}) {
		t.Fatalf("additional root entries = %v", names)
	}
	list("escape", 404)
	list("sub/../escape", 400)
	list(outside, 400)
	list("other-root", 404)
	if _, err := m.Script(t.Context(), "list_session_directory", r.SessionID, "escape"); err == nil {
		t.Fatal("direct listing escaped its root")
	}
}

func TestCLIRepositorySidePages(t *testing.T) {
	m := fakeManager(t)
	r := fixtureRecord(t, m, t.TempDir(), 1, false)
	m.records[r.SessionID].record.Branch = "recorded-branch"
	m.records[r.SessionID].record.PRs = []repositoryPR{{
		URL: "https://github.com/example/project/pull/12", PRNumber: 12, Repo: "example/project", Host: "github.com",
	}}
	var facts repositorySession
	if err := json.Unmarshal([]byte(script(t, m, "read_repository_session", r.SessionID)), &facts); err != nil ||
		facts.CWD != r.CWD || facts.OriginCWD != r.CWD || facts.Branch != "recorded-branch" ||
		facts.Remote || facts.Running || len(facts.PRs) != 1 || facts.PRs[0].PRNumber != 12 {
		t.Fatalf("repository facts = %+v, %v", facts, err)
	}

	cwd, err := os.MkdirTemp(".", "test-project-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cwd) })
	cwd, err = filepath.Abs(cwd)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := platform.RepositoryFolder(cwd); err != nil {
		t.Skip("repository APIs only open projects below the user's home")
	}
	cmd := exec.CommandContext(t.Context(), "git", "init", "-b", "fixture-branch", cwd)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", output, err)
	}
	writeFixture(t, filepath.Join(cwd, "change.txt"), "untracked change\n")
	if err := os.MkdirAll(m.configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	r = fixtureRecord(t, m, cwd, 2, false)
	reader := desktop.NewHostReader(m, nil)
	if err := reader.Read(t.Context(), "getSession", "read_repository_session", &facts, r.SessionID); err != nil || facts.Branch != "fixture-branch" {
		t.Fatalf("Git branch = %q, %v", facts.Branch, err)
	}
	changes := httpapi.NewChangesAPI(m.transcripts, reader, platform.Current(), m.configDir)
	pr := httpapi.NewPRAPI(m.transcripts, reader, platform.Current(), m.configDir)
	assertRepositorySidePages(t, changes, pr, r.SessionID, 403)
	changes.SetCLIRepositoryOpener(m.OpenSessionRepository)
	pr.SetCLIRepositoryOpener(m.OpenSessionRepository)
	var change struct {
		Repo   bool
		Branch string
		Files  []struct{ Path string }
	}
	assertGET(t, changes.Routes()["GET /api/ext/changes"], "/api/ext/changes?id="+r.SessionID, 200, &change)
	if !change.Repo || change.Branch != "fixture-branch" || len(change.Files) != 1 || change.Files[0].Path != "change.txt" {
		t.Fatalf("changes = %+v", change)
	}
	var result map[string]any
	assertGET(t, pr.Routes()["GET /api/ext/pr"], "/api/ext/pr?id="+r.SessionID, 200, &result)
	if number, found := result["number"]; number != nil || !found || result["ok"] != true {
		t.Fatalf("PR = %+v", result)
	}
	trustPath := filepath.Join(m.configDir, ".claude.json")
	if _, err := os.Stat(trustPath); !os.IsNotExist(err) {
		t.Fatalf("CLI repository pages created a trust file: %v", err)
	}
	writeFixture(t, trustPath, jsonString(map[string]any{"projects": map[string]any{cwd: map[string]bool{"hasTrustDialogAccepted": true}}}))
	changes.SetCLIRepositoryOpener(nil)
	pr.SetCLIRepositoryOpener(nil)
	assertRepositorySidePages(t, changes, pr, r.SessionID, 200)
}

func assertRepositorySidePages(t *testing.T, changes *httpapi.ChangesAPI, pr *httpapi.PRAPI, id string, status int) {
	t.Helper()
	for path, handler := range map[string]http.HandlerFunc{
		"/api/ext/changes": changes.Routes()["GET /api/ext/changes"],
		"/api/ext/pr":      pr.Routes()["GET /api/ext/pr"],
	} {
		var result struct{ Error string }
		assertGET(t, handler, path+"?id="+id, status, &result)
		if status == 403 && result.Error != "CHG_UNTRUSTED" {
			t.Fatalf("%s error = %q", path, result.Error)
		}
	}
}

func TestCLISessionRepositoryTrust(t *testing.T) {
	m := fakeManager(t)
	root := t.TempDir()
	if output, err := exec.CommandContext(t.Context(), "git", "init", "-b", "main", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, output)
	}
	for _, name := range []string{"current/subdir", "origin", "additional", "imported", "unrecorded"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(t.TempDir(), "additional-alias")
	if err := os.Symlink(filepath.Join(root, "additional"), alias); err != nil {
		t.Fatal(err)
	}
	r := fixtureRecord(t, m, filepath.Join(root, "current"), 1, false)
	m.mu.Lock()
	m.records[r.SessionID].record.OriginCWD = filepath.Join(root, "origin")
	m.records[r.SessionID].record.AdditionalDirs = []string{alias}
	m.mu.Unlock()
	writeImport(t, filepath.Join(m.configDir, "projects", "fixture"), uuid(),
		map[string]any{"type": "user", "entrypoint": "cli", "cwd": filepath.Join(root, "imported")})
	m.scanImports(t.Context())
	open := func(path string) (*platform.Repository, error) {
		return m.OpenSessionRepository(t.Context(), platform.Current(), filepath.Join(root, path))
	}
	for _, path := range []string{"current", "origin", "additional", "imported"} {
		if _, err := open(path); err != nil {
			t.Errorf("open recorded directory %q: %v", path, err)
		}
	}
	for _, path := range []string{".", "current/subdir", "unrecorded"} {
		if _, err := open(path); !errors.Is(err, platform.ErrRepositoryUntrusted) {
			t.Errorf("open unrecorded directory %q: %v", path, err)
		}
	}
	trusted, err := filepath.EvalSymlinks(filepath.Join(root, "unrecorded"))
	if err != nil {
		t.Fatal(err)
	}
	trust := jsonString(map[string]any{"projects": map[string]any{trusted: map[string]bool{"hasTrustDialogAccepted": true}}})
	trustPath := filepath.Join(m.configDir, ".claude.json")
	writeFixture(t, trustPath, trust)
	if _, err := open("unrecorded"); err != nil {
		t.Fatalf("open via Claude trust record: %v", err)
	}
	if current, err := os.ReadFile(trustPath); err != nil || string(current) != trust {
		t.Fatalf("Claude trust file changed: %v", err)
	}
}

func TestCLIConversationSearch(t *testing.T) {
	m := fakeManager(t)
	project := filepath.Join(m.configDir, "projects", "fake")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	active := fixtureRecord(t, m, cwd, 8, false)
	archive := fixtureRecord(t, m, cwd, 10, true)
	excluded := fixtureRecord(t, m, cwd, 20, false)
	legacy := fixtureRecord(t, m, cwd, 5, false)
	put := func(r record, lines ...string) {
		t.Helper()
		writeFixture(t, filepath.Join(project, r.CLISessionID+".jsonl"), strings.Join(lines, "\n")+"\n")
	}
	put(active,
		`{"type":"user","message":{"content":"nEEdle first"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"🌿 NeEdLe assistant"}]}}`)
	put(archive, `{"type":"user","message":{"content":"NEEDLE archived"}}`)
	put(excluded,
		`{"type":"system","content":"needle"}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"needle"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"needle"},{"type":"tool_use","input":{"text":"needle"}}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"needle"}]}}`)
	put(legacy, `{"type":"user","message":{"content":"needle beyond window"}}`, strings.Repeat("x", searchBytesPerSession))
	handler := httpapi.NewDiscoveryAPI(desktop.NewHostReader(m, nil), m.transcripts).Routes()["GET /api/ext/search"]
	var reply struct {
		Hits []struct {
			ID, Snippet string
			At          int64
			Matches     [][2]int
		}
	}
	assertGET(t, handler, "/api/ext/search?q=needle", 200, &reply)
	if len(reply.Hits) != 1 || reply.Hits[0].ID != active.SessionID || reply.Hits[0].Snippet != "🌿 NeEdLe assistant" ||
		reply.Hits[0].At != 8 || !slices.Equal(reply.Hits[0].Matches, [][2]int{{3, 9}}) {
		t.Fatalf("active results = %+v", reply.Hits)
	}
	assertGET(t, handler, "/api/ext/search?q=needle&archived=1&limit=1", 200, &reply)
	if len(reply.Hits) != 1 || reply.Hits[0].ID != archive.SessionID {
		t.Fatalf("archived results = %+v", reply.Hits)
	}
}

func TestCLISuggestionClearsForNewTurn(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "first turn")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.PromptSuggestion == "Continue" })
	reader := desktop.NewHostReader(m, nil)
	endpoint := httpapi.NewSuggestionAPI(reader).Routes()["GET /api/ext/suggestion"]
	var reply struct{ Suggestion *string }
	path := "/api/ext/suggestion?id=" + id
	assertGET(t, endpoint, path, 200, &reply)
	if reply.Suggestion == nil || *reply.Suggestion != "Continue" {
		t.Fatalf("suggestion was %v", reply.Suggestion)
	}
	script(t, m, "send_background", id, "hold")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.turnRunning && s.record.PromptSuggestion == "" })
	assertGET(t, endpoint, path, 200, &reply)
	if reply.Suggestion != nil {
		t.Fatalf("suggestion during turn = %q", *reply.Suggestion)
	}
	p := liveProcess(t, m, id)
	fakeControl(t, p, "interrupt")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
	if got := script(t, m, "read_suggestion", id); got != "null" {
		t.Fatal(got)
	}
}
