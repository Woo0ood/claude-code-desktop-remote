package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/platform"
)

type BackendControl struct {
	Home     string
	GOOS     string
	Lock     string
	CLI      func() config.CLISettings
	ProbeCLI func(context.Context, string) (string, error)
	Restart  func()

	probeMu      sync.Mutex
	lastCLIError string
}

type cliStatus struct {
	Command   string `json:"command"`
	Connected bool   `json:"connected"`
	Version   string `json:"version,omitempty"`
	Missing   string `json:"missing,omitempty"`
}

func checkCLIVersion(ctx context.Context, probe func(context.Context, string) (string, error), command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return probe(ctx, command)
}

func (c *BackendControl) cliStatus(ctx context.Context) cliStatus {
	command := c.CLI().Command
	version, err := checkCLIVersion(ctx, c.ProbeCLI, command)
	version = strings.TrimSuffix(strings.TrimSpace(version), " (Claude Code)")
	status := cliStatus{Command: command, Connected: err == nil, Version: version}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) || platform.IsNotDir(err) {
		status.Missing = "path"
		if !strings.ContainsRune(command, filepath.Separator) {
			status.Missing = "path-search"
		}
	}
	var diagnostic string
	if err != nil && ctx.Err() == nil {
		raw := errors.Unwrap(err)
		if raw == nil {
			raw = err
		}
		diagnostic = raw.Error()
	}
	c.probeMu.Lock()
	if diagnostic != "" && diagnostic != c.lastCLIError {
		log.Printf("control page Claude Code probe: %s", diagnostic)
	}
	c.lastCLIError = diagnostic
	c.probeMu.Unlock()
	return status
}

type backendStatus struct {
	OK               bool       `json:"ok"`
	Active           string     `json:"active"`
	Lock             string     `json:"lock,omitempty"`
	DesktopSupported bool       `json:"desktopSupported"`
	Desktop          *cdpStatus `json:"desktop,omitempty"`
	CLI              cliStatus  `json:"cli"`
}

func (d Deps) backendStatus(w http.ResponseWriter, r *http.Request) {
	c := d.Connection
	out := backendStatus{OK: true, Active: d.Backend, Lock: c.Lock, DesktopSupported: config.DesktopSupported(c.GOOS)}
	// An inactive Desktop check is short-lived and never runs on Linux.
	if out.DesktopSupported {
		status := d.CDP.status(r.Context())
		out.Desktop = &status
	}
	out.CLI = c.cliStatus(r.Context())
	writeJSON(w, out)
}

// saveBackend returns true only after persisting a change and acknowledging it.
func (d Deps) saveBackend(w http.ResponseWriter, r *http.Request) bool {
	var input struct {
		Backend string `json:"backend"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF || !config.ValidBackend(input.Backend) {
		adminError(w, http.StatusBadRequest, "INVALID_BACKEND")
		return false
	}
	c := d.Connection
	if c.Lock != "" {
		adminError(w, http.StatusConflict, "BACKEND_LOCKED")
		return false
	}
	if input.Backend == config.BackendDesktop && !config.DesktopSupported(c.GOOS) {
		adminError(w, http.StatusBadRequest, "DESKTOP_BACKEND_UNSUPPORTED")
		return false
	}
	if input.Backend == d.Backend {
		writeBackendSaved(w, false)
		return false
	}
	switch input.Backend {
	case config.BackendDesktop:
		if !d.CDP.status(r.Context()).Connected {
			adminError(w, http.StatusConflict, "BACKEND_DESKTOP_UNAVAILABLE")
			return false
		}
	case config.BackendCLI:
		if !c.cliStatus(r.Context()).Connected {
			adminError(w, http.StatusConflict, "BACKEND_CLI_UNAVAILABLE")
			return false
		}
	}
	if err := r.Context().Err(); err != nil {
		return false
	}
	if err := config.SaveSettings(c.Home, map[string]any{"backend": input.Backend}); err != nil {
		log.Printf("save backend: %v", err)
		adminError(w, http.StatusInternalServerError, "BACKEND_NOT_SAVED")
		return false
	}
	writeBackendSaved(w, true)
	return true
}

func writeBackendSaved(w http.ResponseWriter, restarting bool) {
	writeJSON(w, struct {
		OK         bool `json:"ok"`
		Restarting bool `json:"restarting"`
	}{true, restarting})
}
