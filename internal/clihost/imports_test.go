package clihost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/sessions"
)

func writeImport(t *testing.T, dir, id string, rows ...map[string]any) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.Builder{}
	for _, row := range rows {
		if err := json.NewEncoder(&body).Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(body.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImportSelectionAndRescan(t *testing.T) {
	m := fakeManager(t)
	cli := m.cliSettings()
	cli.ImportSDKSessions = true
	m.SetCLISettings(func() config.CLISettings { return cli }, nil)
	project := filepath.Join(m.configDir, "projects", "work")
	cwd := t.TempDir()
	created := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		entrypoint, cwd, title, directory, want string
		sidechain                               bool
	}{
		{"cli", cwd, "Terminal title", project, "Terminal title", false},
		{"sdk-cli", cwd, "", project, "First user prompt", false},
		{"sdk-cli", cwd, "", project, "Imported summary", false},
		{"desktop", cwd, "", project, "", false},
		{"", cwd, "", project, "", false},
		{"cli", "", "", project, "", false},
		{"cli", cwd, "", project, "", true},
		{"cli", cwd, "", filepath.Join(project, "subagents"), "", false},
	} {
		id := uuid()
		rows := []map[string]any{{
			"type": "user", "entrypoint": tc.entrypoint, "cwd": tc.cwd, "isSidechain": tc.sidechain,
			"message": map[string]string{"content": "\n First user prompt \nsecond line"}, "timestamp": created,
		}}
		if tc.title != "" || tc.want == "Imported summary" {
			rows = append(rows, map[string]any{"type": "summary", "summary": "Imported summary"})
		}
		if tc.title != "" {
			rows = append(rows, map[string]any{"type": "custom-title", "customTitle": tc.title})
		}
		writeImport(t, tc.directory, id, rows...)
		m.scanImports(t.Context())
		s := m.session("local_" + id)
		if tc.want == "" {
			if s != nil {
				t.Fatalf("ineligible entry imported: %+v", s.record)
			}
		} else if s == nil || s.record.Title != tc.want || !s.record.Imported || s.record.TitleSource != "import" ||
			s.record.CreatedAt != created.UnixMilli() || s.record.LastActivityAt < s.record.CreatedAt || s.record.CWD != cwd {
			t.Fatalf("record %s = %#v, want title %q", id, s, tc.want)
		}
	}
	// An incomplete file is retried when its size changes.
	id := uuid()
	writeImport(t, project, id, map[string]any{"type": "user", "entrypoint": "cli"})
	m.scanImports(t.Context())
	if m.session("local_"+id) != nil {
		t.Fatal("imported a transcript without cwd")
	}
	writeImport(t, project, id, map[string]any{"type": "user", "entrypoint": "cli", "cwd": cwd})
	m.scanImports(t.Context())
	if m.session("local_"+id) == nil {
		t.Fatal("rescan did not import updated transcript")
	}
}

func TestSDKImportVisibilityChangesLive(t *testing.T) {
	base := fakeManager(t)
	cfg := &config.Config{Home: base.home, ClaudeConfigDir: base.configDir, CLI: base.cliSettings()}
	project := filepath.Join(cfg.ClaudeConfigDir, "projects", "imports")
	cwd, sdkCWD := t.TempDir(), t.TempDir()
	ids := map[string]string{}
	for name, entrypoint := range map[string]string{"managed": sdkEntrypoint, "legacy": sdkEntrypoint, "new": sdkEntrypoint, "terminal": "cli"} {
		cliID := uuid()
		id := "local_" + cliID
		ids[name] = id
		dir := cwd
		if name == "legacy" || name == "new" {
			dir = sdkCWD
		}
		writeImport(t, project, cliID, map[string]any{"type": "user", "entrypoint": entrypoint, "cwd": dir,
			"message": map[string]string{"role": "user", "content": "visible needle"}})
		if name == "managed" || name == "legacy" {
			r := record{SessionID: id, CLISessionID: cliID, CWD: dir, Title: name, Imported: name == "legacy"}
			if err := r.save(base.dir); err != nil {
				t.Fatal(err)
			}
		}
	}
	m, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	rt := config.NewRuntime(cfg)
	m.SetCLISettings(rt.CLI, rt.CLIImportChanges())
	// Pre-scan while disabled so enabling must reconsider unchanged transcript files.
	m.scanImports(t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	store := m.Sessions()
	discovery := httpapi.NewDiscoveryAPI(nil, store)
	discovery.FolderStatus = func(context.Context) map[string]httpapi.FolderSessionStatus {
		return map[string]httpapi.FolderSessionStatus{
			ids["legacy"]: {Running: true}, ids["new"]: {Awaiting: true},
		}
	}
	assertVisible := func(allowSDK bool) {
		t.Helper()
		want := []string{ids["managed"], ids["terminal"]}
		if allowSDK {
			want = append(want, ids["legacy"], ids["new"])
		}
		slices.Sort(want)
		rows, err := store.List(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		listed := make([]string, 0, len(rows))
		for _, row := range rows {
			listed = append(listed, row.ID)
		}
		slices.Sort(listed)
		if !slices.Equal(listed, want) {
			t.Fatalf("listed %v, want %v", listed, want)
		}
		hits, err := m.searchSessions(t.Context(), "visible needle", nil)
		if err != nil {
			t.Fatal(err)
		}
		found := make([]string, 0, len(hits))
		for _, hit := range hits {
			found = append(found, hit.SessionID)
		}
		slices.Sort(found)
		if !slices.Equal(found, want) {
			t.Fatalf("search found %v, want %v", found, want)
		}
		folders, running, awaiting, err := discovery.FolderSummaries(t.Context())
		counts := map[string]int{}
		for _, folder := range folders {
			counts[folder.CWD] = folder.Count
		}
		wantSDK := 0
		if allowSDK {
			wantSDK = 2
		}
		if err != nil || counts[cwd] != 2 || counts[sdkCWD] != wantSDK || running != wantSDK/2 || awaiting != wantSDK/2 {
			t.Fatalf("folders = %+v, running = %d, awaiting = %d, error = %v", folders, running, awaiting, err)
		}
		if _, ok, err := store.Get(t.Context(), ids["legacy"]); err != nil || ok != allowSDK {
			t.Fatalf("legacy detail: found = %v, err = %v", ok, err)
		}
	}

	assertVisible(false)
	newRecordPath := filepath.Join(m.dir, ids["new"]+".json")
	if _, err := os.Stat(newRecordPath); !os.IsNotExist(err) {
		t.Fatalf("SDK transcript was already imported: %v", err)
	}
	cli := rt.CLI()
	cli.ImportSDKSessions = true
	rt.SetCLI(cli)
	wake, stopWake := context.WithTimeout(ctx, 20*time.Second)
	defer stopWake()
	waitFor(t, func() bool {
		_, found, _ := store.Get(wake, ids["new"])
		return found || wake.Err() != nil
	})
	assertVisible(true)
	cli.ImportSDKSessions = false
	rt.SetCLI(cli)
	assertVisible(false)
	for _, name := range []string{"legacy", "new"} {
		if _, err := os.Stat(filepath.Join(m.dir, ids[name]+".json")); err != nil {
			t.Fatalf("hidden record %s was lost: %v", name, err)
		}
	}
	cli.ImportSDKSessions = true
	rt.SetCLI(cli)
	assertVisible(true)
}

func TestImportCommandTitles(t *testing.T) {
	m := fakeManager(t)
	dir := filepath.Join(m.configDir, "projects", "commands")
	cwd := t.TempDir()
	wrapped := "<command-name>/login</command-name>\n<command-message>login</command-message>\n<command-args></command-args>\n" +
		"<local-command-stdout>Logged in</local-command-stdout>\n<local-command-stderr>Example diagnostic</local-command-stderr>"
	for _, tc := range []struct {
		content any
		next    string
		want    string
		legacy  bool
	}{
		{wrapped, "Review this project", "Review this project", true},
		{wrapped, "", "(untitled)", false},
		{[]map[string]string{{"type": "text", "text": wrapped}, {"type": "text", "text": "Keep this prompt"}}, "Later prompt", "Keep this prompt", false},
	} {
		cliID := uuid()
		id := "local_" + cliID
		writeImport(t, dir, cliID,
			map[string]any{"type": "user", "entrypoint": "cli", "cwd": cwd, "message": map[string]any{"content": tc.content}},
			map[string]any{"type": "user", "message": map[string]string{"content": tc.next}},
		)
		if tc.legacy {
			r := record{SessionID: id, CLISessionID: cliID, CWD: cwd, Imported: true, TitleSource: "import", Title: promptTitle(wrapped), IsArchived: true}
			if err := m.addImport(r); err != nil {
				t.Fatal(err)
			}
		}
		m.scanImports(t.Context())
		s := m.session(id)
		if s == nil || s.record.Title != tc.want || s.record.IsArchived != tc.legacy {
			t.Fatalf("record = %#v, want title %q and archived %t", s, tc.want, tc.legacy)
		}
	}
}

func TestImportedSessionRefusesLiveCLIAndResumesWhenFree(t *testing.T) {
	m := fakeManager(t)
	cliID := uuid()
	id := "local_" + cliID
	dir := filepath.Join(m.configDir, "projects", "fake")
	writeImport(t, dir, cliID, map[string]any{"type": "user", "entrypoint": "cli", "cwd": t.TempDir()})
	m.scanImports(t.Context())
	t.Setenv("CCDR_FAKE_AGENTS", `[{"sessionId":"`+cliID+`","pid":123,"status":"running"}]`)
	if _, err := m.Script(t.Context(), "send_queued", id, "conflict", "conflict"); !errors.Is(err, desktop.ErrSessionActiveElsewhere) {
		t.Fatalf("conflicting send = %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.configDir, "received.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("CLI received input after refused send: %v", err)
	}
	m.agentsMu.Lock()
	m.agents.expires = time.Now().Add(fakeWaitLimit)
	m.agentsMu.Unlock()
	t.Setenv("CCDR_FAKE_AGENTS", `{"agents":[{"sessionId":"`+cliID+`","pid":123,"status":"completed"}]}`)
	if _, err := m.Script(t.Context(), "send_queued", id, "cached conflict", "cached"); !errors.Is(err, desktop.ErrSessionActiveElsewhere) {
		t.Fatalf("cached conflicting send = %v", err)
	}
	assertAgentListings(t, m, 1)
	m.agentsMu.Lock()
	m.agents.expires = time.Time{}
	m.agentsMu.Unlock()
	if got := script(t, m, "send_queued", id, "continued", "continued"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	session, ok, err := m.transcripts.Get(t.Context(), id)
	if err != nil || !ok || session.CLIID != cliID {
		t.Fatalf("session = %+v, %v, %v", session, ok, err)
	}
	var continued bool
	err = m.transcripts.VisitTranscript(t.Context(), session, func(line []byte) bool {
		row, valid := sessions.ParseRow(line)
		continued = valid && row.UUID == "continued" && strings.Contains(string(line), `"startedWith":"--resume"`)
		return !continued
	})
	if err != nil || !continued {
		t.Fatalf("transcript did not receive resumed message: %v", err)
	}
	t.Setenv("CCDR_FAKE_AGENTS", `[{"sessionId":"`+cliID+`","status":"running"}]`)
	m.agentsMu.Lock()
	m.agents.expires = time.Time{}
	m.agentsMu.Unlock()
	queueFake(t, m, id, "still owned", "owned")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
	assertAgentListings(t, m, 2)

	// A listing obtained while the ccdr child was alive can outlive that child.
	p := liveProcess(t, m, id)
	m.agentsMu.Lock()
	m.agents.agents = []cliAgent{{SessionID: cliID, PID: p.cmd.Process.Pid, Status: "running"}}
	m.agents.expires = time.Now().Add(fakeWaitLimit)
	m.agentsMu.Unlock()
	p.stop()
	queueFake(t, m, id, "after restart", "after-restart")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 3 })
	assertAgentListings(t, m, 2)
}

func TestImportLaunchAllowsFailedAgentListing(t *testing.T) {
	for _, listing := range []string{"malformed", "unsupported", "timeout"} {
		t.Run(listing, func(t *testing.T) {
			m := fakeManager(t)
			var logs bytes.Buffer
			m.logger = log.New(&logs, "", 0)
			cliID := uuid()
			id := "local_" + cliID
			writeImport(t, filepath.Join(m.configDir, "projects", "fake"), cliID,
				map[string]any{"type": "user", "entrypoint": "cli", "cwd": t.TempDir()})
			m.scanImports(t.Context())
			t.Setenv("CCDR_FAKE_AGENTS", listing)
			queueFake(t, m, id, "continue", "unconfirmed")
			waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
			m.close()
			assertAgentListings(t, m, 1)
			if !strings.Contains(logs.String(), "warning: list active Claude Code sessions") {
				t.Fatalf("missing warning in %q", logs.String())
			}
		})
	}
}

func assertAgentListings(t *testing.T, m *Manager, want int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.configDir, "agents.log"))
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(data, []byte("agents\n")); n != want {
		t.Fatalf("ran agents --json %d times, want %d", n, want)
	}
}
