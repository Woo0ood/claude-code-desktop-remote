package clihost

import (
	"context"
	"slices"
	"time"
)

func (m *Manager) handleEvent(s *liveSession, p *process, e event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.proc != p {
		return
	}
	switch e.Type {
	case "user":
		if e.IsReplay {
			// The echoed UUID identifies our input, including each input in a merged turn.
			delete(s.submitted, e.UUID)
			s.turnRunning = true
		} else {
			s.learnTaskOutputs(e.Message)
		}
	case "stream_event":
		s.turnRunning = true
	case "assistant":
		s.turnRunning = true
		if e.UUID != "" {
			s.lastAssistant = e.UUID
		}
	case "control_request":
		if e.Request.Subtype != "can_use_tool" || e.RequestID == "" ||
			slices.ContainsFunc(s.pending, func(p pendingPermission) bool { return p.RequestID == e.RequestID }) {
			return
		}
		input, suggestions := e.Request.Input, e.Request.Suggestions
		if input == nil {
			input = map[string]any{}
		}
		if suggestions == nil {
			suggestions = []map[string]any{}
		}
		s.pending = append(s.pending, pendingPermission{
			RequestID: e.RequestID, CLIToolUseID: e.Request.ToolUseID,
			ToolName: e.Request.ToolName, Input: input, Suggestions: suggestions,
		})
	case "control_cancel_request":
		s.pending = slices.DeleteFunc(s.pending, func(p pendingPermission) bool { return p.RequestID == e.RequestID })
	case "result":
		s.endTurn()
		s.pending = nil
		s.lastActivity = time.Now()
		r := s.record
		r.CompletedTurns++
		if len(e.ModelUsage) > 0 {
			windows := make(map[string]int64, len(e.ModelUsage))
			for model, usage := range e.ModelUsage {
				if usage.ContextWindow > 0 {
					windows[model] = usage.ContextWindow
				}
			}
			if len(windows) > 0 {
				r.ContextWindows = windows
			}
		}
		if s.lastAssistant != "" {
			r.LastAssistant = s.lastAssistant
		}
		s.lastAssistant = ""
		r.LastActivityAt = s.lastActivity.UnixMilli()
		m.logRecord(s, r)
		m.scheduleFlush(s, p)
	case "prompt_suggestion":
		r := s.record
		r.PromptSuggestion = e.Suggestion
		m.logRecord(s, r)
	case "system":
		r := s.record
		switch e.Subtype {
		case "post_turn_summary":
			r.PostTurnSummary = &e.turnSummary
		case "init":
			s.turnRunning = true
			if r.Model != "" && r.PermissionMode != "" {
				return
			}
			if r.Model == "" {
				r.Model = e.Model
			}
			if r.PermissionMode == "" {
				r.PermissionMode = e.Mode
			}
			if r.Model == s.record.Model && r.PermissionMode == s.record.PermissionMode {
				return
			}
		case "background_tasks_changed", "task_started", "task_updated", "task_notification":
			s.updateTasks(e)
			return
		default:
			return
		}
		m.logRecord(s, r)
	}
}

func (s *liveSession) endTurn() {
	s.turnRunning = false
	if s.turnDone != nil {
		close(s.turnDone)
		s.turnDone = nil
	}
}

func (m *Manager) rejectControlRequest(p *process, e event) {
	subtype := e.Request.Subtype
	m.mu.Lock()
	if m.unsupportedRequests == nil {
		m.unsupportedRequests = make(map[string]bool)
	}
	first := !m.unsupportedRequests[subtype]
	m.unsupportedRequests[subtype] = true
	m.mu.Unlock()
	if first {
		m.logger.Printf("unsupported Claude Code control request subtype %q", subtype)
	}
	go func() {
		err := p.write(context.Background(), map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype": "error", "request_id": e.RequestID, "error": "unsupported by ccdr",
			},
		})
		if err != nil && !p.stopping() {
			m.logger.Printf("write Claude Code control response: %v", err)
		}
	}()
}
