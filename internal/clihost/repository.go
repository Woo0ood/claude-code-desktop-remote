package clihost

import (
	"context"
	"strings"
	"time"

	"ccdr/internal/platform"
)

type repositoryPR struct {
	URL      string `json:"url"`
	PRNumber int    `json:"prNumber"`
	Repo     string `json:"repo"`
	Host     string `json:"host"`
}

type repositorySession struct {
	CWD         string         `json:"cwd"`
	OriginCWD   string         `json:"originCwd"`
	Branch      string         `json:"branch"`
	Running     bool           `json:"running"`
	TurnRunning bool           `json:"turnRunning"`
	Remote      bool           `json:"remote"`
	PRs         []repositoryPR `json:"prs"`
}

// OpenSessionRepository uses the directories in held CLI records as an
// alternative to Claude's trust file.
func (m *Manager) OpenSessionRepository(ctx context.Context, system platform.Platform, cwd string) (*platform.Repository, error) {
	return platform.OpenTrustedCLIRepository(ctx, system, cwd, m.configDir, m.sessionRepositoryTrusted)
}

func (m *Manager) sessionRepositoryTrusted(cwd string) bool {
	m.mu.Lock()
	dirs := make(map[string]struct{})
	for _, s := range m.records {
		dirs[s.record.CWD] = struct{}{}
		dirs[s.record.OriginCWD] = struct{}{}
		for _, dir := range s.record.AdditionalDirs {
			dirs[dir] = struct{}{}
		}
	}
	m.mu.Unlock()
	if _, ok := dirs[cwd]; ok {
		return true
	}
	for dir := range dirs {
		if actual, err := platform.CLIRepositoryFolder(dir); err == nil && actual == cwd {
			return true
		}
	}
	return false
}

func (m *Manager) repositorySession(ctx context.Context, id string) *repositorySession {
	m.mu.Lock()
	s := m.records[id]
	if s == nil {
		m.mu.Unlock()
		return nil
	}
	r := s.record
	session := &repositorySession{
		CWD: r.CWD, OriginCWD: r.OriginCWD, Branch: r.Branch,
		Running: s.running(), TurnRunning: s.turnRunning, PRs: append([]repositoryPR{}, r.PRs...),
	}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if repo, err := m.OpenSessionRepository(ctx, platform.Current(), r.CWD); err == nil {
		branch, err := repo.Run(ctx, "git", "symbolic-ref", "--quiet", "--short", "HEAD")
		if err == nil || platform.RepositoryExitCode(err, 1) {
			session.Branch = strings.TrimSuffix(string(branch), "\n")
		}
	}
	return session
}
