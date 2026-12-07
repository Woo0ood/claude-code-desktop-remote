package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
)

const (
	taskOutputBytes   = 64 * 1024
	taskBridgeTimeout = 8 * time.Second // Leaves time for stop readback within the phone's 15-second budget.
)

type TasksAPI struct {
	reader *desktop.Reader
	writer *desktop.Writer

	mu       sync.Mutex
	stopping map[taskKey]struct{}
}

type taskKey struct {
	session string
	task    string
}

func NewTasksAPI(reader *desktop.Reader, writer *desktop.Writer) *TasksAPI {
	return &TasksAPI{reader: reader, writer: writer, stopping: make(map[taskKey]struct{})}
}

func (a *TasksAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/tasks":        a.list,
		"GET /api/ext/tasks/output": a.output,
		"POST /api/ext/tasks/stop":  a.stop,
	}
}

type backgroundTask struct {
	ID          string `json:"taskId"`
	Description string `json:"description"`
	Started     *int64 `json:"startedAt"`
}

type taskRow struct {
	ID          string  `json:"id"`
	Description *string `json:"description"`
	Status      string  `json:"status"`
	Started     *int64  `json:"started"`
	Ended       *int64  `json:"ended"`
}

func (a *TasksAPI) readTasks(ctx context.Context, id string) ([]backgroundTask, error) {
	var tasks []backgroundTask
	err := a.reader.Read(ctx, "getSession", "read_background_tasks", &tasks, id)
	return tasks, err
}

func (a *TasksAPI) list(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if strings.TrimSpace(id) == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), taskBridgeTimeout)
	defer cancel()
	tasks, err := a.readTasks(ctx, id)
	if err != nil {
		discoveryDesktopError(w, err)
		return
	}
	if tasks == nil {
		apiError(w, http.StatusNotFound, "NO_SUCH_SESSION")
		return
	}

	rows := make([]taskRow, 0, len(tasks))
	for _, task := range tasks {
		row := taskRow{ID: task.ID, Status: "running", Started: task.Started}
		if task.Description != "" {
			row.Description = &task.Description
		}
		rows = append(rows, row)
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK    bool      `json:"ok"`
		Tasks []taskRow `json:"tasks"`
	}{true, rows})
}

type taskOutput struct {
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

func (a *TasksAPI) output(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id, task := query.Get("id"), query.Get("task")
	if strings.TrimSpace(id) == "" || strings.TrimSpace(task) == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), taskBridgeTimeout)
	defer cancel()
	var out *taskOutput
	if err := a.reader.Read(ctx, "getTaskOutput", "read_task_output", &out, id, task); err != nil {
		discoveryDesktopError(w, err)
		return
	}
	if out == nil {
		apiError(w, http.StatusNotFound, "TASK_OUTPUT_UNAVAILABLE")
		return
	}
	if len(out.Output) > taskOutputBytes {
		start := len(out.Output) - taskOutputBytes
		for !utf8.RuneStart(out.Output[start]) {
			start++
		}
		out.Output = out.Output[start:]
		out.Truncated = true
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
		taskOutput
	}{true, *out})
}

func (a *TasksAPI) stop(w http.ResponseWriter, r *http.Request) {
	var input struct{ ID, Task any }
	if !readSendBody(w, r, &input) {
		return
	}
	id, _ := input.ID.(string)
	task, _ := input.Task.(string)
	if strings.TrimSpace(id) == "" || strings.TrimSpace(task) == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}

	key := taskKey{session: id, task: task}
	a.mu.Lock()
	_, pending := a.stopping[key]
	if !pending {
		a.stopping[key] = struct{}{}
	}
	a.mu.Unlock()
	if pending {
		apiError(w, http.StatusConflict, "TASK_STOP_PENDING")
		return
	}
	defer func() {
		a.mu.Lock()
		delete(a.stopping, key)
		a.mu.Unlock()
	}()

	var result struct {
		Status  string `json:"status"`
		Missing string `json:"missing"`
	}
	ctx, cancel := context.WithTimeout(r.Context(), taskBridgeTimeout)
	err := a.writer.Write(ctx, "stop_background_task", &result, id, task)
	cancel()
	var missing *desktop.InterfaceUnavailable
	switch {
	case result.Missing != "":
		discoveryDesktopError(w, &desktop.InterfaceUnavailable{Name: result.Missing})
		return
	case errors.As(err, &missing):
		discoveryDesktopError(w, err)
		return
	case errors.Is(err, cdp.ErrUnavailable) && !errors.Is(err, cdp.ErrNoReply):
		discoveryDesktopError(w, err)
		return
	case err == nil && result.Status == "gone":
		apiError(w, http.StatusConflict, "TASK_GONE")
		return
	case err == nil && result.Status == "requested":
		// The bridge can return void. The response only acknowledges the request.
	default:
		if !a.taskDisappeared(r.Context(), key) {
			apiError(w, http.StatusServiceUnavailable, "TASK_STOP_UNCONFIRMED")
			return
		}
	}

	writeDiscoveryJSON(w, http.StatusAccepted, struct {
		OK bool `json:"ok"`
	}{true})
}

func (a *TasksAPI) taskDisappeared(ctx context.Context, key taskKey) bool {
	// Give readback its own budget if the write used up its deadline.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	tasks, err := a.readTasks(ctx, key.session)
	if err != nil || tasks == nil {
		return false
	}
	for _, task := range tasks {
		if task.ID == key.task {
			return false
		}
	}
	return true
}
