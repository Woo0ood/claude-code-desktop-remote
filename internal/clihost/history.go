package clihost

import (
	"context"
	"slices"
	"time"

	"ccdr/internal/sessions"
)

type fileRewindReply struct {
	CanRewind bool     `json:"canRewind"`
	Error     string   `json:"error,omitempty"`
	Files     []string `json:"filesChanged,omitempty"`
	Added     *int     `json:"insertions,omitempty"`
	Removed   *int     `json:"deletions,omitempty"`
}

func rewindFiles(ctx context.Context, p *process, id string, dryRun bool) (fileRewindReply, error) {
	var reply fileRewindReply
	err := p.control(ctx, controlTimeout, map[string]any{
		"subtype": "rewind_files", "user_message_id": id, "dry_run": dryRun,
	}, &reply)
	return reply, err
}

// historyBusy is checked under m.mu. Held messages are safe because s.op
// serializes their delivery with history changes.
func (s *liveSession) historyBusy() bool { return s.running() || len(s.pending) != 0 }

func (m *Manager) historyState(s *liveSession) (record, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return s.record, s.historyBusy()
}

func transcriptSession(r record) sessions.Session {
	return sessions.Session{CLIID: r.activeCLI(), CWD: r.CWD}
}

func (m *Manager) canRewind(ctx context.Context, id, target string) (bool, error) {
	s := m.session(id)
	if s == nil || !validUUID(target) {
		return false, nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	r, busy := m.historyState(s)
	if busy || r.Imported || checkWorkingDirectory(r.CWD) != nil {
		return false, nil
	}
	point, found, err := m.transcripts.RewindPoint(ctx, transcriptSession(r), target)
	if err != nil || !found || !canUseRewindPoint(point) {
		return false, err
	}
	m.mu.Lock()
	p, busy := s.liveProcess(), s.historyBusy()
	m.mu.Unlock()
	if busy {
		return false, nil
	}
	if p == nil {
		// A transcript prompt is a candidate. The confirmed rewind checks
		// whether the CLI has a file checkpoint for it after resuming.
		return true, nil
	}
	reply, err := rewindFiles(ctx, p, target, true)
	return reply.CanRewind && reply.Error == "", err
}

func historyError(code string) map[string]any { return map[string]any{"error": code} }

func canUseRewindPoint(point sessions.HistoryPoint) bool {
	return point.Prompt != nil && !point.Compacted && (point.Before == "" || validUUID(point.Before))
}

func (r record) pendingFork() resumeOptions {
	if n := len(r.RewindHistory); n != 0 {
		edge := r.RewindHistory[n-1]
		if edge.ForkPoint == "" {
			return resumeOptions{}
		}
		return forkResume(edge.Parent, edge.ForkPoint)
	}
	return forkResume(r.ForkResumeID, r.ForkResumeAt)
}

func (m *Manager) rewind(ctx context.Context, id, target string) (map[string]any, error) {
	s := m.session(id)
	if s == nil {
		return historyError("NO_SUCH_SESSION"), nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	r, busy := m.historyState(s)
	if busy {
		return historyError("REWIND_RUNNING"), nil
	}
	failed := historyError("REWIND_UNAVAILABLE")
	if !validUUID(target) {
		return failed, nil
	}
	if err := checkWorkingDirectory(r.CWD); err != nil {
		return failed, err
	}
	if r.Imported {
		return failed, nil
	}
	point, found, err := m.transcripts.RewindPoint(ctx, transcriptSession(r), target)
	if err != nil || !found || !canUseRewindPoint(point) {
		return failed, err
	}
	p, err := m.ensureProcess(ctx, s)
	if err != nil {
		return failed, err
	}
	dry, err := rewindFiles(ctx, p, target, true)
	if err != nil || !dry.CanRewind || dry.Error != "" {
		return failed, err
	}
	if _, busy := m.historyState(s); busy {
		return historyError("REWIND_RUNNING"), nil
	}
	// Resuming for the dry run can itself update the transcript. Check the
	// current history before submitting the file restore.
	point, found, err = m.transcripts.RewindPoint(ctx, transcriptSession(r), target)
	if err != nil || !found || !canUseRewindPoint(point) {
		return failed, err
	}
	if err := ctx.Err(); err != nil {
		return failed, err
	}
	// Once the file restore is submitted, finish even if the client leaves.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), handshakeTimeout+stopGrace+3*controlTimeout)
	defer cancel()
	restored, err := rewindFiles(finish, p, target, false)
	partial := point.Bash || err != nil || !restored.CanRewind || restored.Error != "" ||
		slices.ContainsFunc(dry.Files, func(path string) bool { return !slices.Contains(restored.Files, path) })
	if err != nil {
		m.logger.Printf("restore files for rewound CLI session %s: %v", id, err)
	}

	p.stop()
	if err := waitForHalt(finish, p.done, stopGrace+time.Second); err != nil {
		return failed, err
	}
	limit := m.resumeToDismiss(finish, s, r)
	m.mu.Lock()
	r = s.record
	r.dismissLimit(limit)
	r.dismissLimit(point.Before)
	r.RewindHistory = append(slices.Clone(r.RewindHistory), rewindEdge{
		Parent: r.activeCLI(), Child: uuid(), ForkPoint: point.Before, At: time.Now().UnixMilli(),
		FilesRestoredPartly: partial,
	})
	r.clearHistoryMetadata()
	err = m.updateRecord(s, r)
	if err == nil {
		s.queuePaused = true
		s.resume = resumeWindow{}
	}
	m.mu.Unlock()
	if err != nil {
		return failed, err
	}

	if _, err := m.startProcess(finish, s, r, r.pendingFork()); err != nil {
		// The persisted edge makes the next send retry the launch without
		// repeating the file restore, and still allows undo.
		m.logger.Printf("restart rewound CLI session %s: %v", id, err)
	}
	m.transcripts.InvalidateList()

	reply := map[string]any{"prefill": *point.Prompt}
	if partial {
		reply["filesRestoredPartly"] = true
	}
	return reply, nil
}

// confirmRewindID runs under m.mu. The stream may emit init before the
// handshake returns or defer it until the first prompt.
func (m *Manager) confirmRewindID(s *liveSession, p *process) bool {
	r := s.record
	if p.rewindID == "" || p.initSessionID == "" || r.activeCLI() != p.rewindID {
		return false
	}
	p.rewindID = ""
	if r.ownsCLI(p.initSessionID) && p.initSessionID != r.activeCLI() {
		m.logger.Printf("rewound CLI session %s reported a previous session id", r.SessionID)
		return false
	}
	r.RewindHistory = slices.Clone(r.RewindHistory)
	r.RewindHistory[len(r.RewindHistory)-1].Child = p.initSessionID
	r.CLISessionID = p.initSessionID
	m.logRecord(s, r)
	return true
}

func (r *record) clearHistoryMetadata() {
	r.LastAssistant, r.PromptSuggestion, r.PostTurnSummary, r.ContextUsage = "", "", nil, nil
	r.LastActivityAt = time.Now().UnixMilli()
	r.TurnStopped = false
}

func (m *Manager) undoRewind(ctx context.Context, id string) (map[string]any, error) {
	s := m.session(id)
	if s == nil {
		return historyError("NO_SUCH_SESSION"), nil
	}
	s.op.Lock()
	defer s.op.Unlock()
	r, busy := m.historyState(s)
	failed := historyError("UNDO_UNAVAILABLE")
	if r.Imported || len(r.RewindHistory) == 0 {
		return failed, nil
	}
	if err := checkWorkingDirectory(r.CWD); err != nil {
		return failed, err
	}
	if busy {
		return historyError("REWIND_RUNNING"), nil
	}
	edge := r.RewindHistory[len(r.RewindHistory)-1]
	if _, found := m.transcripts.TranscriptPath(sessions.Session{CLIID: edge.Parent, CWD: r.CWD}); !found {
		return failed, nil
	}
	m.mu.Lock()
	if s.historyBusy() {
		m.mu.Unlock()
		return historyError("REWIND_RUNNING"), nil
	}
	p := s.lastProcess
	if p != nil {
		p.stop()
	}
	m.mu.Unlock()
	if p != nil {
		if err := waitForHalt(ctx, p.done, stopGrace+time.Second); err != nil {
			return failed, err
		}
	}
	limit := m.resumeToDismiss(ctx, s, r)
	m.mu.Lock()
	r = s.record
	r.dismissLimit(limit)
	r.CLISessionID = edge.Parent
	r.RewindHistory = r.RewindHistory[:len(r.RewindHistory)-1]
	r.clearHistoryMetadata()
	err := m.updateRecord(s, r)
	if err == nil {
		s.queuePaused = true
		s.resume = resumeWindow{}
	}
	m.mu.Unlock()
	if err != nil {
		return failed, err
	}
	m.transcripts.InvalidateList()
	return map[string]any{}, nil
}

func (m *Manager) fork(ctx context.Context, id, target string) (map[string]any, error) {
	parent := m.session(id)
	if parent == nil {
		return historyError("NO_SUCH_SESSION"), nil
	}
	parent.op.Lock()
	defer parent.op.Unlock()
	r, busy := m.historyState(parent)
	if busy {
		return historyError("REWIND_RUNNING"), nil
	}
	failed := historyError("FORK_UNAVAILABLE")
	row := transcriptSession(r)
	if _, exists := m.transcripts.TranscriptPath(row); !exists {
		return failed, nil
	}
	if target != "" {
		_, found, err := m.transcripts.HistoryPoint(ctx, row, target)
		if err != nil || !found || !validUUID(target) {
			return failed, err
		}
	}
	if _, busy := m.historyState(parent); busy {
		return historyError("REWIND_RUNNING"), nil
	}

	limit := m.resumeToDismiss(ctx, parent, r)
	resume := forkResume(r.activeCLI(), target)
	cliID, now := uuid(), time.Now().UnixMilli()
	r = record{
		SessionID: "local_" + cliID, CLISessionID: cliID, Title: r.Title, TitleSource: r.TitleSource,
		CWD: r.CWD, OriginCWD: r.OriginCWD, Branch: r.Branch, Model: r.Model, Effort: r.Effort,
		PermissionMode: r.PermissionMode, AdditionalDirs: r.AdditionalDirs, CreatedAt: now, LastActivityAt: now,
		ForkedFrom: id, ForkResumeID: resume.id, ForkResumeAt: resume.at,
		DeliveredLimits: r.DeliveredLimits, DismissedLimits: r.DismissedLimits,
	}
	r.dismissLimit(limit)
	r.dismissLimit(target)
	child := &liveSession{record: r}
	p, err := m.startProcess(ctx, child, r, resume)
	if err != nil {
		return failed, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || p.stopping() {
		p.stop()
		return failed, nil
	}
	if err := child.record.save(m.dir); err != nil {
		p.stop()
		return failed, err
	}
	m.records[r.SessionID] = child
	if limit != "" {
		next := parent.record
		next.dismissLimit(limit)
		m.logRecord(parent, next)
		parent.resume = resumeWindow{}
	}
	return map[string]any{"sessionId": r.SessionID}, nil
}
