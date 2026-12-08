package clihost

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/platform"
)

func TestCLIRewindAndFork(t *testing.T) {
	m := fakeManager(t)
	t.Setenv("CCDR_FAKE_HISTORY", "1")
	t.Setenv("CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING", "0")
	if health, err := m.Health(t.Context()); err != nil || !health.Capabilities["undoRewind"] {
		t.Fatalf("CLI health = %+v, %v", health, err)
	}
	id := startFake(t, m, "first question")
	var prior string
	waitRecord(t, m, id, func(s *liveSession) bool {
		prior = s.record.LastAssistant
		return !s.running() && validUUID(prior)
	})
	first := readFakeInputs(t, m)[0].UUID
	target := uuid()
	if got := script(t, m, "send_queued", id, "retry this question", target); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.record.CompletedTurns == 2 })
	reader := desktop.NewHostReader(m, nil)
	routes := httpapi.NewRewindAPI(m.transcripts, reader, desktop.NewWriter(reader)).Routes()
	var eligibility struct {
		Can  bool
		UUID string
	}
	assertGET(t, routes["GET /api/ext/rewind/can"], "/api/ext/rewind/can?id="+id+"&uuid="+target, 200, &eligibility)
	if !eligibility.Can || eligibility.UUID != target {
		t.Fatalf("eligibility = %+v", eligibility)
	}
	if _, err := os.Stat(filepath.Join(m.configDir, "rewind-files.log")); !os.IsNotExist(err) {
		t.Fatalf("dry run changed files: %v", err)
	}

	var fork struct{ SessionID string }
	cliPost(t, routes["POST /api/ext/fork"], "/api/ext/fork", map[string]string{"id": id, "uuid": first}, 200, &fork)
	if fork.SessionID == "" || fork.SessionID == id {
		t.Fatalf("fork = %+v", fork)
	}
	child, found, err := m.transcripts.Get(t.Context(), fork.SessionID)
	if err != nil || !found || child.Parent.ID != id || child.Parent.Kind != "fork" {
		t.Fatalf("fork row = %+v, found = %v, err = %v", child, found, err)
	}
	parentCLI := strings.TrimPrefix(id, "local_")
	transcriptPath := func(cli string) string {
		return filepath.Join(m.configDir, "projects", "fake", cli+".jsonl")
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	original := read(transcriptPath(parentCLI))
	assertOriginal := func() {
		t.Helper()
		if got := read(transcriptPath(parentCLI)); !bytes.Equal(got, original) {
			t.Fatalf("parent transcript changed: %s", got)
		}
	}
	assertLaunchFlags(t, m, "--resume", parentCLI, "--resume-session-at", first, "--fork-session", "--session-id", child.CLIID)
	// The CLI may defer writing a fork's transcript until its first prompt.
	if _, err := m.haltSession(t.Context(), fork.SessionID, true); err != nil {
		t.Fatal(err)
	}
	if got := script(t, m, "send_background", fork.SessionID, "fork continuation"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, fork.SessionID, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	assertLaunchFlags(t, m, "--resume", parentCLI, "--resume-session-at", first, "--fork-session", "--session-id", child.CLIID)
	if branched := string(read(transcriptPath(child.CLIID))); !strings.Contains(branched, "fork continuation") || strings.Contains(branched, target) {
		t.Fatalf("fork transcript = %s", branched)
	}
	assertOriginal()
	if _, err := os.Stat(filepath.Join(m.configDir, "rewind-files.log")); !os.IsNotExist(err) {
		t.Fatalf("fork restored files: %v", err)
	}

	if _, err := m.haltSession(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	var rewind struct {
		Prefill             string
		FilesRestoredPartly bool
	}
	cliPost(t, routes["POST /api/ext/rewind"], "/api/ext/rewind", map[string]string{"id": id, "uuid": target}, 200, &rewind)
	if rewind.Prefill != "retry this question" || rewind.FilesRestoredPartly {
		t.Fatalf("rewind = %+v", rewind)
	}
	var rewound record
	waitRecord(t, m, id, func(s *liveSession) bool {
		rewound = s.record
		return len(rewound.RewindHistory) == 1
	})
	edge := rewound.RewindHistory[0]
	if edge.Parent != parentCLI || edge.Child == parentCLI || edge.ForkPoint != prior || edge.At <= 0 || rewound.CLISessionID != parentCLI {
		t.Fatalf("pending rewind = %+v", rewound)
	}
	assertLaunchFlags(t, m, "--resume", parentCLI, "--resume-session-at", prior, "--fork-session", "--session-id", edge.Child)
	assertOriginal()
	row, found, err := m.transcripts.Get(t.Context(), id)
	if err != nil || !found || row.CLIID != edge.Child || row.ID != id {
		t.Fatalf("rewound row = %+v, found = %v, err = %v", row, found, err)
	}
	page := m.transcripts.Transcript(row, 60, nil)
	if !page.OK || len(page.Messages) != 2 || page.Messages[0].Text == nil || *page.Messages[0].Text != "first question" ||
		page.Messages[1].Text == nil || *page.Messages[1].Text != "An assistant reply" {
		t.Fatalf("read-only fork preview = %+v", page)
	}
	logPath := filepath.Join(m.configDir, "rewind-files.log")
	if data := read(logPath); string(data) != target+"\n" {
		t.Fatalf("file rewind calls = %q", data)
	}
	file := filepath.Join(rewound.CWD, "example.txt")
	if data := read(file); string(data) != "restored" {
		t.Fatalf("restored file = %q", data)
	}

	if got := script(t, m, "send_background", id, "hold"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.turnRunning && s.record.CLISessionID == edge.Child })
	for _, path := range []string{"/api/ext/rewind", "/api/ext/fork", "/api/ext/rewind/undo"} {
		var reply struct{ Error string }
		cliPost(t, routes["POST "+path], path, map[string]string{"id": id, "uuid": first}, 409, &reply)
		if reply.Error != "REWIND_RUNNING" {
			t.Fatalf("%s during turn = %+v", path, reply)
		}
	}
	if _, err := m.haltSession(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	priorFork := read(transcriptPath(edge.Child))
	cliPost(t, routes["POST /api/ext/rewind"], "/api/ext/rewind", map[string]string{"id": id, "uuid": first}, 200, &rewind)
	if rewind.Prefill != "first question" {
		t.Fatalf("first rewind = %+v", rewind)
	}
	waitRecord(t, m, id, func(s *liveSession) bool {
		rewound = s.record
		return len(rewound.RewindHistory) == 2
	})
	fresh := rewound.RewindHistory[1]
	if fresh.Parent != edge.Child || fresh.Child == edge.Child || fresh.ForkPoint != "" {
		t.Fatalf("fresh rewind edge = %+v", fresh)
	}
	if args := lastLaunchArgs(t, m); slices.Contains(args, "--resume") || slices.Contains(args, "--fork-session") {
		t.Fatalf("first-message rewind args = %v", args)
	}
	assertLaunchFlags(t, m, "--session-id", fresh.Child)
	assertOriginal()
	if got := read(transcriptPath(edge.Child)); !bytes.Equal(got, priorFork) {
		t.Fatalf("first-message rewind changed the preceding fork: %s", got)
	}

	// Reopening the host preserves both undo edges, even before the fresh
	// process has reported init or created a transcript.
	m.close()
	m, err = New(&config.Config{Home: m.home, ClaudeConfigDir: m.configDir, CLI: m.cliSettings()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.close)
	settings := m.cliSettings()
	settings.ImportSDKSessions = true
	m.SetCLISettings(func() config.CLISettings { return settings }, nil)
	m.scanImports(t.Context())
	if len(m.records) != 2 {
		t.Fatalf("rewind edges leaked into the import list: %v", m.records)
	}
	reader = desktop.NewHostReader(m, nil)
	routes = httpapi.NewRewindAPI(m.transcripts, reader, desktop.NewWriter(reader)).Routes()
	undoPath := "/api/ext/rewind/undo"
	for _, cliID := range []string{edge.Child, parentCLI} {
		var reply struct{ OK bool }
		cliPost(t, routes["POST "+undoPath], undoPath, map[string]string{"id": id}, 200, &reply)
		waitRecord(t, m, id, func(s *liveSession) bool { return reply.OK && s.record.CLISessionID == cliID && s.proc == nil })
	}
	assertOriginal()
	if data := read(logPath); string(data) != target+"\n"+first+"\n" {
		t.Fatalf("undo issued a file restore: %q", data)
	}
	if data := read(file); string(data) != "restored" {
		t.Fatalf("undo changed restored file: %q", data)
	}
	if got := script(t, m, "undo_rewind", id); got != `{"error":"UNDO_UNAVAILABLE"}` {
		t.Fatal(got)
	}
	if got := script(t, m, "send_background", id, "after undo"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.record.CompletedTurns == 3 })
	args := lastLaunchArgs(t, m)
	if slices.Contains(args, "--fork-session") || slices.Contains(args, "--resume-session-at") {
		t.Fatalf("undo did not resume normally: %v", args)
	}
	assertLaunchFlags(t, m, "--resume", parentCLI)
	if got := read(transcriptPath(parentCLI)); !bytes.HasPrefix(got, original) || !bytes.Contains(got, []byte("after undo")) {
		t.Fatalf("undo resumed the wrong history: %s", got)
	}
}

func TestCLIRewindFileRestoreOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, mode, extraRow string
		available, partial   bool
	}{
		{name: "fewer files", mode: "fewer-files", available: true, partial: true},
		{name: "restore error", mode: "error", available: true, partial: true},
		{name: "control rejection", mode: "rejected", available: true, partial: true},
		{name: "Bash", extraRow: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}`, available: true, partial: true},
		{name: "compact boundary", extraRow: `{"type":"system","subtype":"compact_boundary"}`},
		{name: "no checkpoint", mode: "no-checkpoint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fakeManager(t)
			t.Setenv("CCDR_FAKE_REWIND", tc.mode)
			id := startFake(t, m, "original prompt")
			waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.record.CompletedTurns == 1 })
			target := readFakeInputs(t, m)[0].UUID
			path := filepath.Join(m.configDir, "projects", "fake", strings.TrimPrefix(id, "local_")+".jsonl")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.extraRow != "" {
				before = append(before, tc.extraRow+"\n"...)
				if err := os.WriteFile(path, before, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := script(t, m, "can_rewind", id, target); (got == "true") != tc.available {
				t.Fatalf("can_rewind = %s", got)
			}
			reader := desktop.NewHostReader(m, nil)
			route := httpapi.NewRewindAPI(m.transcripts, reader, desktop.NewWriter(reader)).Routes()["POST /api/ext/rewind"]
			var reply struct {
				Error, Prefill      string
				FilesRestoredPartly bool
			}
			status := http.StatusConflict
			if tc.available {
				status = http.StatusOK
			}
			cliPost(t, route, "/api/ext/rewind", map[string]string{"id": id, "uuid": target}, status, &reply)
			if !tc.available {
				if reply.Error != "REWIND_UNAVAILABLE" {
					t.Fatalf("refusal = %+v", reply)
				}
				for _, input := range readFakeInputs(t, m) {
					if r := input.Request; r.Subtype == "rewind_files" &&
						(tc.mode == "" || r.DryRun == nil || !*r.DryRun) {
						t.Fatalf("unexpected checkpoint request: %+v", r)
					}
				}
			} else {
				waitRecord(t, m, id, func(s *liveSession) bool {
					return len(s.record.RewindHistory) == 1 && s.record.RewindHistory[0].FilesRestoredPartly == tc.partial
				})
				if reply.Prefill != "original prompt" || reply.FilesRestoredPartly != tc.partial {
					t.Fatalf("rewind = %+v", reply)
				}
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
				t.Fatalf("original transcript = %q, %v", after, err)
			}
		})
	}
}

func TestCLIRewindUsesReportedSessionID(t *testing.T) {
	m := fakeManager(t)
	t.Setenv("CCDR_FAKE_HISTORY", "1")
	reported := uuid()
	t.Setenv("CCDR_FAKE_FORK_INIT_ID", reported)
	id := startFake(t, m, "first prompt")
	waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.record.CompletedTurns == 1 })
	target := uuid()
	if got := script(t, m, "send_queued", id, "second prompt", target); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.record.CompletedTurns == 2 })
	if got := script(t, m, "rewind_session", id, target); got != `{"prefill":"second prompt"}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CLISessionID == reported && s.record.RewindHistory[0].Child == reported && !s.running()
	})
	if got := script(t, m, "undo_rewind", id); got != `{}` {
		t.Fatal(got)
	}
}

func TestCLIRewindRefusesImportedOrMissingWorkingDirectory(t *testing.T) {
	for _, imported := range []bool{true, false} {
		name := "missing cwd"
		if imported {
			name = "imported"
		}
		t.Run(name, func(t *testing.T) {
			m := fakeManager(t)
			id := startFake(t, m, "original prompt")
			waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.record.CompletedTurns == 1 })
			target := readFakeInputs(t, m)[0].UUID
			if got := script(t, m, "rewind_session", id, target); got != `{"prefill":"original prompt"}` {
				t.Fatal(got)
			}
			if got := script(t, m, "send_background", id, "replacement prompt"); got != `{"ok":true}` {
				t.Fatal(got)
			}
			waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.record.CompletedTurns == 2 })
			s := m.session(id)
			m.mu.Lock()
			s.record.Imported = imported
			if !imported {
				s.record.CWD = filepath.Join(s.record.CWD, "missing")
			}
			m.mu.Unlock()
			inputs := readFakeInputs(t, m)
			target = inputs[len(inputs)-1].UUID
			if got := script(t, m, "can_rewind", id, target); got != "false" {
				t.Fatal(got)
			}
			reader := desktop.NewHostReader(m, nil)
			routes := httpapi.NewRewindAPI(m.transcripts, reader, desktop.NewWriter(reader)).Routes()
			for _, tc := range []struct{ path, want string }{
				{"/api/ext/rewind", "REWIND_UNAVAILABLE"},
				{"/api/ext/rewind/undo", "UNDO_UNAVAILABLE"},
			} {
				want := tc.want
				if !imported {
					want = "BAD_CWD"
				}
				var reply struct{ Error string }
				cliPost(t, routes["POST "+tc.path], tc.path, map[string]string{"id": id, "uuid": target}, 409, &reply)
				if reply.Error != want {
					t.Fatalf("%s = %+v, want %s", tc.path, reply, want)
				}
			}
			if after := readFakeInputs(t, m); len(after) != len(inputs) {
				t.Fatalf("refused actions sent additional CLI input: %+v", after[len(inputs):])
			}
		})
	}
}

func lastLaunchArgs(t *testing.T, m *Manager) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.configDir, "argv.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var args []string
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &args); err != nil {
		t.Fatal(err)
	}
	return args
}

func assertLaunchFlags(t *testing.T, m *Manager, flags ...string) {
	t.Helper()
	args := lastLaunchArgs(t, m)
	i := slices.Index(args, flags[0])
	if i < 0 || i+len(flags) > len(args) || !slices.Equal(args[i:i+len(flags)], flags) {
		t.Fatalf("last launch args = %v, want %v", args, flags)
	}
}

func cliStartRoutes(m *Manager) map[string]http.HandlerFunc {
	reader := desktop.NewHostReader(m, nil)
	start := httpapi.NewStartAPI(m.transcripts, new(httpapi.ModelsCache), func() config.NewSessionDefaults {
		return config.NewSessionDefaults{}
	}, platform.Current(), reader, desktop.NewWriter(reader))
	start.AllowHomePaths()
	start.SetCLIRepositoryOpener(platform.OpenCLIRepository)
	return start.Routes()
}

func TestCLIScratchStart(t *testing.T) {
	m := fakeManager(t)
	routes := cliStartRoutes(m)
	var options struct {
		ScratchAvailable bool
		Projects         []any
	}
	assertGET(t, routes["GET /api/ext/start/options"], "/api/ext/start/options", 200, &options)
	if !options.ScratchAvailable {
		t.Fatal("scratch is missing from start options")
	}
	dirs := make(map[string]bool)
	for range 2 {
		var reply struct {
			SessionID string
			Indexed   bool
		}
		cliPost(t, routes["POST /api/ext/start"], "/api/ext/start",
			map[string]any{"prompt": "scratch task", "scratch": true}, 200, &reply)
		s, found, err := m.transcripts.Get(t.Context(), reply.SessionID)
		if err != nil || !found || !reply.Indexed || !s.Scratch || s.Project != "" {
			t.Fatalf("scratch session = %+v, reply = %+v, found = %v, err = %v", s, reply, found, err)
		}
		info, err := os.Stat(s.CWD)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(s.CWD) != filepath.Join(m.home, "cli", "scratch") || !strings.HasPrefix(filepath.Base(s.CWD), "scratch-") ||
			!info.IsDir() || info.Mode().Perm() != 0o700 || dirs[s.CWD] {
			t.Fatalf("invalid scratch directory %q (%v)", s.CWD, info.Mode())
		}
		dirs[s.CWD] = true
	}
	assertGET(t, routes["GET /api/ext/start/options"], "/api/ext/start/options", 200, &options)
	if len(options.Projects) != 0 {
		t.Fatalf("scratch directories leaked into projects: %v", options.Projects)
	}
}

func TestCLIWorktreeStartAndRollback(t *testing.T) {
	m := fakeManager(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(cwd, "init", "-b", "main")
	commit := func(message, content string, parents ...string) string {
		writeFixture(t, filepath.Join(cwd, "fixture.txt"), content)
		git(cwd, "add", "--", "fixture.txt")
		tree := git(cwd, "write-tree")
		return git(cwd, append([]string{"-c", "user.name=ccdr test", "-c", "user.email=test@example.invalid",
			"-c", "commit.gpgsign=false", "commit-tree", tree, "-m", message}, parents...)...)
	}
	source := commit("source", "source contents")
	head := commit("head", "head contents", "-p", source)
	git(cwd, "update-ref", "refs/heads/main", head)
	git(cwd, "update-ref", "refs/heads/source", source)
	exclude := filepath.Join(cwd, ".git", "info", "exclude")
	writeFixture(t, exclude, "# original exclude without a trailing newline")
	routes := cliStartRoutes(m)
	var options struct {
		Branches      []string
		CurrentBranch string
	}
	assertGET(t, routes["GET /api/ext/start/options"], "/api/ext/start/options?"+url.Values{"cwd": {cwd}}.Encode(), 200, &options)
	if options.CurrentBranch != "main" || !slices.Contains(options.Branches, "source") {
		t.Fatalf("worktree options = %+v", options)
	}
	reader := desktop.NewHostReader(m, nil)
	changes := httpapi.NewChangesAPI(m.transcripts, reader, platform.Current(), m.configDir)
	pr := httpapi.NewPRAPI(m.transcripts, reader, platform.Current(), m.configDir)
	changes.SetCLIRepositoryOpener(m.OpenSessionRepository)
	pr.SetCLIRepositoryOpener(m.OpenSessionRepository)
	for _, tc := range []struct{ branch, tip, content string }{{"", head, "head contents"}, {"source", source, "source contents"}} {
		body := map[string]any{"cwd": cwd, "prompt": "same worktree title", "worktree": true}
		if tc.branch != "" {
			body["branch"] = tc.branch
		}
		var reply struct{ SessionID string }
		cliPost(t, routes["POST /api/ext/start"], "/api/ext/start", body, 200, &reply)
		row, found, err := m.transcripts.Get(t.Context(), reply.SessionID)
		if err != nil || !found || filepath.Dir(row.CWD) != filepath.Join(cwd, ".claude", "worktrees") || row.Project != cwd {
			t.Fatalf("worktree row = %+v, found = %v, err = %v", row, found, err)
		}
		if branch, tip := git(row.CWD, "branch", "--show-current"), git(row.CWD, "rev-parse", "HEAD"); branch != filepath.Base(row.CWD) || tip != tc.tip {
			t.Fatalf("worktree branch = %s, tip = %s", branch, tip)
		}
		if data, err := os.ReadFile(filepath.Join(row.CWD, "fixture.txt")); err != nil || string(data) != tc.content {
			t.Fatalf("worktree file = %q, %v", data, err)
		}
		waitRecord(t, m, reply.SessionID, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
		assertRepositorySidePages(t, changes, pr, reply.SessionID, 200)
	}
	if status := git(cwd, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("worktrees showed up in git status: %s", status)
	}
	if data, err := os.ReadFile(exclude); err != nil || string(data) != "# original exclude without a trailing newline\n/.claude/worktrees/\n" {
		t.Fatalf("repository exclude = %q, error = %v", data, err)
	}
	if got := script(t, m, "start_session", startOptions{CWD: cwd, UseWorktree: true, SourceBranch: "missing", Message: "missing"}); got != `{"refused":true}` {
		t.Fatalf("invalid source = %s", got)
	}
	repo, err := platform.OpenCLIRepository(t.Context(), failWorktreeAttach{platform.Current()}, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorktree(t.Context(), "test-failed", "source"); err == nil {
		t.Fatal("injected Git failure accepted")
	}
	if _, err := os.Lstat(filepath.Join(cwd, ".claude", "worktrees", "test-failed")); !os.IsNotExist(err) {
		t.Fatalf("failed worktree remains: %v", err)
	}
	if refs := git(cwd, "for-each-ref", "refs/heads/test-failed"); refs != "" {
		t.Fatalf("failed branch remains: %s", refs)
	}
	if trees := git(cwd, "worktree", "list", "--porcelain"); strings.Contains(trees, "test-failed") {
		t.Fatalf("failed worktree remains registered: %s", trees)
	}
}

func TestCLIWorktreeRepositoryOpenFailureIsLogged(t *testing.T) {
	m := fakeManager(t)
	var logs bytes.Buffer
	m.logger = log.New(&logs, "", 0)
	var reply struct{ Error string }
	cliPost(t, cliStartRoutes(m)["POST /api/ext/start"], "/api/ext/start", map[string]any{
		"cwd": t.TempDir(), "prompt": "try a worktree", "worktree": true,
	}, http.StatusBadRequest, &reply)
	if reply.Error != "START_FAILED" || !strings.Contains(logs.String(), "open repository: "+platform.ErrNoRepository.Error()) {
		t.Fatalf("worktree refusal = %+v, logs = %s", reply, logs.String())
	}
}

type failWorktreeAttach struct{ platform.Platform }

func (p failWorktreeAttach) Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	if name == "git" && slices.Contains(args, "refs/heads/test-failed") && slices.Contains(args, "symbolic-ref") {
		return exec.CommandContext(ctx, "false")
	}
	return p.Platform.Command(ctx, name, args...)
}
