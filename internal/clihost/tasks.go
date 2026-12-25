package clihost

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

type cliTask struct {
	ID          string `json:"task_id"`
	ToolUseID   string `json:"tool_use_id"`
	Description string `json:"description"`
	StartedAt   *int64 `json:"start_time"`
	Status      string `json:"status"`
	OutputFile  string `json:"output_file"`
}

func (s *liveSession) updateTasks(e event) {
	switch e.Subtype {
	case "background_tasks_changed":
		if e.Tasks == nil {
			return
		}
		// The snapshot replaces membership, even when it contains no tasks.
		current := make(map[string]cliTask, len(e.Tasks))
		for _, task := range e.Tasks {
			if task.ID != "" {
				current[task.ID] = s.mergeTask(s.tasks[task.ID], task)
			}
		}
		s.tasks = current
	case "task_started":
		if e.ID != "" {
			if s.tasks == nil {
				s.tasks = make(map[string]cliTask)
			}
			s.tasks[e.ID] = s.mergeTask(s.tasks[e.ID], e.cliTask)
		}
	case "task_updated":
		s.rememberTaskOutput(e.ID, cmp.Or(e.Patch.OutputFile, e.OutputFile), false)
		if task, ok := s.tasks[e.ID]; ok {
			switch e.Patch.Status {
			case "completed", "failed", "stopped", "killed", "cancelled", "canceled":
				delete(s.tasks, e.ID)
			default:
				s.tasks[e.ID] = mergeTask(task, e.Patch)
			}
		}
	case "task_notification":
		s.rememberTaskOutput(e.ID, e.OutputFile, true)
		delete(s.tasks, e.ID)
	}
}

func (s *liveSession) mergeTask(previous, update cliTask) cliTask {
	task := mergeTask(previous, update)
	if task.StartedAt == nil {
		started := time.Now().UnixMilli()
		task.StartedAt = &started
	}
	s.rememberTaskOutput(task.ID, update.OutputFile, false)
	if path, ok := s.taskResults[task.ToolUseID]; ok {
		s.rememberTaskOutput(task.ID, path, false)
		delete(s.taskResults, task.ToolUseID)
	}
	return task
}

func mergeTask(task, update cliTask) cliTask {
	task.ID = cmp.Or(update.ID, task.ID)
	task.ToolUseID = cmp.Or(update.ToolUseID, task.ToolUseID)
	task.Description = cmp.Or(update.Description, task.Description)
	return task
}

type taskOutputPath struct {
	path  string
	final bool
}

func validTaskOutputPath(id, path string) bool {
	return id != "" && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		filepath.Base(path) == id+".output" && !strings.ContainsRune(path, 0)
}

// Keep entries for seen tasks after they end so the panel can still read them.
func (s *liveSession) rememberTaskOutput(id, path string, final bool) {
	if id == "" || filepath.Base(id) != id {
		return
	}
	if s.taskOutputs == nil {
		s.taskOutputs = make(map[string]taskOutputPath)
	}
	entry := s.taskOutputs[id]
	if (!entry.final || final) && validTaskOutputPath(id, path) {
		entry = taskOutputPath{path, final}
		s.taskOutputDir = filepath.Dir(path)
	}
	s.taskOutputs[id] = entry
}

func (s *liveSession) learnTaskOutputs(raw json.RawMessage) {
	var message struct {
		Content []sessions.ContentBlock `json:"content"`
	}
	if json.Unmarshal(raw, &message) != nil {
		return
	}
	for _, block := range message.Content {
		if block.Type != "tool_result" || block.ToolUseID == "" || block.IsError {
			continue
		}
		var text string
		if json.Unmarshal(block.Content, &text) == nil {
			s.learnTaskOutput(block.ToolUseID, text)
			continue
		}
		var parts []sessions.ContentBlock
		if json.Unmarshal(block.Content, &parts) == nil {
			for _, part := range parts {
				if part.Type == "text" {
					s.learnTaskOutput(block.ToolUseID, part.Text)
				}
			}
		}
	}
}

func (s *liveSession) learnTaskOutput(toolUseID, text string) {
	for line := range strings.SplitSeq(text, "\n") {
		_, sentence, ok := strings.Cut(line, "Output is being written to: ")
		if !ok {
			continue
		}
		path := taskOutputPathFromText(strings.TrimSpace(sentence))
		id, output := strings.CutSuffix(filepath.Base(path), ".output")
		if !output || !validTaskOutputPath(id, path) {
			continue
		}
		if task, ok := s.tasks[id]; ok && task.ToolUseID == toolUseID {
			s.rememberTaskOutput(id, path, false)
			return
		}
		if s.taskResults == nil {
			s.taskResults = make(map[string]string)
		}
		s.taskResults[toolUseID] = path
	}
}

func taskOutputPathFromText(text string) string {
	for rest := text; ; {
		_, after, found := strings.Cut(rest, ".output")
		if !found {
			return ""
		}
		next, size := utf8.DecodeRuneInString(after)
		if size == 0 || next == '.' || unicode.IsSpace(next) {
			return text[:len(text)-len(after)]
		}
		rest = after
	}
}

type backgroundTask struct {
	ID          string `json:"taskId"`
	Description string `json:"description"`
	StartedAt   *int64 `json:"startedAt"`
}

func (s *liveSession) backgroundTasks() []backgroundTask {
	rows := make([]backgroundTask, 0, len(s.tasks))
	for _, task := range s.tasks {
		rows = append(rows, backgroundTask{task.ID, task.Description, task.StartedAt})
	}
	slices.SortFunc(rows, func(a, b backgroundTask) int { return cmp.Compare(a.ID, b.ID) })
	return rows
}

const taskOutputBytes = 64 * 1024

type taskOutput struct {
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

func (m *Manager) taskOutput(id, taskID string) *taskOutput {
	m.mu.Lock()
	var path string
	if s := m.records[id]; s != nil {
		if entry, seen := s.taskOutputs[taskID]; seen {
			path = entry.path
			if path == "" && s.taskOutputDir != "" {
				path = filepath.Join(s.taskOutputDir, taskID+".output")
			}
		}
	}
	m.mu.Unlock()
	if !validTaskOutputPath(taskID, path) {
		return nil
	}

	// Nonblocking open makes FIFOs safe to reject. Check the opened
	// descriptor so a path replacement cannot bypass the file type check.
	f, err := os.OpenFile(path, os.O_RDONLY|platform.OpenNoFollowFlags, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	start := max(0, info.Size()-taskOutputBytes)
	data := make([]byte, info.Size()-start)
	n, err := f.ReadAt(data, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	data = data[:n]
	if start > 0 {
		for len(data) > 0 && !utf8.RuneStart(data[0]) {
			data = data[1:]
		}
	}
	return &taskOutput{Output: string(data), Truncated: start > 0}
}

func (m *Manager) stopTask(ctx context.Context, id, taskID string) (map[string]string, error) {
	gone := map[string]string{"status": "gone"}
	s := m.session(id)
	if s == nil {
		return gone, nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	_, active := s.tasks[taskID]
	p := s.proc
	m.mu.Unlock()
	if !active || p == nil || p.stopping() {
		return gone, nil
	}
	if err := p.control(ctx, controlTimeout, map[string]any{"subtype": "stop_task", "task_id": taskID}, nil); err != nil {
		return nil, err
	}
	return map[string]string{"status": "requested"}, nil
}
