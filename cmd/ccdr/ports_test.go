package main

import (
	"testing"

	"ccdr/internal/config"
)

func TestApplyPortsReplacesOnlyThePort(t *testing.T) {
	cfg := &config.Config{AppAddr: "192.168.1.20:8790", AdminAddr: "127.0.0.1:8791"}
	if err := applyPorts(cfg, 9790, 9791); err != nil {
		t.Fatal(err)
	}
	if cfg.AppAddr != "192.168.1.20:9790" || cfg.AdminAddr != "127.0.0.1:9791" {
		t.Fatalf("addrs = %s %s", cfg.AppAddr, cfg.AdminAddr)
	}
}

func TestApplyPortsKeepsUnsetPorts(t *testing.T) {
	cfg := &config.Config{AppAddr: "127.0.0.1:8790", AdminAddr: "127.0.0.1:8791"}
	if err := applyPorts(cfg, 0, 9791); err != nil {
		t.Fatal(err)
	}
	if cfg.AppAddr != "127.0.0.1:8790" || cfg.AdminAddr != "127.0.0.1:9791" {
		t.Fatalf("addrs = %s %s", cfg.AppAddr, cfg.AdminAddr)
	}
}

func TestApplyPortsRejectsOutOfRange(t *testing.T) {
	for _, ports := range [][2]int{{-1, 0}, {65536, 0}, {0, 70000}} {
		cfg := &config.Config{AppAddr: "127.0.0.1:8790", AdminAddr: "127.0.0.1:8791"}
		if err := applyPorts(cfg, ports[0], ports[1]); err == nil {
			t.Errorf("ports %v accepted", ports)
		}
	}
}

func TestApplyPortsSameForBothFails(t *testing.T) {
	cfg := &config.Config{AppAddr: "127.0.0.1:8790", AdminAddr: "127.0.0.1:8791"}
	if err := applyPorts(cfg, 9000, 9000); err == nil {
		t.Fatal("same port for client and control page accepted")
	}
}
