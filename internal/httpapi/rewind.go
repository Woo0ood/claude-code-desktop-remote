package httpapi

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

type RewindAPI struct {
	store  *sessions.Store
	reader *desktop.Reader
	writer *desktop.Writer
	active sync.Map // Session ID to an in-flight rewind, undo or fork.
}

func NewRewindAPI(store *sessions.Store, reader *desktop.Reader, writer *desktop.Writer) *RewindAPI {
	return &RewindAPI{store: store, reader: reader, writer: writer}
}

func (a *RewindAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/rewind/can":   a.can,
		"POST /api/ext/rewind":      a.change("rewind_session"),
		"POST /api/ext/rewind/undo": a.change("undo_rewind"),
		"POST /api/ext/fork":        a.change("fork_session"),
	}
}

func validRewindID(id string) bool { return id != "" && utf16Length(id) <= 128 }

func validRewindTimestamp(at string) bool {
	if !validRewindID(at) {
		return false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", time.DateOnly} {
		if _, err := time.Parse(layout, at); err == nil {
			return true
		}
	}
	return false
}

func (a *RewindAPI) promptUUID(ctx context.Context, id, at string) (string, error) {
	row, found, err := a.store.Get(ctx, id)
	if err != nil || !found {
		return "", err
	}
	var uuid string
	matches := 0
	err = a.store.VisitTranscript(ctx, row, func(line []byte) bool {
		if candidate, match := sessions.RewindPromptUUID(line, at); match {
			uuid = candidate
			matches++
		}
		return matches < 2
	})
	if err != nil || matches != 1 || !validRewindID(uuid) {
		return "", err
	}
	return uuid, nil
}

type rewindEligibility struct {
	OK   bool    `json:"ok"`
	UUID *string `json:"uuid"`
	Can  bool    `json:"can"`
}

func (a *RewindAPI) can(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, uuid, at := q.Get("id"), q.Get("uuid"), q.Get("at")
	if !validRewindID(id) || (q.Has("uuid") && !validRewindID(uuid)) || (uuid == "" && !validRewindTimestamp(at)) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	out := rewindEligibility{OK: true}
	ctx := r.Context()
	if uuid == "" {
		var err error
		uuid, err = a.promptUUID(ctx, id, at)
		if err != nil {
			apiError(w, http.StatusServiceUnavailable, "REWIND_UNAVAILABLE")
			return
		}
		if uuid == "" {
			writeDiscoveryJSON(w, http.StatusOK, out)
			return
		}
	}
	out.UUID = &uuid
	idle, err := a.readIdle(ctx, id)
	if err == nil && idle {
		out.Can, err = a.canRewindTo(ctx, id, uuid)
	}
	if err != nil {
		rewindError(w, err)
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, out)
}

var errRewindNoSession = errors.New("NO_SUCH_SESSION")

func (a *RewindAPI) readIdle(ctx context.Context, id string) (bool, error) {
	var state *struct{ Idle bool }
	if err := a.reader.Read(ctx, "getSession", "read_rewind_session", &state, id); err != nil {
		return false, err
	}
	if state == nil {
		return false, errRewindNoSession
	}
	return state.Idle, nil
}

func (a *RewindAPI) canRewindTo(ctx context.Context, id, uuid string) (bool, error) {
	var can bool
	err := a.reader.Read(ctx, "canRewindTo", "can_rewind", &can, id, uuid)
	return can, err
}

func (a *RewindAPI) change(script string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			ID   string
			UUID *string
		}
		if !decodePrompt(w, r, &input) {
			return
		}
		if !validRewindID(input.ID) || (input.UUID != nil && !validRewindID(*input.UUID)) || (script == "rewind_session" && input.UUID == nil) {
			apiError(w, http.StatusBadRequest, "BAD_REQUEST")
			return
		}
		if _, busy := a.active.LoadOrStore(input.ID, struct{}{}); busy {
			apiError(w, http.StatusConflict, "REWIND_BUSY")
			return
		}
		defer a.active.Delete(input.ID)
		ctx := r.Context()

		if script == "rewind_session" {
			idle, err := a.readIdle(ctx, input.ID)
			if err != nil {
				rewindError(w, err)
				return
			}
			if !idle {
				apiError(w, http.StatusConflict, "REWIND_RUNNING")
				return
			}
			if !a.reader.UsesHost() {
				can, err := a.canRewindTo(ctx, input.ID, *input.UUID)
				if err != nil {
					rewindError(w, err)
					return
				}
				if !can {
					apiError(w, http.StatusConflict, "REWIND_UNAVAILABLE")
					return
				}
			}
		}

		var result struct {
			Missing, Error      string
			Prefill             *string
			SessionID           string
			FilesRestoredPartly bool
		}
		args := []any{input.ID}
		if script != "undo_rewind" {
			args = append(args, input.UUID)
		}
		if err := a.writer.Write(ctx, script, &result, args...); err != nil {
			if errors.Is(err, cdp.ErrNoReply) {
				// The write might have landed. Refresh the index and let the
				// normal transcript polling reflect changes without replaying it.
				a.refresh(ctx)
			}
			rewindError(w, err)
			return
		}
		if result.Missing != "" {
			rewindError(w, &desktop.InterfaceUnavailable{Name: result.Missing})
			return
		}
		if result.Error != "" {
			if result.Error == errRewindNoSession.Error() {
				rewindError(w, errRewindNoSession)
				return
			}
			apiError(w, http.StatusConflict, result.Error)
			return
		}

		a.refresh(ctx)
		writeDiscoveryJSON(w, http.StatusOK, struct {
			OK                  bool    `json:"ok"`
			Prefill             *string `json:"prefill,omitempty"`
			SessionID           string  `json:"sessionId,omitempty"`
			FilesRestoredPartly bool    `json:"filesRestoredPartly,omitempty"`
		}{true, result.Prefill, result.SessionID, result.FilesRestoredPartly})
	}
}

func (a *RewindAPI) refresh(ctx context.Context) {
	// The mutation is already resolved or uncertain, even if the phone left.
	refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, _ = a.store.List(refresh, true)
}

func rewindError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errRewindNoSession):
		apiError(w, http.StatusNotFound, errRewindNoSession.Error())
	case errors.Is(err, cdp.ErrNoReply) && !errors.Is(err, cdp.ErrUnavailable):
		apiError(w, http.StatusServiceUnavailable, "CDP_NO_REPLY")
	default:
		discoveryDesktopError(w, err)
	}
}
