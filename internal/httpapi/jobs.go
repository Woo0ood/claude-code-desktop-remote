package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"

	"ccdr/internal/auth"
	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
)

// Origin identifies a tab within one authenticated device.
type Origin struct {
	DeviceID string
	Client   string
}

func JobOrigin(r *http.Request) Origin {
	device, ok := auth.DeviceFromContext(r.Context())
	if !ok {
		return Origin{}
	}
	var client string
	if values := r.Header.Values("X-Baton-Client"); len(values) == 1 {
		client = tabClient(values[0])
	}
	return Origin{DeviceID: device.ID, Client: client}
}

func tabClient(value string) string {
	if len(value) > 64 {
		return ""
	}
	for i := range len(value) {
		if c := value[i]; c <= ' ' || c >= 0x7f {
			return ""
		}
	}
	return value
}

type Jobs struct {
	api *ReadAPI
}

func NewJobs(api *ReadAPI) *Jobs { return &Jobs{api: api} }

// Start accepts an authenticated tab's job. The callback lives on the
// server context so a canceled HTTP request cannot abandon accepted work.
func (j *Jobs) Start(w http.ResponseWriter, r *http.Request, op string, run func(context.Context) (map[string]any, error)) {
	origin := JobOrigin(r)
	switch {
	case origin.DeviceID == "":
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	case origin.Client == "":
		apiError(w, http.StatusBadRequest, "BAD_CLIENT")
		return
	case j.api.ctx.Err() != nil:
		apiError(w, http.StatusServiceUnavailable, "SERVER_STOPPING")
		return
	}

	var id [6]byte
	rand.Read(id[:])
	jobID := hex.EncodeToString(id[:])
	go j.finish(origin, jobID, op, run)
	writeDiscoveryJSON(w, http.StatusAccepted, map[string]any{"ok": true, "pending": true, "jobId": jobID})
}

func (j *Jobs) finish(origin Origin, jobID, op string, run func(context.Context) (map[string]any, error)) {
	var fields map[string]any
	var err error
	defer func() {
		if recover() != nil {
			j.api.logger.Printf("UI job %q %s panicked", op, jobID)
			err = errors.New("INTERNAL_ERROR")
		}
		result := make(map[string]any, len(fields)+4)
		maps.Copy(result, fields)
		result["jobId"], result["op"], result["ok"], result["error"] = jobID, op, err == nil, jobFailure(err)
		frame, frameErr := streamFrame("uiresult", result)
		if frameErr != nil {
			frame, _ = streamFrame("uiresult", map[string]any{
				"jobId": jobID, "op": op, "ok": false, "error": "INTERNAL_ERROR",
			})
		}
		j.api.streams.publish(&origin, "uiresult", frame)
	}()
	fields, err = run(j.api.ctx)
}

func jobFailure(err error) any {
	if err == nil {
		return nil
	}
	var capability *desktop.InterfaceUnavailable
	switch {
	case errors.Is(err, cdp.ErrNoReply) && !errors.Is(err, cdp.ErrUnavailable):
		return "CDP_NO_REPLY"
	case errors.Is(err, cdp.ErrUnavailable):
		return "CDP_UNAVAILABLE"
	case errors.Is(err, desktop.ErrUserActive):
		return "USER_ACTIVE"
	case errors.Is(err, desktop.ErrWindowChanged):
		return "WINDOW_CHANGED"
	case errors.As(err, &capability):
		return "DESKTOP_INTERFACE_UNAVAILABLE: " + capability.Error()
	default:
		return err.Error()
	}
}
