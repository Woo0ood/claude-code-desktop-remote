// Package httpapi routes requests for the phone API.
package httpapi

import (
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"strings"
	"time"
)

// phoneRoutes lists the method and path patterns of the client API.
// A nil handler uses the shared Phase 0 stub.
func phoneRoutes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/bootstrap":    nil,
		"GET /api/about":        nil,
		"GET /api/ext/sessions": nil,
		"GET /api/ext/live":     nil,
		"GET /api/session/{id}": nil,
		"GET /api/ext/extras":   nil,
		"GET /api/seen":         nil,
		"POST /api/clientlog":   nil,
		"GET /api/stream":       nil, // Mounted with the read API in production.
		"GET /api/folders":      nil,
		"GET /api/models":       nil,
		"GET /api/ext/search":   nil,

		"GET /api/file":       nil,
		"GET /api/sent-file":  nil,
		"POST /api/preview":   nil,
		"GET /api/ext/image":  nil,
		"GET /api/ext/widget": nil,
		"GET /api/ext/files":  nil,
		"GET /api/ext/step":   nil,
		"POST /api/upload":    nil,

		"POST /api/send":            nil,
		"GET /api/send/status":      nil,
		"GET /api/outbox":           nil,
		"POST /api/queued/cancel":   nil,
		"POST /api/queued/send-now": nil,
		"GET /api/permission":       nil,
		"POST /api/ext/approve":     nil,
		"POST /api/ext/answer":      nil,
		"POST /api/ext/offer":       nil,
		"POST /api/ext/dialog":      nil,
		"POST /api/ext/notice":      nil,
		"POST /api/answer":          nil,
		"POST /api/dialog/press":    nil,
		"POST /api/ext/halt":        nil,
		"POST /api/archive":         nil,
		"POST /api/rename":          nil,

		"GET /api/notify-config":   nil,
		"POST /api/notify-config":  nil,
		"POST /api/push/state":     nil,
		"POST /api/push/subscribe": nil,
		"POST /api/push/test":      nil,

		"POST /api/model":            nil,
		"POST /api/effort":           nil,
		"GET /api/fast":              nil,
		"POST /api/fast":             nil,
		"GET /api/ext/commands":      nil,
		"POST /api/ext/mode":         nil,
		"GET /api/ext/start/options": nil,
		"POST /api/ext/start":        nil,
		"POST /api/chip/start":       nil,

		"GET /api/ext/pr":               nil,
		"POST /api/ext/pr/ready":        nil,
		"POST /api/ext/pr/merge":        nil,
		"POST /api/ext/pr/automerge":    nil,
		"POST /api/ext/pr/reply":        nil,
		"POST /api/ext/pr/resolve":      nil,
		"GET /api/ext/changes":          nil,
		"GET /api/ext/changes/file":     nil,
		"GET /api/ext/changes/commits":  nil,
		"GET /api/ext/changes/commit":   nil,
		"GET /api/ext/changes/branches": nil,
		"POST /api/ext/changes/switch":  nil,

		"GET /api/ext/tasks":        nil,
		"GET /api/ext/tasks/output": nil,
		"POST /api/ext/tasks/stop":  nil,
		"GET /api/ext/rewind/can":   nil,
		"POST /api/ext/rewind":      nil,
		"POST /api/ext/rewind/undo": nil,
		"POST /api/ext/fork":        nil,

		"GET /api/ext/schedule":         nil,
		"POST /api/ext/schedule/status": nil,
		"GET /api/ext/mcp":              nil,
		"POST /api/ext/mcp/reconnect":   nil,
		"POST /api/ext/mcp/enable":      nil,
		"GET /api/ext/suggestion":       nil,
		"GET /api/ext/usage/context":    nil,
		"GET /api/ext/usage/plan":       nil,
		"GET /api/ext/usage/resume":     nil,
		"POST /api/ext/usage/resume":    nil,

		"GET /api/ext/devices":         nil,
		"POST /api/ext/devices/revoke": nil,
		"POST /api/ext/pair-code":      nil,
	}
}

func New(require func(http.Handler) http.Handler, pages http.Handler, logger *log.Logger, read *ReadAPI, additional ...map[string]http.HandlerFunc) http.Handler {
	notImplemented := func(w http.ResponseWriter, r *http.Request) {
		logger.Printf("unimplemented phone API %s %q", r.Method, r.URL.Path)
		apiError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED")
	}
	mux := http.NewServeMux()
	routes := phoneRoutes()
	if read != nil {
		maps.Copy(routes, read.readRoutes())
	}
	for _, group := range additional {
		maps.Copy(routes, group)
	}
	var readLimit, writeLimit deviceBuckets
	for pattern, handler := range routes {
		if handler == nil {
			handler = notImplemented
		} else {
			switch pattern {
			case "GET /api/ext/live", "GET /api/ext/search", "GET /api/seen",
				"GET /api/session/{id}", "GET /api/ext/extras",
				"GET /api/ext/usage/context", "GET /api/ext/usage/plan":
				handler = readLimit.limit(handler, 12, 500*time.Millisecond)
			}
			method, _, _ := strings.Cut(pattern, " ")
			switch method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				handler = writeLimit.limit(handler, writeBurst, writeRefill)
			}
		}
		mux.HandleFunc(pattern, handler)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		logger.Printf("unknown phone API %s %q", r.Method, r.URL.Path)
		apiError(w, http.StatusNotFound, "NOT_FOUND")
	})
	api := require(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/"):
			if crossSiteBlocked(r) {
				apiError(w, http.StatusForbidden, "CROSS_SITE")
				return
			}
			api.ServeHTTP(w, r)
		default:
			pages.ServeHTTP(w, r)
		}
	})
}

func crossSiteBlocked(r *http.Request) bool {
	if site := r.Header.Values("Sec-Fetch-Site"); len(site) != 0 {
		return len(site) != 1 || site[0] != "same-origin"
	}
	switch r.URL.Path {
	case "/api/stream", "/api/file", "/api/sent-file", "/api/tts-audio", "/api/ext/image", "/api/ext/widget":
		return false
	}
	return strings.TrimSpace(r.Header.Get("X-Baton-Client")) == ""
}

func apiError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{Error: code})
}
