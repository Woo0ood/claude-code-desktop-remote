package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/config"
	"ccdr/internal/httpapi"
	"ccdr/internal/logbuf"
)

type fakeSettings struct {
	cur   Settings
	saves []SettingsPatch
}

func (f *fakeSettings) Get() Settings { return f.cur }
func (f *fakeSettings) Save(_ context.Context, p SettingsPatch) (Settings, error) {
	if p.IdleGateSeconds != nil && *p.IdleGateSeconds < 0 {
		return f.cur, ErrInvalidSettings
	}
	f.saves = append(f.saves, p)
	if p.IdleGateSeconds != nil {
		f.cur.IdleGateSeconds = *p.IdleGateSeconds
	}
	return f.cur, nil
}

type testAdmin struct {
	h        http.Handler
	devices  *auth.Devices
	deviceID string
	settings *fakeSettings
	pushed   []string
	logQuery [2]string
}

func newTestAdmin(t *testing.T, cdp *fakeCDP) *testAdmin {
	t.Helper()
	devices, err := auth.OpenDevices(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := devices.Create("Phone", "code", "192.168.1.5")
	if err != nil {
		t.Fatal(err)
	}
	ta := &testAdmin{devices: devices, deviceID: device.ID, settings: &fakeSettings{cur: Settings{IdleGateSeconds: 120}}}
	ta.h = New(testAdminAddr, nil, devices, nil, nil, Deps{
		CDP:          CDPControl{Reader: cdp, Save: func(int) error { return nil }},
		Version:      "v1.2",
		Started:      time.Now().Add(-90 * time.Second),
		PhoneAddr:    "127.0.0.1:8790",
		PublicURL:    func() string { return "https://remote.example" },
		KnownVersion: func(v string) bool { return v == "1.2.3" },
		Folders: func(context.Context) ([]httpapi.FolderSummary, int, int, error) {
			return []httpapi.FolderSummary{{Name: "proj", Count: 2, Running: 1, Awaiting: 1}}, 3, 1, nil
		},
		PushCount: func(id string) int { return map[string]int{device.ID: 2}[id] },
		TestPush: func(_ context.Context, id string) (int, error) {
			ta.pushed = append(ta.pushed, id)
			return 1, nil
		},
		Settings: ta.settings,
		Logs: func(level, q string) []logbuf.Line {
			ta.logQuery = [2]string{level, q}
			return []logbuf.Line{{Level: "info", Text: "hello"}}
		},
	})
	return ta
}

func (ta *testAdmin) get(t *testing.T, path string, out any) int {
	t.Helper()
	rec := httptest.NewRecorder()
	ta.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+testAdminAddr+path, nil))
	if out != nil {
		if err := json.NewDecoder(rec.Body).Decode(out); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return rec.Code
}

func (ta *testAdmin) post(t *testing.T, path, body string, csrf bool) *httptest.ResponseRecorder {
	t.Helper()
	token := ""
	if csrf {
		token = csrfToken(t, ta.h)
	}
	req := httptest.NewRequest(http.MethodPost, "http://"+testAdminAddr+path, strings.NewReader(body))
	req.Header.Set("Origin", "http://"+testAdminAddr)
	if token != "" {
		req.Header.Set("X-CCDR-CSRF", token)
	}
	rec := httptest.NewRecorder()
	ta.h.ServeHTTP(rec, req)
	return rec
}

func TestOverview(t *testing.T) {
	ta := newTestAdmin(t, &fakeCDP{port: 6665})
	var got overview
	if code := ta.get(t, "/api/admin/overview", &got); code != 200 {
		t.Fatalf("status %d", code)
	}
	if got.Version != "v1.2" || got.UptimeSeconds < 90 || got.PhoneAddr != "127.0.0.1:8790" || got.PublicURL != "https://remote.example" {
		t.Fatalf("service fields %+v", got)
	}
	if !got.Claude.Connected || got.Claude.Version != "1.2.3" || !got.Claude.Known || got.Claude.Port != 6665 {
		t.Fatalf("claude %+v", got.Claude)
	}
	if got.Devices.Total != 1 || got.Sessions.Running != 3 || got.Sessions.Awaiting != 1 {
		t.Fatalf("counts %+v %+v", got.Devices, got.Sessions)
	}
}

func TestOverviewDisconnected(t *testing.T) {
	ta := newTestAdmin(t, &fakeCDP{port: 6665, err: errors.New("connection refused")})
	var got overview
	ta.get(t, "/api/admin/overview", &got)
	if got.Claude.Connected || got.Claude.Known || !strings.Contains(got.Claude.Error, "refused") {
		t.Fatalf("claude %+v", got.Claude)
	}
}

func TestSessionsList(t *testing.T) {
	ta := newTestAdmin(t, &fakeCDP{port: 6665})
	var got struct {
		Folders  []httpapi.FolderSummary
		Running  int
		Awaiting int
	}
	ta.get(t, "/api/admin/sessions", &got)
	if len(got.Folders) != 1 || got.Folders[0].Name != "proj" || got.Running != 3 || got.Awaiting != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestDevicesIncludeSourceAndPush(t *testing.T) {
	ta := newTestAdmin(t, &fakeCDP{port: 6665})
	var got struct{ Devices []adminDevice }
	ta.get(t, "/api/admin/devices", &got)
	if len(got.Devices) != 1 || got.Devices[0].From != "192.168.1.5" || got.Devices[0].Push != 2 {
		t.Fatalf("%+v", got.Devices)
	}
}

func TestTestPush(t *testing.T) {
	ta := newTestAdmin(t, &fakeCDP{port: 6665})
	rec := ta.post(t, "/api/admin/devices/test-push", `{"id":"`+ta.deviceID+`"}`, true)
	if rec.Code != 200 || len(ta.pushed) != 1 || ta.pushed[0] != ta.deviceID {
		t.Fatalf("status %d pushed %v", rec.Code, ta.pushed)
	}
	if rec := ta.post(t, "/api/admin/devices/test-push", `{"id":"nope"}`, true); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown device status %d", rec.Code)
	}
	if rec := ta.post(t, "/api/admin/devices/test-push", `{"id":"`+ta.deviceID+`"}`, false); rec.Code != http.StatusForbidden {
		t.Fatalf("no csrf status %d", rec.Code)
	}
}

func TestSettingsGetAndPartialSave(t *testing.T) {
	ta := newTestAdmin(t, &fakeCDP{port: 6665})
	var got Settings
	ta.get(t, "/api/admin/settings", &got)
	if got.IdleGateSeconds != 120 {
		t.Fatalf("%+v", got)
	}
	rec := ta.post(t, "/api/admin/settings", `{"idleGateSeconds":30}`, true)
	if rec.Code != 200 || len(ta.settings.saves) != 1 {
		t.Fatalf("status %d saves %d", rec.Code, len(ta.settings.saves))
	}
	p := ta.settings.saves[0]
	if p.IdleGateSeconds == nil || *p.IdleGateSeconds != 30 || p.NewSession != nil || p.Notifications != nil {
		t.Fatalf("patch %+v", p)
	}
	if rec := ta.post(t, "/api/admin/settings", `{"idleGateSeconds":-1}`, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status %d", rec.Code)
	}
	if rec := ta.post(t, "/api/admin/settings", `{"nope":1}`, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status %d", rec.Code)
	}
	if rec := ta.post(t, "/api/admin/settings", `{"idleGateSeconds":30}`, false); rec.Code != http.StatusForbidden {
		t.Fatalf("no csrf status %d", rec.Code)
	}
}

func TestLogsPassFilters(t *testing.T) {
	ta := newTestAdmin(t, &fakeCDP{port: 6665})
	var got struct{ Lines []logbuf.Line }
	ta.get(t, "/api/admin/logs?level=error&q=dial", &got)
	if ta.logQuery != [2]string{"error", "dial"} || len(got.Lines) != 1 || got.Lines[0].Text != "hello" {
		t.Fatalf("query %v lines %+v", ta.logQuery, got.Lines)
	}
}

// settingsStore checks validation against the real store.
func TestSettingsStoreValidates(t *testing.T) {
	home := t.TempDir()
	rt := config.NewRuntime(&config.Config{IdleGateSeconds: 120})
	push := &fakeNotifications{}
	var applied []string
	store := NewSettingsStore(&config.Config{Home: home}, rt, push, func(m string) bool { return m == "Opus" }, func() []string { return []string{"Opus"} },
		func(u string) { applied = append(applied, u) }, nil, nil)
	bad := []SettingsPatch{
		{IdleGateSeconds: ptr(-1)}, {IdleGateSeconds: ptr(3601)},
		{NewSession: &config.NewSessionDefaults{Effort: "huge"}},
		{NewSession: &config.NewSessionDefaults{Model: "Nope"}},
		{NewSession: &config.NewSessionDefaults{Instructions: strings.Repeat("字", 2001)}},
		{PublicURL: strp("ccdr.example.com")}, {PublicURL: strp("https://ccdr.example.com/app")},
	}
	for _, p := range bad {
		if _, err := store.Save(t.Context(), p); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("patch %+v: err %v", p, err)
		}
	}
	if rt.IdleGateSeconds() != 120 {
		t.Fatal("runtime changed by an invalid save")
	}
	on := true
	got, err := store.Save(t.Context(), SettingsPatch{
		IdleGateSeconds: ptr(30),
		NewSession:      &config.NewSessionDefaults{Model: "Opus", Effort: "xhigh", Instructions: "中文"},
		Notifications:   &NotificationPatch{Done: &on},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rt.IdleGateSeconds() != 30 || rt.NewSession().Effort != "xhigh" || !push.cur.Done || got.IdleGateSeconds != 30 || len(got.Models) != 1 {
		t.Fatalf("rt %d %+v push %+v got %+v", rt.IdleGateSeconds(), rt.NewSession(), push.cur, got)
	}
	if len(applied) != 0 {
		t.Fatalf("public URL applied by an unrelated save: %v", applied)
	}
	got, err = store.Save(t.Context(), SettingsPatch{PublicURL: strp(" https://CCDR.example.com/ ")})
	if err != nil || got.PublicURL != "https://ccdr.example.com" || rt.PublicURL() != "https://ccdr.example.com" ||
		len(applied) != 1 || applied[0] != "https://ccdr.example.com" {
		t.Fatalf("save public URL: %v %+v applied %v", err, got, applied)
	}
	if cfg, err := func() (*config.Config, error) { t.Setenv("CCDR_HOME", home); return config.Load() }(); err != nil || cfg.PublicURL != "https://ccdr.example.com" {
		t.Fatalf("not persisted: %v %+v", err, cfg)
	}
}

type fakeNotifications struct{ cur httpapi.NotificationSettings }

func (f *fakeNotifications) NotificationSettings() httpapi.NotificationSettings { return f.cur }
func (f *fakeNotifications) UpdateNotifications(e, a, d *bool) (httpapi.NotificationSettings, error) {
	if e != nil {
		f.cur.Enabled = *e
	}
	if a != nil {
		f.cur.Awaiting = *a
	}
	if d != nil {
		f.cur.Done = *d
	}
	return f.cur, nil
}

func ptr(n int) *int { return &n }

func strp(s string) *string { return &s }
