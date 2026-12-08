package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
)

const resumeReadCapability = "getLimitAutoResumeState"

type ResumeAPI struct {
	reader *desktop.Reader
	writer *desktop.Writer
	change chan struct{} // One coordinator setting can affect every waiting session.
}

func NewResumeAPI(reader *desktop.Reader, writer *desktop.Writer) *ResumeAPI {
	return &ResumeAPI{reader: reader, writer: writer, change: make(chan struct{}, 1)}
}

func (a *ResumeAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/usage/resume":  a.get,
		"POST /api/ext/usage/resume": a.set,
	}
}

type resumeWindow struct {
	ID      string   `json:"id"`
	ResetMs *float64 `json:"resetMs"`
	Armed   *bool    `json:"armed"`
	Capped  bool     `json:"capped,omitempty"`
}

type resumeState struct {
	CanChange        bool           `json:"canChange"`
	OffByOwnSettings bool           `json:"offByOwnSettings,omitempty"`
	OffByOrg         bool           `json:"offByOrg,omitempty"`
	Windows          []resumeWindow `json:"windows"`
}

func (a *ResumeAPI) read(ctx context.Context) (resumeState, error) {
	var state resumeState
	err := a.reader.Read(ctx, resumeReadCapability, "read_resume_state", &state)
	return state, err
}

func (a *ResumeAPI) get(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), discoveryReadTimeout)
	defer cancel()
	state, err := a.read(ctx)
	if err != nil {
		discoveryDesktopError(w, err)
		return
	}
	writeResumeState(w, state)
}

func (a *ResumeAPI) set(w http.ResponseWriter, r *http.Request) {
	var input struct{ ID, Armed any }
	if !readSendBody(w, r, &input) {
		return
	}
	id, _ := input.ID.(string)
	armed, valid := input.Armed.(bool)
	if id == "" || utf16Length(id) > 128 || !valid {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), discoveryReadTimeout)
	defer cancel()
	select {
	case a.change <- struct{}{}:
		defer func() { <-a.change }()
	case <-ctx.Done():
		discoveryDesktopError(w, ctx.Err())
		return
	}
	if err := ctx.Err(); err != nil {
		discoveryDesktopError(w, err)
		return
	}

	var result struct {
		Status  string       `json:"status"`
		Missing string       `json:"missing"`
		State   *resumeState `json:"state"`
	}
	err := a.writer.Write(ctx, "arm_resume", &result, id, armed)
	switch {
	case err != nil && !errors.Is(err, cdp.ErrNoReply):
		discoveryDesktopError(w, err)
		return
	case result.Missing != "":
		discoveryDesktopError(w, &desktop.InterfaceUnavailable{Name: result.Missing})
		return
	case result.Status == "changed":
		apiError(w, http.StatusConflict, "RESUME_CHANGED")
		return
	case a.reader.UsesHost() && result.State != nil:
		writeResumeState(w, *result.State)
		return
	}

	// A sent write can outlive the request. Read back under the account lock
	// with its own budget and never replay the setter after an uncertain reply.
	readback, finish := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer finish()
	state, err := a.read(readback)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "CDP_NO_REPLY")
		return
	}
	if slices.ContainsFunc(state.Windows, func(window resumeWindow) bool {
		return window.ID == id && window.Armed != nil && *window.Armed == armed
	}) {
		writeResumeState(w, state)
		return
	}
	if result.Status != "requested" {
		apiError(w, http.StatusServiceUnavailable, "CDP_NO_REPLY")
		return
	}
	apiError(w, http.StatusConflict, "RESUME_CHANGED")
}

func writeResumeState(w http.ResponseWriter, state resumeState) {
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK    bool        `json:"ok"`
		State resumeState `json:"state"`
	}{true, state})
}
