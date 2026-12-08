package main

import (
	"errors"
	"net"
	"os"
	"testing"

	"ccdr/internal/config"
)

func TestRestartRestoresAssignedPorts(t *testing.T) {
	cfg := config.Config{Home: t.TempDir(), AppAddr: "127.0.0.1:0", AdminAddr: "127.0.0.1:0"}
	app, admin := &net.TCPAddr{Port: 12345}, &net.TCPAddr{Port: 23456}
	restarted := false
	err := restartServer(&cfg, app, admin, func() error {
		restarted = true
		next := cfg
		if err := restoreRestartPorts(&next); err != nil {
			return err
		}
		if next.AppAddr != "127.0.0.1:12345" || next.AdminAddr != "127.0.0.1:23456" {
			t.Fatalf("restored addresses: %s, %s", next.AppAddr, next.AdminAddr)
		}
		if _, err := os.Stat(restartPortsPath(cfg.Home)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("one-use restart ports remained: %v", err)
		}
		return nil
	})
	if err != nil || !restarted {
		t.Fatalf("restart = %v, error = %v", restarted, err)
	}
}

func TestRestartCleansUpAfterExecFailure(t *testing.T) {
	cfg := config.Config{Home: t.TempDir(), AppAddr: "127.0.0.1:8790", AdminAddr: "127.0.0.1:0"}
	want := errors.New("exec failed")
	err := restartServer(&cfg, &net.TCPAddr{Port: 8790}, &net.TCPAddr{Port: 23456}, func() error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("restart error = %v", err)
	}
	if _, err := os.Stat(restartPortsPath(cfg.Home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restart ports remained after failure: %v", err)
	}
}
