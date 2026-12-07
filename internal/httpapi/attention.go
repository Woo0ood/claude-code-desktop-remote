package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
	"ccdr/internal/store"
)

const (
	attentionPollBudget = 2 * time.Second
	approvalPeekBudget  = 20 * time.Second
	approvalRecheck     = 20 * time.Second
	attentionPeekLimit  = 4
	doneFreshness       = 10 * time.Minute
	doneRetention       = 7 * 24 * time.Hour
	doneBurstWindow     = time.Minute
	// doneSettle is how long a finished turn must stay finished before it is announced: Claude often picks a
	// turn up again by itself (a background task ended, a queued message), and that turn was not over.
	doneSettle     = 5 * time.Second
	pushQueueLimit = 256
)

var apiSessionTitle = regexp.MustCompile(`^\s*API\s*[:·]`)

type attentionAlert struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Tag   string `json:"tag"`
	URL   string `json:"url"`
}

type attentionPush struct {
	attentionAlert
	Renotify           bool               `json:"renotify"`
	RequireInteraction bool               `json:"requireInteraction,omitempty"`
	Actions            *[]attentionAction `json:"actions,omitempty"`
	Risk               *string            `json:"risk"`
}

type attentionAction struct {
	Action string `json:"action"`
	Title  string `json:"title"`
	Raw    string `json:"raw"`
}

type attentionBurst struct {
	tag    string
	last   time.Time
	ids    map[string]bool
	titles []string
}

// coalesce merges notices of different sessions finishing within a minute into one. A session's own notices
// keep its tag, so a newer one replaces the older instead of piling up.
func (b *attentionBurst) coalesce(alert attentionAlert, now time.Time) attentionPush {
	if b.tag == "" || now.Sub(b.last) > doneBurstWindow {
		*b = attentionBurst{tag: fmt.Sprintf("done-%d", now.UnixMilli()), ids: make(map[string]bool)}
	}
	b.last = now
	if !b.ids[alert.ID] {
		b.ids[alert.ID] = true
		if len(b.titles) == 4 {
			b.titles = b.titles[1:]
		}
		b.titles = append(b.titles, prefixText(alert.Title, 40))
	}
	if len(b.ids) == 1 {
		return attentionPush{attentionAlert: alert, Renotify: true}
	}
	alert.Tag = b.tag
	alert.Title = fmt.Sprintf("%d sessions finished", len(b.ids))
	alert.Body = strings.Join(b.titles, " · ")
	if len(b.ids) > len(b.titles) {
		alert.Body = "… " + alert.Body
	}
	alert.URL = "/"
	return attentionPush{attentionAlert: alert, Renotify: true}
}

type attentionObservation struct {
	row     sessions.Session
	running bool
	done    bool
	ask     *attentionAsk
	// idleSince is when the session was first seen finished with nothing announced yet (see doneSettle).
	idleSince time.Time
}

type attentionAsk struct {
	announce     bool
	checking     bool
	checkedAt    time.Time
	stamp        sessions.Stamp
	promptID     string
	transcriptID string
}

type attentionPeek struct {
	id           string
	ask          *attentionAsk
	permission   Permission
	transcriptID string
}

type attentionMonitor struct {
	push     *PushAPI
	read     *ReadAPI
	peek     func(context.Context, string) (Permission, error)
	warmed   bool
	last     map[string]attentionObservation
	results  chan attentionPeek
	inFlight int
	workers  sync.WaitGroup

	queue chan any
	burst attentionBurst
	// announced is the last turn summary announced (or passed over) per session.
	announced map[string]string
	// settling: a finished turn waits out doneSettle; poll at the stream rate until it is announced.
	settling bool
}

// SetAttention supplies the shared Phase 1 read state and the read-only
// permission lookup. Call it before starting Run.
func (p *PushAPI) SetAttention(read *ReadAPI, peek func(context.Context, string) (Permission, error)) {
	p.attentionRead, p.peekPermission = read, peek
}

// Run samples attention until ctx is canceled. Provider I/O and approval reads
// run independently of the poll and the SSE writer.
func (p *PushAPI) Run(ctx context.Context) {
	if p.attentionRead == nil {
		return
	}
	m := attentionMonitor{
		push: p, read: p.attentionRead, peek: p.peekPermission,
		results: make(chan attentionPeek, attentionPeekLimit), queue: make(chan any, pushQueueLimit),
		announced: make(map[string]string),
	}
	m.workers.Go(func() { m.deliver(ctx) })
	defer m.workers.Wait()

	lastPoll := time.Now()
	m.poll(ctx, lastPoll)
	// A short timer also notices a newly attached client during the quiet
	// interval without adding another consumer to the stream poller's wake channel.
	ticker := time.NewTicker(streamPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case result := <-m.results:
			m.finishPeek(result)
		case now := <-ticker.C:
			hub := &m.read.streams
			hub.mu.Lock()
			hasClients := len(hub.subs) > 0
			hub.mu.Unlock()
			if hasClients || m.settling || now.Sub(lastPoll) >= streamPingInterval {
				lastPoll = now
				m.poll(ctx, now)
			}
		}
	}
}

func (m *attentionMonitor) poll(ctx context.Context, now time.Time) {
	m.push.count()
	ctxPoll, cancel := context.WithTimeout(ctx, attentionPollBudget)
	defer cancel()
	snapshot := m.read.snapshot()
	if snapshot == nil {
		return
	}
	rows, err := m.read.sessions.List(ctxPoll, false)
	if err != nil {
		return
	}
	dots := make(map[string]desktop.SnapshotRow, len(snapshot.Sessions))
	for _, dot := range snapshot.Sessions {
		dots[dot.SessionID] = dot
	}
	next := make(map[string]attentionObservation, len(dots))
	var done []attentionAlert
	stamps := make(map[string]time.Time)
	for _, row := range rows {
		if ctxPoll.Err() != nil {
			return
		}
		dot, visible := dots[row.ID]
		if !visible || row.Archived || dot.IsArchived || apiSessionTitle.MatchString(row.Title) ||
			apiSessionTitle.MatchString(dot.Title) {
			continue
		}
		prior := m.last[row.ID]
		state := attentionObservation{row: row, running: dot.Running}
		seen := !dot.Running && m.read.turnSeen(row)
		// Settled: finished, and seen so already on an earlier poll (see doneSettle).
		settled := func() bool {
			state.idleSince = prior.idleSince
			if state.idleSince.IsZero() || prior.running {
				state.idleSince = now
			}
			return now.Sub(state.idleSince) >= doneSettle
		}
		// Fresh: the transcript moved since the last notice, recently (a restart does not announce old turns).
		fresh := func() bool {
			stamp, ok := m.read.sessions.Stamp(row)
			if ok && !stamp.Modified.After(now) && now.Sub(stamp.Modified) <= doneFreshness &&
				stamp.Modified.After(m.push.doneStamps[row.ID]) {
				stamps[row.ID] = stamp.Modified
				return true
			}
			return false
		}
		switch sum := dot.Summary; {
		case dot.Awaiting && !seen:
			state.ask = prior.ask
			if state.ask == nil {
				state.ask = &attentionAsk{announce: m.warmed}
			}
		case sum != nil:
			// As Claude Desktop does: one notice per finished turn, from Claude Code's summary of it.
			if dot.Running || sum.Turn == m.announced[row.ID] {
				break
			}
			if !m.warmed || seen {
				m.announced[row.ID] = sum.Turn
				break
			}
			if !settled() {
				break
			}
			m.announced[row.ID] = sum.Turn
			kind := "done"
			if summaryNeedsYou(sum) {
				kind = "awaiting"
			}
			if m.push.attentionEnabled(kind) && fresh() {
				done = append(done, summaryAlert(row, sum, kind))
			}
		case dot.Unread && !seen || prior.running && !dot.Running || !prior.idleSince.IsZero() && !dot.Running:
			// A Claude that writes no turn summary: the same, from the session going idle.
			if prior.done {
				state.done = true
				break
			}
			if !m.warmed {
				state.done = true
				break
			}
			if !settled() {
				break
			}
			state.done = true
			if m.push.attentionEnabled("done") && fresh() {
				done = append(done, sessionAlert(row, "done"))
			}
		}
		next[row.ID] = state
	}
	if ctxPoll.Err() != nil {
		return
	}
	m.last, m.warmed = next, true
	m.settling = false
	for _, state := range next {
		if !state.idleSince.IsZero() && !state.done {
			m.settling = true
		}
	}
	if m.push.saveDoneStamps(now, stamps) {
		for _, alert := range done {
			m.emit(alert, m.burst.coalesce(alert, now))
		}
	} else {
		for _, alert := range done {
			// Preserve the trigger for a later poll if the durable mark failed.
			state := m.last[alert.ID]
			state.running, state.done = true, false
			m.last[alert.ID] = state
		}
	}
	m.startPeeks(ctx, now)
}

func (m *attentionMonitor) startPeeks(ctx context.Context, now time.Time) {
	var pending []attentionObservation
	for _, state := range m.last {
		if state.ask != nil && !state.ask.checking {
			pending = append(pending, state)
		}
	}
	slices.SortFunc(pending, func(a, b attentionObservation) int {
		return cmp.Or(a.ask.checkedAt.Compare(b.ask.checkedAt), strings.Compare(a.row.ID, b.row.ID))
	})
	for _, state := range pending {
		if ctx.Err() != nil {
			return
		}
		row, ask := state.row, state.ask
		if m.inFlight == attentionPeekLimit {
			// A new ask can still get its basic notice while the read slots are busy.
			if ask.announce {
				ask.announce = false
				m.emitAwaiting(row, Permission{})
			}
			continue
		}
		stamp, _ := m.read.sessions.Stamp(row)
		if stamp == ask.stamp && now.Sub(ask.checkedAt) < approvalRecheck {
			continue
		}
		ask.checking, ask.checkedAt, ask.stamp = true, now, stamp
		m.inFlight++
		m.workers.Go(func() {
			ctxPeek, cancel := context.WithTimeout(ctx, approvalPeekBudget)
			defer cancel()
			result := attentionPeek{id: row.ID, ask: ask}
			if m.peek != nil {
				permission, err := m.peek(ctxPeek, row.ID)
				if err == nil && ctxPeek.Err() == nil && permission.Here == row.ID {
					result.permission = permission
					result.transcriptID = permission.transcriptID
				}
			}
			if result.permission.promptID == "" && ctxPeek.Err() == nil {
				if question := m.read.sessions.PendingQuestionContext(ctxPeek, row); question != nil {
					result.transcriptID = question.ID
				} else if calls := m.read.openCalls(ctxPeek, row); len(calls) != 0 {
					result.transcriptID = calls[len(calls)-1].ID
				}
			}
			select {
			case m.results <- result:
			case <-ctx.Done():
			}
		})
	}
}

func (m *attentionMonitor) finishPeek(result attentionPeek) {
	m.inFlight--
	ask := result.ask
	ask.checking = false
	state := m.last[result.id]
	if state.ask != ask {
		return
	}
	id, transcriptID := result.permission.promptID, result.transcriptID
	var changed bool
	if id != "" && ask.promptID != "" {
		changed = id != ask.promptID
	} else if transcriptID != "" && ask.transcriptID != "" {
		changed = transcriptID != ask.transcriptID
		if changed {
			// The transcript has taken over from a lost bridge read. Seed a
			// fresh bridge identity on reconnect for the same transcript call.
			ask.promptID = ""
		}
	}
	if ask.announce || changed {
		m.emitAwaiting(state.row, result.permission)
	}
	ask.announce = false
	ask.promptID = cmp.Or(id, ask.promptID)
	ask.transcriptID = cmp.Or(transcriptID, ask.transcriptID)
}

// summaryNeedsYou is Claude Desktop's reading of a turn summary: blocked, waiting on input or failed.
func summaryNeedsYou(sum *desktop.TurnSummary) bool {
	return sum.Category == "blocked" || sum.Category == "need_input" || sum.Category == "failed"
}

// summaryAlert says what Claude wrote about the turn: what it needs from the user, or how it went.
func summaryAlert(row sessions.Session, sum *desktop.TurnSummary, kind string) attentionAlert {
	alert := sessionAlert(row, kind)
	text := sum.Detail
	if kind == "awaiting" && strings.TrimSpace(sum.Action) != "" {
		text = sum.Action
	}
	if text = singleLine(text); text != "" {
		alert.Body = prefixText(text, 180)
	}
	return alert
}

func sessionAlert(row sessions.Session, kind string) attentionAlert {
	body := "Finished"
	if kind == "awaiting" {
		body = "Needs your input"
	}
	if row.CWD != "" {
		body += " · " + filepath.Base(row.CWD)
	}
	return attentionAlert{
		ID: row.ID, Kind: kind, Title: prefixText(cmp.Or(row.Title, row.ID), 80),
		Body: body, Tag: "sess-" + row.ID, URL: "/?s=" + strings.ReplaceAll(url.QueryEscape(row.ID), "+", "%20"),
	}
}

func (m *attentionMonitor) emitAwaiting(row sessions.Session, permission Permission) {
	if !m.push.attentionEnabled("awaiting") {
		return
	}
	alert := sessionAlert(row, "awaiting")
	if permission.Present {
		payload := approvalAlert(alert, permission)
		m.emit(payload.attentionAlert, payload)
		return
	}
	m.emit(alert, alert)
}

func approvalAlert(alert attentionAlert, permission Permission) attentionPush {
	request := singleLine(permission.Request)
	riskText := request
	for _, option := range permission.Options {
		riskText += " " + option.Label
	}
	risk := approvalRisk(riskText)
	actions := make([]attentionAction, 0, 2)
	for _, kind := range []string{"allow", "deny"} {
		if kind == "allow" && risk != nil {
			continue
		}
		for _, option := range permission.Options {
			if option.Kind == kind {
				actions = append(actions, attentionAction{kind, prefixText(option.Label, 30), cmp.Or(option.Raw, option.Label)})
				break
			}
		}
	}
	alert.Kind = "approval"
	alert.Title = "Approval needed · " + prefixText(alert.Title, 60)
	alert.Body = prefixText(request, 260)
	if risk != nil {
		alert.Body += fmt.Sprintf(" · %q: open Claude Code Desktop Remote to read it all and answer", *risk)
	}
	alert.Tag = "approval-" + alert.ID
	return attentionPush{attentionAlert: alert, Renotify: true, RequireInteraction: true, Actions: &actions, Risk: risk}
}

func (m *attentionMonitor) emit(alert attentionAlert, payload any) {
	m.read.Publish(nil, "alert", alert)
	select {
	case m.queue <- payload:
	default:
		m.push.logger.Print("push: attention delivery queue full")
		m.push.recordAttentionDelivery(pushDelivery{targets: m.push.count()})
	}
}

func (m *attentionMonitor) deliver(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case payload := <-m.queue:
			result := m.push.sendPush(ctx, payload)
			if ctx.Err() == nil {
				m.push.recordAttentionDelivery(result)
			}
		}
	}
}

func (p *PushAPI) saveDoneStamps(now time.Time, added map[string]time.Time) bool {
	cutoff := now.Add(-doneRetention)
	old := false
	for _, stamp := range p.doneStamps {
		if stamp.Before(cutoff) {
			old = true
			break
		}
	}
	if !old && len(added) == 0 {
		return true
	}
	next := make(map[string]time.Time, len(p.doneStamps)+len(added))
	for id, stamp := range p.doneStamps {
		if !stamp.Before(cutoff) {
			next[id] = stamp
		}
	}
	for id, stamp := range added {
		next[id] = stamp
	}
	if err := store.WriteJSON(p.donePath, next); err != nil {
		p.logger.Print("push: could not save completion stamps")
		return false
	}
	p.doneStamps = next
	return true
}
