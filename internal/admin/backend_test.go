package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/store"
)

func TestBackendSwitch(t *testing.T) {
	for _, target := range []string{config.BackendCLI, config.BackendDesktop} {
		t.Run(target, func(t *testing.T) {
			home := t.TempDir()
			active := config.BackendDesktop
			if target == config.BackendDesktop {
				active = config.BackendCLI
			}
			if err := config.SaveSettings(home, map[string]any{"backend": active, "cdpPort": 7000, "unknown": "keep"}); err != nil {
				t.Fatal(err)
			}
			var restarts int
			var probed string
			c := &BackendControl{
				Home: home, GOOS: "darwin",
				CLI: func() config.CLISettings { return config.CLISettings{Command: "fake-claude"} },
				ProbeCLI: func(ctx context.Context, cmd string) (string, error) {
					probed = cmd
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 2*time.Second {
						t.Error("missing short CLI probe timeout")
					}
					return "2.1.0", nil
				},
				Restart: func() {
					restarts++
					var saved map[string]any
					if err := store.ReadJSON(filepath.Join(home, "settings.json"), &saved); err != nil {
						t.Fatal(err)
					}
					if saved["backend"] != target || saved["cdpPort"] != float64(7000) || saved["unknown"] != "keep" {
						t.Errorf("settings at restart = %v", saved)
					}
				},
			}
			ta := testAdmin{h: New(testAdminAddr, nil, nil, nil, nil, Deps{
				Backend: active, Connection: c, CDP: CDPControl{Reader: &fakeCDP{port: 7000}},
			})}
			body := `{"backend":"` + target + `"}`
			req := httptest.NewRequest(http.MethodPost, "http://"+testAdminAddr+"/api/admin/backend", strings.NewReader(body))
			req.Header.Set("Origin", "http://other.example")
			req.Header.Set("X-CCDR-CSRF", csrfToken(t, ta.h))
			rec := httptest.NewRecorder()
			ta.h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("cross-origin switch: %d %s", rec.Code, rec.Body)
			}
			if response := ta.post(t, "/api/admin/backend", body, false); response.Code != http.StatusForbidden {
				t.Fatalf("without CSRF: %d %s", response.Code, response.Body)
			}
			if response := ta.post(t, "/api/admin/backend", `{"backend":"`+active+`"}`, true); response.Code != http.StatusOK || restarts != 0 {
				t.Fatalf("unchanged backend: %d %s, restarts %d", response.Code, response.Body, restarts)
			}
			if response := ta.post(t, "/api/admin/backend", body, true); response.Code != http.StatusOK || response.Body.String() != "{\"ok\":true,\"restarting\":true}\n" {
				t.Fatalf("switch: %d %s", response.Code, response.Body)
			}
			if response := ta.post(t, "/api/admin/backend", body, true); response.Code != http.StatusConflict {
				t.Fatalf("second switch: %d %s", response.Code, response.Body)
			}
			if restarts != 1 || (target == config.BackendCLI && probed != "fake-claude") || (target == config.BackendDesktop && probed != "") {
				t.Fatalf("restarts = %d, CLI probed = %q", restarts, probed)
			}
		})
	}
}

func TestBackendSwitchRefusal(t *testing.T) {
	for _, test := range []struct {
		name, active, goos, lock, body, code string
		status                               int
	}{
		{"unknown", "desktop", "darwin", "", `{"backend":"other"}`, "INVALID_BACKEND", 400},
		{"trailing JSON", "desktop", "darwin", "", `{"backend":"cli"}{}`, "INVALID_BACKEND", 400},
		{"flag", "desktop", "darwin", "--backend", `{"backend":"cli"}`, "BACKEND_LOCKED", 409},
		{"env", "cli", "darwin", "CCDR_BACKEND", `{"backend":"desktop"}`, "BACKEND_LOCKED", 409},
		{"linux", "cli", "linux", "", `{"backend":"desktop"}`, "BACKEND_REQUIRES_MACOS", 400},
		{"non-darwin", "cli", "freebsd", "", `{"backend":"desktop"}`, "BACKEND_REQUIRES_MACOS", 400},
		{"debugger down", "cli", "darwin", "", `{"backend":"desktop"}`, "BACKEND_DESKTOP_UNAVAILABLE", 409},
		{"cli down", "desktop", "darwin", "", `{"backend":"cli"}`, "BACKEND_CLI_UNAVAILABLE", 409},
		{"write failed", "desktop", "darwin", "", `{"backend":"cli"}`, "BACKEND_NOT_SAVED", 500},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			if test.name == "write failed" {
				home = filepath.Join(home, "file")
				if err := os.WriteFile(home, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ta := testAdmin{h: New(testAdminAddr, nil, nil, nil, nil, Deps{
				Backend: test.active,
				CDP:     CDPControl{Reader: &fakeCDP{port: 6665, err: errors.New("no debugger")}},
				Connection: &BackendControl{
					Home: home, GOOS: test.goos, Lock: test.lock,
					CLI: func() config.CLISettings { return config.CLISettings{Command: "fake-claude"} },
					ProbeCLI: func(context.Context, string) (string, error) {
						if test.code == "BACKEND_NOT_SAVED" {
							return "2.1.0", nil
						}
						if test.code != "BACKEND_CLI_UNAVAILABLE" {
							t.Error("ran CLI probe before validating the request")
						}
						return "", errors.New("no executable")
					},
					Restart: func() { t.Error("restarted after refusing the switch") },
				},
			})}
			rec := ta.post(t, "/api/admin/backend", test.body, true)
			if rec.Code != test.status || rec.Body.String() != "{\"ok\":false,\"error\":\""+test.code+"\"}\n" {
				t.Fatalf("response = %d %s", rec.Code, rec.Body)
			}
			if _, err := os.Stat(filepath.Join(home, "settings.json")); err == nil {
				t.Fatal("settings changed after refusal")
			}
		})
	}
}

func TestBackendAndOverviewStatus(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			ta := testAdmin{h: New(testAdminAddr, nil, nil, nil, nil, Deps{
				Backend: config.BackendCLI,
				CDP:     CDPControl{Reader: &fakeCDP{port: 7000}},
				Connection: &BackendControl{
					GOOS: goos, Lock: "CCDR_BACKEND",
					CLI:      func() config.CLISettings { return config.CLISettings{Command: "/tmp/fake-claude"} },
					ProbeCLI: func(context.Context, string) (string, error) { return "2.1.0 (Claude Code)\n", nil },
				},
			})}
			var status backendStatus
			ta.get(t, "/api/admin/backend", &status)
			if !status.OK || status.Active != config.BackendCLI || status.Lock != "CCDR_BACKEND" ||
				!status.CLI.Connected || status.CLI.Version != "2.1.0" || status.DesktopSupported != (goos == "darwin") {
				t.Fatalf("backend status = %+v", status)
			}
			if goos == "darwin" && (status.Desktop == nil || !status.Desktop.Connected || status.Desktop.Port != 7000) {
				t.Fatalf("desktop status = %+v", status.Desktop)
			}
			if goos == "linux" && status.Desktop != nil {
				t.Fatalf("desktop status = %+v", status.Desktop)
			}
			var overview overview
			ta.get(t, "/api/admin/overview", &overview)
			if overview.Backend != status.Active || !overview.Claude.Connected ||
				overview.Claude.Version != "2.1.0" || overview.Claude.Command != "/tmp/fake-claude" {
				t.Fatalf("CLI overview = %+v", overview)
			}
		})
	}
}

func TestSaveCLISettings(t *testing.T) {
	cfg := &config.Config{Home: t.TempDir(), CLI: config.CLISettings{Command: "original", IdleMinutes: 30}}
	initial := map[string]any{"backend": "cli", "cli": map[string]any{"future": true, "command": "original"}}
	if err := config.SaveSettings(cfg.Home, initial); err != nil {
		t.Fatal(err)
	}
	rt := config.NewRuntime(cfg)
	probes := 0
	settings := NewSettingsStore(cfg, rt, &fakeNotifications{}, nil, func() []string { return nil }, nil,
		func(_ context.Context, command string) (string, error) {
			probes++
			if command == "/tmp/fake claude" {
				return "2.1.0", nil
			}
			return "", errors.New("no executable")
		})
	ta := testAdmin{h: New(testAdminAddr, nil, nil, nil, nil, Deps{Settings: settings})}
	for _, test := range []struct {
		body string
		code int
	}{
		{`{"cli":{"idleMinutes":0}}`, 400}, {`{"cli":{"idleMinutes":1441}}`, 400},
		{`{"cli":{"command":"missing","idleMinutes":1}}`, 400},
	} {
		if rec := ta.post(t, "/api/admin/settings", test.body, true); rec.Code != test.code {
			t.Fatalf("settings: %d %s", rec.Code, rec.Body)
		}
	}
	if rt.CLI() != cfg.CLI || probes != 1 {
		t.Fatalf("invalid save changed settings: %+v, %d probes", rt.CLI(), probes)
	}
	if rec := ta.post(t, "/api/admin/settings", `{"cli":{"command":" /tmp/fake claude "}}`, true); rec.Code != 200 {
		t.Fatalf("command: %d %s", rec.Code, rec.Body)
	}
	if rec := ta.post(t, "/api/admin/settings", `{"cli":{"idleMinutes":1440}}`, true); rec.Code != 200 {
		t.Fatalf("idle: %d %s", rec.Code, rec.Body)
	}
	want := config.CLISettings{Command: "/tmp/fake claude", IdleMinutes: 1440}
	if rt.CLI() != want || probes != 2 {
		t.Fatalf("CLI = %+v, probes = %d", rt.CLI(), probes)
	}
	var saved struct {
		Backend string
		CLI     struct {
			config.CLISettings
			Future bool
		}
	}
	if err := store.ReadJSON(filepath.Join(cfg.Home, "settings.json"), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Backend != "cli" || saved.CLI.CLISettings != want || !saved.CLI.Future {
		t.Fatalf("saved = %+v", saved)
	}
}

func TestSaveCLICommandLocked(t *testing.T) {
	cfg := &config.Config{Home: t.TempDir(), CLICommandLocked: true, CLI: config.CLISettings{Command: "environment-claude", IdleMinutes: 30}}
	rt := config.NewRuntime(cfg)
	settings := NewSettingsStore(cfg, rt, &fakeNotifications{}, nil, func() []string { return nil }, nil, nil)
	ta := testAdmin{h: New(testAdminAddr, nil, nil, nil, nil, Deps{Settings: settings})}
	var before Settings
	ta.get(t, "/api/admin/settings", &before)
	if !before.CLICommandLocked || before.CLI.Command != cfg.CLI.Command {
		t.Fatalf("CLI settings = %+v", before)
	}
	if rec := ta.post(t, "/api/admin/settings", `{"cli":{"command":"fake-claude"}}`, true); rec.Code != 409 {
		t.Fatalf("locked command: %d %s", rec.Code, rec.Body)
	}
	if rec := ta.post(t, "/api/admin/settings", `{"cli":{"idleMinutes":1}}`, true); rec.Code != 200 {
		t.Fatalf("idle setting with locked command: %d %s", rec.Code, rec.Body)
	}
	if got := rt.CLI(); got.Command != cfg.CLI.Command || got.IdleMinutes != 1 {
		t.Fatalf("CLI = %+v", got)
	}
}
