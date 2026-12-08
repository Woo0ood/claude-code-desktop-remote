package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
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
	// attentionPollInterval keeps notices close to the turn's end whether or not a client is open, as Claude
	// Desktop's are: the snapshot they come from refreshes every second.
	attentionPollInterval = time.Second
	// doneSettle is how long a finished turn must stay finished before it is announced: Claude often picks a
	// turn up again by itself (a background task ended, a queued message), and that turn was not over.
	doneSettle = 2 * time.Second
	// summaryWait is how long Claude Desktop waits for Claude Code's summary of a finished turn before it
	// announces the turn without one.
	summaryWait    = 5 * time.Second
	pushQueueLimit = 256
)

var apiSessionTitle = regexp.MustCompile(`^\s*API\s*[:·]`)

// attentionAlert is one notice. Kind is done, awaiting, question, approval or device-paired. Title and Body are
// the notice in English as Claude Desktop words it; Detail, Session and Approval are its parts, so the client
// can show it in the reader's language.
type attentionAlert struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Tag   string `json:"tag"`
	URL   string `json:"url"`
	// Detail is what Claude wrote: its summary of the turn, what it needs from you, or its question. Empty
	// when it wrote nothing, and the notice says so in stock words.
	Detail   string          `json:"detail,omitempty"`
	Session  string          `json:"session,omitempty"`
	Approval *approvalNotice `json:"approval,omitempty"`
}

type attentionPush struct {
	attentionAlert
	Renotify           bool `json:"renotify"`
	RequireInteraction bool `json:"requireInteraction,omitempty"`
	// Silent: as in Claude Desktop, a finished turn is a quiet notice; one that needs you makes a sound.
	Silent  bool               `json:"silent,omitempty"`
	Actions *[]attentionAction `json:"actions,omitempty"`
	Risk    *string            `json:"risk"`
}

type attentionAction struct {
	Action string `json:"action"`
	Title  string `json:"title"`
	Raw    string `json:"raw"`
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
	question     string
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
	// announced is the last turn summary announced (or passed over) per session.
	announced map[string]string
	// summarized: sessions seen with a turn summary. As in Claude Desktop, a turn of theirs that ends without
	// one is announced as finished; one from a Claude that never writes them, as waiting for you.
	summarized map[string]bool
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
		announced: make(map[string]string), summarized: make(map[string]bool),
	}
	m.workers.Go(func() { m.deliver(ctx) })
	defer m.workers.Wait()

	m.poll(ctx, time.Now())
	// Poll at the snapshot's own rate, client or no client: a phone in a pocket has no page open.
	ticker := time.NewTicker(attentionPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case result := <-m.results:
			m.finishPeek(result)
		case now := <-ticker.C:
			m.poll(ctx, now)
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
		sum := dot.Summary
		if sum != nil {
			m.summarized[row.ID] = true
		}
		// idleFor: how long the session has been finished, counted from the first poll that saw it so.
		idleFor := func() time.Duration {
			state.idleSince = prior.idleSince
			if state.idleSince.IsZero() || prior.running {
				state.idleSince = now
			}
			return now.Sub(state.idleSince)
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
		switch {
		case dot.Awaiting && !seen:
			state.ask = prior.ask
			if state.ask == nil {
				state.ask = &attentionAsk{announce: m.warmed}
			}
		case dot.Running:
		case sum != nil && sum.Turn != m.announced[row.ID]:
			// As Claude Desktop does: one notice per finished turn, from Claude Code's summary of it.
			state.done = true
			if !m.warmed || seen || prior.done && prior.row.TurnMark == row.TurnMark {
				// The same turn went out without its summary, which came late. Desktop does not announce it twice.
				m.announced[row.ID] = sum.Turn
				break
			}
			if idleFor() < doneSettle {
				state.done = false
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
		case dot.Unread && !seen || prior.running || !prior.idleSince.IsZero():
			// The turn ended and its summary has not come (yet).
			if prior.done || !m.warmed || seen {
				state.done = true
				break
			}
			if idleFor() < summaryWait {
				break
			}
			state.done = true
			kind := "done"
			if !m.summarized[row.ID] {
				kind = "awaiting"
			}
			if m.push.attentionEnabled(kind) && fresh() {
				done = append(done, sessionAlert(row, kind))
			}
		default:
			state.done = prior.done
		}
		next[row.ID] = state
	}
	if ctxPoll.Err() != nil {
		return
	}
	m.last, m.warmed = next, true
	if m.push.saveDoneStamps(now, stamps) {
		for _, alert := range done {
			// Each session its own notice, as in Claude Desktop; a newer one for the same session replaces it.
			m.emit(alert, attentionPush{attentionAlert: alert, Renotify: true, Silent: alert.Kind == "done"})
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
				m.emitAwaiting(row, Permission{}, "")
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
					result.question = permission.question
				}
			}
			if result.permission.promptID == "" && ctxPeek.Err() == nil {
				if question := m.read.sessions.PendingQuestionContext(ctxPeek, row); question != nil {
					result.transcriptID = question.ID
					if len(question.Questions) != 0 {
						result.question = question.Questions[0].Question
					}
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
		m.emitAwaiting(state.row, result.permission, result.question)
	}
	ask.announce = false
	ask.promptID = cmp.Or(id, ask.promptID)
	ask.transcriptID = cmp.Or(transcriptID, ask.transcriptID)
}

// summaryNeedsYou is Claude Desktop's reading of a turn summary: blocked, waiting on input or failed.
func summaryNeedsYou(sum *desktop.TurnSummary) bool {
	return sum.Category == "blocked" || sum.Category == "need_input" || sum.Category == "failed"
}

// summaryAlert is Claude Desktop's turn-end notice: the session's title over what Claude wrote about the turn,
// or what it needs from you when it does.
func summaryAlert(row sessions.Session, sum *desktop.TurnSummary, kind string) attentionAlert {
	alert := sessionAlert(row, kind)
	detail := ""
	if kind == "awaiting" {
		detail = noticeProse(sum.Action, noticeLimit)
	}
	if detail == "" {
		detail = noticeProse(sum.Detail, noticeLimit)
	}
	if detail != "" {
		alert.Detail, alert.Body = detail, detail
	}
	return alert
}

// sessionAlert is a session's notice in Claude Desktop's stock words, for when Claude wrote none.
func sessionAlert(row sessions.Session, kind string) attentionAlert {
	body := noticeDone
	switch kind {
	case "awaiting":
		body = noticeAwaiting
	case "question":
		body = noticeQuestion
	}
	return attentionAlert{
		ID: row.ID, Kind: kind, Title: noticeTitle(row.Title), Body: body,
		Tag: "sess-" + row.ID, URL: "/?s=" + strings.ReplaceAll(url.QueryEscape(row.ID), "+", "%20"),
	}
}

func (m *attentionMonitor) emitAwaiting(row sessions.Session, permission Permission, question string) {
	if !m.push.attentionEnabled("awaiting") {
		return
	}
	var payload attentionPush
	question = cmp.Or(question, permission.question)
	switch {
	case permission.Present:
		payload = approvalAlert(row, permission)
	case permission.asksQuestion || question != "":
		// Claude Desktop shows the question itself.
		alert := sessionAlert(row, "question")
		if detail := noticeLine(question, noticeLimit); detail != "" {
			alert.Detail, alert.Body = detail, detail
		}
		alert.Tag = "question-" + row.ID
		payload = attentionPush{attentionAlert: alert, Renotify: true}
	default:
		payload = attentionPush{attentionAlert: sessionAlert(row, "awaiting"), Renotify: true}
	}
	m.emit(payload.attentionAlert, payload)
}

// approvalAlert is Claude Desktop's approval notice: the project as the title, "Allow Claude to run …?", and
// the session it is for.
func approvalAlert(row sessions.Session, permission Permission) attentionPush {
	riskText := singleLine(permission.Request)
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
	notice := permission.notice
	if notice.Body == "" {
		target := noticeLine(permission.Request, noticeTargetLimit)
		notice = approvalNotice{Target: target, Body: "Allow Claude to continue" + suffix(": ", target) + "?"}
	}
	alert := sessionAlert(row, "approval")
	alert.Title = noticeProject(row.CWD)
	alert.Session = noticeLine(row.Title, noticeLimit)
	alert.Approval = &notice
	alert.Body = notice.Body
	if risk != nil {
		alert.Body += fmt.Sprintf(" It contains %q: open Claude Code Desktop Remote to read it all before you answer.", *risk)
	}
	if alert.Session != "" {
		alert.Body += "\n" + alert.Session
	}
	alert.Tag = "approval-" + row.ID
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
