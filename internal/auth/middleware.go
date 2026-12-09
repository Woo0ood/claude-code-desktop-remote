package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const CookieName = "ccdr_device"

type deviceContextKey struct{}

// WithDevice records the authenticated device on a request context.
func WithDevice(ctx context.Context, device Device) context.Context {
	return context.WithValue(ctx, deviceContextKey{}, device)
}

func DeviceFromContext(ctx context.Context) (Device, bool) {
	device, ok := ctx.Value(deviceContextKey{}).(Device)
	return device, ok
}

func (d *Devices) Require(proxies TrustedProxies, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, cookie := range r.CookiesNamed(CookieName) {
			value := cookie.Value
			if device, ok, renew := d.verify(value, true); ok {
				if renew {
					setDeviceCookie(w, value, proxies.secure(r))
				}
				next.ServeHTTP(w, r.WithContext(WithDevice(r.Context(), device)))
				return
			}
		}

		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}{Error: "unauthorized"})
			return
		}
		renderPage(w, r, http.StatusUnauthorized, "unpaired", pageData{Name: guessName(r.UserAgent()), PasswordOn: d.passwordPairing()})
	})
}

func setDeviceCookie(w http.ResponseWriter, value string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   int(deviceIdleLimit / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

func (d *Devices) passwordPairing() bool {
	if on := d.passwordOn.Load(); on != nil {
		return (*on)()
	}
	return false
}
