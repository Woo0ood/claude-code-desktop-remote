package clihost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ccdr/internal/desktop"
	"ccdr/internal/platform"
)

type startOptions struct {
	CWD, Message, Model, Effort, PermissionMode string
	SourceBranch                                string
	UseWorktree                                 bool
	SpawnedFrom                                 json.RawMessage
	AdditionalDirectories                       []string
}

func (m *Manager) startSession(ctx context.Context, args []any) (map[string]any, error) {
	var opts startOptions
	refused := map[string]any{"refused": true}
	logWorktreeRefusal := func(err error) {
		if opts.UseWorktree {
			m.logger.Printf("refuse CLI worktree start in %q: %v", opts.CWD, err)
		}
	}
	if err := decodeArg(args, 0, &opts); err != nil {
		logWorktreeRefusal(err)
		return refused, nil
	}
	if (len(opts.SpawnedFrom) != 0 && string(opts.SpawnedFrom) != "null") || !filepath.IsAbs(opts.CWD) {
		logWorktreeRefusal(errors.New("expected an absolute working directory and no spawned task"))
		return refused, nil
	}
	if err := checkWorkingDirectory(opts.CWD); err != nil {
		logWorktreeRefusal(fmt.Errorf("check working directory: %w", err))
		if errors.Is(err, desktop.ErrSessionFolderMissing) {
			return nil, err
		}
		return refused, nil
	}
	now, id := time.Now().UnixMilli(), uuid()
	cwd, origin, branch := opts.CWD, opts.CWD, ""
	var worktree *platform.Worktree
	keep := false
	if opts.UseWorktree {
		repo, err := platform.OpenCLIRepository(ctx, platform.Current(), opts.CWD)
		if err != nil {
			logWorktreeRefusal(fmt.Errorf("open repository: %w", err))
			return refused, nil
		}
		unlock, err := m.worktrees.Lock(ctx, repo.Root())
		if err != nil {
			logWorktreeRefusal(fmt.Errorf("lock repository: %w", err))
			return refused, err
		}
		defer unlock()
		worktree, err = repo.CreateWorktree(ctx, "ccdr-"+uuid()[:13], opts.SourceBranch)
		if err != nil {
			logWorktreeRefusal(fmt.Errorf("create worktree: %w", err))
			return refused, nil
		}
		defer func() {
			if !keep {
				if err := worktree.Remove(ctx); err != nil {
					m.logger.Printf("remove unused CLI worktree: %v", err)
				}
			}
		}()
		cwd, origin, branch = worktree.Path, repo.Root(), worktree.Branch
	}
	s := &liveSession{record: record{
		SessionID: "local_" + id, CLISessionID: id, CWD: cwd, OriginCWD: origin, Branch: branch, TitleSource: "prompt",
		Title: promptTitle(firstPrompt(opts)), Model: opts.Model, Effort: opts.Effort, PermissionMode: opts.PermissionMode,
		CreatedAt: now, LastActivityAt: now, AdditionalDirs: opts.AdditionalDirectories,
	}}
	p, err := m.ensureProcess(ctx, s)
	if worktree != nil && s.lastProcess != nil {
		defer func() {
			if !keep {
				s.lastProcess.stop()
				<-s.lastProcess.done
			}
		}()
	}
	if err != nil {
		m.logger.Printf("start CLI session %s: %v", id, err)
		if errors.Is(err, desktop.ErrSessionFolderMissing) {
			return nil, err
		}
		return refused, nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	if m.closed || p.stopping() {
		m.mu.Unlock()
		logWorktreeRefusal(errors.New("session manager or CLI process is stopping"))
		return refused, nil
	}
	if err := s.record.save(m.dir); err != nil {
		m.mu.Unlock()
		p.stop()
		logWorktreeRefusal(fmt.Errorf("save session record: %w", err))
		return refused, err
	}
	sessionID := s.record.SessionID
	keep = true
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
		if err != nil {
			m.logger.Printf("%s for CLI session %s: %v", name, id, err)
		}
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
	if hard && !s.record.ResumeHardStopped {
		r := s.record
		r.ResumeHardStopped = true
		m.logRecord(s, r)
	}
	if p == nil || (wait && !hard && !s.running()) {
		previous := s.lastProcess
		m.mu.Unlock()
		if hard && wait && previous != nil {
			return true, waitForHalt(ctx, previous.done, stopGrace+time.Second)
		}
		return true, nil
	}
	if hard {
		s.queuePaused = true
		p.hardStopped = true
		for i := range s.queue {
			s.queue[i].heldOnly = true
		}
		s.queueError = ""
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
		// Wait for this turn's result even if the CLI immediately starts another turn.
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
	m.mu.Lock()
	if s.proc == p && s.running() {
		s.interruptRequested = true
	}
	m.mu.Unlock()
	err := p.control(ctx, controlTimeout, map[string]any{"subtype": "interrupt"}, &reply)
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.proc == p {
		if err != nil {
			s.interruptRequested = false
		} else if reply.StillQueued != nil {
			// Keep only outstanding UUIDs that survived the interrupt.
			s.submitted = slices.DeleteFunc(s.submitted, func(msg userMessage) bool {
				return !slices.Contains(reply.StillQueued, msg.uuid)
			})
			// The result may have arrived while these submissions still blocked the queue.
			m.scheduleFlush(s, p)
		}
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

func (m *Manager) createScratch() (map[string]string, error) {
	root := filepath.Join(m.home, "cli", "scratch")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	cwd, err := os.MkdirTemp(root, "scratch-"+time.Now().Format(time.DateOnly)+"-")
	if err != nil {
		return nil, err
	}
	return map[string]string{"cwd": cwd}, nil
}
