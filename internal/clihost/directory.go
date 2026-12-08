package clihost

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"ccdr/internal/platform"
)

func (m *Manager) AdditionalDirectories(id string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.records[id]; s != nil {
		return slices.Clone(s.record.AdditionalDirs)
	}
	return nil
}

func (m *Manager) listSessionDirectory(ctx context.Context, id, path string) (string, error) {
	m.mu.Lock()
	s := m.records[id]
	if s == nil {
		m.mu.Unlock()
		return "null", nil
	}
	r := s.record
	m.mu.Unlock()

	root, relative, ok := platform.SessionDirectory(r.CWD, r.AdditionalDirs, path)
	if !ok {
		return "", platform.ErrOutsideRoot
	}
	entries, err := platform.ListProjectDirectory(ctx, root, relative, filepath.Join(m.home, "uploads"), m.configDir)
	if err != nil {
		return "", err
	}
	return jsonString(entries), nil
}

func (m *Manager) addDirectories(ctx context.Context, id string, args []any) sendReply {
	var dirs []string
	s := m.session(id)
	if s == nil || decodeArg(args, 1, &dirs) != nil {
		return sendReply{Rejected: true}
	}
	for i, dir := range dirs {
		if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
			return sendReply{Rejected: true}
		}
		dirs[i] = filepath.Clean(dir)
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	p := s.proc
	r := s.record
	r.AdditionalDirs = slices.Clone(r.AdditionalDirs)
	for _, dir := range dirs {
		if !slices.Contains(r.AdditionalDirs, dir) {
			r.AdditionalDirs = append(r.AdditionalDirs, dir)
		}
	}
	if len(r.AdditionalDirs) != len(s.record.AdditionalDirs) {
		if err := m.updateRecord(s, r); err != nil {
			m.mu.Unlock()
			m.logger.Printf("save additional directories for CLI session %s: %v", id, err)
			return sendReply{Threw: true}
		}
	}
	m.mu.Unlock()
	if p == nil || p.stopping() || len(r.AdditionalDirs) == 0 {
		return sendReply{OK: true}
	}
	request := map[string]any{
		"subtype":  "apply_flag_settings",
		"settings": map[string]any{"permissions": map[string]any{"additionalDirectories": r.AdditionalDirs}},
	}
	if err := p.control(ctx, controlTimeout, request, nil); err != nil {
		m.logger.Printf("apply additional directories for CLI session %s: %v", id, err)
		return sendReply{Threw: true}
	}
	return sendReply{OK: true}
}
