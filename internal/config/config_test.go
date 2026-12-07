package config

import (
	"encoding/json"
	"os"
	"path/filepath"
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
