package clihost

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/platform"
)

func TestCLIContextUsageCache(t *testing.T) {
	m := fakeManager(t)
	unstarted := fixtureRecord(t, m, t.TempDir(), 1, false)
	if got := script(t, m, "read_context_usage", unstarted.SessionID); got != "null" {
		t.Fatal(got)
	}
	id := startFake(t, m, "context")
	live := script(t, m, "read_context_usage", id)
	want := `{"used":35064,"limit":1000000,"breakdown":[{"name":"Messages","tokens":34064},{"name":"Tools","tokens":1000},{"name":"Skills","tokens":5},{"name":"Memory","tokens":4},{"name":"Prompt","tokens":3},{"name":"Agents","tokens":2}],"autoCompact":true}`
	if live != want {
		t.Fatalf("context = %s", live)
	}
	if !slices.ContainsFunc(readFakeInputs(t, m), func(in fakeInput) bool { return in.Request.Subtype == "get_context_usage" }) {
		t.Fatal("missing get_context_usage request")
	}
	if got := script(t, m, "ccdr_halt", id, true); got != "false" {
		t.Fatal(got)
	}
	if got := script(t, m, "read_context_usage", id); got != want {
		t.Fatalf("offline context = %s", got)
	}
	records, err := loadRecords(m.dir, m.logger)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(records, func(r record) bool {
		return r.SessionID == id && r.ContextUsage != nil && r.ContextUsage.Used == 35064
	}) {
		t.Fatal("context summary was not persisted")
	}
}

func TestCLIPlanUsageAvailabilityAndStreamRefresh(t *testing.T) {
	m := fakeManager(t)
	if got := script(t, m, "read_plan_usage"); got != `{"windows":[]}` {
		t.Fatal(got)
	}
	id := startFake(t, m, "usage")
	p := liveProcess(t, m, id)
	writeFixture(t, filepath.Join(m.configDir, "no-plan"), "")
	if got := script(t, m, "read_plan_usage"); got != `{"windows":[]}` {
		t.Fatal(got)
	}
	fakeControl(t, p, "emit-rate-limits")
	handler := httpapi.NewDiscoveryAPI(desktop.NewHostReader(m, nil), m.transcripts).Routes()["GET /api/ext/usage/plan"]
	var hidden struct{ Windows []planWindow }
	assertGET(t, handler, "/api/ext/usage/plan", http.StatusOK, &hidden)
	if hidden.Windows == nil || len(hidden.Windows) != 0 {
		t.Fatalf("unavailable plan = %+v", hidden)
	}
	if err := os.Remove(filepath.Join(m.configDir, "no-plan")); err != nil {
		t.Fatal(err)
	}
	initial := `{"windows":[{"id":"five_hour","label":"5-hour","percent":26.4,"resetsAt":"2026-12-08T12:00:00Z"},{"id":"seven_day","label":"Weekly (all models)","percent":12,"resetsAt":"2026-12-09T12:00:00Z"}]}`
	if got := script(t, m, "read_plan_usage"); got != initial {
		t.Fatalf("live plan = %s", got)
	}
	fakeControl(t, p, "emit-rate-limits")
	script(t, m, "ccdr_halt", id, true)
	var plan struct{ Windows []planWindow }
	if err := json.Unmarshal([]byte(script(t, m, "read_plan_usage")), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Windows) != 2 || plan.Windows[0].Percent != 31 || plan.Windows[1].Percent != 13 ||
		plan.Windows[0].ResetsAt == nil || *plan.Windows[0].ResetsAt != time.Unix(1796731200, 0).UTC().Format(time.RFC3339) {
		t.Fatalf("cached plan = %+v", plan.Windows)
	}
	script(t, m, "send_background", id, "resume")
	writeFixture(t, filepath.Join(m.configDir, "no-plan"), "")
	if got := script(t, m, "read_plan_usage"); got != `{"windows":[]}` {
		t.Fatalf("previous plan remained visible: %s", got)
	}
}

func TestCLISendAttachmentsAppliesAndPersistsDirectories(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "existing session")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	other := t.TempDir()
	if got := script(t, m, "add_directories", id, []string{other, other}); got != `{"ok":true}` {
		t.Fatal(got)
	}
	uploads := filepath.Join(m.home, "uploads")
	if err := os.Mkdir(uploads, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(uploads, "attached.txt")
	writeFixture(t, path, "attachment")
	reader := desktop.NewHostReader(m, nil)
	snapshots := desktop.NewSnapshots(m.home, m.home, reader, false)
	cfg := &config.Config{Home: m.home, Backend: config.BackendCLI}
	ctx, cancel := context.WithTimeout(t.Context(), fakeWaitLimit)
	view := httpapi.NewReadAPI(ctx, cfg, m.transcripts, reader, snapshots, platform.Current(), nil, func() string { return "test" }, m.logger)
	sender, err := httpapi.OpenSend(m.home, view, desktop.NewWriter(reader),
		func(_ context.Context, paths []string) ([]string, error) { return paths, nil })
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sender.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	if _, err := sender.Send(ctx, httpapi.Origin{DeviceID: "fake-device", Client: "fake-tab"}, id,
		"read-upload", []string{path}, "attachment-1", true); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 2 && len(s.pending) == 0
	})
	want := []string{other, uploads}
	seenApply := false
	for _, input := range readFakeInputs(t, m) {
		if input.Request.Subtype == "apply_flag_settings" &&
			slices.Equal(input.Request.Settings.Permissions.AdditionalDirectories, want) {
			seenApply = true
		}
		if input.Message.Content == "@"+path+"\nread-upload" && !seenApply {
			t.Fatal("attachment was sent before applying the full directory list")
		}
	}
	if !seenApply {
		t.Fatal("missing apply_flag_settings with full directory list")
	}
	records, err := loadRecords(m.dir, m.logger)
	if err != nil || len(records) != 1 || !slices.Equal(records[0].AdditionalDirs, want) {
		t.Fatalf("saved directories = %+v, %v", records, err)
	}
	script(t, m, "ccdr_halt", id, true)
	if got := script(t, m, "send_background", id, "@"+path+"\nread-upload"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 3 && len(s.pending) == 0 })
}

func TestCLITaskDurationStartsAtReceipt(t *testing.T) {
	m := fakeManager(t)
	before := time.Now().UnixMilli()
	id := startFake(t, m, "background")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 && len(s.tasks) == 1 })
	var reply struct {
		Tasks []struct {
			ID      string
			Started *int64
		}
	}
	reader := desktop.NewHostReader(m, nil)
	handler := httpapi.NewTasksAPI(reader, desktop.NewWriter(reader)).Routes()["GET /api/ext/tasks"]
	assertGET(t, handler, "/api/ext/tasks?id="+id, http.StatusOK, &reply)
	if len(reply.Tasks) != 1 || reply.Tasks[0].Started == nil || *reply.Tasks[0].Started < before ||
		*reply.Tasks[0].Started > time.Now().UnixMilli() {
		t.Fatalf("task did not report its launch receipt: %+v", reply.Tasks)
	}
	started := *reply.Tasks[0].Started
	s := m.session(id)
	m.mu.Lock()
	older := before - 10000
	s.updateTasks(event{Subtype: "background_tasks_changed", Tasks: []cliTask{{ID: fakeBackgroundTaskID, StartedAt: &older}, {ID: "snapshot-only"}}})
	s.updateTasks(event{Subtype: "task_updated", cliTask: cliTask{ID: fakeBackgroundTaskID}, Patch: cliTask{StartedAt: &older}})
	rows := s.backgroundTasks()
	m.mu.Unlock()
	if len(rows) != 2 || rows[0].StartedAt == nil || *rows[0].StartedAt != started ||
		rows[1].ID != "snapshot-only" || rows[1].StartedAt == nil || *rows[1].StartedAt < started {
		t.Fatalf("task timestamps after updates = %+v", rows)
	}
}
