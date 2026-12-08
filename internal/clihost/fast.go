package clihost

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"ccdr/internal/store"
)

const fastOptInRequired = "sdk_opt_in_required"

type fastStatus struct {
	State  string `json:"fast_mode_state"`
	Reason string `json:"fast_mode_disabled_reason"`
}

func (m *Manager) fastSettingsPath() string {
	return filepath.Join(m.home, "cli", "fast-mode.json")
}

// readFast runs under m.mu.
func (m *Manager) readFast() any {
	rows := make(map[string]any)
	for id, s := range m.records {
		if p := s.proc; p != nil && !p.stopping() && p.fast.State != "" {
			rows[id] = map[string]any{
				"state": p.fast.State, "reason": optional(p.fast.Reason),
				"model": optional(s.record.Model), "running": s.running(),
			}
		}
	}
	return map[string]any{"total": len(m.records), "sessions": rows}
}

func (m *Manager) applyFast(ctx context.Context, p *process, enabled bool) error {
	m.mu.Lock()
	revision := p.fastRevision
	m.mu.Unlock()
	err := p.control(ctx, controlTimeout, map[string]any{
		"subtype": "apply_flag_settings", "settings": map[string]bool{"fastMode": enabled},
	}, nil)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// The acknowledgement has no state. An init report received during the
	// request wins. Otherwise reflect the setting if the last report allowed it.
	if p.fastRevision == revision && p.fast.State != "" {
		switch {
		case !enabled:
			p.fast.State = "off"
			if p.fast.Reason == "" {
				p.fast.Reason = fastOptInRequired
			}
		case p.fast.Reason == "" || p.fast.Reason == fastOptInRequired:
			if p.fast.State != "cooldown" {
				p.fast.State = "on"
			}
			p.fast.Reason = ""
		}
	}
	return nil
}

func (m *Manager) setFast(ctx context.Context, id string, enabled bool) error {
	m.fastMu.Lock()
	defer m.fastMu.Unlock()
	m.mu.Lock()
	s := m.records[id]
	if s == nil || s.proc == nil || s.proc.stopping() {
		m.mu.Unlock()
		return errors.New("NO_LIVE_SESSION")
	}
	handle := s.proc
	var processes []*process
	for p := range m.processes {
		if p.fastReady && !p.stopping() {
			processes = append(processes, p)
		}
	}
	m.mu.Unlock()

	if m.fastSetting == nil || *m.fastSetting != enabled {
		if err := store.WriteJSON(m.fastSettingsPath(), struct {
			Enabled bool `json:"enabled"`
		}{enabled}); err != nil {
			return err
		}
		m.fastSetting = &enabled
	}
	var group sync.WaitGroup
	failures := make(chan error, len(processes))
	for _, p := range processes {
		group.Go(func() {
			if err := m.applyFast(ctx, p, enabled); err != nil && (p == handle || !p.stopping()) {
				failures <- err
			}
		})
	}
	group.Wait()
	close(failures)
	var err error
	for failure := range failures {
		err = errors.Join(err, failure)
	}
	return err
}
