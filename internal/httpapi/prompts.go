package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
	"ccdr/internal/store"
)

type Answer struct {
	Labels []string `json:"labels"`
	Other  string   `json:"other"`
}

// AnswerSender is the bridge-only part of the Task 2.2 Send entry point. The
// integration adapter can discard SendResult because this route reports its own job result.
type AnswerSender interface {
	SendAnswer(context.Context, Origin, string, string, []string, string, bool) error
}

type AnswerSenderFunc func(context.Context, Origin, string, string, []string, string, bool) error

func (send AnswerSenderFunc) SendAnswer(ctx context.Context, origin Origin, id, text string, attachments []string, cmid string, bridgeOnly bool) error {
	return send(ctx, origin, id, text, attachments, cmid, bridgeOnly)
}

type Permission struct {
	Present bool               `json:"present"`
	Here    string             `json:"here,omitempty"`
	Request string             `json:"request,omitempty"`
	Options []PermissionOption `json:"options,omitempty"`

	promptID     string
	transcriptID string
	// For notices: what an approval asks in Claude Desktop's words, or the question Claude asks.
	notice       approvalNotice
	asksQuestion bool
	question     string
}

type PermissionOption struct {
	Label string `json:"label"`
	Raw   string `json:"raw"`
	Kind  string `json:"kind"`
}

const respondCapability = "respondToToolPermission"

type PromptAPI struct {
	sessions *sessions.Store
	reader   *desktop.Reader
	writer   *desktop.Writer
	ui       *desktop.UI
	jobs     *Jobs
	send     AnswerSender
	files    *FileAPI

	attemptPath string
	attemptMu   sync.Mutex
	attempts    map[string]promptAttempt
	active      map[string]bool
}

func NewPromptAPI(sessions *sessions.Store, reader *desktop.Reader, writer *desktop.Writer, ui *desktop.UI, jobs *Jobs, send AnswerSender) *PromptAPI {
	cfg := jobs.api.cfg
	return &PromptAPI{
		sessions: sessions, reader: reader, writer: writer, ui: ui, jobs: jobs, send: send,
		files:       NewFileAPI(sessions, nil, filepath.Join(cfg.Home, "uploads"), cfg.ClaudeConfigDir),
		attemptPath: filepath.Join(cfg.Home, "state", "prompt-attempts.json"),
		active:      make(map[string]bool),
	}
}

func (a *PromptAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/permission":    a.permission,
		"POST /api/ext/approve":  a.approve,
		"POST /api/ext/answer":   a.answerDirect,
		"POST /api/ext/offer":    a.answerOffer,
		"POST /api/ext/dialog":   a.answerDialog,
		"POST /api/ext/notice":   a.pressNotice,
		"POST /api/answer":       a.answerAsMessage,
		"POST /api/dialog/press": a.pressDialog,
		"GET /api/ext/step":      a.step,
	}
}

type bridgePending struct {
	pendingTool
	CLIToolUseID string
	raw          json.RawMessage
}

// pending always reads Desktop directly. A missing session is an unavailable
// read. A present session with an empty list gives a definitive answer.
func (a *PromptAPI) pending(ctx context.Context, id string) ([]bridgePending, error) {
	if a.reader == nil {
		return nil, cdp.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, desktopReadBudget)
	defer cancel()
	health, err := a.reader.Check(ctx)
	if err != nil {
		return nil, err
	}
	for _, method := range []string{respondCapability, "getSession"} {
		if !health.Capabilities[method] {
			return nil, &desktop.InterfaceUnavailable{Name: method}
		}
	}
	var rows map[string][]json.RawMessage
	err = a.reader.ReadJSON(ctx, respondCapability, "read_pending", &rows, []string{id})
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, &desktop.InterfaceUnavailable{Name: respondCapability}
	}
	if rows[id] == nil {
		return nil, cdp.ErrUnavailable
	}
	out := make([]bridgePending, 0, len(rows[id]))
	for _, raw := range rows[id] {
		req := bridgePending{raw: raw}
		if json.Unmarshal(raw, &req) != nil {
			return nil, errBridge
		}
		out = append(out, req)
	}
	return out, nil
}

// PeekPermission describes the first approval reported by the bridge. It also
// retains the pending request identity for the attention poll, including questions.
func (a *PromptAPI) PeekPermission(ctx context.Context, id string) (Permission, error) {
	pending, err := a.pending(ctx, id)
	if err != nil || len(pending) == 0 {
		return Permission{}, err
	}
	req := pending[0]
	if req.Offer && req.RequestID != "" {
		// Notified like a question: Claude waits for New session or Do it here.
		return Permission{Here: id, promptID: req.RequestID, asksQuestion: true, question: offerTitle(req.Input)}, nil
	}
	if req.Dialog && req.RequestID != "" {
		return Permission{Here: id, promptID: req.RequestID, asksQuestion: true, question: dialogNotice(req.Input)}, nil
	}
	if req.Other || req.Offer || req.Dialog || req.ToolName == "" || req.RequestID == "" {
		return Permission{}, nil
	}
	permission := Permission{Here: id, promptID: req.RequestID, transcriptID: req.CLIToolUseID}
	if req.ToolName == "AskUserQuestion" {
		var input struct{ Questions []struct{ Question string } }
		_ = json.Unmarshal(req.Input, &input)
		permission.asksQuestion = true
		if len(input.Questions) != 0 {
			permission.question = input.Questions[0].Question
		}
		return permission, nil
	}

	card := describeApproval(req.ToolName, req.Input, req.OnlyOnCard)
	permission.Present, permission.Request = true, card.Text
	permission.notice = describeApprovalNotice(req.ToolName, req.Input)
	if *card.Allow {
		if card.Kind == "plan" {
			permission.Options = append(permission.Options,
				PermissionOption{Label: "Approve plan", Raw: "default", Kind: "allow"},
				PermissionOption{Label: "Approve and accept edits", Raw: "acceptEdits", Kind: "allow"})
		} else {
			permission.Options = append(permission.Options, PermissionOption{Label: "Allow once", Kind: "allow"})
			if alwaysRules(req.pendingTool) != nil {
				permission.Options = append(permission.Options, PermissionOption{Label: "Always allow", Raw: "always", Kind: "allow"})
			}
		}
	}
	permission.Options = append(permission.Options, PermissionOption{Label: "Deny", Kind: "deny"})
	return permission, nil
}

func (a *PromptAPI) permission(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if _, ok := a.getSession(w, r, id); !ok {
		return
	}
	a.jobs.Start(w, r, "permission", func(ctx context.Context) (map[string]any, error) {
		fields := map[string]any{"id": id, "permission": nil}
		prompt, err := a.PeekPermission(ctx, id)
		if prompt.Present {
			fields["permission"] = prompt
		}
		return fields, err
	})
}

var (
	errChanged   = errors.New("CHANGED")
	errQuestion  = errors.New("QUESTION_GONE")
	errBridge    = errors.New("BRIDGE_ERROR")
	errOnPC      = errors.New("ON_COMPUTER")
	errAmbiguous = errors.New("AMBIGUOUS_CHOICE")
	errAttempts  = errors.New("PROMPT_STATE_UNAVAILABLE")
)

func (a *PromptAPI) getSession(w http.ResponseWriter, r *http.Request, id string) (sessions.Session, bool) {
	row, found, err := a.sessions.Get(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
	} else if !found {
		apiError(w, http.StatusNotFound, "NO_SUCH_SESSION")
	}
	return row, found && err == nil
}

func decodePrompt(w http.ResponseWriter, r *http.Request, body any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	if decoder.Decode(body) != nil || decoder.Decode(new(any)) != io.EOF {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return false
	}
	return true
}

func promptError(w http.ResponseWriter, err error) {
	var missing *desktop.InterfaceUnavailable
	switch {
	case errors.As(err, &missing):
		writeDiscoveryJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "error": "DESKTOP_INTERFACE_UNAVAILABLE", "message": missing.Error(),
		})
	case errors.Is(err, cdp.ErrUnavailable), errors.Is(err, cdp.ErrNoReply), errors.Is(err, errAttempts):
		apiError(w, http.StatusServiceUnavailable, jobFailure(err).(string))
	case errors.Is(err, errChanged), errors.Is(err, errQuestion), errors.Is(err, errOnPC), errors.Is(err, errAmbiguous):
		apiError(w, http.StatusConflict, err.Error())
	default:
		apiError(w, http.StatusConflict, errBridge.Error())
	}
}

func (a *PromptAPI) approve(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID, ToolID, Expect, Kind, Raw, Reason, Rules string }
	if !decodePrompt(w, r, &body) {
		return
	}
	expect := singleLine(body.Expect)
	if body.ID == "" || body.ToolID == "" || expect == "" || (body.Kind != "allow" && body.Kind != "deny") {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	row, ok := a.getSession(w, r, body.ID)
	if !ok {
		return
	}
	pending, err := a.pending(r.Context(), row.ID)
	if err != nil {
		promptError(w, err)
		return
	}
	req, ok := uniquePrompt(pending, body.ToolID)
	if !ok || req.Other || req.ToolName == "" || req.ToolName == "AskUserQuestion" {
		promptError(w, errChanged)
		return
	}
	card := describeApproval(req.ToolName, req.Input, req.OnlyOnCard)
	if singleLine(card.Text) != expect {
		promptError(w, errChanged)
		return
	}

	decision := "once"
	var patch map[string]any
	switch body.Kind {
	case "deny":
		if body.Raw != "" {
			promptError(w, errAmbiguous)
			return
		}
		decision = "deny"
		if reason := strings.TrimFunc(body.Reason, jsSpace); reason != "" {
			value, _ := clippedJSONText(reason, 8000)
			patch = map[string]any{"_feedbackMessage": value}
		}
	case "allow":
		if !*card.Allow {
			promptError(w, errOnPC)
			return
		}
		if card.Kind == "plan" {
			mode := firstText(body.Raw, "default")
			if mode != "default" && mode != "acceptEdits" {
				promptError(w, errAmbiguous)
				return
			}
			patch = map[string]any{"_targetMode": mode}
		} else if body.Raw != "" {
			rules := alwaysRules(req.pendingTool)
			if body.Raw != "always" || rules == nil {
				promptError(w, errAmbiguous)
				return
			}
			if body.Rules != *rules {
				promptError(w, errChanged)
				return
			}
			decision = "always"
		}
	}
	if err := a.respond(r.Context(), row, req, decision, patch, errChanged); err != nil {
		promptError(w, err)
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "id": row.ID, "kind": body.Kind, "chose": decision})
}

func (a *PromptAPI) answerDirect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID, AskID string
		Answers   []Answer
	}
	if !decodePrompt(w, r, &body) {
		return
	}
	if body.ID == "" || body.AskID == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	row, ok := a.getSession(w, r, body.ID)
	if !ok {
		return
	}
	pending, err := a.pending(r.Context(), row.ID)
	if err != nil {
		promptError(w, err)
		return
	}
	req, ok := uniquePrompt(pending, body.AskID)
	if !ok || req.Other || req.ToolName != "AskUserQuestion" {
		promptError(w, errQuestion)
		return
	}
	if req.OnlyOnCard {
		promptError(w, errOnPC)
		return
	}
	var input struct{ Questions []sessions.Question }
	if json.Unmarshal(req.Input, &input) != nil {
		promptError(w, errQuestion)
		return
	}
	answers := questionAnswers(input.Questions, body.Answers)
	if answers == nil {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if err := a.respond(r.Context(), row, req, "once", map[string]any{"answers": answers}, errQuestion); err != nil {
		promptError(w, err)
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// answerOffer answers Claude's "Start this in its own session?" card: New session, Do it here, or Don't ask again.
func (a *PromptAPI) answerOffer(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID, TaskID, Choice string }
	if !decodePrompt(w, r, &body) {
		return
	}
	if body.ID == "" || body.TaskID == "" || (body.Choice != "new" && body.Choice != "here" && body.Choice != "mute") {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	row, ok := a.getSession(w, r, body.ID)
	if !ok {
		return
	}
	pending, err := a.pending(r.Context(), row.ID)
	if err != nil {
		promptError(w, err)
		return
	}
	if req, ok := uniquePrompt(pending, body.TaskID); !ok || !req.Offer {
		promptError(w, errChanged)
		return
	}
	var result string
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	err = a.writer.Write(ctx, "answer_offer", &result, row.ID, body.TaskID, body.Choice)
	cancel()
	switch {
	case err != nil:
		promptError(w, err)
	case result == "changed":
		promptError(w, errChanged)
	case result == "no-accept":
		promptError(w, &desktop.InterfaceUnavailable{Name: "acceptSideSessionOffer"})
	case result == "no-mute":
		promptError(w, &desktop.InterfaceUnavailable{Name: "muteSideSessionOffers"})
	case result == "no-pop":
		promptError(w, &desktop.InterfaceUnavailable{Name: "popBackgroundTaskSuggestionById"})
	case result == "no-read":
		promptError(w, &desktop.InterfaceUnavailable{Name: "getSession"})
	case result == "unreadable":
		promptError(w, cdp.ErrUnavailable)
	case result != "submitted":
		promptError(w, errBridge)
	default:
		writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "id": row.ID, "choice": body.Choice})
	}
}

// pressNotice presses a button on one of Claude Desktop's session notices: ignore a suggested task,
// retry a side session that never started, or resume a session imported from the CLI.
func (a *PromptAPI) pressNotice(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID, Action, TaskID string }
	if !decodePrompt(w, r, &body) {
		return
	}
	if body.ID == "" || !slices.Contains([]string{"dismiss", "retry", "import"}, body.Action) || (body.Action == "dismiss") != (body.TaskID != "") {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	row, ok := a.getSession(w, r, body.ID)
	if !ok {
		return
	}
	var result string
	ctx, cancel := context.WithTimeout(r.Context(), 22*time.Second)
	err := a.writer.Write(ctx, "session_notice", &result, row.ID, body.Action, body.TaskID)
	cancel()
	switch {
	case err != nil:
		promptError(w, err)
	case result == "changed":
		promptError(w, errChanged)
	case strings.HasPrefix(result, "no-"):
		promptError(w, &desktop.InterfaceUnavailable{Name: strings.TrimPrefix(result, "no-")})
	case result == "unreadable":
		promptError(w, cdp.ErrUnavailable)
	case result != "submitted":
		promptError(w, errBridge)
	default:
		writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "id": row.ID, "action": body.Action})
	}
}

// dialogChoices are the answers Claude Code takes for each dialog, as Claude Desktop's buttons send them.
var dialogChoices = map[string][]string{
	"refusal":  {"retry_fallback", "edit_prompt"},
	"autoMode": {"continue", "interrupt"},
	"trust":    {"trust", "decline"},
}

// dialogNotice is the line a push notification shows for a dialog.
func dialogNotice(raw json.RawMessage) string {
	var d struct{ Kind, Title, Directory, FallbackModel string }
	_ = json.Unmarshal(raw, &d)
	switch d.Kind {
	case "refusal":
		return "Claude declined this message. Retry with " + firstText(d.FallbackModel, "another model") + "?"
	case "autoMode":
		return firstText(d.Title, "Auto mode needs your answer")
	case "trust":
		return "Trust " + firstText(d.Directory, "this folder") + "?"
	}
	return ""
}

// answerDialog answers one of Claude Code's own dialogs: a refused message, auto mode's safety check or a folder to trust.
func (a *PromptAPI) answerDialog(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID, PromptID, Kind, Choice string }
	if !decodePrompt(w, r, &body) {
		return
	}
	if body.ID == "" || body.PromptID == "" || !slices.Contains(dialogChoices[body.Kind], body.Choice) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	row, ok := a.getSession(w, r, body.ID)
	if !ok {
		return
	}
	pending, err := a.pending(r.Context(), row.ID)
	if err != nil {
		promptError(w, err)
		return
	}
	req, ok := uniquePrompt(pending, body.PromptID)
	var kind struct{ Kind string }
	if ok {
		_ = json.Unmarshal(req.Input, &kind)
	}
	if !ok || !req.Dialog || kind.Kind != body.Kind {
		promptError(w, errChanged)
		return
	}
	var result string
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	err = a.writer.Write(ctx, "answer_dialog", &result, row.ID, body.PromptID, body.Kind, body.Choice)
	cancel()
	switch {
	case err != nil:
		promptError(w, err)
	case result == "changed":
		promptError(w, errChanged)
	case strings.HasPrefix(result, "no-"):
		promptError(w, &desktop.InterfaceUnavailable{Name: strings.TrimPrefix(result, "no-")})
	case result == "unreadable":
		promptError(w, cdp.ErrUnavailable)
	case result != "submitted":
		promptError(w, errBridge)
	default:
		writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "id": row.ID, "choice": body.Choice})
	}
}

func questionAnswers(questions []sessions.Question, given []Answer) map[string]any {
	if len(questions) == 0 || len(questions) != len(given) {
		return nil
	}
	out := make(map[string]any, len(questions))
	for i, question := range questions {
		labels := answerLabels(given[i].Labels)
		other := strings.TrimFunc(given[i].Other, jsSpace)
		if _, duplicate := out[question.Question]; duplicate || question.Question == "" || len(labels) == 0 && other == "" {
			return nil
		}
		for _, label := range labels {
			if len(question.Options) > 0 && !slices.ContainsFunc(question.Options, func(option sessions.QuestionOption) bool { return option.Label == label }) {
				return nil
			}
		}
		multi := question.MultiSelect != nil && *question.MultiSelect
		if !multi && len(labels) > 1 {
			return nil
		}
		switch {
		case multi:
			if other != "" {
				labels = append(labels, other)
			}
			out[question.Question] = labels
		case other != "":
			out[question.Question] = other
		default:
			out[question.Question] = labels[0]
		}
	}
	return out
}

func answerLabels(given []string) []string {
	labels := make([]string, 0, len(given))
	for _, label := range given {
		if label != "" {
			labels = append(labels, label)
		}
	}
	return labels
}

func (a *PromptAPI) answerAsMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string
		Answers []Answer
	}
	if !decodePrompt(w, r, &body) {
		return
	}
	if body.ID == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	row, ok := a.getSession(w, r, body.ID)
	if !ok {
		return
	}
	question := a.sessions.PendingQuestionContext(r.Context(), row)
	if question == nil || question.ID == "" {
		promptError(w, errQuestion)
		return
	}
	text := answersAsText(body.Answers)
	if len(question.Questions) != len(body.Answers) || text == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	for i, item := range question.Questions {
		if (item.MultiSelect == nil || !*item.MultiSelect) && len(answerLabels(body.Answers[i].Labels)) > 1 {
			apiError(w, http.StatusBadRequest, "BAD_REQUEST")
			return
		}
	}
	origin := JobOrigin(r)
	a.jobs.Start(w, r, "answer", func(ctx context.Context) (map[string]any, error) {
		fields := map[string]any{"id": row.ID}
		if a.send == nil {
			return fields, &desktop.InterfaceUnavailable{Name: "sendMessage"}
		}
		// A classic card cannot answer a current bridge request.
		pending, err := a.pending(ctx, row.ID)
		var missing *desktop.InterfaceUnavailable
		if err != nil && !(errors.As(err, &missing) && missing.Name == respondCapability) {
			return fields, err
		}
		current := a.sessions.PendingQuestionContext(ctx, row)
		if len(pending) != 0 || current == nil || !reflect.DeepEqual(current, question) {
			return fields, errQuestion
		}
		digest := sha256.Sum256([]byte(row.ID + "\x00" + question.ID + "\x00" + text))
		cmid := "answer-" + hex.EncodeToString(digest[:20])
		if err := a.send.SendAnswer(ctx, origin, row.ID, text, nil, cmid, true); err != nil {
			return fields, err
		}
		fields["fallback"], fields["sentText"] = "message", text
		return fields, nil
	})
}

func answersAsText(answers []Answer) string {
	lines := make([]string, len(answers))
	count, only := 0, ""
	for i, answer := range answers {
		text := firstText(strings.TrimFunc(answer.Other, jsSpace), strings.Join(answerLabels(answer.Labels), ", "))
		if text != "" {
			count++
			only = text
		}
		lines[i] = strconv.Itoa(i+1) + ". " + firstText(text, "(no answer)")
	}
	if count <= 1 {
		return only
	}
	return strings.Join(lines, "\n")
}

func uniquePrompt(pending []bridgePending, requestID string) (bridgePending, bool) {
	var found bridgePending
	for _, p := range pending {
		if p.RequestID == requestID {
			if found.RequestID != "" {
				return bridgePending{}, false
			}
			found = p
		}
	}
	return found, found.RequestID != ""
}

func (a *PromptAPI) respond(ctx context.Context, row sessions.Session, req bridgePending, decision string, patch map[string]any, gone error) error {
	keyBytes, _ := json.Marshal([2]string{row.ID, req.RequestID})
	key := string(keyBytes)
	prior, err := a.reservePrompt(key)
	if err != nil {
		return err
	}
	if prior == "active" {
		return gone
	}
	if prior != "" {
		if a.reconcilePrompt(ctx, row, req) {
			_ = a.settlePrompt(key, "", false)
			return gone
		}
		if prior == errBridge.Error() {
			return errBridge
		}
		return cdp.ErrNoReply
	}

	retain := cdp.ErrNoReply.Error()
	defer func() { _ = a.settlePrompt(key, retain, true) }()

	// Reserve the attempt on disk before the evaluate can reach Desktop.
	var result string
	writeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	err = a.writer.Write(writeCtx, "respond_permission", &result, row.ID, req.raw, decision, patch)
	cancel()
	switch {
	case err != nil:
		var missing *desktop.InterfaceUnavailable
		beforeSubmit := !errors.Is(err, cdp.ErrNoReply) &&
			(errors.Is(err, cdp.ErrUnavailable) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
		if beforeSubmit || errors.As(err, &missing) {
			retain = ""
			return err
		}
		if a.reconcilePrompt(ctx, row, req) {
			retain = ""
			return nil
		}
		return cdp.ErrNoReply
	case result == "changed":
		retain = ""
		return gone
	case result == "no-respond":
		retain = ""
		return &desktop.InterfaceUnavailable{Name: respondCapability}
	case result == "no-read":
		retain = ""
		return &desktop.InterfaceUnavailable{Name: "getSession"}
	case result == "unreadable":
		retain = ""
		return cdp.ErrUnavailable
	case result != "submitted":
		retain = errBridge.Error()
		if a.reconcilePrompt(ctx, row, req) {
			retain = ""
			return nil
		}
		return errBridge
	}

	verify, stop := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer stop()
	for i := 0; i < 20; i++ {
		if i > 0 {
			select {
			case <-verify.Done():
				return cdp.ErrNoReply
			case <-time.After(150 * time.Millisecond):
			}
		}
		pending, err := a.pending(verify, row.ID)
		if err != nil {
			if a.reconcilePrompt(verify, row, req) {
				retain = ""
				return nil
			}
			return cdp.ErrNoReply
		}
		if !slices.ContainsFunc(pending, func(p bridgePending) bool { return p.RequestID == req.RequestID }) {
			retain = ""
			return nil
		}
	}
	retain = errBridge.Error()
	return errBridge
}

func (a *PromptAPI) reconcilePrompt(ctx context.Context, row sessions.Session, req bridgePending) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	// Read the local result first. If it exists, allow the renderer a short
	// period to catch up, but require the exact request to be absent there.
	toolID := firstText(req.CLIToolUseID, req.RequestID)
	var resolved bool
	_ = a.sessions.VisitTranscriptTail(ctx, row, 4<<20, func(line []byte) {
		if resolved {
			return
		}
		record, ok := sessions.ParseRow(line)
		if ok {
			resolved = slices.ContainsFunc(record.Blocks(), func(block sessions.ContentBlock) bool {
				return block.Type == "tool_result" && block.ToolUseID == toolID
			})
		}
	})
	for {
		pending, err := a.pending(ctx, row.ID)
		if err == nil && !slices.ContainsFunc(pending, func(p bridgePending) bool { return p.RequestID == req.RequestID }) {
			return true
		}
		if !resolved || err != nil {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(150 * time.Millisecond):
		}
	}
}

type promptAttempt struct {
	code    string
	expires time.Time
}

// Keep the legacy string format for bridge permission attempts.
func (p promptAttempt) MarshalJSON() ([]byte, error) {
	if p.expires.IsZero() {
		return json.Marshal(p.code)
	}
	return json.Marshal(p.expires)
}

func (p *promptAttempt) UnmarshalJSON(raw []byte) error {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	if expiry, err := time.Parse(time.RFC3339Nano, value); err == nil {
		p.expires, p.code = expiry, cdp.ErrNoReply.Error()
	} else {
		p.code = value
	}
	return nil
}

func dialogAttemptKey(key, hash string) string {
	raw, _ := json.Marshal([3]string{"dialog", key, hash})
	return string(raw)
}

func dialogAttemptParts(key string) (parts []string) {
	if strings.HasPrefix(key, `["dialog",`) {
		_ = json.Unmarshal([]byte(key), &parts)
	}
	if len(parts) != 3 {
		return nil
	}
	return parts
}

func (a *PromptAPI) reservePrompt(key string) (string, error) {
	a.attemptMu.Lock()
	defer a.attemptMu.Unlock()
	if err := a.loadAttempts(); err != nil {
		return "", err
	}
	if a.active[key] {
		return "active", nil
	}
	if prior := a.attempts[key]; prior.code != "" && (prior.expires.IsZero() || time.Now().Before(prior.expires)) {
		return prior.code, nil
	}
	if err := a.writeAttempt(key, cdp.ErrNoReply.Error()); err != nil {
		return "", err
	}
	a.active[key] = true
	return "", nil
}

func (a *PromptAPI) settlePrompt(key, code string, owner bool) error {
	a.attemptMu.Lock()
	defer a.attemptMu.Unlock()
	if owner {
		delete(a.active, key)
	} else if a.active[key] {
		return nil
	}
	if err := a.loadAttempts(); err != nil {
		return err
	}
	if a.attempts[key].code == code {
		return nil
	}
	return a.writeAttempt(key, code)
}

// Call with attemptMu held.
func (a *PromptAPI) loadAttempts() error {
	if a.attempts != nil {
		return nil
	}
	var saved map[string]promptAttempt
	if err := store.ReadJSON(a.attemptPath, &saved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errAttempts
	}
	if saved == nil {
		saved = make(map[string]promptAttempt)
	}
	a.attempts = saved
	return nil
}

func (a *PromptAPI) writeAttempt(key, code string) error {
	next := maps.Clone(a.attempts)
	if code == "" {
		delete(next, key)
	} else {
		attempt := promptAttempt{code: code}
		if dialogAttemptParts(key) != nil {
			attempt.expires = time.Now().Add(dialogAttemptTTL)
		}
		next[key] = attempt
	}
	for key, attempt := range next {
		if !a.active[key] && !attempt.expires.IsZero() && !time.Now().Before(attempt.expires) {
			delete(next, key)
		}
	}
	if err := os.MkdirAll(filepath.Dir(a.attemptPath), 0o700); err != nil {
		return errAttempts
	}
	if err := store.WriteJSON(a.attemptPath, next); err != nil {
		return errAttempts
	}
	a.attempts = next
	return nil
}

func (a *PromptAPI) pressDialog(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key, Hash, Label string
		Index            *int
	}
	if !decodePrompt(w, r, &body) {
		return
	}
	if hash, err := hex.DecodeString(body.Hash); err != nil || len(hash) != sha256.Size ||
		!desktop.ValidDialogKey(body.Key) || body.Label == "" || body.Index == nil ||
		(*body.Index < 0 && (*body.Index != -1 || body.Label != desktop.DialogDismiss)) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	a.jobs.Start(w, r, "dialog-press", func(ctx context.Context) (map[string]any, error) {
		fields := map[string]any{"key": body.Key, "label": body.Label, "closed": false}
		if a.ui == nil {
			return fields, cdp.ErrUnavailable
		}
		// Protect the same dialog identity across a reconnect or server restart.
		key := dialogAttemptKey(body.Key, body.Hash)
		var reserved bool
		closed, err := a.ui.PressDialog(ctx, body.Key, body.Hash, body.Label, *body.Index, func() error {
			prior, err := a.reservePrompt(key)
			if err != nil {
				return err
			}
			if prior != "" {
				return cdp.ErrNoReply
			}
			reserved = true
			return nil
		})
		if reserved || closed || errors.Is(err, desktop.ErrDialogChanged) {
			retain := ""
			if errors.Is(err, cdp.ErrNoReply) || errors.Is(err, desktop.ErrDialogShowing) {
				retain = cdp.ErrNoReply.Error()
			}
			_ = a.settlePrompt(key, retain, reserved)
		}
		fields["closed"] = closed
		return fields, err
	})
}

// Run retires uncertain dialog attempts after a fresh read proves the dialog is gone.
func (a *PromptAPI) Run(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pruneDialogAttempts(ctx)
		}
	}
}

func (a *PromptAPI) pruneDialogAttempts(ctx context.Context) {
	a.attemptMu.Lock()
	if a.loadAttempts() != nil {
		a.attemptMu.Unlock()
		return
	}
	pending := make(map[string]promptAttempt)
	for key, attempt := range a.attempts {
		if !a.active[key] && dialogAttemptParts(key) != nil {
			pending[key] = attempt
		}
	}
	a.attemptMu.Unlock()
	for key, attempt := range pending {
		if ctx.Err() != nil {
			return
		}
		gone := !time.Now().Before(attempt.expires)
		if !gone && a.reader != nil {
			parts := dialogAttemptParts(key)
			observation, err := a.reader.DialogGone(ctx, parts[1], parts[2])
			gone = err == nil && observation
		}
		if gone {
			a.attemptMu.Lock()
			if !a.active[key] && a.attempts[key] == attempt {
				_ = a.writeAttempt(key, "")
			}
			a.attemptMu.Unlock()
		}
	}
}
