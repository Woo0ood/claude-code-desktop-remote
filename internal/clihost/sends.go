package clihost

import (
	"context"
	"errors"
	"slices"
	"time"

	"ccdr/internal/desktop"
)

type sendAttempt struct {
	state   string
	expires time.Time
}

type sendReply struct {
	OK        bool `json:"ok,omitempty"`
	Rejected  bool `json:"rejected,omitempty"`
	Threw     bool `json:"threw,omitempty"`
	Unwritten bool `json:"unwritten,omitempty"`
}

func (m *Manager) guardSend(args []any) any {
	action, token := argString(args, 0), argString(args, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	attempt := m.attempts[token]
	switch action {
	case "reserve":
		for token, a := range m.attempts {
			if !a.expires.After(now) {
				delete(m.attempts, token)
			}
		}
		var ms int64
		if m.attempts[token] != nil || token == "" || decodeArg(args, 2, &ms) != nil || ms <= 0 {
			return map[string]any{"reserved": false}
		}
		m.attempts[token] = &sendAttempt{state: "reserved", expires: now.Add(time.Duration(ms) * time.Millisecond)}
		return map[string]any{"reserved": true, "process": m.identity}
	case "recover":
		if attempt == nil || !attempt.expires.After(now) {
			return ""
		}
		if attempt.state == "reserved" {
			attempt.state = "never-started"
		}
		return attempt.state
	default:
		return ""
	}
}

func (m *Manager) deliver(ctx context.Context, args []any) (sendReply, error) {
	token, script := argString(args, 0), argString(args, 1)
	if script != "send_background" && script != "send_queued" {
		return sendReply{Unwritten: true}, nil
	}
	m.mu.Lock()
	attempt := m.attempts[token]
	switch {
	case attempt != nil && (attempt.state == "started" || attempt.state == "finished"):
		m.mu.Unlock()
		return sendReply{Threw: true}, nil
	case attempt == nil || attempt.state != "reserved" || !attempt.expires.After(time.Now()):
		m.mu.Unlock()
		return sendReply{Unwritten: true}, nil
	}
	attempt.state = "started"
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		attempt.state = "finished"
		m.mu.Unlock()
	}()
	return m.send(ctx, script, args[2:])
}

func (m *Manager) send(ctx context.Context, script string, args []any) (sendReply, error) {
	id := argString(args, 0)
	s := m.session(id)
	if s == nil || len(args) < 2 {
		return sendReply{Rejected: true}, nil
	}
	msg := userMessage{uuid: argString(args, 2), body: args[1]}
	if script == "send_background" || msg.uuid == "" {
		msg.uuid = uuid()
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	archived := s.record.IsArchived
	m.mu.Unlock()
	if archived {
		return sendReply{Rejected: true}, nil
	}
	p, err := m.ensureProcess(ctx, s)
	if err != nil {
		m.logger.Printf("send to CLI session %s: %v", id, err)
		if errors.Is(err, desktop.ErrSessionFolderMissing) || errors.Is(err, desktop.ErrSessionActiveElsewhere) {
			return sendReply{}, err
		}
		if errors.Is(err, errImportedUnavailable) {
			return sendReply{Rejected: true}, nil
		}
		return sendReply{Unwritten: true}, nil
	}
	m.mu.Lock()
	if s.proc != p || p.stopping() {
		m.mu.Unlock()
		return sendReply{Unwritten: true}, nil
	}
	s.queue = append(s.queue, msg)
	s.queuePaused = false
	busy := s.running() || len(s.pending) > 0
	index := s.nextQueued()
	m.mu.Unlock()
	if !busy && m.writeQueued(ctx, s, p, index) != nil {
		// This send was rejected. Keep any previously accepted held messages.
		m.mu.Lock()
		s.removeQueued(len(s.queue) - 1)
		m.mu.Unlock()
		return sendReply{Threw: true}, nil
	}
	return sendReply{OK: true}, nil
}

func (m *Manager) changeQueue(ctx context.Context, name, id, uuid string) (map[string]bool, error) {
	reply := map[string]bool{"ok": false}
	s := m.session(id)
	if s == nil {
		return reply, nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	index := slices.IndexFunc(s.queue, func(msg userMessage) bool { return msg.uuid == uuid })
	if index < 0 {
		m.mu.Unlock()
		return reply, nil
	}
	if name == "cancel_queued" {
		s.removeQueued(index)
		m.mu.Unlock()
		reply["ok"] = true
		return reply, nil
	}
	m.mu.Unlock()
	p, err := m.ensureProcess(ctx, s)
	if err != nil {
		m.logger.Printf("deliver queue for CLI session %s: %v", id, err)
		if errors.Is(err, desktop.ErrSessionFolderMissing) || errors.Is(err, desktop.ErrSessionActiveElsewhere) {
			return nil, err
		}
		if errors.Is(err, errImportedUnavailable) {
			reply["rejected"] = true
		} else {
			reply["threw"] = true
		}
		return reply, nil
	}
	if err := m.writeQueued(ctx, s, p, index); err != nil {
		reply["threw"] = true
		return reply, nil
	}
	m.mu.Lock()
	s.queuePaused = false
	// The promoted message may have completed before the pipe write returned.
	m.scheduleFlush(s, p)
	m.mu.Unlock()
	reply["ok"] = true
	return reply, nil
}

// writeQueued runs under s.op, keeping the queue stable while stdout advances
// independently. Register the UUID before writing so a fast replay can see it.
func (m *Manager) writeQueued(ctx context.Context, s *liveSession, p *process, index int) error {
	m.mu.Lock()
	return m.writeUser(ctx, s, p, s.queue[index], index)
}

// writeUser is called with m.mu and s.op held and releases m.mu to write.
// A negative queue index denotes an automatic message ready for immediate delivery.
func (m *Manager) writeUser(ctx context.Context, s *liveSession, p *process, msg userMessage, index int) error {
	id := s.record.SessionID
	oldWindow, oldSignal := s.resume, s.resumeStreamSignal
	oldRevision := s.resumeStreamRevision
	if index >= 0 {
		// Let an immediate reply establish a new limit for the person's turn.
		s.resume = resumeWindow{}
		s.resumeStreamSignal = false
	}
	if s.proc == p {
		s.submitted = append(s.submitted, msg)
	}
	m.mu.Unlock()
	err := p.user(ctx, msg)
	m.mu.Lock()
	if err == nil {
		if index >= 0 {
			s.removeQueued(index)
			m.personSent(s, oldWindow.UUID)
		}
		s.lastActivity = time.Now()
	} else {
		s.removeSubmitted(msg.uuid)
		if index >= 0 {
			s.queueError = msg.uuid
			if oldRevision == s.resumeStreamRevision {
				s.resume, s.resumeStreamSignal = oldWindow, oldSignal
			}
		}
	}
	m.mu.Unlock()
	if err != nil && index >= 0 {
		m.logger.Printf("write to CLI session %s: %v", id, err)
	}
	return err
}

func (s *liveSession) removeSubmitted(id string) {
	s.submitted = slices.DeleteFunc(s.submitted, func(msg userMessage) bool { return msg.uuid == id })
}

func (s *liveSession) nextQueued() int {
	return slices.IndexFunc(s.queue, func(msg userMessage) bool { return !msg.heldOnly })
}

// removeQueued runs with both s.op and m.mu held.
func (s *liveSession) removeQueued(index int) {
	if s.queue[index].uuid == s.queueError {
		s.queueError = ""
	}
	s.queue = slices.Delete(s.queue, index, index+1)
}

func (s *liveSession) canFlush(p *process) bool {
	return s.proc == p && !p.stopping() && !s.running() && len(s.pending) == 0 &&
		!s.queuePaused && s.queueError == "" && s.nextQueued() >= 0
}

// scheduleFlush runs under m.mu. The stdout reader must keep draining stdout
// while a queued stdin write is in progress.
func (m *Manager) scheduleFlush(s *liveSession, p *process) {
	if s.flushing || !s.canFlush(p) {
		return
	}
	s.flushing = true
	go func() {
		s.op.Lock()
		defer s.op.Unlock()
		m.mu.Lock()
		s.flushing = false
		// A new process may have replaced the one that scheduled this flush.
		current := s.proc
		ready := current != nil && s.canFlush(current)
		index := s.nextQueued()
		m.mu.Unlock()
		if ready {
			_ = m.writeQueued(context.Background(), s, current, index)
		}
	}()
}
