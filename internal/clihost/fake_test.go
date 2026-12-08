package clihost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const fakeBackgroundTaskID = "fake-loop"

type fakeInput struct {
	Type    string
	ID      string `json:"request_id"`
	UUID    string
	Request struct {
		Subtype, Model, Mode string
		TaskID               string `json:"task_id"`
	}
	Message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	Response struct {
		Subtype  string
		Error    string
		ID       string `json:"request_id"`
		Response map[string]any
	}
}

type fakeCLI struct {
	mu              sync.Mutex
	args            []string
	dir             string
	out             *json.Encoder
	held            bool
	merge           bool
	dropOnInterrupt bool
	unsupported     int
	queue           []fakeInput
	tasks           []cliTask
}

func (f *fakeCLI) reply(id string, value any) {
	_ = f.out.Encode(map[string]any{
		"type":     "control_response",
		"response": map[string]any{"subtype": "success", "request_id": id, "response": value},
	})
}

func (f *fakeCLI) receive(req fakeInput, raw []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		os.Exit(15)
	}
	fakeAppend(filepath.Join(f.dir, "received.jsonl"), raw)
	switch req.Type {
	case "user":
		if f.held {
			f.queue = append(f.queue, req)
			return
		}
		f.user(req)
	case "control_response":
		if f.unsupported > 0 {
			f.unsupported--
			if f.unsupported > 0 {
				return
			}
		}
		f.finish("success")
	case "control_request":
		switch req.Request.Subtype {
		case "interrupt":
			if f.dropOnInterrupt {
				f.queue = nil
				f.dropOnInterrupt = false
			}
			queued := make([]string, 0, len(f.queue))
			for _, user := range f.queue {
				queued = append(queued, user.UUID)
			}
			f.reply(req.ID, map[string]any{"still_queued": queued})
			_ = f.out.Encode(map[string]any{
				"type": "user", "message": map[string]string{"role": "user", "content": "[Request interrupted by user]"},
			})
			f.finish("error_during_execution")
		case "stop_task":
			f.reply(req.ID, map[string]any{})
			f.finishTask(req.Request.TaskID, "killed", "stopped")
		case "release":
			f.reply(req.ID, map[string]any{})
			f.finish("success")
		case "release-with-closed-stdin":
			_ = os.Stdin.Close()
			f.reply(req.ID, map[string]any{})
			f.finish("success")
			time.Sleep(30 * time.Second)
		case "set_model":
			model := req.Request.Model
			if !strings.HasPrefix(model, "claude-") {
				model = "claude-" + model + "-4-6"
			}
			f.reply(req.ID, map[string]string{"model": model})
		case "set_permission_mode":
			f.reply(req.ID, map[string]string{"mode": req.Request.Mode})
		case "apply_flag_settings":
			f.reply(req.ID, map[string]any{})
		case "crash":
			os.Exit(17)
		}
	}
}

func (f *fakeCLI) user(req fakeInput) {
	f.initTurn()
	f.take(req)
	switch req.Message.Content {
	case "hold":
		f.held = true
	case "hold-merge":
		f.held, f.merge = true, true
	case "hold-drop":
		f.held, f.dropOnInterrupt = true, true
	case "background", "background-monitor":
		f.startTasks(req.Message.Content == "background-monitor")
		f.finish("success")
	case "hold-before-read":
		f.held = true
		gate := filepath.Join(f.dir, "unblock-stdin")
		for deadline := time.Now().Add(5 * time.Second); ; {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			if time.Now().After(deadline) {
				os.Exit(18)
			}
			time.Sleep(10 * time.Millisecond)
		}
		_ = f.out.Encode(map[string]any{
			"type": "assistant", "uuid": "while-writing",
			"message": strings.Repeat("x", 1<<20),
		})
	case "unsupported":
		f.held, f.unsupported = true, 2
		for _, id := range []string{"unsupported-first", "unsupported-second"} {
			_ = f.out.Encode(map[string]any{
				"type": "control_request", "request_id": id,
				"request": map[string]string{"subtype": "fake_unsupported"},
			})
		}
	default:
		if tool, ok := strings.CutPrefix(req.Message.Content, "permission "); ok {
			f.held = true
			f.permission(req.UUID, tool)
			return
		}
		f.finish("success")
	}
}

func (f *fakeCLI) initTurn() {
	_ = f.out.Encode(map[string]any{"type": "system", "subtype": "init"})
}

func (f *fakeCLI) startTasks(monitor bool) {
	dir := filepath.Join(f.dir, "tasks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		os.Exit(15)
	}
	path := filepath.Join(dir, fakeBackgroundTaskID+".output")
	if err := os.WriteFile(path, []byte(strings.Repeat("é", taskOutputBytes)+"\ntick log\n!"), 0o600); err != nil {
		os.Exit(15)
	}
	f.tasks = append(f.tasks, cliTask{ID: fakeBackgroundTaskID, Description: "Emit ticks", OutputFile: path})
	if monitor {
		f.tasks = append(f.tasks, cliTask{ID: "fake-monitor", Description: "Monitor ticks", OutputFile: filepath.Join(dir, "fake-monitor.output")})
	}
	for _, task := range f.tasks {
		_ = f.out.Encode(map[string]any{
			"type": "system", "subtype": "task_started", "task_id": task.ID,
			"run_id": "run-" + task.ID, "tool_use_id": "tool-" + task.ID, "description": task.Description,
			"is_backgrounded": true, "task_type": "local_bash",
		})
	}
	f.taskSnapshot()
	_ = f.out.Encode(map[string]any{
		"type": "user", "message": map[string]any{"role": "user", "content": []map[string]string{{
			"type": "tool_result", "tool_use_id": "tool-" + fakeBackgroundTaskID,
			"content": "Command running in background with ID: " + fakeBackgroundTaskID + ". Output is being written to: " + path + ".",
		}}},
	})
	if monitor {
		go f.monitorTicks()
	}
}

func (f *fakeCLI) taskSnapshot() {
	rows := make([]map[string]any, 0, len(f.tasks))
	for _, task := range f.tasks {
		rows = append(rows, map[string]any{
			"task_id": task.ID, "task_type": "local_bash", "run_id": "run-" + task.ID,
			"description": task.Description,
		})
	}
	_ = f.out.Encode(map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": rows})
}

func (f *fakeCLI) finishTask(id, status, notification string) {
	index := slices.IndexFunc(f.tasks, func(task cliTask) bool { return task.ID == id })
	if index < 0 {
		return
	}
	task := f.tasks[index]
	f.tasks = slices.Delete(f.tasks, index, index+1)
	_ = f.out.Encode(map[string]any{
		"type": "system", "subtype": "task_updated", "task_id": id,
		"patch": map[string]any{"status": status, "end_time": time.Now().UnixMilli()},
	})
	_ = f.out.Encode(map[string]any{
		"type": "system", "subtype": "task_notification", "task_id": id,
		"tool_use_id": "tool-" + id, "status": notification, "output_file": task.OutputFile,
	})
	f.taskSnapshot()
}

func (f *fakeCLI) monitorTicks() {
	ticker := time.NewTicker(160 * time.Millisecond)
	defer ticker.Stop()
	for tick := 1; tick <= 3; {
		<-ticker.C
		f.mu.Lock()
		if len(f.tasks) != 2 {
			f.mu.Unlock()
			return
		}
		if !f.held {
			if tick == 3 {
				f.finishTask(fakeBackgroundTaskID, "completed", "completed")
			}
			f.held = true
			f.initTurn()
			_ = f.out.Encode(map[string]any{"type": "stream_event", "event": map[string]string{"type": "message_start"}})
			_ = f.out.Encode(map[string]any{"type": "assistant", "uuid": uuid()})
			_ = f.out.Encode(map[string]any{
				"type": "user", "parent_tool_use_id": "tool-fake-monitor",
				"message": map[string]any{"role": "user", "content": []map[string]string{{"type": "tool_result"}}},
			})
			tick++
		}
		f.mu.Unlock()
	}
}

func (f *fakeCLI) take(req fakeInput) {
	i := slices.Index(f.args, "--session-id")
	flag := "--session-id"
	if i < 0 {
		i = slices.Index(f.args, "--resume")
		flag = "--resume"
	}
	if i < 0 {
		os.Exit(16)
	}
	id := f.args[i+1]
	dir := filepath.Join(f.dir, "projects", "fake")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		os.Exit(15)
	}
	cwd, _ := os.Getwd()
	row, _ := json.Marshal(map[string]any{
		"type": "user", "uuid": req.UUID, "message": req.Message, "sessionId": id,
		"cwd": cwd, "entrypoint": "sdk-cli", "timestamp": time.Now(), "startedWith": flag,
	})
	fakeAppend(filepath.Join(dir, id+".jsonl"), row)
	_ = f.out.Encode(map[string]any{
		"type": "user", "message": req.Message, "uuid": req.UUID,
		"session_id": id, "parent_tool_use_id": nil, "isReplay": true,
	})
}

func (f *fakeCLI) permission(requestID, tool string) {
	_ = f.out.Encode(map[string]any{
		"type": "control_request", "request_id": requestID, "request": map[string]any{
			"subtype": "can_use_tool", "tool_name": tool, "tool_use_id": "tool-" + requestID,
			"input": map[string]any{"original": "value"},
			"permission_suggestions": []map[string]any{
				{"type": "addRules", "rules": []map[string]string{{"toolName": "Bash", "ruleContent": "echo *"}}, "destination": "localSettings", "behavior": "allow"},
				{"type": "setMode", "mode": "acceptEdits", "destination": "session"},
			},
		},
	})
}

func (f *fakeCLI) finish(subtype string) {
	id := uuid()
	if subtype == "success" {
		_ = f.out.Encode(map[string]any{"type": "assistant", "uuid": id})
	}
	_ = f.out.Encode(map[string]any{"type": "result", "subtype": subtype, "modelUsage": map[string]any{
		"claude-opus-5-5": map[string]int{"contextWindow": 200000},
	}})
	if subtype == "success" {
		_ = f.out.Encode(map[string]any{"type": "system", "subtype": "post_turn_summary", "summarizes_uuid": id, "status_category": "completed"})
		_ = f.out.Encode(map[string]any{"type": "prompt_suggestion", "suggestion": "Continue"})
	}
	f.held = false
	if f.merge && len(f.queue) >= 2 {
		queued := f.queue
		f.merge, f.queue = false, nil
		f.initTurn()
		for _, req := range queued {
			f.take(req)
		}
		f.finish("success")
		return
	}
	if len(f.queue) > 0 {
		req := f.queue[0]
		f.queue = f.queue[1:]
		f.user(req)
	}
}

func fakeAppend(path string, line []byte) {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(15)
	}
	if _, err := file.Write(append(slices.Clone(line), '\n')); err != nil {
		os.Exit(15)
	}
	if err := file.Close(); err != nil {
		os.Exit(15)
	}
}
