package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/store"
)

type restartPorts struct {
	SavedAt time.Time
	App     int
	Admin   int
}

// Exec keeps the PID, so the new process image can read a one-use port receipt
// without changing argv, the environment, or settings.json.
func restartPortsPath(home string) string {
	return filepath.Join(home, fmt.Sprintf(".restart-ports-%d.json", os.Getpid()))
}

func restartServer(cfg *config.Config, app, admin *net.TCPAddr, restart func() error) error {
	receipt := restartPorts{SavedAt: time.Now()}
	if _, automatic := automaticPort(cfg.AppAddr); automatic {
		receipt.App = app.Port
	}
	if _, automatic := automaticPort(cfg.AdminAddr); automatic {
		receipt.Admin = admin.Port
	}
	if receipt.App != 0 || receipt.Admin != 0 {
		path := restartPortsPath(cfg.Home)
		if err := store.WriteJSON(path, receipt); err != nil {
			return fmt.Errorf("save bound ports for restart: %w", err)
		}
		defer os.Remove(path)
	}
	return restart()
}

func restoreRestartPorts(cfg *config.Config) error {
	appHost, autoApp := automaticPort(cfg.AppAddr)
	adminHost, autoAdmin := automaticPort(cfg.AdminAddr)
	if !autoApp && !autoAdmin {
		return nil
	}
	path := restartPortsPath(cfg.Home)
	var receipt restartPorts
	err := store.ReadJSON(path, &receipt)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read restart ports: %w", err)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove restart ports: %w", err)
	}
	age := time.Since(receipt.SavedAt)
	if age < 0 || age > time.Minute {
		return nil
	}
	if autoApp && receipt.App >= 1 && receipt.App <= 65535 {
		cfg.AppAddr = net.JoinHostPort(appHost, strconv.Itoa(receipt.App))
	}
	if autoAdmin && receipt.Admin >= 1 && receipt.Admin <= 65535 {
		cfg.AdminAddr = net.JoinHostPort(adminHost, strconv.Itoa(receipt.Admin))
	}
	return nil
}

// listenWithRetry waits briefly for a restarted process to inherit the ports
// from its exiting predecessor (Restart on Windows starts a child rather than
// replacing the process image).
func listenWithRetry(network, addr string) (net.Listener, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		listener, err := net.Listen(network, addr)
		if err == nil || os.Getenv("CCDR_RESTART_CHILD") != "1" || time.Now().After(deadline) {
			return listener, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func automaticPort(addr string) (host string, automatic bool) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", false
	}
	number, err := strconv.Atoi(port)
	return host, err == nil && number == 0
}
