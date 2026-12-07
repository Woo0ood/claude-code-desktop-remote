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
