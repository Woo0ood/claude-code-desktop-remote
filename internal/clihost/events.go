package clihost

import (
	"context"
	"slices"
	"time"
)

func (m *Manager) handleEvent(s *liveSession, p *process, e event) {
	m.mu.Lock()
	changedCLI := false
	defer func() {
		m.mu.Unlock()
		if changedCLI {
			m.transcripts.InvalidateList()
		}
	}()
	startupRewindInit := false
	if e.Type == "system" && e.Subtype == "init" && p.initSessionID == "" && validUUID(e.SessionID) {
		startupRewindInit = p.rewindID != "" && !s.running()
		p.initSessionID = e.SessionID
		if s.proc == p {
			changedCLI = m.confirmRewindID(s, p)
		}
	}
	if s.proc != p {
		return
	}
	switch e.Type {
	case "user":
		if e.IsReplay {
			// The echoed UUID identifies our input, including each input in a merged turn.
			s.removeSubmitted(e.UUID)
			m.beginTurn(s)
		} else {
			s.learnTaskOutputs(e.Message)
		}
	case "stream_event":
		m.beginTurn(s)
	case "assistant":
		m.beginTurn(s)
		if e.APIErrorParams.RateLimit != nil {
			m.observeResumeSignal(s, *e.APIErrorParams.RateLimit, e.UUID)
		} else if e.Error == "rate_limit" {
			m.markResumeCheck(s, true)
		} else if e.isModelReply() {
			m.clearResumeAccountReset()
		}
		m.answerResume(s, p)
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
		r.TurnStopped = e.Subtype != "success" && (s.interruptRequested || p.stopping())
		s.interruptRequested = false
		r.CompletedTurns++
		if s.lastAssistant != "" {
			r.LastAssistant = s.lastAssistant
		}
		s.lastAssistant = ""
		r.LastActivityAt = s.lastActivity.UnixMilli()
		m.logRecord(s, r)
		m.markResumeCheck(s, false)
		m.answerResume(s, p)
		m.scheduleFlush(s, p)
	case "prompt_suggestion":
		if s.turnRunning {
			return
		}
		r := s.record
		r.PromptSuggestion = e.Suggestion
		m.logRecord(s, r)
	case "rate_limit_event":
		m.refreshPlanLimits(e)
		if e.RateLimit != nil {
			m.observeResumeSignal(s, *e.RateLimit, "")
		}
	case "system":
		r := s.record
		switch e.Subtype {
		case "post_turn_summary":
			r.PostTurnSummary = &e.turnSummary
		case "init":
			if !startupRewindInit {
				m.beginTurn(s)
			}
			r = s.record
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

func (m *Manager) beginTurn(s *liveSession) {
	s.turnRunning = true
	s.processCrashed = false
	if s.record.PromptSuggestion != "" || s.record.TurnStopped {
		r := s.record
		r.PromptSuggestion = ""
		r.TurnStopped = false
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
