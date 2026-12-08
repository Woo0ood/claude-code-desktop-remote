// Package admin serves the loopback-only controls.
package admin

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"

	"ccdr/internal/auth"
)

// New takes the actual admin listener address so the Host guard uses its bound port.
func New(adminAddr string, links *auth.PairLinks, devices *auth.Devices, passwords *auth.PairPasswords, page http.Handler, deps Deps) http.Handler {
	cdp := deps.CDP
	_, port, _ := net.SplitHostPort(adminAddr)
	token := rand.Text()
	var settingsMu sync.Mutex
	restarting := false

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'none'; form-action 'none'")

		host := strings.ToLower(r.Host)
		if host != "127.0.0.1:"+port && host != "localhost:"+port {
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
			return
		}
		origin := r.Header.Values("Origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			csrf := r.Header.Values("X-CCDR-CSRF")
			if len(origin) != 1 || origin[0] != "http://"+host ||
				len(csrf) != 1 || subtle.ConstantTimeCompare([]byte(csrf[0]), []byte(token)) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		crossOrigin := (len(origin) != 0 && (len(origin) != 1 || origin[0] != "http://"+host)) ||
			r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Sec-Fetch-Site") == "same-site"
		if r.Method == http.MethodPost {
			switch r.URL.Path {
			case "/api/admin/backend", "/api/admin/settings", "/api/admin/cdp":
				// Keep the target check and settings writes ordered through shutdown.
				settingsMu.Lock()
				defer settingsMu.Unlock()
				if restarting {
					adminError(w, http.StatusConflict, "BACKEND_RESTARTING")
					return
				}
			}
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/csrf":
			if len(origin) != 0 || crossOrigin {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			writeJSON(w, struct {
				OK    bool   `json:"ok"`
				Token string `json:"token"`
			}{OK: true, Token: token})
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/devices":
			if crossOrigin {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			writeJSON(w, struct {
				OK      bool          `json:"ok"`
				Devices []adminDevice `json:"devices"`
			}{true, deps.deviceList(devices)})
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/devices/revoke":
			revokeDevice(w, r, devices)
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/devices/rename":
			renameDevice(w, r, devices)
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/pair-password":
			if crossOrigin {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			writePasswordStatus(w, passwords)
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/pair-password":
			changePassword(w, r, passwords)
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/cdp" && cdp.Reader != nil:
			if crossOrigin {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			writeJSON(w, cdp.status(r.Context()))
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/cdp" && cdp.Reader != nil && cdp.Save != nil:
			cdp.save(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/devices/test-push" && deps.TestPush != nil:
			deps.testPush(w, r, devices)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/admin/") && crossOrigin:
			http.Error(w, "forbidden", http.StatusForbidden)
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/overview":
			deps.overview(w, r, devices)
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/backend" && deps.Connection != nil:
			deps.backendStatus(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/backend" && deps.Connection != nil && deps.Connection.Restart != nil:
			if deps.saveBackend(w, r) {
				restarting = true
				// Send the acknowledgment before cancellation starts shutting down workers.
				_ = http.NewResponseController(w).Flush()
				deps.Connection.Restart()
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/sessions" && deps.Folders != nil:
			deps.sessions(w, r)
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/settings" && deps.Settings != nil:
			writeSettings(w, deps.Settings.Get())
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/settings" && deps.Settings != nil:
			saveSettings(w, r, deps.Settings)
		case r.Method == http.MethodGet && r.URL.Path == "/api/admin/logs" && deps.Logs != nil:
			deps.logs(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/admin/pair-code":
			code, expires, issued := links.Issue()
			if code == "" {
				adminError(w, http.StatusTooManyRequests, "PAIR_CODE_LIMIT")
				return
			}
			writeJSON(w, struct {
				OK        bool            `json:"ok"`
				Code      string          `json:"code"`
				ExpiresAt int64           `json:"expiresAt"`
				Links     []auth.PairLink `json:"links"`
			}{true, code, expires, issued})
		case page != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead):
			page.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func revokeDevice(w http.ResponseWriter, r *http.Request, devices *auth.Devices) {
	var input struct {
		ID string `json:"id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.ID) == "" || decoder.Decode(new(any)) != io.EOF {
		adminError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	revoked, err := devices.RevokeDevice(input.ID)
	if err != nil {
		adminError(w, http.StatusInternalServerError, "REVOCATION_NOT_SAVED")
		return
	}
	if !revoked {
		adminError(w, http.StatusNotFound, "NO_SUCH_DEVICE")
		return
	}
	writeJSON(w, struct {
		OK bool `json:"ok"`
	}{true})
}

func renameDevice(w http.ResponseWriter, r *http.Request, devices *auth.Devices) {
	var input struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.ID) == "" || decoder.Decode(new(any)) != io.EOF {
		adminError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	renamed, err := devices.RenameDevice(input.ID, input.Name)
	switch {
	case errors.Is(err, auth.ErrInvalidDeviceName):
		adminError(w, http.StatusBadRequest, "BAD_REQUEST")
	case err != nil:
		log.Printf("rename device: %v", err)
		adminError(w, http.StatusInternalServerError, "RENAME_FAILED")
	case !renamed:
		adminError(w, http.StatusNotFound, "NO_SUCH_DEVICE")
	default:
		writeJSON(w, struct {
			OK bool `json:"ok"`
		}{true})
	}
}

func adminError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{false, code})
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
