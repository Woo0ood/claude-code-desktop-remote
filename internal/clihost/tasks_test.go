package clihost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
)

func TestStreamTurnStartMarkers(t *testing.T) {
	for _, line := range []string{
		`{"type":"system","subtype":"init"}`,
		`{"type":"assistant"}`,
		`{"type":"stream_event"}`,
		`{"type":"user","isReplay":true}`,
	} {
		t.Run(line, func(t *testing.T) {
			m := fakeManager(t)
			id := "local_" + uuid()
			s := &liveSession{record: record{SessionID: id, CLISessionID: strings.TrimPrefix(id, "local_"),
				Model: "already set", PermissionMode: "plan"}}
			m.records[id] = s
			p := &process{}
			s.proc = p
			var e event
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatal(err)
			}
			m.handleEvent(s, p, e)
			if !s.turnRunning {
				t.Fatal("stream marker did not start a turn")
			}
			done := make(chan struct{})
			s.turnDone = done
			m.handleEvent(s, p, event{Type: "result"})
			m.handleEvent(s, p, event{Type: "system", Subtype: "init"})
			select {
			case <-done:
			default:
				t.Fatal("result did not release the waiter for the previous turn")
			}
			if !s.turnRunning {
				t.Fatal("the next init did not start a new turn")
			}
		})
	}
}

func TestBackgroundTaskSnapshotReplacesMembership(t *testing.T) {
	s := &liveSession{}
	s.updateTasks(event{Subtype: "task_started", cliTask: cliTask{ID: "first", Description: "first task"}})
	s.updateTasks(event{Subtype: "task_started", cliTask: cliTask{ID: "second", Description: "second task"}})
	s.updateTasks(event{Subtype: "background_tasks_changed", Tasks: []cliTask{{ID: "second"}}})
	rows := s.backgroundTasks()
	if len(rows) != 1 || rows[0].ID != "second" || rows[0].Description != "second task" {
		t.Fatalf("snapshot rows = %+v", rows)
	}
	s.updateTasks(event{Subtype: "background_tasks_changed", Tasks: []cliTask{}})
	s.updateTasks(event{Subtype: "task_notification", cliTask: cliTask{ID: "second", OutputFile: "/tmp/second.output"}})
	if len(s.tasks) != 0 || s.taskOutputs["second"].path != "/tmp/second.output" {
		t.Fatalf("tasks = %+v, output files = %+v", s.tasks, s.taskOutputs)
	}
}

func TestClaudeInitiatedTurnsCanBeInterrupted(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "background-monitor")
	p := liveProcess(t, m, id)
	ctx := t.Context()
	reader := desktop.NewHostReader(m, nil)
	writer := desktop.NewWriter(reader)
	actions := desktop.NewSessionActions(writer, nil)
	for completed := 1; completed <= 2; completed++ {
		waitRecord(t, m, id, func(s *liveSession) bool {
			return s.record.CompletedTurns == completed && s.turnRunning && len(s.submitted) == 0 && len(s.tasks) == 2
		})
		assertRunning(t, m, id, true)
		state, err := desktop.NewSendBridge(writer).State(ctx, id)
		if err != nil || !state.Turn || !state.Running {
			t.Fatalf("send state = %+v, %v", state, err)
		}
		if unchanged, err := actions.Halt(ctx, id, false); err != nil || unchanged {
			t.Fatalf("Halt = %t, %v", unchanged, err)
		}
		waitRecord(t, m, id, func(s *liveSession) bool {
			return s.proc == p && s.record.CompletedTurns == completed+1
		})
		if completed == 1 {
			waitRecord(t, m, id, func(s *liveSession) bool { return len(s.tasks) == 2 })
		}
	}

	// Finishing the loop also wakes Claude without any user input.
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 3 && s.turnRunning && len(s.tasks) == 1
	})
	var users, interrupts int
	for _, input := range readFakeInputs(t, m) {
		if input.Type == "user" {
			users++
		}
		switch input.Request.Subtype {
		case "interrupt":
			interrupts++
		case "stop_task":
			t.Fatal("soft Halt sent stop_task")
		}
	}
	if users != 1 || interrupts != 2 {
		t.Fatalf("received %d user inputs and %d interrupts", users, interrupts)
	}
}

func assertRunning(t *testing.T, m *Manager, id string, want bool) {
	t.Helper()
	reader := desktop.NewHostReader(m, nil)
	var sidebar struct {
		Sessions []struct {
			ID, Status string
			Running    bool
		}
	}
	status := "idle"
	if want {
		status = "running"
	}
	if err := reader.ReadJSON(t.Context(), "", "scrape_sidebar", &sidebar); err != nil ||
		len(sidebar.Sessions) != 1 || sidebar.Sessions[0].ID != id ||
		sidebar.Sessions[0].Running != want || sidebar.Sessions[0].Status != status {
		t.Fatalf("sidebar = %+v, %v", sidebar, err)
	}
	var running map[string]struct{ Running bool }
	if err := reader.ReadJSON(t.Context(), "", "read_running_all", &running, []string{id}); err != nil || running[id].Running != want {
		t.Fatalf("running all = %+v, %v", running, err)
	}
	var halt struct{ Found, Running, Turn bool }
	if err := reader.Read(t.Context(), "getSession", "read_halt_state", &halt, id, false); err != nil ||
		!halt.Found || halt.Running != want || halt.Turn != want {
		t.Fatalf("halt state = %+v, %v", halt, err)
	}
}

func TestBackgroundTasksPanelAndReaper(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "background")
	p := liveProcess(t, m, id)
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 1 && !s.running() && len(s.tasks) == 1
	})
	assertRunning(t, m, id, false)
	reapAt := time.Now().Add(time.Hour)
	m.reap(reapAt)
	if p.stopping() {
		t.Fatal("idle reaper stopped a process with an active background task")
	}

	reader := desktop.NewHostReader(m, nil)
	writer := desktop.NewWriter(reader)
	mux := http.NewServeMux()
	for route, handler := range httpapi.NewTasksAPI(reader, writer).Routes() {
		mux.HandleFunc(route, handler)
	}
	call := func(method, path, body string, status int, out any) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s returned %d %s", method, path, rec.Code, rec.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var list struct {
		Tasks []struct {
			ID, Description, Status string
			Started                 *int64
		}
	}
	listURL := "/api/ext/tasks?id=" + id
	call("GET", listURL, "", http.StatusOK, &list)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != fakeBackgroundTaskID || list.Tasks[0].Description != "Emit ticks" ||
		list.Tasks[0].Status != "running" || list.Tasks[0].Started != nil {
		t.Fatalf("task list = %+v", list.Tasks)
	}
	outputURL := "/api/ext/tasks/output?id=" + id + "&task=" + fakeBackgroundTaskID
	var out taskOutput
	call("GET", outputURL, "", http.StatusOK, &out)
	if !out.Truncated || len(out.Output) != taskOutputBytes-1 || !utf8.ValidString(out.Output) || !strings.HasSuffix(out.Output, "\ntick log\n!") {
		t.Fatalf("tail = %d bytes, truncated = %t", len(out.Output), out.Truncated)
	}
	call("GET", "/api/ext/tasks/output?id="+id+"&task=/etc/passwd", "", http.StatusNotFound, nil)
	stopBody := `{"id":"` + id + `","task":"` + fakeBackgroundTaskID + `"}`
	call("POST", "/api/ext/tasks/stop", stopBody, http.StatusAccepted, nil)
	waitRecord(t, m, id, func(s *liveSession) bool { return len(s.tasks) == 0 })
	call("GET", listURL, "", http.StatusOK, &list)
	if list.Tasks == nil || len(list.Tasks) != 0 {
		t.Fatalf("task list after stop = %+v", list.Tasks)
	}
	call("GET", outputURL, "", http.StatusOK, &out)
	call("POST", "/api/ext/tasks/stop", stopBody, http.StatusConflict, nil)
	m.reap(reapAt)
	if !p.stopping() {
		t.Fatal("idle reaper kept a process after its last background task stopped")
	}
	<-p.done
	call("GET", outputURL, "", http.StatusOK, &out)
}

func TestHardHaltStopsIdleBackgroundProcess(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "background")
	waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && len(s.tasks) == 1 })
	actions := desktop.NewSessionActions(desktop.NewWriter(desktop.NewHostReader(m, nil)), nil)
	if unchanged, err := actions.Halt(t.Context(), id, false); err != nil || !unchanged {
		t.Fatalf("idle soft Halt = %t, %v", unchanged, err)
	}
	if unchanged, err := actions.Halt(t.Context(), id, true); err != nil || unchanged {
		t.Fatalf("hard Halt = %t, %v", unchanged, err)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.proc == nil && len(s.tasks) == 0 })
}

func TestLearnTaskOutputPath(t *testing.T) {
	const taskID = "bcaesb7dq"
	const path = "/private/tmp/claude-501/-private-tmp-claude-501-s-858725489337-scratchpad-proj/59d347e0-64f8-4745-8f7f-35c93e3feb5a/tasks/bcaesb7dq.output"
	const prefix = "Output is being written to: "
	for _, tc := range []struct{ name, text, want string }{
		{"Claude Bash result", "Command running in background with ID: bcaesb7dq. Output is being written to: /private/tmp/claude-501/-private-tmp-claude-501-s-858725489337-scratchpad-proj/59d347e0-64f8-4745-8f7f-35c93e3feb5a/tasks/bcaesb7dq.output. You will be notified when it completes. To check interim output, use Read on that file path.", path},
		{"end of line with period", prefix + path + ".\nNext line", path},
		{"end of text", prefix + path, path},
		{"whitespace", prefix + path + "\u00a0More text", path},
		{"output in parent directory", prefix + "/tmp/parent.output/" + taskID + ".output. More text", "/tmp/parent.output/" + taskID + ".output"},
		{"longer extension", prefix + path + "ter", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &liveSession{}
			s.updateTasks(event{Subtype: "task_started", cliTask: cliTask{ID: taskID, ToolUseID: "tool-bash"}})
			s.learnTaskOutput("tool-bash", tc.text)
			if got := s.taskOutputs[taskID].path; got != tc.want {
				t.Fatalf("task output path = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBackgroundTaskOutputRetry(t *testing.T) {
	m := fakeManager(t)
	p := &process{}
	s := &liveSession{proc: p}
	m.records["session"] = s
	reader := desktop.NewHostReader(m, nil)
	mux := http.NewServeMux()
	for route, handler := range httpapi.NewTasksAPI(reader, desktop.NewWriter(reader)).Routes() {
		mux.HandleFunc(route, handler)
	}
	read := func(id string, status int, want string) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/api/ext/tasks/output?id=session&task="+id, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("read %s returned %d %s", id, rec.Code, rec.Body.String())
		}
		if status == http.StatusOK {
			var out taskOutput
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Output != want {
				t.Fatalf("read %s = %+v, %v", id, out, err)
			}
		}
	}
	stream := func(line string) {
		t.Helper()
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		m.handleEvent(s, p, e)
	}
	result := func(tool, path string) {
		t.Helper()
		stream(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":` + jsonString(tool) +
			`,"content":[{"type":"text","text":` + jsonString("Output is being written to: "+path+".") + `}]}]}}`)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "tasks with spaces")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bash := filepath.Join(dir, "bash.output")
	monitor := filepath.Join(dir, "monitor.output")
	write(bash, "running Bash")
	write(monitor, "running Monitor")
	stream(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"bash"},{"task_id":"monitor"}]}`)
	stream(`{"type":"system","subtype":"task_started","task_id":"bash","tool_use_id":"tool-bash"}`)
	read("monitor", http.StatusNotFound, "")
	result("wrong-tool", bash)
	result("tool-bash", monitor)
	result("tool-bash", dir+"/../"+filepath.Base(dir)+"/bash.output")
	read("bash", http.StatusNotFound, "")
	result("tool-bash", bash)
	read("bash", http.StatusOK, "running Bash")
	read("monitor", http.StatusOK, "running Monitor")
	read("unseen", http.StatusNotFound, "")

	// A result can precede task_started, and the final path takes precedence.
	final := filepath.Join(t.TempDir(), "monitor.output")
	write(final, "final Monitor")
	stream(`{"type":"system","subtype":"task_notification","task_id":"monitor","output_file":` + jsonString(final) + `}`)
	stream(`{"type":"system","subtype":"task_updated","task_id":"monitor","output_file":` + jsonString(monitor) + `}`)
	read("monitor", http.StatusOK, "final Monitor")
	stream(`{"type":"system","subtype":"background_tasks_changed","tasks":[]}`)
	read("bash", http.StatusOK, "running Bash")

	early := filepath.Join(dir, "early.output")
	write(early, "early tool result")
	result("tool-early", early)
	stream(`{"type":"system","subtype":"task_started","task_id":"early","tool_use_id":"tool-early"}`)
	read("early", http.StatusOK, "early tool result")
}

func TestTaskOutputRejectsNonRegularFiles(t *testing.T) {
	dir := t.TempDir()
	fifo, link := filepath.Join(dir, "pipe.output"), filepath.Join(dir, "link.output")
	subdir := filepath.Join(dir, "dir.output")
	if err := os.Mkdir(subdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("output"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	s := &liveSession{}
	m := &Manager{records: map[string]*liveSession{"session": s}}
	for id, path := range map[string]string{"dir": subdir, "pipe": fifo, "link": link} {
		s.rememberTaskOutput(id, path, false)
		if s.taskOutputs[id].path != path {
			t.Fatalf("did not register %s", path)
		}
		if got := m.taskOutput("session", id); got != nil {
			t.Errorf("accepted %s as a regular output file", path)
		}
	}
}
