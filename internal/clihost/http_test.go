package clihost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/platform"
)

func TestCLIMissingImportedFolder(t *testing.T) {
	m := fakeManager(t)
	cliID := uuid()
	id := "local_" + cliID
	cwd := filepath.Join(t.TempDir(), "removed")
	target := uuid()
	writeImport(t, filepath.Join(m.configDir, "projects", "removed"), cliID, map[string]any{
		"type": "user", "entrypoint": "cli", "uuid": target, "cwd": cwd,
		"timestamp": time.Now(), "message": map[string]string{"content": "old prompt"},
	})
	m.scanImports(t.Context())
	if s := m.session(id); s == nil || !s.record.Imported {
		t.Fatal("session was not imported")
	}
	reader := desktop.NewHostReader(m, nil)
	writer := desktop.NewWriter(reader)
	path := "/api/ext/mcp"
	var connectors connectorList
	assertGET(t, httpapi.NewMCPAPI(reader, writer).Routes()["GET "+path], path+"?id="+id, 200, &connectors)
	if !connectors.NotRunning {
		t.Fatalf("connector state = %+v", connectors)
	}
	for _, path := range []string{"/api/ext/rewind", "/api/ext/fork"} {
		var reply struct{ Error string }
		cliPost(t, httpapi.NewRewindAPI(m.transcripts, reader, writer).Routes()["POST "+path], path, map[string]string{"id": id, "uuid": target}, 409, &reply)
		if reply.Error != "BAD_CWD" {
			t.Fatalf("%s = %+v", path, reply)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	view := httpapi.NewReadAPI(ctx, &config.Config{Home: m.home, Backend: config.BackendCLI}, m.transcripts, reader, nil, platform.Current(), nil, func() string { return "test" }, m.logger)
	sends, err := httpapi.OpenSend(m.home, view, writer, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sends.Run(ctx)
	}()
	defer func() { cancel(); <-done }()
	result, err := sends.Send(ctx, httpapi.Origin{DeviceID: "fake-device", Client: "fake-client"}, id, "try to resume", nil, "missing-cwd", true)
	if err == nil || result.OK || result.Error == nil || *result.Error != "BAD_CWD" {
		t.Fatalf("send = %+v, %v", result, err)
	}
	for _, log := range []string{"agents.log", "argv.jsonl"} {
		if _, err := os.Stat(filepath.Join(m.configDir, log)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing folder caused CLI execution (%s): %v", log, err)
		}
	}
}

func TestCLIThroughHTTP(t *testing.T) {
	m := fakeManager(t)
	ctx := t.Context()
	if err := m.handshakeProbe(ctx); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	cwd := filepath.Join(home, "first project")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	relativeCWD, err := filepath.Rel(userHome, cwd)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Home: home, Backend: config.BackendCLI}
	reader := desktop.NewHostReader(m, m.logger)
	system := platform.Current()
	snapshots := desktop.NewSnapshots(home, home, reader, false)
	view := httpapi.NewReadAPI(ctx, cfg, m.transcripts, reader, snapshots, system, nil, func() string { return "test" }, m.logger)
	writer := desktop.NewWriter(reader)
	start := httpapi.NewStartAPI(m.transcripts, view.ModelsCache(), func() config.NewSessionDefaults {
		return config.NewSessionDefaults{}
	}, system, reader, writer)
	start.AllowHomePaths()
	controls := httpapi.NewControlsAPI(view, httpapi.NewJobs(view), reader, reader, writer)
	resume := httpapi.NewResumeAPI(reader, writer, cfg.Backend)
	discovery := httpapi.NewDiscoveryAPI(reader, m.transcripts)
	uploads := t.TempDir()
	path := filepath.Join(uploads, "file.txt")
	if err := os.WriteFile(path, []byte("attachment"), 0o600); err != nil {
		t.Fatal(err)
	}
	start.AcceptUploads(func(_ context.Context, paths []string) ([]string, error) { return paths, nil }, uploads)
	handler := httpapi.New(func(next http.Handler) http.Handler { return next }, nil, m.logger, view,
		start.Routes(), controls.Routes(), resume.Routes(), discovery.Routes())
	callStatus := func(method, path, body string, status int, out any) {
		t.Helper()
		req := httptest.NewRequestWithContext(auth.WithDevice(ctx, auth.Device{ID: "fake-device"}), method, path, strings.NewReader(body))
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("X-Baton-Client", "fake-client")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s returned %d %s", method, path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, path, body string, out any) {
		t.Helper()
		callStatus(method, path, body, http.StatusOK, out)
	}

	var catalog struct {
		httpapi.Models
		Unavailable string
	}
	call("GET", "/api/models", "", &catalog)
	if catalog.Unavailable != "" || !slices.Equal(catalog.Models.Models, []string{"Opus 5.5", "Sonnet 4.6", "Haiku 4.5", "Sonnet 4.5"}) ||
		catalog.IDs["Haiku 4.5"] != "claude-haiku-4-5-20251001" || len(catalog.More) != 0 {
		t.Fatalf("models = %+v", catalog)
	}
	var bootstrap struct {
		Backend string
		CDP     bool
		Models  []string
	}
	call("GET", "/api/bootstrap", "", &bootstrap)
	if bootstrap.Backend != "cli" || !bootstrap.CDP || !slices.Equal(bootstrap.Models, catalog.Models.Models) {
		t.Fatalf("bootstrap = %+v", bootstrap)
	}
	var options struct{ Projects []json.RawMessage }
	call("GET", "/api/ext/start/options", "", &options)
	if options.Projects == nil || len(options.Projects) != 0 {
		t.Fatalf("expected no project history, got %s", options.Projects)
	}
	var startReply struct {
		SessionID string
		Indexed   bool
	}
	body, _ := json.Marshal(map[string]any{
		"cwd": "~/" + relativeCWD, "prompt": "Read this file", "mode": "default", "model": "claude-opus-5-5", "attachments": []string{path},
	})
	call("POST", "/api/ext/start", string(body), &startReply)
	if startReply.SessionID == "" || !startReply.Indexed {
		t.Fatalf("start = %+v", startReply)
	}
	id := startReply.SessionID
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 1 && s.record.Model == "claude-opus-5-5" && s.record.CWD == cwd
	})
	inputs := readFakeInputs(t, m)
	if len(inputs) != 1 || inputs[0].Message.Content != "@"+path+"\nRead this file" {
		t.Fatalf("start inputs = %+v", inputs)
	}
	if got := script(t, m, "send_queued", id, "permission Bash", "pending-http"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	pendingFor(t, m, id)
	if err := snapshots.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Sessions []struct {
			ID, Title         string
			Running, Awaiting bool
		}
	}
	call("GET", "/api/ext/sessions", "", &list)
	if len(list.Sessions) != 1 || list.Sessions[0].ID != id || list.Sessions[0].Title != "Read this file" ||
		!list.Sessions[0].Running || !list.Sessions[0].Awaiting {
		t.Fatalf("sessions = %+v", list.Sessions)
	}
	var detail struct {
		Transcript struct {
			Messages []json.RawMessage
		}
	}
	call("GET", "/api/session/"+id, "", &detail)
	if len(detail.Transcript.Messages) != 2 {
		t.Fatalf("transcript = %s", detail.Transcript.Messages)
	}
	var resumeReply struct {
		State struct {
			CanChange bool
			Windows   []json.RawMessage
		}
	}
	call("GET", "/api/ext/usage/resume", "", &resumeReply)
	if resumeReply.State.CanChange || resumeReply.State.Windows == nil || len(resumeReply.State.Windows) != 0 {
		t.Fatalf("resume = %+v", resumeReply)
	}
	var usage struct{ Context *contextUsage }
	usagePath := "/api/ext/usage/context?id=" + id
	call("GET", usagePath, "", &usage)
	if usage.Context == nil || usage.Context.Used != 35064 || usage.Context.Limit != 1000000 ||
		!usage.Context.AutoCompact || len(usage.Context.Breakdown) != 6 || usage.Context.Breakdown[0].Name != "Messages" {
		t.Fatalf("context = %+v", usage.Context)
	}
	var plan struct{ Windows []planWindow }
	call("GET", "/api/ext/usage/plan", "", &plan)
	if len(plan.Windows) != 2 || plan.Windows[0].Percent != 26.4 || plan.Windows[1].Percent != 12 {
		t.Fatalf("plan = %+v", plan)
	}
	var live struct {
		PCIdle bool
		Rows   map[string]struct {
			Approval *struct{ ToolID, Tool, Always string }
		}
	}
	call("GET", "/api/ext/live", "", &live)
	approval := live.Rows[id].Approval
	if !live.PCIdle || approval == nil || approval.Tool != "Bash" || approval.ToolID != "pending-http" || approval.Always != "Bash(mkdir rt-x *)" {
		t.Fatalf("live = %+v, approval = %+v", live, approval)
	}
	var job struct{ JobID string }
	callStatus("POST", "/api/model", `{"id":"`+id+`","model":"claude-haiku-4-5-20251001"}`, http.StatusAccepted, &job)
	if job.JobID == "" {
		t.Fatal("model write did not return a job")
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.Model == "claude-haiku-4-5-20251001" })
}

func TestCLIRetryFailedSend(t *testing.T) {
	for _, code := range []string{"BAD_CWD", "SESSION_ACTIVE_ELSEWHERE"} {
		t.Run(code, func(t *testing.T) {
			m := fakeManager(t)
			cliID := uuid()
			id := "local_" + cliID
			cwd := filepath.Join(t.TempDir(), "project")
			listed := `[]`
			if code == "SESSION_ACTIVE_ELSEWHERE" {
				if err := os.Mkdir(cwd, 0o700); err != nil {
					t.Fatal(err)
				}
				listed = `[{"sessionId":"` + cliID + `","pid":123,"status":"running"}]`
			}
			t.Setenv("CCDR_FAKE_AGENTS", listed)
			writeImport(t, filepath.Join(m.configDir, "projects", "fake"), cliID, map[string]any{
				"type": "user", "entrypoint": "cli", "cwd": cwd,
			})
			m.scanImports(t.Context())
			ctx, cancel := context.WithTimeout(t.Context(), fakeWaitLimit)
			reader := desktop.NewHostReader(m, nil)
			view := httpapi.NewReadAPI(ctx, &config.Config{Home: m.home, Backend: config.BackendCLI},
				m.transcripts, reader, nil, platform.Current(), nil, func() string { return "test" }, m.logger)
			sends, err := httpapi.OpenSend(m.home, view, desktop.NewWriter(reader), nil)
			if err != nil {
				cancel()
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); sends.Run(ctx) }()
			defer func() { cancel(); <-done }()
			origin := httpapi.Origin{DeviceID: "fake-device", Client: "fake-client"}
			const cmid, prompt = "retry-cmid", "retry this message"
			failed, err := sends.Send(ctx, origin, id, prompt, nil, cmid, true)
			if err == nil || failed.OK || failed.Error == nil || *failed.Error != code {
				t.Fatalf("initial send = %+v, %v", failed, err)
			}
			if code == "BAD_CWD" {
				if err := os.Mkdir(cwd, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv("CCDR_FAKE_AGENTS", `[]`)
				m.agentsMu.Lock()
				m.agents.expires = time.Time{}
				m.agentsMu.Unlock()
			}
			const path = "/api/send"
			post := sends.Routes()["POST "+path]
			body := map[string]string{"id": id, "text": prompt, "cmid": cmid}
			var duplicate struct {
				Failed       bool
				JobID, Error string
			}
			cliPost(t, post, path, body, http.StatusServiceUnavailable, &duplicate)
			if !duplicate.Failed || duplicate.JobID != failed.JobID || duplicate.Error != code {
				t.Fatalf("plain duplicate = %+v", duplicate)
			}
			body["retryJobId"] = failed.JobID
			var retry struct{ JobID string }
			cliPost(t, post, path, body, http.StatusAccepted, &retry)
			result, err := sends.Send(ctx, origin, id, prompt, nil, cmid, true)
			if err != nil || !result.OK || result.JobID != retry.JobID || result.JobID == failed.JobID || result.OutboxID != failed.OutboxID {
				t.Fatalf("retry = %+v, %v", result, err)
			}
			cliPost(t, post, path, body, http.StatusOK, nil)
			inputs := readFakeInputs(t, m)
			if count := len(slices.DeleteFunc(inputs, func(input fakeInput) bool { return input.Type != "user" || input.Message.Content != prompt })); count != 1 {
				t.Fatalf("fake CLI received message %d times", count)
			}
		})
	}
}

func TestCLIHardHaltRestoresSendNowInOutbox(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "hold")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.turnRunning })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	reader := desktop.NewHostReader(m, nil)
	writer := desktop.NewWriter(reader)
	view := httpapi.NewReadAPI(ctx, &config.Config{Home: m.home, Backend: config.BackendCLI},
		m.transcripts, reader, nil, platform.Current(), nil, func() string { return "test" }, m.logger)
	sends, err := httpapi.OpenSend(m.home, view, writer, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sends.Run(ctx)
	}()
	defer func() { cancel(); <-done }()
	result, err := sends.Send(ctx, httpapi.Origin{DeviceID: "fake-device", Client: "fake-client"}, id, "queued message", nil, "queue-cmid", true)
	if err != nil || !result.OK || !result.Held {
		t.Fatalf("initial send = %+v, %v", result, err)
	}

	routes := sends.Routes()
	body := map[string]string{"id": id, "outboxId": result.OutboxID}
	sendNow := "/api/queued/send-now"
	cliPost(t, routes["POST "+sendNow], sendNow, body, http.StatusAccepted, nil)
	outbox := func() (held bool, delivery string) {
		t.Helper()
		var reply struct {
			Pending []struct {
				ID, Delivery string
				Held         bool
			}
		}
		assertGET(t, routes["GET /api/outbox"], "/api/outbox", http.StatusOK, &reply)
		for _, item := range reply.Pending {
			if item.ID == result.OutboxID {
				return item.Held, item.Delivery
			}
		}
		return false, ""
	}
	waitFor(t, func() bool {
		held, delivery := outbox()
		return !held && delivery == "sent-now"
	})
	actions, err := httpapi.OpenSessionActions(m.home, httpapi.NewJobs(view), desktop.NewSessionActions(writer, nil))
	if err != nil {
		t.Fatal(err)
	}
	halt := "/api/ext/halt"
	cliPost(t, actions.Routes()["POST "+halt], halt, map[string]any{"id": id, "hard": true}, http.StatusAccepted, nil)
	waitFor(t, func() bool {
		held, delivery := outbox()
		return held && delivery == "held"
	})
	remove := "/api/queued/cancel"
	cliPost(t, routes["POST "+remove], remove, body, http.StatusAccepted, nil)
	waitFor(t, func() bool { _, delivery := outbox(); return delivery == "" })
	waitRecord(t, m, id, func(s *liveSession) bool { return s.proc == nil && !s.running() && len(s.queue) == 0 })
}
