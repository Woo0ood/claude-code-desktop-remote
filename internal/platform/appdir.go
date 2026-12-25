package platform

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// activeClaudeAppDir chooses the Claude Desktop user-data directory to read.
// Official account sign-in stores state under the first candidate (…/Claude)
// while third-party inference mode (CC Switch, "Configure Third-Party
// Inference") runs Claude Desktop with a separate profile directory
// (…/Claude-3p). Both can exist on one machine, so pick the one whose
// claude-code state was written most recently; a candidate that does not exist
// never wins over one that does. Callers can still override the result with
// CCDR_CLAUDE_APP_DIR.
func activeClaudeAppDir(candidates []string) string {
	best, newest := "", time.Time{}
	fallback := ""
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if fallback == "" {
			fallback = candidate
		}
		when, ok := claudeAppDirTime(candidate)
		if ok && (best == "" || when.After(newest)) {
			best, newest = candidate, when
		}
	}
	if best != "" {
		return best
	}
	return fallback
}

// Compare session records, not directory timestamps or installed CLI binaries.
// An existing empty profile is a fallback only when no candidate has sessions.
func claudeAppDirTime(dir string) (time.Time, bool) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return time.Time{}, false
	}
	// The same account/org/local_*.json layout used by sessions.Store.
	var newest time.Time
	root := filepath.Join(dir, "claude-code-sessions")
	accounts, _ := os.ReadDir(root)
	for _, account := range accounts {
		if !account.IsDir() {
			continue
		}
		base := filepath.Join(root, account.Name())
		orgs, _ := os.ReadDir(base)
		for _, org := range orgs {
			if !org.IsDir() {
				continue
			}
			rows, _ := os.ReadDir(filepath.Join(base, org.Name()))
			for _, row := range rows {
				if !row.Type().IsRegular() || !strings.HasPrefix(row.Name(), "local_") || !strings.HasSuffix(row.Name(), ".json") {
					continue
				}
				if info, err := row.Info(); err == nil && info.ModTime().After(newest) {
					newest = info.ModTime()
				}
			}
		}
	}
	return newest, true
}
