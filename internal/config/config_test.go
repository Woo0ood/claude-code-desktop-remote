package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func readSettings(t *testing.T, home string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSaveCDPPortCreatesFile(t *testing.T) {
	home := t.TempDir()
	if err := SaveCDPPort(home, 6665); err != nil {
		t.Fatal(err)
	}
	got := readSettings(t, home)
	if len(got) != 1 || got["cdpPort"] != float64(6665) {
		t.Fatalf("settings = %v", got)
	}
}

func TestSaveCDPPortKeepsOtherKeys(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "settings.json"),
		[]byte(`{"remote":{"publicUrl":"https://x"},"cdpPort":9229}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveCDPPort(home, 7000); err != nil {
		t.Fatal(err)
	}
	got := readSettings(t, home)
	remote, _ := got["remote"].(map[string]any)
	if remote["publicUrl"] != "https://x" || got["cdpPort"] != float64(7000) {
		t.Fatalf("settings = %v", got)
	}
}

func TestSaveCDPPortRejectsInvalid(t *testing.T) {
	home := t.TempDir()
	if err := SaveCDPPort(home, 0); err == nil {
		t.Fatal("expected error for port 0")
	}
	if _, err := os.Stat(filepath.Join(home, "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("settings.json written for invalid port: %v", err)
	}
}

func TestLoadDefaultCDPPort(t *testing.T) {
	t.Setenv("CCDR_HOME", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CDPPort != DefaultCDPPort || DefaultCDPPort != 6665 {
		t.Fatalf("CDPPort = %d, default %d", cfg.CDPPort, DefaultCDPPort)
	}
}

func TestValidCDPPort(t *testing.T) {
	for port, want := range map[int]bool{0: false, 1: true, 6665: true, 65535: true, 65536: false, -1: false} {
		if ValidCDPPort(port) != want {
			t.Errorf("ValidCDPPort(%d) = %v", port, !want)
		}
	}
}

func TestSaveSettingsPatchesTopLevel(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "settings.json"),
		[]byte(`{"remote":{"publicUrl":"https://x"},"idleGateSeconds":120,"cdpPort":6665}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := SaveSettings(home, map[string]any{
		"idleGateSeconds": 30,
		"newSession":      NewSessionDefaults{Model: "Opus", Effort: "high", Instructions: "中文"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := readSettings(t, home)
	remote, _ := got["remote"].(map[string]any)
	ns, _ := got["newSession"].(map[string]any)
	if remote["publicUrl"] != "https://x" || got["cdpPort"] != float64(6665) || got["idleGateSeconds"] != float64(30) ||
		ns["model"] != "Opus" || ns["effort"] != "high" || ns["instructions"] != "中文" {
		t.Fatalf("settings = %v", got)
	}
}

func TestRuntimeRoundTrip(t *testing.T) {
	rt := NewRuntime(&Config{IdleGateSeconds: 120, NewSession: NewSessionDefaults{Effort: "low"}})
	if rt.IdleGateSeconds() != 120 || rt.NewSession().Effort != "low" {
		t.Fatalf("initial %d %+v", rt.IdleGateSeconds(), rt.NewSession())
	}
	rt.SetIdleGateSeconds(5)
	rt.SetNewSession(NewSessionDefaults{Model: "m"})
	if rt.IdleGateSeconds() != 5 || rt.NewSession() != (NewSessionDefaults{Model: "m"}) {
		t.Fatalf("after set %d %+v", rt.IdleGateSeconds(), rt.NewSession())
	}
}

func TestNormalizePublicURL(t *testing.T) {
	good := map[string]string{
		"":                               "",
		"  ":                             "",
		"https://CCDR.Example.com":       "https://ccdr.example.com",
		"https://ccdr.example.com/":      "https://ccdr.example.com",
		"http://192.168.1.20:8790":       "http://192.168.1.20:8790",
		"https://ccdr.example.com:8443/": "https://ccdr.example.com:8443",
	}
	for in, want := range good {
		got, err := NormalizePublicURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizePublicURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ccdr.example.com", "ftp://x.com", "https://", "https://user:secret@example.com", "https://x.com/app", "https://x.com/?a=1", "https://x.com/#f", "https://x .com"} {
		if _, err := NormalizePublicURL(bad); err == nil {
			t.Errorf("NormalizePublicURL(%q) accepted", bad)
		}
	}
}

func TestSavePublicURLKeepsOtherRemoteKeys(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "settings.json"),
		[]byte(`{"remote":{"publicUrl":"https://old.example","note":"keep"},"cdpPort":6665}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SavePublicURL(home, "https://new.example"); err != nil {
		t.Fatal(err)
	}
	got := readSettings(t, home)
	remote, _ := got["remote"].(map[string]any)
	if remote["publicUrl"] != "https://new.example" || remote["note"] != "keep" || got["cdpPort"] != float64(6665) {
		t.Fatalf("settings = %v", got)
	}
	cfg, err := func() (*Config, error) { t.Setenv("CCDR_HOME", home); return Load() }()
	if err != nil || cfg.PublicURL != "https://new.example" {
		t.Fatalf("reload: %v %q", err, cfg.PublicURL)
	}
}

func TestPushSubjectFollowsPublicURLUnlessSet(t *testing.T) {
	if got := PushSubjectFor("", "https://a.example"); got != "https://a.example" {
		t.Fatalf("derived = %q", got)
	}
	if got := PushSubjectFor("", "http://192.168.1.2:8790"); got != "" {
		t.Fatalf("http derived = %q", got)
	}
	if got := PushSubjectFor("mailto:me@example.com", "https://a.example"); got != "mailto:me@example.com" {
		t.Fatalf("explicit = %q", got)
	}
}

func TestRuntimePublicURL(t *testing.T) {
	rt := NewRuntime(&Config{PublicURL: "https://a.example"})
	rt.SetPublicURL("https://b.example")
	if rt.PublicURL() != "https://b.example" {
		t.Fatal(rt.PublicURL())
	}
}

func TestLoadBackendSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CCDR_HOME", dir)
	cfg, err := Load()
	if err != nil || cfg.Backend != defaultBackend(runtime.GOOS) || cfg.BackendLock != "" || cfg.CLI != (CLISettings{Command: "claude", IdleMinutes: 30, AutoContinue: true}) {
		t.Fatalf("default backend config = %+v, %v", cfg, err)
	}
	if err := SaveSettings(dir, map[string]any{"backend": "cli", "cli": map[string]any{"idleMinutes": 12, "importSdkSessions": true}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CCDR_CLAUDE_COMMAND", "/tmp/fake-claude")
	cfg, err = Load()
	if err != nil || cfg.Backend != BackendCLI || !cfg.CLICommandLocked || cfg.CLI != (CLISettings{Command: "/tmp/fake-claude", IdleMinutes: 12, ImportSDKSessions: true, AutoContinue: true}) {
		t.Fatalf("CLI config = %+v, %v", cfg, err)
	}
	t.Setenv("CCDR_BACKEND", "cli")
	cfg, err = Load()
	if err != nil || cfg.Backend != BackendCLI || cfg.BackendLock != "CCDR_BACKEND" {
		t.Fatalf("env backend config = %+v, %v", cfg, err)
	}
	t.Setenv("CCDR_BACKEND", "bad")
	if _, err := Load(); err == nil {
		t.Fatal("accepted an unknown backend")
	}
	backend := BackendDesktop
	cfg, err = LoadWithBackend(&backend)
	if err != nil || cfg.Backend != BackendDesktop || cfg.BackendLock != "--backend" {
		t.Fatalf("overridden config = %+v, %v", cfg, err)
	}
}

func TestBackendPlatformDefaults(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "freebsd", "windows"} {
		want := BackendCLI
		if goos == "darwin" || goos == "windows" {
			want = BackendDesktop
		}
		if got := defaultBackend(goos); got != want || DesktopSupported(goos) != (want == BackendDesktop) {
			t.Errorf("%s: backend = %q, Desktop supported = %v", goos, got, DesktopSupported(goos))
		}
	}
}
