package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
)

type sessionActionDesktop interface {
	Halt(context.Context, string, bool) (bool, error)
	Archive(context.Context, string, bool) error
	Rename(context.Context, string, string) error
	ReplayRename(context.Context, string, string, *string, func() error) error
	Idle() bool
}

// SessionActionsAPI accepts session jobs from the authenticated phone mux.
type SessionActionsAPI struct {
	jobs    *Jobs
	desktop sessionActionDesktop
	queue   *renameQueue
}

func OpenSessionActions(home string, jobs *Jobs, actions *desktop.SessionActions) (*SessionActionsAPI, error) {
	return openSessionActions(home, jobs, actions)
}

func openSessionActions(home string, jobs *Jobs, actions sessionActionDesktop) (*SessionActionsAPI, error) {
	queue, err := openRenameQueue(filepath.Join(home, "state", "ui-queue.json"))
	if err != nil {
		return nil, err
	}
	return &SessionActionsAPI{jobs: jobs, desktop: actions, queue: queue}, nil
}

func (a *SessionActionsAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"POST /api/ext/halt": a.halt,
		"POST /api/archive":  a.archive,
		"POST /api/rename":   a.rename,
	}
}

type sessionActionRequest struct {
	ID    string `json:"id"`
	Hard  bool   `json:"hard"`
	Force bool   `json:"force"`
	Title string `json:"title"`
}

func readSessionAction(w http.ResponseWriter, r *http.Request) (sessionActionRequest, bool) {
	var body sessionActionRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF ||
		strings.TrimSpace(body.ID) == "" || len(body.ID) > 256 {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return body, false
	}
	return body, true
}

func (a *SessionActionsAPI) halt(w http.ResponseWriter, r *http.Request) {
	if body, ok := readSessionAction(w, r); ok {
		a.jobs.Start(w, r, "halt", func(ctx context.Context) (map[string]any, error) {
			unchanged, err := a.desktop.Halt(ctx, body.ID, body.Hard)
			return map[string]any{"id": body.ID, "unchanged": unchanged}, err
		})
	}
}

func (a *SessionActionsAPI) archive(w http.ResponseWriter, r *http.Request) {
	if body, ok := readSessionAction(w, r); ok {
		a.jobs.Start(w, r, "archive", func(ctx context.Context) (map[string]any, error) {
			err := a.desktop.Archive(ctx, body.ID, body.Force)
			return map[string]any{"id": body.ID, "forced": body.Force}, err
		})
	}
}

func (a *SessionActionsAPI) rename(w http.ResponseWriter, r *http.Request) {
	if body, ok := readSessionAction(w, r); ok {
		row, found, err := a.jobs.api.sessions.Get(r.Context(), body.ID)
		if err != nil {
			apiError(w, 503, "SESSION_UNAVAILABLE")
			return
		}
		if !found {
			apiError(w, 404, "NO_SUCH_SESSION")
			return
		}
		a.jobs.Start(w, r, "rename", func(ctx context.Context) (map[string]any, error) {
			fields := map[string]any{"id": body.ID}
			title, err := desktop.NormalizeTitle(body.Title)
			if err != nil {
				return fields, err
			}

			entry, found := a.queue.lookup(body.ID, title, row.Title, time.Now())
			if found && entry.InFlight {
				return fields, cdp.ErrNoReply
			}
			if !found {
				err = a.desktop.Rename(ctx, body.ID, title)
				if !errors.Is(err, desktop.ErrIdleTimeout) {
					if err == nil {
						a.waitTitleRecord(ctx, body.ID, title)
					}
					return fields, err
				}
				entry, err = a.queue.enqueue(body.ID, title, row.Title, time.Now())
				if err != nil {
					a.jobs.api.logger.Printf("could not save queued rename: %v", err)
					return fields, desktop.ErrUserActive
				}
				if entry.InFlight {
					return fields, cdp.ErrNoReply
				}
			}
			fields["queued"] = map[string]any{"id": entry.ID, "willRunAtNextIdleWindow": true}
			fields["message"] = "Rename queued for the next idle window."
			return fields, desktop.ErrUserActive
		})
	}
}

// waitTitleRecord refreshes the session store until the record carries title, for up to about two seconds.
// Claude answers a rename and saves the record a moment later, so a read right after the answer still
// shows the old name.
func (a *SessionActionsAPI) waitTitleRecord(ctx context.Context, id, title string) {
	api := a.jobs.api
	if api == nil || api.sessions == nil {
		return
	}
	for attempt := range 15 {
		if attempt > 0 {
			timer := time.NewTimer(150 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		rows, err := api.sessions.List(ctx, true)
		if err != nil {
			return
		}
		for _, row := range rows {
			if row.ID == id && strings.TrimSpace(row.Title) == title {
				return
			}
		}
	}
	api.sessions.InvalidateList()
}

// Run drains queued renames every 45 seconds while the server is running.
// The original request already got its result. Normal session reads show a
// rename when the Desktop accepts it.
func (a *SessionActionsAPI) Run(ctx context.Context) {
	ticker := time.NewTicker(renameDrainInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if err := a.drainRenames(ctx, now); err != nil && ctx.Err() == nil {
				a.jobs.api.logger.Printf("could not drain queued renames: %v", err)
			}
		}
	}
}
