package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ccdr/internal/desktop"
)

type fakeCDP struct {
	port  int
	err   error
	saved []int
}

func (f *fakeCDP) Port() int        { return f.port }
func (f *fakeCDP) SetPort(port int) { f.port = port }
func (f *fakeCDP) Check(context.Context) (desktop.Health, error) {
	if f.err != nil {
		return desktop.Health{}, f.err
	}
	return desktop.Health{Version: "1.2.3"}, nil
}

const testAdminAddr = "127.0.0.1:8791"

func newCDPHandler(f *fakeCDP) http.Handler {
	return New(testAdminAddr, nil, nil, nil, nil, Deps{CDP: CDPControl{Reader: f, Save: func(port int) error {
		f.saved = append(f.saved, port)
		return nil
	}}})
}

func csrfToken(t *testing.T, h http.Handler) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://"+testAdminAddr+"/api/admin/csrf", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct{ Token string }
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil || out.Token == "" {
		t.Fatalf("csrf: %v %q", err, rec.Body.String())
	}
	return out.Token
}

func postCDP(h http.Handler, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://"+testAdminAddr+"/api/admin/cdp", strings.NewReader(body))
	req.Header.Set("Origin", "http://"+testAdminAddr)
	if token != "" {
		req.Header.Set("X-CCDR-CSRF", token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeStatus(t *testing.T, rec *httptest.ResponseRecorder) cdpStatus {
	t.Helper()
	var out cdpStatus
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCDPStatusConnected(t *testing.T) {
	h := newCDPHandler(&fakeCDP{port: 6665})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+testAdminAddr+"/api/admin/cdp", nil))
	got := decodeStatus(t, rec)
	if rec.Code != 200 || !got.OK || got.Port != 6665 || !got.Connected || got.Version != "1.2.3" || got.Error != "" {
		t.Fatalf("status %d %+v", rec.Code, got)
	}
}

func TestCDPStatusError(t *testing.T) {
	h := newCDPHandler(&fakeCDP{port: 6665, err: errors.New("connection refused")})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+testAdminAddr+"/api/admin/cdp", nil))
	got := decodeStatus(t, rec)
	if got.Connected || !strings.Contains(got.Error, "connection refused") {
		t.Fatalf("%+v", got)
	}
}

func TestCDPSave(t *testing.T) {
	f := &fakeCDP{port: 6665}
	h := newCDPHandler(f)
	rec := postCDP(h, csrfToken(t, h), `{"port":7000}`)
	got := decodeStatus(t, rec)
	if rec.Code != 200 || got.Port != 7000 || f.port != 7000 || len(f.saved) != 1 || f.saved[0] != 7000 {
		t.Fatalf("status %d %+v saved %v", rec.Code, got, f.saved)
	}
}

func TestCDPSaveRejectsInvalidPort(t *testing.T) {
	for _, body := range []string{`{"port":0}`, `{"port":65536}`, `{"port":"6665"}`, `{"port":6665,"x":1}`, `{}`} {
		f := &fakeCDP{port: 6665}
		h := newCDPHandler(f)
		rec := postCDP(h, csrfToken(t, h), body)
		if rec.Code != http.StatusBadRequest || len(f.saved) != 0 || f.port != 6665 {
			t.Errorf("%s: status %d saved %v port %d", body, rec.Code, f.saved, f.port)
		}
	}
}

func TestCDPSaveNeedsCSRF(t *testing.T) {
	f := &fakeCDP{port: 6665}
	rec := postCDP(newCDPHandler(f), "", `{"port":7000}`)
	if rec.Code != http.StatusForbidden || len(f.saved) != 0 {
		t.Fatalf("status %d saved %v", rec.Code, f.saved)
	}
}
