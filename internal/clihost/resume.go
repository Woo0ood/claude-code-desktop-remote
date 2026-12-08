package clihost

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

const (
	resumeMessage = "I hit my usage limit while you were working, but it has reset now. Please continue from where you left off."
	resumeDelay   = 90 * time.Second
	resumeExpiry  = 6 * time.Hour
	resumeRetry   = 45 * time.Second
	resumeRecheck = 30 * time.Second
	resumeSpacing = 12 * time.Second
	resumeTimeout = 240 * time.Second
	resumeCap     = 3
)

type resumeWindow struct {
	sessions.UsageLimit
	fireAt            time.Time
	attempts          int
	waitingForAccount bool
}

func (w resumeWindow) reset() time.Time { return time.Unix(w.ResetsAt, 0) }

type resumeDelivery struct {
	process  *process
	uuid     string
	window   sessions.UsageLimit
	deadline time.Time
}

type resumeState struct {
	CanChange        bool              `json:"canChange"`
	OffByOwnSettings bool              `json:"offByOwnSettings,omitempty"`
	OffByOrg         bool              `json:"offByOrg,omitempty"`
	Windows          []resumeStateItem `json:"windows"`
}

type resumeStateItem struct {
	ID      string `json:"id"`
	ResetMs int64  `json:"resetMs"`
	Armed   bool   `json:"armed"`
	Capped  bool   `json:"capped,omitempty"`
}

func (m *Manager) resumeStateLocked() resumeState {
	now := m.resumeNow()
	policy := m.syncResumeSetting(now)
	state := resumeState{
		CanChange: policy == "", OffByOwnSettings: policy == "off_by_own_settings",
		OffByOrg: policy == "off_by_org", Windows: []resumeStateItem{},
	}
	cli := m.cliSettings()
	for id, s := range m.records {
		w := s.resume
		if w.ResetsAt != 0 && !now.After(w.reset().Add(resumeExpiry)) &&
			(cli.ImportSDKSessions || !s.record.hiddenImport()) {
			state.Windows = append(state.Windows, resumeStateItem{
				ID: id, ResetMs: w.ResetsAt * 1000, Armed: !w.fireAt.IsZero() && s.resumeDelivery == nil,
				Capped: s.record.ResumeContinues >= resumeCap && s.resumeDelivery == nil,
			})
		}
	}
	slices.SortFunc(state.Windows, func(a, b resumeStateItem) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return state
}

func (m *Manager) armResume(id string, armed bool) (any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.resumeStateLocked()
	if !state.CanChange {
		return map[string]any{"status": "requested", "state": state}, nil
	}
	if !slices.ContainsFunc(state.Windows, func(w resumeStateItem) bool { return w.ID == id && !w.Capped }) {
		return map[string]string{"status": "changed"}, nil
	}
	if err := m.saveAutoContinue(armed); err != nil {
		return nil, err
	}
	state = m.resumeStateLocked()
	if armed && state.CanChange {
		m.rearmResumeWindows(m.resumeNow())
		state = m.resumeStateLocked()
	}
	m.wakeResumeWorker()
	return map[string]any{"status": "requested", "state": state}, nil
}

func (m *Manager) wakeResumeWorker() {
	select {
	case m.resumeWake <- struct{}{}:
	default:
	}
}

func (m *Manager) markResumeCheck(s *liveSession, hint bool) {
	if s.resumeStreamSignal {
		return
	}
	s.resumeDirty = true
	if hint {
		s.resumeHintUntil = m.resumeNow().Add(resumeRecheck)
	}
	m.wakeResumeWorker()
}

func (m *Manager) discoverResumeWindows(ctx context.Context, startup bool) {
	m.mu.Lock()
	var records []record
	for _, s := range m.records {
		if startup || (s.record.Imported && s.proc == nil && !s.resumeStreamSignal) {
			records = append(records, s.record)
		}
	}
	m.mu.Unlock()
	cutoff := m.resumeNow().Add(-2 * resumeExpiry)
	for _, r := range records {
		if ctx.Err() != nil {
			return
		}
		stamp, ok := m.transcripts.Stamp(transcriptSession(r))
		if ok && (stamp.Modified.After(cutoff) || time.UnixMilli(r.LastActivityAt).After(cutoff)) {
			m.mu.Lock()
			s := m.records[r.SessionID]
			m.markResumeCheck(s, false)
			m.mu.Unlock()
		}
	}
}

func (m *Manager) runResumeWorker(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.resumeWake:
		case <-ticker.C:
		}
		m.checkResumeWindows(ctx)
	}
}

func (m *Manager) checkResumeWindows(ctx context.Context) {
	m.mu.Lock()
	now := m.resumeNow()
	m.syncResumeSetting(now)
	cli := m.cliSettings()
	var candidates []*liveSession
	for _, s := range m.records {
		if pending := s.resumeDelivery; pending != nil && !now.Before(pending.deadline) {
			m.finishResumeDelivery(s, false, "answer_timeout")
		}
		if w := s.resume; w.ResetsAt != 0 && now.After(w.reset().Add(resumeExpiry)) {
			m.dropResume(s, "expired")
		}
		if !cli.ImportSDKSessions && s.record.hiddenImport() {
			continue
		}
		if s.resumeDirty || !s.resumeScanAt.IsZero() && !now.Before(s.resumeScanAt) ||
			m.resumeDue(s, now) {
			candidates = append(candidates, s)
		}
	}
	slices.SortFunc(candidates, func(a, b *liveSession) int {
		return cmp.Compare(a.record.SessionID, b.record.SessionID)
	})
	m.mu.Unlock()

	for _, s := range candidates {
		if ctx.Err() != nil {
			return
		}
		if s.op.TryLock() {
			m.checkResumeWindow(ctx, s)
			s.op.Unlock()
		}
	}
}

func (m *Manager) resumeDue(s *liveSession, now time.Time) bool {
	w := s.resume
	return s.resumeDelivery == nil && !w.fireAt.IsZero() && !now.Before(w.fireAt) &&
		!(w.waitingForAccount && w.reset().Before(m.resumeAccountReset) && now.Before(m.resumeAccountReady))
}

// checkResumeWindow runs under s.op, so user sends and session mutations
// cannot pass the checks and race the automatic stdin write.
func (m *Manager) checkResumeWindow(ctx context.Context, s *liveSession) {
	m.mu.Lock()
	r := s.record
	dirty := s.resumeDirty || !s.resumeScanAt.IsZero() && !m.resumeNow().Before(s.resumeScanAt)
	if dirty {
		s.resumeDirty = false
		s.resumeScanAt = time.Time{}
	}
	m.mu.Unlock()
	if dirty {
		m.scanResumeTail(ctx, s, r)
	}

	m.mu.Lock()
	if !m.resumeBeforeTail(s) {
		m.mu.Unlock()
		return
	}
	w := s.resume.UsageLimit
	last := s.lastProcess
	m.mu.Unlock()

	limit, err := m.transcripts.LatestUsageLimit(ctx, transcriptSession(r))
	m.mu.Lock()
	if !m.resumeBeforeTail(s) || w != s.resume.UsageLimit || !m.verifyResumeTail(s, limit.UsageLimit, err) {
		m.mu.Unlock()
		return
	}
	w = s.resume.UsageLimit
	m.mu.Unlock()

	var pid int
	if last != nil {
		pid = last.cmd.Process.Pid
	}
	if err := m.checkImported(ctx, r, pid, true); err != nil {
		reason := "active_session_check_unavailable"
		if errors.Is(err, desktop.ErrSessionActiveElsewhere) {
			reason = "active_elsewhere"
		}
		m.mu.Lock()
		if w == s.resume.UsageLimit && m.resumeBeforeTail(s) {
			m.deferResume(s, reason, m.resumeNow().Add(resumeRecheck))
		}
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	if w != s.resume.UsageLimit || !m.resumeBeforeTail(s) || !m.resumeAfterTail(s) {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	if err := checkWorkingDirectory(r.CWD); err != nil {
		m.mu.Lock()
		if w == s.resume.UsageLimit && m.resumeBeforeTail(s) {
			if errors.Is(err, desktop.ErrSessionFolderMissing) {
				m.disarmResume(s, "folder_gone")
			} else {
				m.deferResume(s, "folder_unavailable", m.resumeNow().Add(resumeRecheck))
			}
		}
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	if w != s.resume.UsageLimit || !m.resumeBeforeTail(s) || !m.resumeAfterTail(s) || !m.resumeCanSend(s) {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	p, err := m.ensureProcessForSend(ctx, s, true)
	if err != nil {
		m.mu.Lock()
		if w == s.resume.UsageLimit && m.resumeBeforeTail(s) {
			switch {
			case errors.Is(err, desktop.ErrSessionFolderMissing):
				m.disarmResume(s, "folder_gone")
			case errors.Is(err, errImportedUnavailable):
				m.deferResume(s, "transcript_unavailable", m.resumeNow().Add(resumeRecheck))
			default:
				m.deferResume(s, "process_unavailable", m.resumeNow().Add(resumeRecheck))
			}
		}
		m.mu.Unlock()
		return
	}

	// Initialization can take time. Check the tail and timer again before writing.
	limit, err = m.transcripts.LatestUsageLimit(ctx, transcriptSession(r))
	m.mu.Lock()
	if ctx.Err() != nil || s.liveProcess() != p || w != s.resume.UsageLimit ||
		!m.resumeBeforeTail(s) || !m.verifyResumeTail(s, limit.UsageLimit, err) ||
		!m.resumeAfterTail(s) || !m.resumeCanSend(s) {
		m.mu.Unlock()
		return
	}
	m.sendResume(ctx, s, p)
}

func (m *Manager) resumeBeforeTail(s *liveSession) bool {
	now := m.resumeNow()
	if m.closed || !m.resumeDue(s, now) {
		return false
	}
	m.syncResumeSetting(now)
	if !m.resumeDue(s, now) {
		return false
	}
	if now.After(s.resume.reset().Add(resumeExpiry)) {
		m.dropResume(s, "expired")
		return false
	}
	switch {
	case len(s.queue) != 0:
		m.disarmResume(s, "queued_or_held")
	case s.record.ResumeHardStopped:
		m.disarmResume(s, "stopped_until_person_sends")
	default:
		return true
	}
	return false
}

func (m *Manager) resumeAfterTail(s *liveSession) bool {
	if s.record.IsArchived {
		m.disarmResume(s, "archived")
		return false
	}
	return true
}

func (m *Manager) resumeCanSend(s *liveSession) bool {
	now := m.resumeNow()
	switch {
	case s.historyBusy() || s.flushing:
		m.deferResume(s, "turn_in_progress", now.Add(resumeRecheck))
	case s.resume.reset().Before(m.resumeAccountReset) && now.Before(m.resumeAccountReset):
		m.logResumeDecision(s, "account_limit")
		s.resume.waitingForAccount = true
	case now.Before(m.resumeLastSend.Add(resumeSpacing)):
		m.deferResume(s, "account_spacing", m.resumeLastSend.Add(resumeSpacing))
	default:
		return true
	}
	return false
}

func (m *Manager) verifyResumeTail(s *liveSession, limit sessions.UsageLimit, err error) bool {
	switch {
	case err != nil:
		m.deferResume(s, "transcript_unavailable", m.resumeNow().Add(resumeRecheck))
	case limit.ResetsAt != s.resume.ResetsAt || (s.resume.UUID != "" && limit.UUID != s.resume.UUID) ||
		slices.Contains(s.record.DeliveredLimits, limit.UUID) || slices.Contains(s.record.DismissedLimits, limit.UUID):
		m.dropResume(s, "transcript_advanced")
	default:
		s.resume.UUID = limit.UUID
		return true
	}
	return false
}

// sendResume is entered with m.mu and always releases it.
func (m *Manager) sendResume(ctx context.Context, s *liveSession, p *process) {
	now := m.resumeNow()
	w := s.resume
	next := s.record
	next.ResumeAttemptReset, next.ResumeAttempts = w.ResetsAt, w.attempts+1
	next.ResumeContinues++
	// Reserve durably before writing to stdin. A restart after an uncertain
	// write must not replay the same limit line or reset the session count.
	next.DeliveredLimits = append(slices.Clone(next.DeliveredLimits), w.UUID)
	if err := m.updateRecord(s, next); err != nil {
		m.deferResume(s, "reservation_failed", now.Add(resumeRecheck))
		m.mu.Unlock()
		return
	}
	s.resume.attempts++
	s.resume.fireAt = time.Time{}
	msg := userMessage{uuid: uuid(), body: resumeMessage}
	s.resumeDelivery = &resumeDelivery{process: p, uuid: msg.uuid, window: w.UsageLimit, deadline: now.Add(resumeTimeout)}
	s.resumeStreamSignal = false
	m.logResumeDecision(s, "attempt_started")
	err := m.writeUser(ctx, s, p, msg, -1)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resumeLastSend = m.resumeNow()
	if pending := s.resumeDelivery; err != nil && pending != nil && pending.uuid == msg.uuid {
		m.finishResumeDelivery(s, false, "write_failed")
	}
}

func (m *Manager) answerResume(s *liveSession, p *process) {
	if delivery := s.resumeDelivery; delivery != nil && delivery.process == p {
		if m.resumeNow().Before(delivery.deadline) {
			m.finishResumeDelivery(s, true, "answered")
		} else {
			m.finishResumeDelivery(s, false, "answer_timeout")
		}
	}
}

func (m *Manager) finishResumeDelivery(s *liveSession, delivered bool, reason string) {
	pending := s.resumeDelivery
	if pending == nil {
		return
	}
	s.resumeDelivery = nil
	if delivered {
		switch {
		case s.record.ResumeContinues >= resumeCap:
			m.disarmResume(s, "session_cap")
		case s.resume.UsageLimit == pending.window && !s.resumeDirty:
			m.dropResume(s, reason)
		default:
			m.logResumeDecision(s, reason)
		}
		return
	}
	m.logResumeDecision(s, reason)
	s.removeSubmitted(pending.uuid)
	next := s.record
	next.ResumeContinues--
	next.DeliveredLimits = slices.DeleteFunc(slices.Clone(next.DeliveredLimits), func(id string) bool {
		return id == pending.window.UUID
	})
	m.logRecord(s, next)
	if s.resume.ResetsAt == 0 {
		return
	}
	if s.resume.attempts >= resumeCap {
		m.disarmResume(s, "attempt_cap")
		return
	}
	if m.resumeEnabled && next.ResumeContinues < resumeCap && s.resume.fireAt.IsZero() {
		m.scheduleResume(s, m.resumeNow())
	}
}

func (m *Manager) scheduleResume(s *liveSession, now time.Time) {
	w := &s.resume
	w.waitingForAccount = false
	w.fireAt = maxTime(w.reset().Add(resumeDelay), now).Add(m.resumeJitter())
	if w.attempts > 0 {
		w.fireAt = maxTime(w.fireAt, now.Add(resumeRetry))
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (m *Manager) deferResume(s *liveSession, reason string, until time.Time) {
	m.logResumeDecision(s, reason)
	s.resume.waitingForAccount = false
	s.resume.fireAt = until
}

func (m *Manager) disarmResume(s *liveSession, reason string) {
	m.logResumeDecision(s, reason)
	s.resume.fireAt = time.Time{}
}

func (m *Manager) dropResume(s *liveSession, reason string) {
	m.logResumeDecision(s, reason)
	s.resume = resumeWindow{}
	next := s.record
	next.ResumeAttemptReset, next.ResumeAttempts = 0, 0
	if next.ResumeAttempts != s.record.ResumeAttempts {
		m.logRecord(s, next)
	}
}

func (m *Manager) logResumeDecision(s *liveSession, reason string) {
	m.logger.Printf("CLI usage-limit continuation session=%s reason=%s", s.record.SessionID, reason)
}

func (m *Manager) personSent(s *liveSession, previousLimit string) {
	r := s.record
	r.dismissLimit(previousLimit)
	r.ResumeHardStopped = false
	r.ResumeContinues = 0
	r.ResumeAttemptReset, r.ResumeAttempts = 0, 0
	if s.resumeDelivery != nil {
		// A manual promotion can bypass a pending automatic input.
		s.resumeDelivery = nil
	}
	if s.resume.ResetsAt != 0 {
		s.resume.attempts = 0
		if m.resumeEnabled {
			m.scheduleResume(s, m.resumeNow())
		}
	}
	if s.record.ResumeContinues != 0 || s.record.ResumeHardStopped ||
		s.record.ResumeAttempts != 0 || len(r.DismissedLimits) != len(s.record.DismissedLimits) {
		m.logRecord(s, r)
	}
}

func (m *Manager) observeResumeSignal(s *liveSession, info sessions.RateLimitInfo, id string) {
	s.resumeStreamSignal = true
	s.resumeDirty = false
	s.resumeHintUntil, s.resumeScanAt = time.Time{}, time.Time{}
	s.resumeStreamRevision++
	if info.Status != "" && info.Status != "rejected" {
		m.clearResumeAccountReset()
	}
	now := m.resumeNow()
	if !info.RejectsFiveHour() || !validResumeReset(info.ResetsAt, now) {
		if s.resume.ResetsAt != 0 {
			m.dropResume(s, "limit_closed")
		}
		return
	}
	reset := time.Unix(info.ResetsAt, 0)
	if reset.After(now) {
		m.setResumeAccountReset(reset)
	}
	if id == "" && s.resume.ResetsAt == info.ResetsAt {
		id = s.resume.UUID
		if p := s.resumeDelivery; p != nil && p.window.UUID == id {
			id = "" // The stream signal may precede the new transcript row.
		}
	}
	m.openResumeWindow(s, sessions.UsageLimit{UUID: id, ResetsAt: info.ResetsAt}, now)
	m.wakeResumeWorker()
}

func (m *Manager) setResumeAccountReset(reset time.Time) {
	if !reset.Equal(m.resumeAccountReset) {
		m.resumeAccountReset = reset
		m.resumeAccountReady = reset.Add(resumeDelay + m.resumeJitter())
	}
}

func (m *Manager) clearResumeAccountReset() {
	m.resumeAccountClearedAt = m.resumeNow()
	if !m.resumeAccountReset.IsZero() {
		m.resumeAccountReset, m.resumeAccountReady = time.Time{}, time.Time{}
		m.wakeResumeWorker()
	}
}

func validResumeReset(reset int64, now time.Time) bool {
	return reset > 0 && time.Unix(reset, 0).Sub(now).Abs() < resumeExpiry
}

func (m *Manager) openResumeWindow(s *liveSession, limit sessions.UsageLimit, now time.Time) {
	if limit == s.resume.UsageLimit || slices.Contains(s.record.DeliveredLimits, limit.UUID) ||
		slices.Contains(s.record.DismissedLimits, limit.UUID) {
		return
	}
	m.syncResumeSetting(now)
	attempts := s.resume.attempts
	previousReset := s.resume.ResetsAt
	if previousReset == 0 {
		previousReset, attempts = s.record.ResumeAttemptReset, s.record.ResumeAttempts
	}
	if time.Unix(previousReset, 0).Sub(time.Unix(limit.ResetsAt, 0)).Abs() > time.Hour {
		attempts = 0
	}
	s.resume = resumeWindow{UsageLimit: limit, attempts: attempts}
	switch {
	case s.record.ResumeContinues >= resumeCap:
		m.logResumeDecision(s, "session_cap")
	case attempts >= resumeCap:
		m.logResumeDecision(s, "attempt_cap")
	case m.resumeEnabled:
		m.scheduleResume(s, now)
	default:
		m.logResumeDecision(s, cmp.Or(m.resumePolicy.reason, "disabled"))
	}
}

// The transcript is a fallback when the current turn did not provide a
// structured stream signal. A newer stream decision wins over an in-flight read.
func (m *Manager) scanResumeTail(ctx context.Context, s *liveSession, r record) {
	m.mu.Lock()
	revision := s.resumeStreamRevision
	seen := s.resumeStreamSignal
	m.mu.Unlock()
	if seen {
		return
	}
	limit, err := m.transcripts.LatestUsageLimit(ctx, transcriptSession(r))
	m.mu.Lock()
	defer m.mu.Unlock()
	if revision != s.resumeStreamRevision || s.record.activeCLI() != r.activeCLI() {
		return
	}
	now := m.resumeNow()
	if err == nil && validResumeReset(limit.ResetsAt, now) &&
		!slices.Contains(s.record.DeliveredLimits, limit.UUID) && !slices.Contains(s.record.DismissedLimits, limit.UUID) {
		reset := time.Unix(limit.ResetsAt, 0)
		// A transcript can supply a session window even when a later live
		// response has cleared the account-wide limit.
		if reset.After(now) && reset.After(m.resumeAccountReset) &&
			(m.resumeAccountClearedAt.IsZero() || limit.Timestamp.After(m.resumeAccountClearedAt)) {
			m.setResumeAccountReset(reset)
		}
		m.openResumeWindow(s, limit.UsageLimit, now)
		s.resumeHintUntil = time.Time{}
		return
	}
	if now.Before(s.resumeHintUntil) {
		s.resumeScanAt = now.Add(time.Second)
	}
	if err == nil && s.resume.ResetsAt != 0 && s.record.ResumeContinues < resumeCap &&
		s.resume.fireAt.IsZero() && s.resumeDelivery == nil &&
		slices.Contains(s.record.DeliveredLimits, s.resume.UUID) {
		m.dropResume(s, "transcript_advanced")
	}
}

func (r *record) dismissLimit(id string) {
	if id != "" && !slices.Contains(r.DeliveredLimits, id) && !slices.Contains(r.DismissedLimits, id) {
		r.DismissedLimits = append(slices.Clone(r.DismissedLimits), id)
	}
}

// resumeToDismiss also checks disk in case the stream or startup scan has yet
// to publish the window. Callers hold s.op and persist the updated record.
func (m *Manager) resumeToDismiss(ctx context.Context, s *liveSession, r record) string {
	limit, err := m.transcripts.LatestUsageLimit(ctx, transcriptSession(r))
	if err == nil && limit.UUID != "" {
		return limit.UUID
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return s.resume.UUID
}
