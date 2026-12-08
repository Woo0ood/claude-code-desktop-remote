package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
)

type ScheduleAPI struct {
	reader *desktop.Reader
	writer *desktop.Writer

	mu       sync.Mutex
	changing map[string]struct{}
}

func NewScheduleAPI(reader *desktop.Reader, writer *desktop.Writer) *ScheduleAPI {
	return &ScheduleAPI{reader: reader, writer: writer, changing: make(map[string]struct{})}
}

func (a *ScheduleAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/schedule":         a.list,
		"POST /api/ext/schedule/status": a.status,
	}
}

func (a *ScheduleAPI) list(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), desktopReadBudget)
	defer cancel()
	var tasks json.RawMessage
	if err := a.reader.Read(ctx, "getAllScheduledTasks", "read_schedule", &tasks); err != nil {
		desktopFeatureError(w, err, "SCHEDULE_UNAVAILABLE")
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK    bool            `json:"ok"`
		Tasks json.RawMessage `json:"tasks"`
	}{true, tasks})
}

type scheduledTaskStatus struct {
	Enabled   *bool
	CanChange bool
}

func (a *ScheduleAPI) taskStatus(ctx context.Context, id string) (*scheduledTaskStatus, error) {
	var status *scheduledTaskStatus
	err := a.reader.Read(ctx, "getAllScheduledTasks", "read_schedule", &status, id)
	return status, err
}

func (a *ScheduleAPI) status(w http.ResponseWriter, r *http.Request) {
	var input struct{ ID, Enabled any }
	if !readSendBody(w, r, &input) {
		return
	}
	id, _ := input.ID.(string)
	enabled, valid := input.Enabled.(bool)
	if strings.TrimSpace(id) == "" || !valid {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}

	a.mu.Lock()
	_, pending := a.changing[id]
	if !pending {
		a.changing[id] = struct{}{}
	}
	a.mu.Unlock()
	if pending {
		apiError(w, http.StatusConflict, "SCHEDULE_BUSY")
		return
	}
	defer func() {
		a.mu.Lock()
		delete(a.changing, id)
		a.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(r.Context(), desktopReadBudget)
	defer cancel()
	before, err := a.taskStatus(ctx, id)
	if err != nil {
		desktopFeatureError(w, err, "SCHEDULE_UNAVAILABLE")
		return
	}
	if before == nil || !before.CanChange {
		apiError(w, http.StatusConflict, "SCHEDULE_STATUS_REFUSED")
		return
	}

	if before.Enabled == nil || *before.Enabled != enabled {
		var result struct {
			Accepted bool
			Missing  string
		}
		err := a.writer.Write(ctx, "set_schedule_status", &result, id, enabled)
		if result.Missing != "" {
			err = &desktop.InterfaceUnavailable{Name: result.Missing}
		}
		if err == nil && !result.Accepted {
			apiError(w, http.StatusConflict, "SCHEDULE_STATUS_REFUSED")
			return
		}
		if desktopWriteNeedsReadback(err) {
			verify, finish := context.WithTimeout(context.WithoutCancel(r.Context()), desktopReadBudget)
			after, readErr := a.taskStatus(verify, id)
			finish()
			if readErr == nil && after != nil && after.CanChange && after.Enabled != nil && *after.Enabled == enabled {
				err = nil
			}
		}
		if err != nil {
			desktopFeatureError(w, err, "SCHEDULE_UNAVAILABLE")
			return
		}
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK      bool   `json:"ok"`
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}{true, id, enabled})
}

// Reads can report both errors when a request received no reply. A writer
// reports ErrNoReply alone when an evaluation may already have run.
func desktopFeatureError(w http.ResponseWriter, err error, fallback string) {
	var missing *desktop.InterfaceUnavailable
	switch {
	case errors.As(err, &missing), errors.Is(err, cdp.ErrUnavailable), errors.Is(err, desktop.ErrSessionFolderMissing):
		discoveryDesktopError(w, err)
	case errors.Is(err, cdp.ErrNoReply):
		apiError(w, http.StatusServiceUnavailable, "CDP_NO_REPLY")
	default:
		apiError(w, http.StatusServiceUnavailable, fallback)
	}
}

func desktopWriteNeedsReadback(err error) bool {
	var missing *desktop.InterfaceUnavailable
	return err != nil && !errors.Is(err, cdp.ErrUnavailable) && !errors.Is(err, desktop.ErrSessionFolderMissing) && !errors.As(err, &missing)
}
