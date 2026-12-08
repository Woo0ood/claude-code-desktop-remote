package clihost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ccdr/internal/desktop"
)

type startOptions struct {
	CWD, Message, Model, Effort, PermissionMode string
	UseWorktree                                 bool
	SpawnedFrom                                 json.RawMessage
	AdditionalDirectories                       []string
}

func (m *Manager) startSession(ctx context.Context, args []any) (map[string]any, error) {
	var opts startOptions
	refused := map[string]any{"refused": true}
	if decodeArg(args, 0, &opts) != nil || opts.UseWorktree ||
		(len(opts.SpawnedFrom) != 0 && string(opts.SpawnedFrom) != "null") || !filepath.IsAbs(opts.CWD) {
		return refused, nil
	}
	info, err := os.Stat(opts.CWD)
	if err != nil || !info.IsDir() {
		return refused, nil
	}
	now, id := time.Now().UnixMilli(), uuid()
	s := &liveSession{record: record{
		SessionID: "local_" + id, CLISessionID: id, CWD: opts.CWD, OriginCWD: opts.CWD, TitleSource: "prompt",
		Title: promptTitle(firstPrompt(opts)), Model: opts.Model, Effort: opts.Effort, PermissionMode: opts.PermissionMode,
		CreatedAt: now, LastActivityAt: now, AdditionalDirs: opts.AdditionalDirectories,
	}}
	p, err := m.ensureProcess(ctx, s)
	if err != nil {
		m.logger.Printf("start CLI session %s: %v", id, err)
		return refused, nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	if m.closed || p.stopping() {
		m.mu.Unlock()
		return refused, nil
	}
	if err := s.record.save(m.dir); err != nil {
		m.mu.Unlock()
		p.stop()
		return refused, err
	}
	sessionID := s.record.SessionID
	m.records[sessionID] = s
	s.queue = append(s.queue, userMessage{uuid: uuid(), body: opts.Message})
	m.mu.Unlock()
	if err := m.writeQueued(ctx, s, p, 0); err != nil {
		m.mu.Lock()
		s.removeQueued(0)
		m.mu.Unlock()
		p.stop()
		return nil, err
	}
	return map[string]any{"sessionId": sessionID}, nil
}

// The start handler prefixes attachments with one @path per line.
func firstPrompt(opts startOptions) string {
	message := opts.Message
	for message != "" {
		line, rest, _ := strings.Cut(message, "\n")
		path, ok := strings.CutPrefix(line, "@")
		if !ok || !filepath.IsAbs(path) {
			break
		}
		included := false
		for _, dir := range opts.AdditionalDirectories {
			rel, err := filepath.Rel(dir, path)
			included = included || err == nil && filepath.IsLocal(rel)
		}
		if !included {
			break
		}
		message = rest
	}
	return message
}

func (m *Manager) setSession(ctx context.Context, name, id, value string) (any, error) {
	reply := func(err error) (any, error) {
		if name == "set_permission_mode" {
			return err == nil, err
		}
		if err != nil {
			return "THREW:" + prefix(err.Error(), 200), nil
		}
		return "OK", nil
	}
	s := m.session(id)
	if s == nil {
		return reply(errors.New("NO_SUCH_SESSION"))
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	p := s.proc
	m.mu.Unlock()
	var request map[string]any
	var model struct{ Model string }
	var out any
	switch name {
	case "set_session_model":
		request = map[string]any{"subtype": "set_model", "model": value}
		out = &model
	case "set_session_effort":
		request = map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": value}}
	case "set_permission_mode":
		request = map[string]any{"subtype": "set_permission_mode", "mode": value}
	}
	if p != nil && !p.stopping() {
		if err := p.control(ctx, controlTimeout, request, out); err != nil {
			return reply(err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := s.record
	switch name {
	case "set_session_model":
		next.Model = value
		if model.Model != "" {
			next.Model = model.Model
		}
	case "set_session_effort":
		next.Effort = value
	case "set_permission_mode":
		next.PermissionMode = value
	}
	err := m.updateRecord(s, next)
	if err != nil && p != nil {
		// Read-back must reflect what the live CLI accepted.
		s.record = next
	}
	return reply(err)
}

func (m *Manager) halt(ctx context.Context, id string, hard bool) any {
	s := m.session(id)
	var err error
	if s != nil {
		s.op.Lock()
		defer s.op.Unlock()
		_, err = m.haltProcess(ctx, s, hard, false)
	}
	if hard {
		if err != nil {
			return "bridge-error"
		}
		return "ok"
	}
	if err != nil {
		return sendReply{Threw: true}
	}
	return sendReply{OK: true}
}

func (m *Manager) haltSession(ctx context.Context, id string, hard bool) (bool, error) {
	s := m.session(id)
	if s == nil {
		return false, errors.New("NO_SUCH_SESSION")
	}
	s.op.Lock()
	defer s.op.Unlock()
	return m.haltProcess(ctx, s, hard, true)
}

// haltProcess runs under s.op. The page scripts return after submitting the
// control, while SessionActions verifies the result or the process teardown.
func (m *Manager) haltProcess(ctx context.Context, s *liveSession, hard, wait bool) (bool, error) {
	m.mu.Lock()
	p := s.proc
	if p == nil || (wait && !hard && !s.running()) {
		m.mu.Unlock()
		return true, nil
	}
	s.queuePaused = true
	if hard {
		p.stop()
		m.mu.Unlock()
		if wait {
			return false, waitForHalt(ctx, p.done, stopGrace+time.Second)
		}
		return false, nil
	}
	hadTurn := s.turnRunning
	var done chan struct{}
	if wait {
		if s.turnDone == nil {
			s.turnDone = make(chan struct{})
		}
		done = s.turnDone
	}
	m.mu.Unlock()
	if p.stopping() {
		if wait {
			return false, waitForHalt(ctx, p.done, stopGrace+time.Second)
		}
		return false, nil
	}
	if err := m.interrupt(ctx, s, p); err != nil {
		if wait && ctx.Err() == nil {
			return false, errors.New("BRIDGE_ERROR")
		}
		return false, err
	}
	if !wait {
		return false, nil
	}
	m.mu.Lock()
	// A submission can be dropped before the CLI starts a turn.
	dropped := !hadTurn && !s.running()
	m.mu.Unlock()
	if dropped {
		return false, nil
	}
	return false, waitForHalt(ctx, done, 4*time.Second)
}

func waitForHalt(ctx context.Context, done <-chan struct{}, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("STILL_RUNNING")
	}
}

func (m *Manager) interrupt(ctx context.Context, s *liveSession, p *process) error {
	var reply struct {
		StillQueued []string `json:"still_queued"`
	}
	err := p.control(ctx, controlTimeout, map[string]any{"subtype": "interrupt"}, &reply)
	if err == nil && reply.StillQueued != nil {
		m.mu.Lock()
		if s.proc == p {
			// Keep only outstanding UUIDs that survived the interrupt.
			for id := range s.submitted {
				if !slices.Contains(reply.StillQueued, id) {
					delete(s.submitted, id)
				}
			}
		}
		m.mu.Unlock()
	}
	return err
}

func (m *Manager) archive(ctx context.Context, id string, force bool) error {
	s := m.session(id)
	if s == nil {
		return errors.New("NO_SUCH_SESSION")
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	running, awaiting, p := s.running(), len(s.pending) > 0, s.proc
	m.mu.Unlock()
	if (running || awaiting) && !force {
		if awaiting {
			return errors.New("PROTECTED: awaiting input")
		}
		return errors.New("PROTECTED: running")
	}
	if running || awaiting {
		_, _ = m.haltProcess(ctx, s, true, false)
		if p != nil {
			select {
			case <-p.done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := s.record
	r.IsArchived = true
	if err := m.updateRecord(s, r); err != nil {
		return err
	}
	s.queue, s.queueError = nil, ""
	return nil
}

func (m *Manager) rename(id string, args []any) error {
	title, err := desktop.NormalizeTitle(argString(args, 1))
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.records[id]
	if s == nil {
		return errors.New("NO_SUCH_SESSION")
	}
	if len(args) > 2 && s.record.Title != argString(args, 2) {
		return desktop.ErrWindowChanged
	}
	r := s.record
	r.Title, r.TitleSource = title, "user"
	return m.updateRecord(s, r)
}
