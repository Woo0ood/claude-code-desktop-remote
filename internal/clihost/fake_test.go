package clihost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
		Subtype, Model, Mode, ServerName string
		TaskID                           string `json:"task_id"`
		UserMessageID                    string `json:"user_message_id"`
		DryRun                           *bool  `json:"dry_run"`
		Enabled                          *bool
		Settings                         struct {
			FastMode    *bool
			EffortLevel string
			Permissions struct{ AdditionalDirectories []string }
		}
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
	additionalDirs  []string
	fastOn          bool
	connectors      map[string]string
	forkHistory     []byte
	lastUUID        string
	sessionID       string
}

func (f *fakeCLI) reply(id string, value any) {
	_ = f.out.Encode(map[string]any{
		"type":     "control_response",
		"response": map[string]any{"subtype": "success", "request_id": id, "response": value},
	})
}

func (f *fakeCLI) fail(id, message string) {
	_ = f.out.Encode(map[string]any{
		"type":     "control_response",
		"response": map[string]any{"subtype": "error", "request_id": id, "error": message},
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
			reply := map[string]any{"still_queued": queued}
			lateReply := os.Getenv("CCDR_FAKE_LATE_INTERRUPT_REPLY") == "1"
			if !lateReply {
				f.reply(req.ID, reply)
			}
			_ = f.out.Encode(map[string]any{
				"type": "user", "message": map[string]string{"role": "user", "content": "[Request interrupted by user]"},
			})
			f.finish("error_during_execution")
			if lateReply {
				f.reply(req.ID, reply)
			}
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
			if model == "reject-model" {
				f.fail(req.ID, "fake model rejected")
				return
			}
			if !strings.HasPrefix(model, "claude-") {
				model = "claude-" + model + "-4-6"
			}
			f.reply(req.ID, map[string]string{"model": model})
		case "set_permission_mode":
			if req.Request.Mode == "bypassPermissions" && !slices.Contains(f.args, "--allow-dangerously-skip-permissions") {
				f.fail(req.ID, "bypassPermissions requires --allow-dangerously-skip-permissions")
				return
			}
			if req.Request.Mode == "reject-mode" {
				f.fail(req.ID, "fake permission mode rejected")
				return
			}
			f.reply(req.ID, map[string]string{"mode": req.Request.Mode})
		case "apply_flag_settings":
			if req.Request.Settings.EffortLevel == "reject-effort" {
				f.fail(req.ID, "fake effort rejected")
				return
			}
			if fast := req.Request.Settings.FastMode; fast != nil {
				f.fastOn = *fast
			}
			if dirs := req.Request.Settings.Permissions.AdditionalDirectories; dirs != nil {
				f.additionalDirs = dirs
			}
			f.reply(req.ID, map[string]any{})
		case "mcp_status":
			servers := make([]map[string]any, 0, len(f.connectors))
			for _, name := range []string{"plugin:github:github", "disabled", "pending", "auth", "ccdr"} {
				server := map[string]any{
					"name": name, "status": f.connectors[name], "transport": "http", "scope": "dynamic", "source": "plugin",
					"config": map[string]any{
						"headers": map[string]string{"Authorization": "secret-header"},
						"env":     map[string]string{"TOKEN": "secret-env"},
					},
				}
				if name == "plugin:github:github" {
					server["tools"] = []map[string]string{{"name": "fake-tool", "description": "private-tool-detail"}}
				}
				servers = append(servers, server)
			}
			f.reply(req.ID, map[string]any{"mcpServers": servers})
		case "mcp_reconnect", "mcp_toggle":
			name := req.Request.ServerName
			if _, ok := f.connectors[name]; !ok {
				f.fail(req.ID, "Server not found: "+name)
				return
			}
			if name == "auth" {
				f.reply(req.ID, map[string]any{"authUrl": "https://example.invalid/secret-sign-in"})
				return
			}
			if req.Request.Subtype == "mcp_toggle" && req.Request.Enabled == nil {
				f.fail(req.ID, "expected enabled")
				return
			}
			f.connectors[name] = "connected"
			if req.Request.Enabled != nil && !*req.Request.Enabled {
				f.connectors[name] = "disabled"
			}
			_ = f.out.Encode(map[string]any{
				"type": "control_response", "response": map[string]string{"subtype": "success", "request_id": req.ID},
			})
		case "rewind_files":
			reply := fileRewindReply{}
			switch {
			case os.Getenv("CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING") != "1":
				reply.Error = "File rewinding is not enabled."
			case req.Request.DryRun == nil || !validUUID(req.Request.UserMessageID):
				reply.Error = "No file checkpoint found."
			default:
				reply.CanRewind, reply.Files = true, []string{"example.txt"}
				added, removed := 1, 2
				reply.Added, reply.Removed = &added, &removed
				mode := os.Getenv("CCDR_FAKE_REWIND")
				if *req.Request.DryRun && mode == "no-checkpoint" {
					reply.CanRewind, reply.Error = false, "No file checkpoint found."
				}
				if !*req.Request.DryRun {
					fakeAppend(filepath.Join(f.dir, "rewind-files.log"), []byte(req.Request.UserMessageID))
					switch mode {
					case "fewer-files":
						reply.Files = nil
					case "error":
						reply.Error = "Could not restore a file."
					case "rejected":
						f.fail(req.ID, "rewind_files failed")
						return
					default:
						if err := os.WriteFile("example.txt", []byte("restored"), 0o600); err != nil {
							os.Exit(15)
						}
					}
				}
			}
			f.reply(req.ID, reply)
		case "get_context_usage":
			f.reply(req.ID, json.RawMessage(`{"categories":[
				{"name":"Reserved","kind":"reserved","tokens":50000},
				{"name":"Tools","kind":"used","tokens":1000},
				{"name":"Messages","kind":"used","tokens":34064},
				{"name":"Empty","kind":"used","tokens":0},
				{"name":"Skills","kind":"used","tokens":5},
				{"name":"Memory","kind":"used","tokens":4},
				{"name":"Prompt","kind":"used","tokens":3},
				{"name":"Agents","kind":"used","tokens":2},
				{"name":"Extra","kind":"used","tokens":1}],
				"totalTokens":35064,"maxTokens":200000,"rawMaxTokens":1000000,
				"percentage":4,"model":"claude-haiku-5-5","isAutoCompactEnabled":true}`))
		case "get_usage":
			if _, err := os.Stat(filepath.Join(f.dir, "no-plan")); err == nil {
				f.reply(req.ID, json.RawMessage(`{"rate_limits_available":false,"rate_limits":{"five_hour":{"utilization":99}}}`))
			} else {
				f.reply(req.ID, json.RawMessage(`{"subscription_type":"max","rate_limits_available":true,
					"session":{"total_cost_usd":0.01,"model_usage":{}},
					"rate_limits":{"five_hour":{"utilization":26,"utilization_precise":26.4,"resets_at":"2026-12-08T12:00:00Z"},
					"seven_day":{"utilization":12,"resets_at":"2026-12-09T12:00:00Z"}}}`))
			}
		case "emit-rate-limits":
			_ = f.out.Encode(json.RawMessage(`{"type":"rate_limit_event","rate_limit_info":
				{"rateLimitType":"five_hour","utilization":0.31,"resetsAt":1796731200}}`))
			_ = f.out.Encode(json.RawMessage(`{"type":"rate_limit_event","rate_limits":
				{"seven_day":{"utilization":13,"resets_at":"2026-12-09T12:00:00Z"}}}`))
			f.reply(req.ID, map[string]any{})
		case "emit-limit-assistant", "emit-limit-rate-event", "emit-limit-result", "emit-limit-followed":
			switch req.Request.Subtype {
			case "emit-limit-assistant":
				f.usageLimit(true, false, false, false)
			case "emit-limit-rate-event":
				f.usageLimit(false, true, false, false)
			case "emit-limit-result":
				f.usageLimit(false, false, false, true)
			case "emit-limit-followed":
				f.usageLimit(true, true, true, true)
			}
			f.reply(req.ID, map[string]any{})
		case "crash":
			os.Exit(17)
		}
	}
}

func (f *fakeCLI) user(req fakeInput) {
	if req.Message.Content == resumeMessage {
		if _, err := os.Stat(filepath.Join(f.dir, "ignore-resume")); err == nil {
			return
		}
	}
	f.initTurn()
	f.take(req)
	switch req.Message.Content {
	case "tool tree active", "tool tree idle":
		startFakeToolTree(f.dir)
		if req.Message.Content == "tool tree idle" {
			f.finish("success")
		} else {
			f.held = true
		}
	case "hold":
		f.held = true
	case "hit usage limit":
		f.usageLimit(true, true, false, true)
	case "hit usage limit in transcript":
		f.usageLimit(false, false, false, true)
	case "hold at usage limit":
		f.held = true
		f.usageLimit(true, true, false, false)
	case resumeMessage:
		if _, err := os.Stat(filepath.Join(f.dir, "repeat-limit")); err == nil {
			f.usageLimit(true, true, false, true)
		} else {
			f.finish("success")
		}
	case "hold-merge":
		f.held, f.merge = true, true
	case "hold-drop":
		f.held, f.dropOnInterrupt = true, true
	case "background", "background-monitor":
		f.startTasks(req.Message.Content == "background-monitor")
		f.finish("success")
	case "hold-before-read":
		f.held = true
		waitForFakeGate(filepath.Join(f.dir, "unblock-stdin"))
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
		if first, prompt, ok := strings.Cut(req.Message.Content, "\n"); ok && prompt == "read-upload" {
			path := strings.TrimPrefix(first, "@")
			if !slices.Contains(f.additionalDirs, filepath.Dir(path)) {
				f.held = true
				f.permission(req.UUID, "Read")
				return
			}
		}
		if tool, ok := strings.CutPrefix(req.Message.Content, "permission "); ok {
			f.held = true
			f.permission(req.UUID, tool)
			return
		}
		f.finish("success")
	}
}

func fakeLimitRow(id string, reset int64) map[string]any {
	return map[string]any{
		"type": "assistant", "uuid": id, "error": "rate_limit", "isApiErrorMessage": true, "apiErrorStatus": 429,
		"quotaLimits": map[string]any{"status": "rejected", "resetsAt": reset, "rateLimitType": "five_hour"},
		"message":     map[string]any{"model": "<synthetic>", "content": []map[string]string{{"type": "text", "text": "You've hit your session limit"}}},
	}
}

func (f *fakeCLI) usageLimit(assistant, rateEvent, followingUser, result bool) {
	reset, err := strconv.ParseInt(os.Getenv("CCDR_FAKE_RESUME_RESET"), 10, 64)
	if err != nil {
		os.Exit(25)
	}
	id := uuid()
	path := filepath.Join(f.dir, "projects", "fake", f.sessionID+".jsonl")
	row := fakeLimitRow(id, reset)
	row["parentUuid"] = f.lastUUID
	raw, _ := json.Marshal(row)
	fakeAppend(path, raw)
	f.lastUUID = id
	if followingUser {
		fakeAppend(path, []byte(`{"type":"user","message":{"role":"user","content":"Following user message"}}`))
	}
	if assistant {
		row["api_error_params"] = map[string]any{"rate_limit_info": row["quotaLimits"]}
		_ = f.out.Encode(row)
	}
	if rateEvent {
		_ = f.out.Encode(map[string]any{"type": "rate_limit_event", "rate_limit_info": row["quotaLimits"]})
	}
	if result {
		f.finish("error_during_execution")
	}
}

// The parent opens the file gate or kills the child during cleanup.
func waitForFakeGate(path string) {
	ticks := time.NewTicker(10 * time.Millisecond)
	defer ticks.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		<-ticks.C
	}
}

func (f *fakeCLI) initTurn() {
	state, reason := f.fastState()
	_ = f.out.Encode(map[string]any{"type": "system", "subtype": "init",
		"session_id": f.sessionID, "fast_mode_state": state, "fast_mode_disabled_reason": reason})
}

func (f *fakeCLI) fastState() (string, string) {
	if _, err := os.Stat(filepath.Join(f.dir, "fast-blocked")); err == nil {
		return "off", "extra_usage_disabled"
	}
	if f.fastOn {
		return "on", ""
	}
	return "off", "sdk_opt_in_required"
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
	flag := "--session-id"
	if slices.Contains(f.args, "--resume") {
		flag = "--resume"
	}
	id := f.sessionID
	dir := filepath.Join(f.dir, "projects", "fake")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		os.Exit(15)
	}
	cwd, _ := os.Getwd()
	row, _ := json.Marshal(map[string]any{
		"type": "user", "uuid": req.UUID, "message": req.Message, "sessionId": id,
		"cwd": cwd, "entrypoint": "sdk-cli", "timestamp": time.Now(), "startedWith": flag,
		"parentUuid": f.lastUUID,
	})
	path := filepath.Join(dir, id+".jsonl")
	if len(f.forkHistory) > 0 {
		if err := os.WriteFile(path, f.forkHistory, 0o600); err != nil {
			os.Exit(15)
		}
		f.forkHistory = nil
	}
	fakeAppend(path, row)
	f.lastUUID = req.UUID
	_ = f.out.Encode(map[string]any{
		"type": "user", "message": req.Message, "uuid": req.UUID,
		"session_id": id, "parent_tool_use_id": nil, "isReplay": true,
	})
}

func (f *fakeCLI) permission(requestID, tool string) {
	suggestions := []map[string]any{{"type": "setMode", "mode": "acceptEdits", "destination": "session"}}
	if tool == "Bash" {
		cwd, _ := os.Getwd()
		suggestions = append([]map[string]any{
			{"type": "addRules", "rules": []map[string]string{{"toolName": "Bash", "ruleContent": "mkdir rt-x *"}}, "destination": "localSettings", "behavior": "allow"},
			{"type": "addDirectories", "directories": []string{cwd}, "destination": "session"},
			{"type": "addRules", "rules": []map[string]string{{"toolName": "Bash"}}, "destination": "localSettings", "behavior": "deny"},
		}, suggestions...)
	}
	_ = f.out.Encode(map[string]any{
		"type": "control_request", "request_id": requestID, "request": map[string]any{
			"subtype": "can_use_tool", "tool_name": tool, "tool_use_id": "tool-" + requestID,
			"input":                  map[string]any{"original": "value"},
			"permission_suggestions": suggestions,
		},
	})
}

func (f *fakeCLI) finish(subtype string) {
	id := uuid()
	if subtype == "success" {
		message := map[string]any{
			"model": "claude-opus-5-5", "content": []map[string]string{{"type": "text", "text": "An assistant reply"}},
		}
		_ = f.out.Encode(map[string]any{"type": "assistant", "uuid": id, "message": message})
		if os.Getenv("CCDR_FAKE_HISTORY") == "1" {
			row, _ := json.Marshal(map[string]any{
				"type": "assistant", "uuid": id, "parentUuid": f.lastUUID,
				"timestamp": time.Now(), "message": message,
			})
			fakeAppend(filepath.Join(f.dir, "projects", "fake", f.sessionID+".jsonl"), row)
			f.lastUUID = id
		}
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

func (f *fakeCLI) loadHistory() {
	resume := slices.Index(f.args, "--resume")
	at := slices.Index(f.args, "--resume-session-at")
	fork := slices.Contains(f.args, "--fork-session")
	if resume < 0 || (at < 0 && !fork && os.Getenv("CCDR_FAKE_HISTORY") != "1") {
		return
	}
	body, err := os.ReadFile(filepath.Join(f.dir, "projects", "fake", f.args[resume+1]+".jsonl"))
	if err != nil {
		os.Exit(22)
	}
	var history []byte
	found := false
	for line := range strings.SplitSeq(strings.TrimSuffix(string(body), "\n"), "\n") {
		history = append(history, line...)
		history = append(history, '\n')
		var row struct{ UUID string }
		if json.Unmarshal([]byte(line), &row) == nil && row.UUID != "" {
			f.lastUUID = row.UUID
			if at >= 0 && f.lastUUID == f.args[at+1] {
				found = true
				break
			}
		}
	}
	if at >= 0 && !found {
		os.Exit(23)
	}
	if fork {
		if i := slices.Index(f.args, "--session-id"); i < 0 || f.args[i+1] == f.args[resume+1] {
			os.Exit(24)
		}
		f.forkHistory = history
	}
}
