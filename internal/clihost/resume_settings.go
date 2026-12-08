package clihost

import (
	"cmp"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"ccdr/internal/store"
)

const resumeSettingsTTL = 30 * time.Second

type resumePolicy struct {
	managedDir string
	readAt     time.Time
	reason     string
}

func claudeManagedSettingsDir() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/ClaudeCode"
	}
	return "/etc/claude-code"
}

func randomResumeJitter() time.Duration {
	return 2*time.Second + rand.N(6*time.Second+1)
}

func (p *resumePolicy) offReason(configDir string, now time.Time) string {
	if !p.readAt.IsZero() && now.Sub(p.readAt) < resumeSettingsTTL {
		return p.reason
	}
	p.readAt = now
	p.reason = ""
	if p.managedDir != "" && managedResumeDisabled(p.managedDir) {
		p.reason = "off_by_org"
	} else if off, _ := resumeSetting(filepath.Join(configDir, "settings.json")); off {
		p.reason = "off_by_own_settings"
	}
	return p.reason
}

func resumeSetting(path string) (off, set bool) {
	var settings struct {
		AutoContinue *bool `json:"autoContinueAtUsageLimit"`
	}
	if store.ReadJSON(path, &settings) != nil || settings.AutoContinue == nil {
		return false, false
	}
	return !*settings.AutoContinue, true
}

func managedResumeDisabled(dir string) bool {
	off, _ := resumeSetting(filepath.Join(dir, "managed-settings.json"))
	dropIns := filepath.Join(dir, "managed-settings.d")
	entries, _ := os.ReadDir(dropIns) // ReadDir returns entries in filename order.
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
			if value, set := resumeSetting(filepath.Join(dropIns, entry.Name())); set {
				off = value
			}
		}
	}
	return off
}

// ResumeOffReason reports the Claude Code setting that overrides ccdr's switch.
func (m *Manager) ResumeOffReason() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.syncResumeSetting(m.resumeNow())
}

// syncResumeSetting runs under m.mu and applies changes from either UI or
// the Claude Code settings files.
func (m *Manager) syncResumeSetting(now time.Time) string {
	previous := m.resumePolicy.reason
	reason := m.resumePolicy.offReason(m.configDir, now)
	enabled := reason == "" && m.cliSettings().AutoContinue
	if enabled != m.resumeEnabled || reason != previous {
		m.resumeEnabled = enabled
		if enabled {
			m.rearmResumeWindows(now)
		} else {
			for _, s := range m.records {
				if !s.resume.fireAt.IsZero() {
					m.disarmResume(s, cmp.Or(reason, "disabled"))
				}
			}
		}
	}
	return reason
}

func (m *Manager) rearmResumeWindows(now time.Time) {
	for _, s := range m.records {
		if s.resume.ResetsAt != 0 && s.resume.fireAt.IsZero() && s.resumeDelivery == nil &&
			!now.After(s.resume.reset().Add(resumeExpiry)) &&
			s.resume.attempts < resumeCap && s.record.ResumeContinues < resumeCap {
			m.scheduleResume(s, now)
		}
	}
}
