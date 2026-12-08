package clihost

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"ccdr/internal/desktop"
	"ccdr/internal/platform"
)

func (m *Manager) waitForCatalog(ctx context.Context) error {
	m.mu.Lock()
	ready, probe := m.catalog != nil, m.catalogProbe
	m.mu.Unlock()
	if !ready && probe != nil {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-probe:
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

func (m *Manager) readScript(name string, args []any) (any, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.records[argString(args, 0)]
	switch name {
	case "read_fast_all":
		return m.readFast(), true
	case "read_rewind_session":
		if s == nil {
			return nil, true
		}
		return map[string]bool{"idle": !s.historyBusy()}, true
	case "read_suggestion":
		if s == nil || s.running() {
			return nil, true
		}
		text := strings.TrimFunc(s.record.PromptSuggestion, func(r rune) bool {
			return r == '\uFEFF' || r != '\u0085' && unicode.IsSpace(r)
		})
		units := 0
		for i, r := range text {
			units += utf16.RuneLen(r)
			if units > 500 {
				text = text[:i]
				break
			}
		}
		return optional(text), true
	case "read_send_state":
		if s == nil {
			return map[string]any{"exists": false}, true
		}
		state := map[string]any{
			"exists": true, "running": s.running(), "turn": s.turnRunning,
			"held": len(s.queue) > 0, "activity": strconv.FormatInt(s.record.LastActivityAt, 10),
		}
		if s.record.TurnStopped {
			state["turnStopped"] = true
		}
		if len(s.pending) != 0 {
			state["awaiting"] = true
		}
		return state, true
	case "read_halt_state":
		if s == nil {
			return map[string]any{"found": false, "running": false, "turn": false, "title": "", "archived": nil}, true
		}
		return map[string]any{"found": true, "running": s.running(), "turn": s.turnRunning, "title": s.record.Title, "archived": s.record.IsArchived}, true
	case "read_background_tasks":
		if s == nil {
			return nil, true
		}
		return s.backgroundTasks(), true
	case "read_pending":
		out := map[string][]pendingPermission{}
		for _, id := range scriptIDs(args) {
			if session := m.records[id]; session != nil {
				pending := make([]pendingPermission, 0, len(session.pending))
				for _, prompt := range session.pending {
					pending = append(pending, prompt.clientView())
				}
				out[id] = pending
			}
		}
		return jsonString(out), true
	case "read_running_all":
		out := map[string]any{}
		for _, id := range scriptIDs(args) {
			if session := m.records[id]; session != nil {
				out[id] = map[string]any{"running": session.running(), "summary": summarize(session.record.PostTurnSummary)}
			}
		}
		return jsonString(out), true
	case "scrape_sidebar":
		return m.sidebar(), true
	case "read_start_defaults":
		defaults := m.defaults()
		return jsonString(map[string]any{"model": optional(defaults.Model), "effort": optional(defaults.Effort)}), true
	case "read_model_catalog":
		ids := []string{}
		seen := map[string]bool{}
		if m.catalog != nil {
			for _, model := range m.catalog.Models {
				id := strings.TrimSpace(model.ResolvedModel)
				if id != "" && !seen[id] {
					ids = append(ids, id)
					seen[id] = true
				}
			}
		}
		return map[string]any{"managerKnown": m.catalog != nil, "ids": ids}, true
	case "read_commands":
		commands := []command{}
		if m.catalog != nil {
			commands = append(commands, m.catalog.Commands...)
		}
		return commands, true
	case "read_detected_projects":
		return m.projects(), true
	case "read_held_uuids":
		ids := []string{}
		if s != nil {
			for _, msg := range s.queue {
				ids = append(ids, msg.uuid)
			}
		}
		return map[string]any{"managerKnown": true, "known": s != nil, "uuids": ids, "pending": len(ids), "process": m.identity}, true
	case "read_tier":
		if s == nil {
			return nil, true
		}
		var getEffort any
		var include bool
		_ = decodeArg(args, 1, &include)
		if include {
			getEffort = optional(s.record.Effort)
		}
		return map[string]any{
			"model": s.record.Model, "effort": s.record.Effort, "running": s.running(),
			"getEffort": getEffort, "ultracode": false, "permissionMode": optional(s.record.PermissionMode),
		}, true
	case "read_extras":
		if s == nil {
			return "null", true
		}
		return jsonString(map[string]any{"prs": []any{}, "chips": []any{}, "permissionMode": optional(s.record.PermissionMode)}), true
	}
	return nil, false
}

func scriptIDs(args []any) []string {
	var ids []string
	_ = decodeArg(args, 0, &ids)
	return ids
}

func optional(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func summarize(p *turnSummary) *desktop.TurnSummary {
	if p == nil || p.Turn == "" {
		return nil
	}
	return &desktop.TurnSummary{
		Category: prefix(p.Category, 500), Detail: prefix(p.Detail, 500), Action: prefix(p.Action, 500),
		Turn: prefix(p.Turn, 500), AsksUser: p.AsksUser,
	}
}

func prefix(text string, size int) string {
	runes := []rune(text)
	return string(runes[:min(size, len(runes))])
}

func (m *Manager) orderedSessions() []*liveSession {
	rows := make([]*liveSession, 0, len(m.records))
	includeSDK := m.cliSettings().ImportSDKSessions
	for _, s := range m.records {
		if includeSDK || !s.record.hiddenImport() {
			rows = append(rows, s)
		}
	}
	slices.SortFunc(rows, func(a, b *liveSession) int {
		return cmp.Or(cmp.Compare(b.record.LastActivityAt, a.record.LastActivityAt), cmp.Compare(a.record.SessionID, b.record.SessionID))
	})
	return rows
}

func (m *Manager) sidebar() string {
	rows := make([]map[string]any, 0, len(m.records))
	for _, s := range m.orderedSessions() {
		awaiting, running, errored := len(s.pending) > 0, s.running(), s.queueError != ""
		status := "idle"
		switch {
		case s.record.IsArchived:
			status, awaiting, running = "archived", false, false
		case awaiting:
			status = "awaiting input"
		case running:
			status = "running"
		case errored:
			status = "error"
		}
		row := map[string]any{
			"id": s.record.SessionID, "title": s.record.Title, "status": status, "group": "(none)",
			"awaiting": awaiting, "running": running, "unread": false, "errored": errored, "archived": s.record.IsArchived,
		}
		if s.processCrashed {
			row["processCrashed"] = true
		}
		rows = append(rows, row)
	}
	return jsonString(map[string]any{"sessions": rows, "groups": []any{}, "blocker": nil, "active": ""})
}

func (m *Manager) projects() any {
	type project struct {
		CWD  string `json:"cwd"`
		Name string `json:"name"`
	}
	projects := []project{}
	seen := map[string]bool{}
	for _, s := range m.orderedSessions() {
		cwd := s.record.CWD
		if cwd == "" || m.transcripts.IsScratch(cwd) {
			continue
		}
		root := s.record.OriginCWD
		if root == "" {
			root = cmp.Or(platform.MainWorktree(cwd), cwd)
		}
		root = filepath.Clean(root)
		if seen[root] || m.transcripts.IsScratch(root) {
			continue
		}
		seen[root] = true
		projects = append(projects, project{root, filepath.Base(root)})
	}
	return map[string]any{"scratchAvailable": true, "projects": projects}
}
