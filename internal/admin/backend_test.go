package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ccdr/internal/clihost"
	"ccdr/internal/config"
	"ccdr/internal/store"
)

func TestMissingCLIStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("CLI mode is not supported on Windows; fixture is a POSIX shell script")
	}
	folder := t.TempDir()
	command := filepath.Join(folder, "fake-claude")
	if err := os.WriteFile(command, []byte("#!/bin/sh\nprintf '2.1.328 (Claude Code)\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", folder)
	control := &BackendControl{
		GOOS: "linux", ProbeCLI: clihost.ProbeVersion,
		CLI: func() config.CLISettings { return config.CLISettings{Command: command} },
	}
	handler := New(testAdminAddr, nil, nil, nil, nil, Deps{Backend: config.BackendCLI, Connection: control})
	for _, tc := range []struct {
		command, missing, version string
	}{
		{command, "", "2.1.328"},
		{filepath.Join(folder, "missing"), "path", ""},
		{"missing", "path-search", ""},
	} {
		command = tc.command
		for _, route := range []string{"backend", "overview"} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+testAdminAddr+"/api/admin/"+route, nil))
			var response struct{ CLI, Claude cliStatus }
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			status := response.CLI
			if route == "overview" {
				status = response.Claude
			}
			if rec.Code != http.StatusOK || status.Command != tc.command || status.Missing != tc.missing ||
				status.Version != tc.version || status.Connected != (tc.version != "") || strings.Contains(rec.Body.String(), "fork/exec") {
				t.Fatalf("%s: %d %s", route, rec.Code, rec.Body.String())
			}
		}
	}
}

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
		{"linux", "cli", "linux", "", `{"backend":"desktop"}`, "DESKTOP_BACKEND_UNSUPPORTED", 400},
		{"non-darwin", "cli", "freebsd", "", `{"backend":"desktop"}`, "DESKTOP_BACKEND_UNSUPPORTED", 400},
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
		}, nil, nil)
	ta := testAdmin{h: New(testAdminAddr, nil, nil, nil, nil, Deps{Settings: settings})}
	for _, test := range []struct {
		body string
		code int
	}{
		{`{"cli":{"idleMinutes":0}}`, 400}, {`{"cli":{"idleMinutes":1441}}`, 400},
		{`{"cli":{"command":"missing","idleMinutes":1}}`, 400}, {`{"cli":{"importSdkSessions":"true"}}`, 400},
		{`{"cli":{"autoContinue":"true"}}`, 400},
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
	if rec := ta.post(t, "/api/admin/settings", `{"cli":{"importSdkSessions":true,"autoContinue":true}}`, true); rec.Code != 200 {
		t.Fatalf("enable SDK imports: %d %s", rec.Code, rec.Body)
	}
	select {
	case <-rt.CLIImportChanges():
	default:
		t.Fatal("saving the import setting did not wake the worker")
	}
	want := config.CLISettings{Command: "/tmp/fake claude", IdleMinutes: 1440, ImportSDKSessions: true, AutoContinue: true}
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
	if rec := ta.post(t, "/api/admin/settings", `{"cli":{"importSdkSessions":false}}`, true); rec.Code != 200 {
		t.Fatalf("disable SDK imports: %d %s", rec.Code, rec.Body)
	}
	want.ImportSDKSessions = false
	if err := store.ReadJSON(config.SettingsPath(cfg.Home), &saved); err != nil || saved.CLI.CLISettings != want || rt.CLI() != want {
		t.Fatalf("disabled SDK imports: saved = %+v, runtime = %+v, err = %v", saved, rt.CLI(), err)
	}
}

func TestAdminSettingsPathUsesCCDRHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir uses USERPROFILE on Windows.
	for _, tc := range []struct{ dir, want string }{
		{filepath.Join(home, "custom"), filepath.Join("~", "custom", "settings.json")},
		{home + "-outside", filepath.Join(home+"-outside", "settings.json")},
	} {
		t.Setenv("CCDR_HOME", tc.dir)
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		settings := NewSettingsStore(cfg, config.NewRuntime(cfg), &fakeNotifications{}, nil, func() []string { return nil }, nil, nil, nil, nil)
		ta := testAdmin{h: New(testAdminAddr, nil, nil, nil, nil, Deps{Settings: settings})}
		var got Settings
		ta.get(t, "/api/admin/settings", &got)
		if got.SettingsPath != tc.want {
			t.Fatalf("settingsPath = %q, want %q", got.SettingsPath, tc.want)
		}
	}
}

func TestSaveCLICommandLocked(t *testing.T) {
	cfg := &config.Config{Home: t.TempDir(), CLICommandLocked: true, CLI: config.CLISettings{Command: "environment-claude", IdleMinutes: 30}}
	rt := config.NewRuntime(cfg)
	settings := NewSettingsStore(cfg, rt, &fakeNotifications{}, nil, func() []string { return nil }, nil, nil, nil, nil)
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
