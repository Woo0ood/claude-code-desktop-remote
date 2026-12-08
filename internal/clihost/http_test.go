package clihost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ccdr/internal/auth"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/platform"
)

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
	var usage struct{ Context *struct{ Used, Limit int64 } }
	usagePath := "/api/ext/usage/context?id=" + id
	call("GET", usagePath, "", &usage)
	if usage.Context != nil {
		t.Fatalf("context before assistant usage = %+v", usage.Context)
	}
	transcript := filepath.Join(m.configDir, "projects", "fake", strings.TrimPrefix(id, "local_")+".jsonl")
	fakeAppend(transcript, []byte(`{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"input_tokens":10}}}`))
	fakeAppend(transcript, []byte(`{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"input_tokens":100,"cache_read_input_tokens":900,"cache_creation_input_tokens":40,"output_tokens":25}}}`))
	fakeAppend(transcript, []byte(`{"type":"assistant","isSidechain":true,"message":{"model":"claude-opus-5-5","usage":{"input_tokens":9999}}}`))
	call("GET", usagePath, "", &usage)
	if usage.Context == nil || usage.Context.Used != 1065 || usage.Context.Limit != 200000 {
		t.Fatalf("context = %+v", usage.Context)
	}
	var live struct {
		PCIdle bool
		Rows   map[string]struct {
			Approval *struct{ ToolID, Tool string }
		}
	}
	call("GET", "/api/ext/live", "", &live)
	approval := live.Rows[id].Approval
	if !live.PCIdle || approval == nil || approval.Tool != "Bash" || approval.ToolID != "pending-http" {
		t.Fatalf("live = %+v, approval = %+v", live, approval)
	}
	var job struct{ JobID string }
	callStatus("POST", "/api/model", `{"id":"`+id+`","model":"claude-haiku-4-5-20251001"}`, http.StatusAccepted, &job)
	if job.JobID == "" {
		t.Fatal("model write did not return a job")
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.Model == "claude-haiku-4-5-20251001" })
}
