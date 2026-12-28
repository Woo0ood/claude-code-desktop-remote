package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

// AttachmentResolver validates published uploads in request order.
type AttachmentResolver func(context.Context, []string) ([]string, error)

type sendDesktop interface {
	Check(context.Context) error
	State(context.Context, string) (desktop.SendState, error)
	Held(context.Context, string) (desktop.HeldInput, error)
	ReserveSend(context.Context, string, time.Duration) (string, error)
	RecoverSend(context.Context, string) (desktop.SendAttemptState, error)
	Deliver(context.Context, string, string, string, string) error
	Cancel(context.Context, string, string) (bool, error)
	AddDirectory(context.Context, string, string) error
	Steer(context.Context, string, string) (bool, error)
	Promote(context.Context, string, string) (bool, error)
	Interrupt(context.Context, string) error
}

type SendResult struct {
	JobID     string  `json:"jobId"`
	ID        string  `json:"id"`
	OK        bool    `json:"ok"`
	CMID      *string `json:"cmid"`
	Error     *string `json:"error"`
	Delivery  *string `json:"delivery"`
	Confirmed bool    `json:"confirmed"`
	OutboxID  string  `json:"outboxId"`
	Held      bool    `json:"held"`
	Attempts  int     `json:"attempts,omitempty"`
	Text      *string `json:"text,omitempty"`
}

type SendAPI struct {
	*outbox
	read    *ReadAPI
	jobs    *Jobs
	bridge  sendDesktop
	resolve AttachmentResolver
	wake    chan struct{}
	// Worker and queue-action claims serialize all writes to one session.
	claims map[string]chan struct{}
	polls  map[string]sendPollState
	// uploads is where files sent from the phone wait; reading sessions are let in once (see letReadUploads).
	uploads   string
	uploaders map[string]bool
}

func OpenSend(home string, read *ReadAPI, writer *desktop.Writer, resolve AttachmentResolver) (*SendAPI, error) {
	box, err := openOutbox(home)
	if err != nil {
		return nil, err
	}
	return &SendAPI{
		outbox: box, read: read, jobs: NewJobs(read), bridge: desktop.NewSendBridge(writer), resolve: resolve,
		wake: make(chan struct{}, 1), claims: make(map[string]chan struct{}), polls: make(map[string]sendPollState),
		uploads: filepath.Join(absoluteFilePath(home), uploadDir), uploaders: make(map[string]bool),
	}, nil
}

// letReadUploads lets a session that receives files from the phone read the uploads folder, so Claude does not
// ask before every attachment. Once per session and process; a failure only means Claude asks as before.
func (a *SendAPI) letReadUploads(ctx context.Context, session string) {
	a.mu.Lock()
	done := a.uploaders[session]
	a.mu.Unlock()
	if done {
		return
	}
	add, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if a.bridge.AddDirectory(add, session, a.uploads) == nil {
		a.mu.Lock()
		a.uploaders[session] = true
		a.mu.Unlock()
	}
}

func (a *SendAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"POST /api/send":            a.postSend,
		"GET /api/send/status":      a.sendStatus,
		"GET /api/outbox":           a.getOutbox,
		"POST /api/queued/cancel":   a.queued(false),
		"POST /api/queued/send-now": a.queued(true),
	}
}

type sendInput struct {
	ID, Text, CMID string
	Attachments    []string
	RetryJobID     string
}

type sendProblem struct {
	status int
	code   string
}

func (e *sendProblem) Error() string { return e.code }

func (e *sendProblem) Unwrap() error {
	if e.code == "CDP_UNAVAILABLE" {
		return cdp.ErrUnavailable
	}
	return nil
}

func sendError(w http.ResponseWriter, err error) {
	var problem *sendProblem
	if errors.As(err, &problem) {
		apiError(w, problem.status, problem.code)
		return
	}
	apiError(w, http.StatusInternalServerError, "OUTBOX_UNAVAILABLE")
}

var validCMID = regexp.MustCompile("^[A-Za-z0-9_-]{6,64}$")

func (a *SendAPI) admit(ctx context.Context, origin Origin, input sendInput) (outboxEntry, bool, error) {
	if origin.DeviceID == "" {
		return outboxEntry{}, false, &sendProblem{401, "unauthorized"}
	}
	if !validCMID.MatchString(input.CMID) {
		input.CMID = ""
	}
	if existing, ok := a.lookup(origin, input.CMID); ok {
		if !existing.canRetry(input.RetryJobID) {
			return existing, true, nil
		}
		input.ID, input.Text, input.Attachments = existing.Session, existing.Text, existing.Attachments
	} else if input.RetryJobID != "" {
		return outboxEntry{}, false, &sendProblem{404, "NO_SUCH_MESSAGE"}
	}
	if origin.Client == "" {
		return outboxEntry{}, false, &sendProblem{400, "BAD_CLIENT"}
	}
	if a.read.ctx.Err() != nil {
		return outboxEntry{}, false, &sendProblem{503, "SERVER_STOPPING"}
	}
	if input.ID == "" || (strings.TrimSpace(input.Text) == "" && len(input.Attachments) == 0) {
		return outboxEntry{}, false, &sendProblem{400, "EMPTY_MESSAGE"}
	}
	if utf16Length(input.Text) > maxSendTextUnits {
		return outboxEntry{}, false, &sendProblem{413, "TEXT_TOO_LONG"}
	}
	_, found, err := a.read.sessions.Get(ctx, input.ID)
	if err != nil {
		return outboxEntry{}, false, err
	}
	if !found {
		return outboxEntry{}, false, &sendProblem{404, "NO_SUCH_SESSION"}
	}
	attachments, err := a.resolveAttachments(ctx, input.Attachments)
	if err != nil {
		return outboxEntry{}, false, err
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = a.bridge.Check(check)
	cancel()
	if err != nil {
		// Another request may have persisted this cmid during the check.
		if existing, ok := a.lookup(origin, input.CMID); ok && !existing.canRetry(input.RetryJobID) {
			return existing, true, nil
		}
		return outboxEntry{}, false, &sendProblem{503, "CDP_UNAVAILABLE"}
	}
	if err := ctx.Err(); err != nil {
		return outboxEntry{}, false, err
	}
	id := sendJobID()
	e, again, err := a.add(outboxEntry{
		pcOutboxItem: pcOutboxItem{ID: "ob_" + id, Session: input.ID, Text: input.Text, At: time.Now().UnixMilli(), State: "pending"},
		Origin:       origin, CMID: input.CMID, JobID: id, Attachments: slices.Clone(attachments),
	}, input.RetryJobID)
	if err == nil {
		a.pollSoon(e.Session, 0)
	}
	return e, again, err
}

func (a *SendAPI) resolveAttachments(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if len(paths) <= maxSendAttachments && a.resolve != nil {
		resolved, err := a.resolve(ctx, paths)
		if err == nil && len(resolved) == len(paths) &&
			!slices.ContainsFunc(resolved, func(path string) bool { return !validAttachmentPath(path) }) {
			return resolved, nil
		}
	}
	return nil, &sendProblem{400, "INVALID_ATTACHMENT"}
}

func sendBody(text string, paths []string) string {
	if len(paths) == 0 {
		return text
	}
	body := "@" + strings.Join(paths, "\n@")
	if strings.TrimSpace(text) != "" {
		body += "\n" + text
	}
	return body
}

// Send shares durable admission with HTTP. The caller waits on the stored
// result, while the service owns the accepted send for either bridgeOnly value.
func (a *SendAPI) Send(ctx context.Context, origin Origin, id, text string, attachments []string, cmid string, _ bool) (SendResult, error) {
	e, _, err := a.admit(ctx, origin, sendInput{ID: id, Text: text, CMID: cmid, Attachments: attachments})
	if err != nil {
		return SendResult{}, err
	}
	for {
		current, changed := a.get(e.ID)
		if current.ID == "" {
			return SendResult{}, &sendProblem{503, "NOT_YET"}
		}
		if current.Result != nil {
			result := *current.wireResult()
			return result, result.failure()
		}
		if current.Error != nil && *current.Error == "CDP_UNAVAILABLE" {
			return SendResult{}, cdp.ErrUnavailable
		}
		select {
		case <-ctx.Done():
			return SendResult{}, ctx.Err()
		case <-a.read.ctx.Done():
			return SendResult{}, a.read.ctx.Err()
		case <-changed:
		}
	}
}

const missingSendInterface = "DESKTOP_INTERFACE_UNAVAILABLE: Claude Desktop interface unavailable: "

func (r SendResult) failure() error {
	if r.Error == nil {
		return nil
	}
	if name, ok := strings.CutPrefix(*r.Error, missingSendInterface); ok {
		return &desktop.InterfaceUnavailable{Name: name}
	}
	switch *r.Error {
	case "BRIDGE_REJECTED":
		return desktop.ErrSendRejected
	case "SESSION_ACTIVE_ELSEWHERE":
		return desktop.ErrSessionActiveElsewhere
	case "CDP_UNAVAILABLE":
		return cdp.ErrUnavailable
	case "CDP_NO_REPLY":
		return cdp.ErrNoReply
	default:
		return errors.New(*r.Error)
	}
}

func readSendBody(w http.ResponseWriter, r *http.Request, input any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(input); err != nil || dec.Decode(new(any)) != io.EOF {
		apiError(w, 400, "BAD_JSON")
		return false
	}
	return true
}

func (a *SendAPI) postSend(w http.ResponseWriter, r *http.Request) {
	var input sendInput
	if !readSendBody(w, r, &input) {
		return
	}
	e, again, err := a.admit(r.Context(), JobOrigin(r), input)
	if err != nil {
		sendError(w, err)
		return
	}
	if again && e.Result != nil && e.Result.OK {
		writeDiscoveryJSON(w, 200, map[string]any{"ok": true, "already": true, "jobId": e.JobID, "result": e.wireResult()})
		return
	}
	if again && e.Result == nil && e.Attempt != nil && e.Attempt.Outcome == "unknown" {
		writeSendRetryError(w, e.JobID, "NOT_YET", false)
		return
	}
	if again && e.Result != nil && !e.Result.OK && e.Result.Error != nil {
		writeSendRetryError(w, e.JobID, *e.Result.Error, true)
		return
	}
	if again && e.Error != nil && *e.Error == "CDP_UNAVAILABLE" {
		writeSendRetryError(w, e.JobID, *e.Error, false)
		return
	}
	response := map[string]any{"ok": true, "queued": true, "jobId": e.JobID}
	if again {
		response["again"] = true
	}
	writeDiscoveryJSON(w, 202, response)
}

func writeSendRetryError(w http.ResponseWriter, jobID, code string, failed bool) {
	writeDiscoveryJSON(w, http.StatusServiceUnavailable, map[string]any{
		"ok": false, "error": code, "jobId": jobID, "failed": failed,
	})
}

func (a *SendAPI) sendStatus(w http.ResponseWriter, r *http.Request) {
	e, ok := a.lookup(JobOrigin(r), r.URL.Query().Get("cmid"))
	if !ok {
		writeDiscoveryJSON(w, 200, map[string]any{"ok": true, "known": false})
		return
	}
	writeDiscoveryJSON(w, 200, map[string]any{
		"ok": true, "known": true, "done": e.Result != nil,
		"running": e.Result == nil, "jobId": e.JobID, "result": e.wireResult(),
	})
}

func (a *SendAPI) getOutbox(w http.ResponseWriter, r *http.Request) {
	writeDiscoveryJSON(w, 200, map[string]any{"ok": true, "pending": a.pending(time.Now())})
}

func (a *SendAPI) save(e outboxEntry) error {
	first, err := a.update(e)
	if err != nil {
		a.read.logger.Printf("save PC outbox %s: %v", e.ID, err)
		return err
	}
	if first {
		a.read.Publish(&e.Origin, "sendresult", e.wireResult())
	}
	return nil
}

func resultFor(e outboxEntry, code string) *SendResult {
	result := &SendResult{
		JobID: e.JobID, ID: e.Session, OK: code == "", CMID: optionalString(e.CMID),
		Error: optionalString(code), Delivery: e.Delivery, Confirmed: e.State == "confirmed",
		OutboxID: e.ID, Held: e.Held,
	}
	if e.Attempt != nil {
		result.Attempts = 1
		if e.Resent {
			result.Attempts++
		}
	}
	return result
}

func (e outboxEntry) wireResult() *SendResult {
	if e.Result == nil || e.Result.OK && e.Result.Confirmed {
		return e.Result
	}
	result := *e.Result
	result.Text = &e.Text
	return &result
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// Run resumes persisted sends and reconciles unresolved entries until shutdown.
func (a *SendAPI) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(a.read.ctx, cancel)
	defer stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	var nextExpiry, nextWatch time.Time
	for ctx.Err() == nil {
		now := time.Now()
		if !now.Before(nextExpiry) {
			if err := a.expire(now, func(id string) bool { return a.claims[id] != nil }); err != nil {
				a.read.logger.Printf("expire PC outbox: %v", err)
			}
			nextExpiry = now.Add(sendPoll)
		}
		if !now.Before(nextWatch) {
			a.watchTranscripts(ctx)
			nextWatch = now.Add(time.Second)
		}
		for _, session := range a.dueSessions(now) {
			if release, _ := a.claim(session); release != nil {
				workers.Go(func() {
					defer release()
					work, finish := context.WithTimeout(ctx, time.Minute)
					defer finish()
					a.processSession(work, session)
				})
			}
		}
		select {
		case <-ctx.Done():
		case <-a.wake:
		case <-tick.C:
		}
	}
}

func (a *SendAPI) claim(session string) (func(), <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if held := a.claims[session]; held != nil {
		return nil, held
	}
	held := make(chan struct{})
	a.claims[session] = held
	return func() {
		a.mu.Lock()
		delete(a.claims, session)
		close(held)
		a.mu.Unlock()
	}, nil
}

func (a *SendAPI) queued(now bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct{ ID, OutboxID string }
		if !readSendBody(w, r, &input) {
			return
		}
		e, _ := a.get(input.OutboxID)
		if err := queueCheck(e, input.ID); err != nil {
			sendError(w, err)
			return
		}
		op := "cancel-queued"
		if now {
			op = "send-now"
		}
		a.jobs.Start(w, r, op, func(ctx context.Context) (map[string]any, error) {
			return a.actOnQueue(ctx, input.ID, input.OutboxID, now)
		})
	}
}

func queueCheck(e outboxEntry, id string) error {
	switch {
	case e.ID == "" || e.Session != id || e.State == "cancelled":
		return &sendProblem{404, "NO_SUCH_MESSAGE"}
	case e.State == "confirmed":
		return &sendProblem{409, "ALREADY_DELIVERED"}
	case e.UUID == "" || e.Attempt == nil:
		return &sendProblem{409, "NOT_ADDRESSABLE"}
	case e.QueueAction == "unknown":
		return &sendProblem{409, "CDP_NO_REPLY"}
	case e.QueueAction == "sent-now":
		return &sendProblem{409, "ALREADY_SENT"}
	}
	return nil
}

func (a *SendAPI) actOnQueue(ctx context.Context, session, slip string, sendNow bool) (map[string]any, error) {
	fields := map[string]any{"id": session, "outboxId": slip, "cancelled": false, "interrupted": false, "alreadySent": false, "note": ""}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		release, ready := a.claim(session)
		if release != nil {
			defer release()
			break
		}
		select {
		case <-ctx.Done():
			return fields, ctx.Err()
		case <-ready:
		}
	}
	e, _ := a.get(slip)
	if err := queueCheck(e, session); err != nil {
		return fields, err
	}
	row, _, err := a.read.sessions.Get(ctx, session)
	if err != nil {
		return fields, err
	}
	proof := a.readProof(ctx, row)
	claims := claimsFor(a.sessionEntries(session))
	if line := evidenceFor(e, proof, &claims).confirmed; line != (transcriptLineID{}) {
		if err := a.confirm(e, line, time.Now()); err != nil {
			return fields, err
		}
		fields["alreadySent"] = true
		return fields, &sendProblem{409, "ALREADY_DELIVERED"}
	}

	// Persist the unresolved action before the first possible Desktop write.
	e.QueueAction = "unknown"
	if err := a.save(e); err != nil {
		return fields, err
	}
	e, _ = a.get(slip)
	if !sendNow {
		return fields, a.cancelQueued(ctx, e, fields)
	}
	return fields, a.sendQueuedNow(ctx, e, fields)
}

func (a *SendAPI) cancelQueued(ctx context.Context, e outboxEntry, fields map[string]any) error {
	cancelled, err := a.bridge.Cancel(ctx, e.Session, e.UUID)
	if err != nil {
		return a.queueWriteError(e, err)
	}
	e.QueueAction = ""
	if cancelled {
		e.State, e.FinishedAt = "cancelled", time.Now().UnixMilli()
		e.Held = false
		if e.Result == nil {
			e.Result = resultFor(e, "CANCELLED")
		}
		fields["cancelled"] = true
		if a.read != nil && strings.TrimSpace(e.Text) == "/compact" {
			a.read.noteCompactTookBack(e.Session, time.Now().UnixMilli())
		}
	}
	if err := a.save(e); err != nil {
		return err
	}
	if !cancelled {
		fields["alreadySent"] = true
		fields["note"] = "Already sent. There was nothing to take back."
		a.pollSoon(e.Session, 0)
		return &sendProblem{409, "ALREADY_SENT"}
	}
	a.read.Publish(nil, "outbox", map[string]any{"cancelled": []outboxRef{{ID: e.ID, Session: e.Session}}})
	return nil
}

func (a *SendAPI) sendQueuedNow(ctx context.Context, e outboxEntry, fields map[string]any) error {
	steered, err := a.bridge.Steer(ctx, e.Session, e.UUID)
	if err != nil {
		return a.queueWriteError(e, err)
	}
	if !steered {
		promoted, err := a.bridge.Promote(ctx, e.Session, e.UUID)
		if err != nil {
			return a.queueWriteError(e, err)
		}
		if !promoted {
			e.QueueAction = ""
			if err := a.save(e); err != nil {
				return err
			}
			fields["alreadySent"] = true
			fields["note"] = "Already sent. The turn may have ended before this request."
			a.pollSoon(e.Session, 0)
			return &sendProblem{409, "ALREADY_SENT"}
		}
	}
	e.Delivery, e.Accepted, e.Held = optionalString("sent-now"), true, false
	// Persist the successful queue change before any interrupt. An ambiguous
	// interrupt or interrupted job will never run the promotion again.
	e.QueueAction = "sent-now"
	if err := a.save(e); err != nil {
		return err
	}
	defer a.pollSoon(e.Session, 2500*time.Millisecond)
	if steered {
		return nil
	}
	state, err := a.bridge.State(ctx, e.Session)
	if err != nil {
		return err
	}
	if state.Busy() {
		if err := a.bridge.Interrupt(ctx, e.Session); err != nil {
			return err
		}
		fields["interrupted"] = true
	}
	return nil
}

func (a *SendAPI) queueWriteError(e outboxEntry, err error) error {
	if definitelyUnwritten(err) {
		e.QueueAction = ""
		if saveErr := a.save(e); saveErr != nil {
			return saveErr
		}
	}
	a.pollSoon(e.Session, 0)
	if errors.Is(err, desktop.ErrSessionFolderMissing) {
		return &sendProblem{http.StatusConflict, desktop.ErrSessionFolderMissing.Error()}
	}
	if errors.Is(err, desktop.ErrSessionActiveElsewhere) {
		return &sendProblem{http.StatusConflict, desktop.ErrSessionActiveElsewhere.Error()}
	}
	return err
}

func (a *SendAPI) readProof(ctx context.Context, row sessions.Session) transcriptProof {
	return loadSendProof(ctx, a.read.sessions, row)
}
