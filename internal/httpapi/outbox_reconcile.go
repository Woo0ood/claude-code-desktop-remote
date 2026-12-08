package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

const (
	sendPoll       = 5 * time.Second
	sendSettle     = 8 * time.Second
	sendAccept     = time.Minute
	sendDeadline   = 3 * time.Minute
	sendSuspect    = 15 * time.Minute
	sendRetryUntil = 30 * time.Minute
	sendBusyCap    = 45 * time.Minute
)

type outboxRef struct {
	ID      string `json:"id"`
	Session string `json:"session"`
}

type transcriptLineID struct {
	File   string
	Offset int64
}

type sendLine struct {
	key  transcriptLineID
	at   time.Time
	uuid string
	text string
	user bool
}

type transcriptProof struct {
	window  sessions.TranscriptWindow
	lines   []sendLine
	invalid []int64
}

func loadSendProof(ctx context.Context, store *sessions.Store, session sessions.Session) transcriptProof {
	window, err := store.ReadTranscriptWindow(session, 2<<20)
	if err != nil {
		return transcriptProof{}
	}
	proof := transcriptProof{window: window}
	err = window.Visit(ctx, func(raw []byte, offset int64) {
		var row struct {
			Type, UUID, CommandUUID, Operation, SessionID string
			IsSidechain, IsMeta                           bool
			Timestamp                                     string
			Content                                       json.RawMessage
			Message                                       struct {
				Role    string
				Content json.RawMessage
			}
			Attachment struct {
				Type, UUID, Prompt string
				SourceUUID         string `json:"source_uuid"`
			}
		}
		if len(raw) == 0 {
			return
		}
		if !json.Valid(raw) {
			proof.invalid = append(proof.invalid, offset)
			return
		}
		if json.Unmarshal(raw, &row) != nil {
			proof.invalid = append(proof.invalid, offset)
			return
		}
		if row.IsSidechain || row.IsMeta || (row.SessionID != "" && row.SessionID != session.CLIID && row.SessionID != session.ID) {
			return
		}
		at, _ := time.Parse(time.RFC3339Nano, row.Timestamp)
		line := sendLine{key: transcriptLineID{window.End.File, offset}, at: at, uuid: row.UUID}
		switch {
		case row.Type == "user" && row.Message.Role == "user":
			line.user = true
			line.text = commandSendText(userSendText(row.Message.Content))
			// Tool results and other synthetic user rows do not establish a send.
			if strings.TrimSpace(line.text) == "" {
				return
			}
		case row.Type == "queue-operation":
			if row.Operation != "enqueue" && row.Operation != "remove" && row.Operation != "dequeue" {
				return
			}
			line.uuid = row.CommandUUID
			if row.Operation == "enqueue" {
				line.text = userSendText(row.Content)
			}
		case row.Type == "attachment" && row.Attachment.Type == "queued_command":
			if row.Attachment.UUID != "" {
				line.uuid = row.Attachment.UUID
			}
			// A message sent during a turn is taken into that turn: this attachment, naming the
			// queued message, is the only row that carries it to Claude (there is no user row).
			if row.Attachment.SourceUUID != "" && strings.TrimSpace(row.Attachment.Prompt) != "" {
				line.uuid, line.text, line.user = row.Attachment.SourceUUID, row.Attachment.Prompt, true
			}
		default:
			return
		}
		proof.lines = append(proof.lines, line)
	})
	if err != nil {
		return transcriptProof{}
	}
	return proof
}

func userSendText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "tool_result" {
			return ""
		}
		// Desktop can put its own reminder block before the person's text in the same row.
		if block.Type == "text" && !reminderBlock.MatchString(block.Text) {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

var reminderBlock = regexp.MustCompile(`(?s)^\s*<system-reminder>.*</system-reminder>\s*$`)

var commandMarkup = regexp.MustCompile(`(?s)^\s*<command-name>(.*?)</command-name>.*?(?:<command-args>(.*?)</command-args>)?\s*$`)

// commandSendText turns the markup a slash command leaves in the transcript back into what was sent.
func commandSendText(text string) string {
	m := commandMarkup.FindStringSubmatch(text)
	if m == nil {
		return text
	}
	return strings.TrimSpace(strings.TrimSpace(m[1]) + " " + strings.TrimSpace(m[2]))
}

type deliveryEvidence struct {
	confirmed transcriptLineID
	accepted  bool
}

type lineClaims struct {
	used      map[transcriptLineID]bool
	addresses map[string]string
}

func claimsFor(entries []outboxEntry) lineClaims {
	claims := lineClaims{used: make(map[transcriptLineID]bool), addresses: make(map[string]string)}
	for _, e := range entries {
		if e.ConfirmedBy != (transcriptLineID{}) {
			claims.used[e.ConfirmedBy] = true
		}
		if e.UUID != "" {
			claims.addresses[e.UUID] = e.ID
		}
	}
	return claims
}

func evidenceFor(e outboxEntry, proof transcriptProof, claims *lineClaims) deliveryEvidence {
	var evidence deliveryEvidence
	for _, attempt := range []*sendAttempt{e.Previous, e.Attempt} {
		if attempt == nil {
			continue
		}
		boundary := attempt.Boundary
		var body string
		if attempt.Transport != "queued" {
			body = e.wireBody(attempt, e.Attachments)
		}
		continuous := proof.window.Continues(boundary)
		for _, line := range proof.lines {
			// Claude may take several queued messages as one turn; that row carries the first one's id.
			together := attempt.Transport == "queued" && line.user && takenTogether(line.text, e.wireBody(attempt, e.Attachments))
			if !together && claims != nil && (claims.used[line.key] || claims.addresses[line.uuid] != "" && claims.addresses[line.uuid] != e.ID) {
				continue
			}
			if line.key.File == "" || boundary.Read && (line.key.File != boundary.File || line.key.Offset < boundary.Offset) {
				continue
			}
			at := time.UnixMilli(attempt.At)
			if !line.at.IsZero() && line.at.UnixMilli() < attempt.At {
				continue
			}
			if !continuous && (boundary.Read || line.at.IsZero()) {
				continue
			}
			if attempt.Transport == "queued" {
				// Send now has Claude put the message back at the front of its queue under a new id,
				// so after it only the delivered text names it.
				sentNow := e.QueueAction == "sent-now" && line.user && !line.at.IsZero() &&
					sameSendText(line.text, e.wireBody(attempt, e.Attachments), len(e.Attachments))
				if !sentNow && !together && (e.UUID == "" || line.uuid != e.UUID) {
					continue
				}
			} else if line.at.IsZero() || line.at.After(at.Add(sendDeadline)) ||
				!sameSendText(line.text, body, len(e.Attachments)) {
				continue
			}
			if line.user {
				evidence.confirmed = line.key
				return evidence
			}
			evidence.accepted = true
		}
	}
	return evidence
}

// takenTogether reports whether want is one of several messages Claude joined, with blank lines, into one turn.
func takenTogether(got, want string) bool {
	parts := strings.Split(strings.TrimSpace(got), "\n\n")
	if len(parts) < 2 || strings.TrimSpace(want) == "" {
		return false
	}
	for i := range parts {
		for j := i + 1; j <= len(parts); j++ {
			if (i > 0 || j < len(parts)) && sameSendText(strings.Join(parts[i:j], "\n\n"), want, 0) {
				return true
			}
		}
	}
	return false
}

func sameSendText(got, want string, attachments int) bool {
	if attachments > 0 {
		gotLines, wantLines := strings.SplitN(got, "\n", attachments+1), strings.SplitN(want, "\n", attachments+1)
		if len(gotLines) < attachments || len(wantLines) < attachments ||
			!slices.Equal(gotLines[:attachments], wantLines[:attachments]) {
			return false
		}
		got, want = strings.Join(gotLines[attachments:], "\n"), strings.Join(wantLines[attachments:], "\n")
	}
	return strings.Join(strings.Fields(got), " ") == strings.Join(strings.Fields(want), " ")
}

func (p transcriptProof) completeSince(attempt *sendAttempt) bool {
	if attempt == nil || !p.window.Continues(attempt.Boundary) || !p.window.Complete() {
		return false
	}
	for _, offset := range p.invalid {
		if offset >= attempt.Boundary.Offset {
			return false
		}
	}
	return true
}

type sendPollState struct {
	next, followup time.Time
	stamp          sessions.Stamp
}

func (a *SendAPI) dueSessions(now time.Time) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var due []string
	seen := make(map[string]bool)
	for _, e := range a.entries {
		if e.State == "confirmed" || e.State == "cancelled" || seen[e.Session] {
			continue
		}
		seen[e.Session] = true
		poll := a.polls[e.Session]
		followupDue := !poll.followup.IsZero() && !now.Before(poll.followup)
		if a.claims[e.Session] == nil && (followupDue || !now.Before(poll.next)) {
			due = append(due, e.Session)
			if followupDue {
				poll.followup = time.Time{}
			}
			poll.next = now.Add(sendPoll)
			a.polls[e.Session] = poll
		}
	}
	for session := range a.polls {
		if !seen[session] {
			delete(a.polls, session)
		}
	}
	return due
}

func (a *SendAPI) pollSoon(session string, delay time.Duration) {
	a.mu.Lock()
	poll := a.polls[session]
	next := time.Now().Add(delay)
	if poll.next.IsZero() || next.Before(poll.next) {
		poll.next = next
		a.polls[session] = poll
	}
	a.mu.Unlock()
	signalStream(a.wake)
}

func (a *SendAPI) watchTranscripts(ctx context.Context) {
	a.mu.Lock()
	ids := make(map[string]bool)
	for _, e := range a.entries {
		if e.Attempt != nil && e.State != "confirmed" && e.State != "cancelled" {
			ids[e.Session] = true
		}
	}
	a.mu.Unlock()
	for id := range ids {
		row, found, err := a.read.sessions.Get(ctx, id)
		if err != nil || !found {
			continue
		}
		stamp, _ := a.read.sessions.Stamp(row)
		a.mu.Lock()
		poll := a.polls[id]
		if stamp != poll.stamp {
			poll.stamp, poll.next = stamp, time.Now()
			a.polls[id] = poll
		}
		a.mu.Unlock()
	}
}

func (a *SendAPI) afterSend(session string) {
	a.mu.Lock()
	poll := a.polls[session]
	now := time.Now()
	poll.next = now.Add(4 * time.Second)
	poll.followup = now.Add(15 * time.Second)
	a.polls[session] = poll
	a.mu.Unlock()
	signalStream(a.wake)
}

func (a *SendAPI) processSession(ctx context.Context, id string) {
	row, found, err := a.read.sessions.Get(ctx, id)
	if err != nil || !found {
		return
	}
	var proof transcriptProof
	var stamp sessions.Stamp
	var scanned bool
	var finishedToken string
scan:
	for ctx.Err() == nil {
		entries := a.sessionEntries(id)
		live, held, stateErr := a.liveSendState(ctx, id)
		current, _ := a.read.sessions.Stamp(row)
		if !scanned || stamp != current {
			proof = a.readProof(ctx, row)
			stamp, scanned = current, true
		}
		claims := claimsFor(entries)
		now := time.Now()
		blocked := false
		dispatched := false
		for _, e := range entries {
			if e.State == "cancelled" || e.State == "confirmed" {
				continue
			}
			ev := evidenceFor(e, proof, &claims)
			if ev.confirmed != (transcriptLineID{}) {
				if a.confirm(e, ev.confirmed, now) == nil {
					claims.used[ev.confirmed] = true
				} else {
					// A failed durable confirmation must not free this row
					// or allow a later write to overtake its owner.
					return
				}
				continue
			}
			if e.State == "failed" {
				continue
			}
			e = a.reconcile(e, ev, now, live, held, stateErr)
			if e.ID == "" {
				return
			}
			if blocked || e.State == "confirmed" {
				continue
			}
			if e.QueueAction != "" {
				blocked = blocked || !e.Accepted
				continue
			}
			attemptState := a.recoverSendAttempt(ctx, e, now, stateErr)
			retry := eligibleRedelivery(e, now, proof, live, held, stateErr, attemptState)
			if retry && attemptState == desktop.SendFinished && finishedToken != e.Attempt.Token {
				// This bridge call may have ended during our first reads.
				// Check transcript and held input again after observing its end.
				finishedToken, scanned = e.Attempt.Token, false
				continue scan
			}
			switch {
			case attemptState == desktop.SendNeverStarted:
				dispatched = a.dispatch(ctx, e, proof, live, e.Attempt.Resend, true)
			case stateErr == nil && e.Attempt == nil && e.State == "pending" && e.RetryAt <= now.UnixMilli():
				dispatched = a.dispatch(ctx, e, proof, live, false, false)
			case retry && !e.Resent:
				dispatched = a.dispatch(ctx, e, proof, live, true, false)
			case retry && e.Resent:
				a.lostTwice(e)
				if current, _ := a.get(e.ID); current.NotDelivered {
					e = current
				}
			}
			if dispatched {
				break // Refresh the transcript and bridge state before the next write.
			}
			if e.State == "pending" && !e.Accepted {
				blocked = true
			}
		}
		if !dispatched {
			return
		}
	}
}

func (a *SendAPI) liveSendState(ctx context.Context, id string) (desktop.SendState, desktop.HeldInput, error) {
	short, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	state, err := a.bridge.State(short, id)
	if err != nil {
		return state, desktop.HeldInput{}, err
	}
	held, _ := a.bridge.Held(short, id)
	return state, held, nil
}

func (a *SendAPI) reconcile(e outboxEntry, ev deliveryEvidence, now time.Time, live desktop.SendState, held desktop.HeldInput, stateErr error) outboxEntry {
	age := now.Sub(time.UnixMilli(e.At))
	update := false
	heldHere := e.UUID != "" && slices.Contains(held.UUIDs, e.UUID)
	if heldHere && a.read.cfg.Backend == config.BackendCLI && e.QueueAction != "" {
		// A hard stop can return a submitted message to the CLI host's held queue.
		e.QueueAction, update = "", true
	}
	if (ev.accepted || heldHere) && !e.Accepted {
		e.Accepted, update = true, true
	}
	if heldHere && !e.Held && e.QueueAction != "sent-now" {
		e.Held, update = true, true
		e.Delivery = optionalString("held")
	}
	if held.Known && e.Held && !heldHere && e.Accepted {
		e.Held, update = false, true
	}
	if e.Attempt == nil && e.Result == nil && stateErr != nil {
		code := sendFailureCode(stateErr)
		if e.Error == nil || *e.Error != code {
			e.Error, update = optionalString(code), true
		}
		if !errors.Is(stateErr, cdp.ErrUnavailable) {
			e.State, e.Result, update = "failed", resultFor(e, code), true
		}
	}
	if e.Result == nil {
		switch {
		case e.Accepted:
			e.Error = nil
			e.Result, update = resultFor(e, ""), true
		case e.Attempt != nil && e.Attempt.Outcome == "acknowledged":
			elapsed := now.Sub(time.UnixMilli(e.Attempt.At))
			changed := stateErr == nil && live != e.Attempt.Before
			switch {
			case e.Attempt.Transport == "queued" && e.Attempt.Before.Busy():
				e.Held = true
			case changed:
				e.Delivery = optionalString("generating")
			case elapsed < 3*time.Second:
				a.pollSoon(e.Session, 150*time.Millisecond)
			}
			if e.Held || changed || elapsed >= 3*time.Second {
				e.Result, update = resultFor(e, ""), true
			}
		case age >= sendDeadline:
			e.Delivery = optionalString("pc-outbox")
			e.Result, update = resultFor(e, ""), true
		}
	}
	if update {
		if a.save(e) != nil {
			return outboxEntry{} // A later write must wait for reconciliation to succeed.
		}
		e, _ = a.get(e.ID)
	}
	busy := live.Busy() || e.Held
	if !e.Suspect && !e.NotDelivered && age >= sendSuspect && (!busy || age >= sendBusyCap) {
		e.Suspect, e.HeldLong = true, busy
		if a.save(e) == nil {
			a.alert(e, "A message may not have arrived")
			e, _ = a.get(e.ID)
		}
	}
	return e
}

func (a *SendAPI) recoverSendAttempt(ctx context.Context, e outboxEntry, now time.Time, stateErr error) desktop.SendAttemptState {
	attempt := e.Attempt
	if attempt == nil || attempt.Token == "" || (attempt.Outcome != "writing" && attempt.Outcome != "unknown") ||
		e.Accepted || e.State != "pending" || e.NotDelivered || stateErr != nil ||
		now.Sub(time.UnixMilli(e.At)) >= sendRetryUntil || now.UnixMilli() < e.RetryAt ||
		now.Sub(time.UnixMilli(attempt.At)) < sendSettle {
		return ""
	}
	probe, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	state, err := a.bridge.RecoverSend(probe, attempt.Token)
	if err != nil {
		return ""
	}
	return state
}

func eligibleRedelivery(e outboxEntry, now time.Time, proof transcriptProof, state desktop.SendState, held desktop.HeldInput, stateErr error, attemptState desktop.SendAttemptState) bool {
	attempt := e.Attempt
	if attempt == nil || e.Accepted || e.NotDelivered || stateErr != nil ||
		now.Sub(time.UnixMilli(e.At)) >= sendRetryUntil || now.UnixMilli() < e.RetryAt ||
		state.Busy() || state.Held || !held.Known || held.Pending != 0 || len(held.UUIDs) != 0 ||
		!proof.completeSince(attempt) {
		return false
	}
	elapsed := now.Sub(time.UnixMilli(attempt.At))
	switch attempt.Outcome {
	case "writing", "unknown":
		// Closing the WebSocket can leave the Desktop promise running.
		minimum := sendSettle
		if e.Resent {
			minimum = sendAccept
		}
		processEnded := attempt.Process != "" && held.Process != "" && held.Process != attempt.Process
		return elapsed >= minimum && (processEnded || attemptState == desktop.SendFinished)
	case "acknowledged":
		return elapsed >= sendAccept
	}
	return false
}

func sendFailureCode(err error) string {
	var capability *desktop.InterfaceUnavailable
	switch {
	case errors.As(err, &capability):
		return missingSendInterface + capability.Name
	case errors.Is(err, cdp.ErrUnavailable):
		return "CDP_UNAVAILABLE"
	case errors.Is(err, cdp.ErrNoReply):
		return "CDP_NO_REPLY"
	case errors.Is(err, desktop.ErrNoSession):
		return "NO_SUCH_SESSION"
	case errors.Is(err, desktop.ErrSessionFolderMissing):
		return desktop.ErrSessionFolderMissing.Error()
	case errors.Is(err, desktop.ErrSessionActiveElsewhere):
		return desktop.ErrSessionActiveElsewhere.Error()
	case errors.Is(err, desktop.ErrWorkspaceTrust):
		return "TRUST_REQUIRED"
	default:
		return "BRIDGE_ERROR"
	}
}

func definitelyUnwritten(err error) bool {
	var missing *desktop.InterfaceUnavailable
	return !errors.Is(err, cdp.ErrNoReply) &&
		(errors.Is(err, cdp.ErrUnavailable) || errors.Is(err, desktop.ErrSendUnwritten) || errors.Is(err, desktop.ErrWorkspaceTrust) ||
			errors.Is(err, desktop.ErrSessionFolderMissing) || errors.Is(err, desktop.ErrSessionActiveElsewhere) || errors.As(err, &missing))
}

func (a *SendAPI) dispatch(ctx context.Context, e outboxEntry, proof transcriptProof, before desktop.SendState, resend, resumeUnwritten bool) bool {
	paths, err := a.resolveAttachments(ctx, e.Attachments)
	if err != nil || !slices.Equal(paths, e.Attachments) {
		if ctx.Err() == nil {
			a.failWrite(e, "INVALID_ATTACHMENT")
		}
		return false
	}
	if len(paths) > 0 {
		a.letReadUploads(ctx, e.Session)
	}
	token := newMessageUUID()
	reserve, cancel := context.WithTimeout(ctx, 4*time.Second)
	process, err := a.bridge.ReserveSend(reserve, token, sendRetryUntil)
	cancel()
	if err != nil {
		var unavailable *desktop.InterfaceUnavailable
		if errors.As(err, &unavailable) {
			a.failWrite(e, sendFailureCode(err))
		} else if ctx.Err() == nil {
			e.Error = optionalString("CDP_UNAVAILABLE")
			e.RetryAt = time.Now().Add(sendPoll).UnixMilli()
			_ = a.save(e)
		}
		return false
	}
	now := time.Now()
	attempt := &sendAttempt{At: now.UnixMilli(), Token: token, Boundary: proof.window.End, Before: before, Process: process,
		Transport: "background", Outcome: "writing", Resend: resend}
	old := e
	if resumeUnwritten {
		attempt.Prefix, attempt.LegacyBody = e.Attempt.Prefix, e.Attempt.LegacyBody
	} else if resend {
		e.Previous, e.Resent = e.Attempt, true
		if e.Attempt.Outcome != "writing" && e.Attempt.Outcome != "unknown" {
			attempt.Prefix = redeliveryPrefix(e, now)
		}
	}
	if before.Busy() || e.UUID != "" {
		attempt.Transport = "queued"
		if e.UUID == "" {
			e.UUID = newMessageUUID()
		}
	}
	e.Attempt, e.Error = attempt, nil
	if err := a.save(e); err != nil {
		return false
	}
	e, _ = a.get(e.ID)
	writeCtx, finish := context.WithTimeout(ctx, 30*time.Second)
	err = a.bridge.Deliver(writeCtx, e.Session, e.wireBody(attempt, paths), e.UUID, attempt.Token)
	finish()
	if ctx.Err() != nil {
		// The persisted attempt is the recovery record even if shutdown races the method reply.
		return false
	}
	if definitelyUnwritten(err) {
		old.Version = e.Version
		var unavailable *desktop.InterfaceUnavailable
		if errors.As(err, &unavailable) || errors.Is(err, desktop.ErrSessionFolderMissing) || errors.Is(err, desktop.ErrSessionActiveElsewhere) {
			a.failWrite(old, sendFailureCode(err))
		} else {
			old.Error = optionalString("CDP_UNAVAILABLE")
			if errors.Is(err, desktop.ErrWorkspaceTrust) {
				old.Error = optionalString(sendFailureCode(err))
			}
			old.RetryAt = time.Now().Add(sendPoll).UnixMilli()
			_ = a.save(old)
		}
		return false
	}
	recorded := *attempt
	e.Attempt = &recorded
	switch {
	case err == nil:
		recorded.Outcome = "acknowledged"
		if attempt.Transport == "queued" && before.Busy() {
			e.Delivery = optionalString("held")
		} else {
			e.Delivery = optionalString("queued")
		}
	case errors.Is(err, desktop.ErrSendRejected):
		recorded.Outcome = "rejected"
		e.State, e.FinishedAt = "failed", time.Now().UnixMilli()
		e.Error = optionalString("BRIDGE_REJECTED")
		e.Result = resultFor(e, "BRIDGE_REJECTED")
	default:
		recorded.Outcome = "unknown"
		e.Error = optionalString(sendFailureCode(err))
	}
	if resend {
		e.Redelivered = true
	}
	if a.save(e) != nil {
		return false
	}
	if resend {
		a.read.Publish(nil, "outbox", map[string]any{"redelivered": []struct {
			outboxRef
			OK bool `json:"ok"`
		}{{outboxRef{e.ID, e.Session}, err == nil}}})
	}
	a.afterSend(e.Session)
	return true
}

func (a *SendAPI) failWrite(e outboxEntry, code string) {
	e.State, e.Error = "failed", optionalString(code)
	if e.Result == nil {
		e.Result = resultFor(e, code)
	}
	_ = a.save(e)
}

func (a *SendAPI) lostTwice(e outboxEntry) {
	e.NotDelivered, e.State = true, "failed"
	e.Error = optionalString("NOT delivered: Desktop dropped it twice")
	if e.Result == nil {
		e.Result = resultFor(e, "NOT_DELIVERED")
	}
	if a.save(e) == nil {
		a.alert(e, "Message NOT delivered")
	}
}

func (a *SendAPI) confirm(e outboxEntry, line transcriptLineID, now time.Time) error {
	e.State, e.ConfirmedBy, e.FinishedAt = "confirmed", line, now.UnixMilli()
	e.Accepted, e.Held, e.NotDelivered, e.Error, e.QueueAction = true, false, false, nil, ""
	if e.Delivery == nil || *e.Delivery == "queued" || *e.Delivery == "held" {
		e.Delivery = optionalString("generating")
	}
	e.Result = resultFor(e, "")
	if err := a.save(e); err != nil {
		return err
	}
	a.read.Publish(nil, "outbox", map[string]any{"confirmed": []outboxRef{{e.ID, e.Session}}})
	return nil
}

func (a *SendAPI) alert(e outboxEntry, title string) {
	body := []rune(sendBody(e.Text, e.Attachments))
	a.read.Publish(nil, "alert", map[string]any{
		"kind": "outbox", "title": title, "body": string(body[:min(120, len(body))]),
		"id": e.Session, "outboxId": e.ID,
	})
}

func redeliveryPrefix(e outboxEntry, now time.Time) string {
	return fmt.Sprintf("[Redelivered by Claude Code Desktop Remote at %s: the first send at %s never reached this session]\n",
		now.Local().Format("15:04 MST"), time.UnixMilli(e.At).Local().Format("15:04 MST"))
}
