package httpapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/sessions"
)

type LiveRow struct {
	Phase      string                    `json:"phase"`
	StartedAt  *int64                    `json:"startedAt"`
	OutTokens  int64                     `json:"outTokens"`
	CtxTokens  *int64                    `json:"ctxTokens"`
	Step       *liveStep                 `json:"step"`
	Approval   *liveApproval             `json:"approval"`
	Question   *sessions.PendingQuestion `json:"question"`
	Ask        **string                  `json:"ask,omitempty"`
	OnComputer bool                      `json:"onComputer,omitempty"`
	Offer      *liveOffer                `json:"offer,omitempty"`
	// Dialog is one of Claude Code's own questions in the session (see read_pending.js): its kind, id and contents.
	Dialog json.RawMessage `json:"dialog,omitempty"`
}

// liveOffer is Claude asking whether a task should start in its own session (start_session "offer").
// The turn waits until it is answered.
type liveOffer struct {
	TaskID string `json:"taskId"`
	Title  string `json:"title"`
}

type liveStep struct {
	Tool string `json:"tool"`
	Meta string `json:"meta"`
}

type liveApproval struct {
	ToolID    string   `json:"toolId"`
	Tool      string   `json:"tool"`
	Text      string   `json:"text"`
	Truncated bool     `json:"truncated"`
	Risk      *string  `json:"risk"`
	OpenCalls int      `json:"openCalls"`
	Direct    bool     `json:"direct,omitempty"`
	Always    **string `json:"always,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Allow     *bool    `json:"allow,omitempty"`
	Reason    *string  `json:"reason,omitempty"`
}

type pendingTool struct {
	RequestID   string
	ToolName    string
	Input       json.RawMessage
	OnlyOnCard  bool
	Other       bool
	Offer       bool
	Dialog      bool
	Suggestions []struct {
		Type, Behavior string
		Rules          []struct{ ToolName, RuleContent string }
	}
}

type pendingRead struct {
	ids  []string
	done chan struct{}
	at   time.Time
	rows map[string][]pendingTool
}

// A nil per-session slice means the bridge or that session could not be read.
// An empty, non-nil slice means Desktop explicitly reports no pending requests.
func (a *ReadAPI) pendingAsks(ctx context.Context, ids []string) map[string][]pendingTool {
	if a.reader == nil || len(ids) == 0 {
		return nil
	}
	a.pendingMu.Lock()
	read := a.pending
	if read == nil || !slices.Equal(read.ids, ids) ||
		(!read.at.IsZero() && time.Since(read.at) >= 800*time.Millisecond) {
		read = &pendingRead{ids: ids, done: make(chan struct{})}
		a.pending = read
		go a.fetchPending(ctx, read)
	}
	a.pendingMu.Unlock()

	select {
	case <-read.done:
		return read.rows
	case <-ctx.Done():
		return nil
	}
}

func (a *ReadAPI) fetchPending(ctx context.Context, read *pendingRead) {
	if err := a.readDesktop(ctx, "respondToToolPermission", "read_pending", &read.rows, read.ids); err != nil {
		read.rows = nil
	}
	a.pendingMu.Lock()
	read.at = time.Now()
	close(read.done)
	a.pendingMu.Unlock()
}

func directQuestion(asks []pendingTool) *sessions.PendingQuestion {
	if len(asks) == 0 || asks[0].ToolName != "AskUserQuestion" {
		return nil
	}
	var input struct{ Questions []sessions.Question }
	_ = json.Unmarshal(asks[0].Input, &input)
	if input.Questions == nil {
		input.Questions = []sessions.Question{}
	}
	return &sessions.PendingQuestion{ID: asks[0].RequestID, Direct: true, Questions: input.Questions}
}

// idleAskChecks is how many of the latest idle sessions the live read checks for an open question.
const idleAskChecks = 8

func (a *ReadAPI) live(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	view, err := a.sessionView(ctx)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	// Preserve activity order within a priority, with waits first.
	want := make([]SlimSession, 0, 30)
	for _, awaiting := range []bool{true, false} {
		for _, row := range view {
			if len(want) == 30 {
				break
			}
			if !row.Archived && (row.Running || row.Awaiting) && row.Awaiting == awaiting {
				want = append(want, row)
			}
		}
	}
	ids := make([]string, 0, len(want)+idleAskChecks)
	for _, row := range want {
		ids = append(ids, row.ID)
	}
	// A folder to trust can wait on a session whose turn has ended, and Desktop's sidebar does not flag it,
	// so the latest idle sessions are checked too. They get a row only when one of those questions is open.
	idle := make([]SlimSession, 0, len(view))
	for _, row := range view {
		if !row.Archived && !row.Running && !row.Awaiting {
			idle = append(idle, row)
		}
	}
	slices.SortStableFunc(idle, func(x, y SlimSession) int { return cmp.Compare(y.At, x.At) })
	idle = idle[:min(len(idle), idleAskChecks)]
	for _, row := range idle {
		ids = append(ids, row.ID)
	}
	pending := a.pendingAsks(ctx, ids)
	for _, row := range idle {
		if asks := pending[row.ID]; len(asks) > 0 && (asks[0].Dialog || asks[0].Offer) {
			want = append(want, row)
		}
	}
	rows := make(map[string]LiveRow, len(want))
	for _, row := range want {
		session, found, err := a.sessions.Get(ctx, row.ID)
		if err != nil || !found {
			continue
		}
		messages := a.sessions.Transcript(session, 60, nil)
		calls := a.openCalls(ctx, session)
		asks := pending[row.ID]
		var question *sessions.PendingQuestion
		if asks == nil {
			question = a.sessions.PendingQuestion(session)
		}
		compacting := a.compacting(row.ID, messages.Compacting, row.Running, time.Now())
		rows[row.ID] = makeLiveRow(row, messages.Messages, calls, question, asks, compacting)
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK     bool               `json:"ok"`
		At     int64              `json:"at"`
		PCIdle bool               `json:"pcIdle"`
		Rows   map[string]LiveRow `json:"rows"`
	}{true, time.Now().UnixMilli(), a.pcIdle(), rows})
}

func (a *ReadAPI) pcIdle() bool {
	if a.cfg != nil && a.cfg.Backend == config.BackendCLI {
		return true
	}
	a.idleMu.Lock()
	defer a.idleMu.Unlock()
	if !time.Now().Before(a.idleUntil) {
		idle, err := a.system.IdleFor()
		a.idle = err == nil && idle >= time.Duration(a.idleGateSeconds())*time.Second
		a.idleUntil = time.Now().Add(time.Second)
	}
	return a.idle
}

func makeLiveRow(s SlimSession, messages []sessions.Message, calls []sessions.ContentBlock, fallback *sessions.PendingQuestion, asks []pendingTool, compacting *int64) LiveRow {
	row := LiveRow{Phase: "run"}
	start := -1
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if (msg.Role == "user" && (msg.Queued == nil || !*msg.Queued)) || msg.Role == "peer" || msg.Role == "notice" {
			start = i
			if msg.TS != nil {
				if ts, err := time.Parse(time.RFC3339Nano, *msg.TS); err == nil {
					ms := ts.UnixMilli()
					row.StartedAt = &ms
				}
			}
			break
		}
	}
	for i, msg := range messages {
		if msg.Usage == nil {
			continue
		}
		if i >= start {
			row.OutTokens += msg.Usage.Out
		}
		if msg.Usage.In != 0 {
			contextTokens := msg.Usage.In
			row.CtxTokens = &contextTokens
		}
	}
	var last *sessions.ContentBlock
	if len(calls) > 0 {
		last = &calls[len(calls)-1]
	}
	switch {
	case len(asks) > 0:
		req := asks[0]
		switch {
		case req.ToolName == "AskUserQuestion":
			row.Phase, row.Question = "question", directQuestion(asks)
		case req.Dialog:
			row.Phase, row.Dialog = "dialog", req.Input
		case req.Offer:
			row.Phase, row.Offer = "offer", &liveOffer{TaskID: req.RequestID, Title: offerTitle(req.Input)}
		case req.Other:
			row.Phase, row.OnComputer = "waiting", true
		default:
			approval := describeApproval(req.ToolName, req.Input, req.OnlyOnCard)
			approval.ToolID, approval.OpenCalls, approval.Direct = req.RequestID, 1, true
			always := alwaysRules(req)
			approval.Always = &always
			if approval.Kind == "command" {
				approval.Risk = approvalRisk(approval.Text)
			}
			row.Phase, row.Approval = "approval", &approval
		}
	case fallback != nil:
		row.Phase, row.Question = "question", fallback
	case compacting != nil && s.Running:
		// A /compact runs as its own turn: no tokens yet, and the clock starts when it was taken.
		row.Phase, row.StartedAt, row.OutTokens = "compacting", compacting, 0
	case s.Running && (asks != nil || !s.Awaiting || last == nil):
		if last != nil {
			row.Step = &liveStep{Tool: last.Name, Meta: stepMeta(*last)}
		}
	case asks == nil && last != nil:
		text := describeApproval(last.Name, last.Input, false)
		row.Phase = "approval"
		row.Approval = &liveApproval{ToolID: last.ID, Tool: last.Name, Text: text.Text,
			Truncated: text.Truncated, Risk: approvalRisk(text.Text), OpenCalls: len(calls)}
	default:
		ask := endedWith(messages)
		row.Phase, row.Ask = "waiting", &ask
	}
	return row
}

func offerTitle(raw json.RawMessage) string {
	var input struct{ Title string }
	_ = json.Unmarshal(raw, &input)
	return prefixText(singleLine(input.Title), 200)
}

func endedWith(messages []sessions.Message) *string {
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Role == "user" || msg.Role == "peer" {
			break
		}
		for j := len(msg.Tools) - 1; j >= 0; j-- {
			if box := msg.Tools[j].Box; box != nil {
				return optionalText(box.Ask)
			}
		}
	}
	return nil
}

func (a *ReadAPI) openCalls(ctx context.Context, row sessions.Session) []sessions.ContentBlock {
	open := make(map[string]sessions.ContentBlock)
	order := make([]string, 0)
	_ = a.sessions.VisitTranscriptTail(ctx, row, 256*1024, func(line []byte) {
		if !bytes.Contains(line, []byte("tool_")) {
			return
		}
		r, ok := sessions.ParseRow(line)
		if !ok || r.Message == nil {
			return
		}
		for _, block := range r.Blocks() {
			switch block.Type {
			case "tool_use":
				if _, exists := open[block.ID]; exists {
					order = slices.DeleteFunc(order, func(id string) bool { return id == block.ID })
				}
				open[block.ID] = block
				order = append(order, block.ID)
			case "tool_result":
				if _, exists := open[block.ToolUseID]; exists {
					delete(open, block.ToolUseID)
					order = slices.DeleteFunc(order, func(id string) bool { return id == block.ToolUseID })
				}
			}
		}
	})
	calls := make([]sessions.ContentBlock, 0, len(open))
	for _, id := range order {
		block := open[id]
		if block.Name != "AskUserQuestion" && block.Name != "ExitPlanMode" {
			calls = append(calls, block)
		}
	}
	return calls
}

func shellTool(name string) bool {
	return name == "Bash" || name == "BashTool" || name == "PowerShell"
}

func stepMeta(block sessions.ContentBlock) string {
	var input map[string]string
	_ = json.Unmarshal(block.Input, &input)
	var raw string
	switch {
	case shellTool(block.Name):
		raw = firstText(input["command"], input["description"])
	case input["file_path"] != "" || input["notebook_path"] != "":
		path := firstText(input["file_path"], input["notebook_path"])
		raw = path[strings.LastIndexAny(path, "/\\")+1:]
	default:
		raw = firstText(input["pattern"], input["url"], input["query"], input["description"], input["skill"])
	}
	return prefixText(singleLine(raw), 160)
}

var computerOnlyTool = regexp.MustCompile(`^(mcp__ccd_directory__\w+|credentials_request|browser:submit_credentials|elicitation:ask|vm:ask)$`)
var riskyApproval = regexp.MustCompile(`(?i)\b(passwords?|credentials?|api[ -]?keys?|tokens?|secrets?|otp|2fa|login|sign[ -]?in|pay(ment)?s?|bank|upi|card|transfer|wallet|invoice payment|delete|deleting|remove|erase|wipe|format|uninstall|rm -rf|drop table|registry|regedit|firewall|defender|antivirus|security|uac|administrator|admin rights|group policy|bitlocker|system settings?|control panel)\b`)

func approvalRisk(text string) *string {
	return optionalText(strings.ToLower(riskyApproval.FindString(text)))
}

func describeApproval(name string, raw json.RawMessage, onlyOnCard bool) liveApproval {
	var input map[string]json.RawMessage
	_ = json.Unmarshal(raw, &input)
	str := func(key string) string {
		var value string
		_ = json.Unmarshal(input[key], &value)
		return strings.TrimSpace(value)
	}
	var formatted bytes.Buffer
	if len(raw) == 0 || json.Indent(&formatted, raw, "", "  ") != nil {
		formatted.WriteString("{}")
	}
	kind, text := "tool", formatted.String()
	computerOnly := computerOnlyTool.MatchString(name)
	allow := !computerOnly && !onlyOnCard
	var reason *string
	switch {
	case name == "computer:request_access":
		var apps []struct {
			Resolved      struct{ DisplayName string }
			RequestedName string
		}
		_ = json.Unmarshal(input["apps"], &apps)
		names := make([]string, 0, len(apps))
		for _, app := range apps {
			if label := firstText(strings.TrimSpace(app.Resolved.DisplayName), strings.TrimSpace(app.RequestedName)); label != "" {
				names = append(names, label)
			}
		}
		disabled := false
		_ = json.Unmarshal(input["featureDisabled"], &disabled)
		kind, text = "access", firstText(strings.Join(names, ", "), str("reason"), name)
		summary := prefixText(str("reason"), 600)
		reason = &summary
		allow = !disabled && input["tccState"] == nil && len(names) > 0 && !onlyOnCard
	case name == "ExitPlanMode" && str("plan") != "":
		kind, text = "plan", str("plan")
	case name == "SandboxNetworkAccess":
		kind, text = "network", firstText(str("host"), text)
	case name == "elicitation:ask":
		kind, text = "form", firstText(str("message"), text)
	case computerOnly:
		kind, text = "computer", firstText(str("path"), str("suggested"), str("origin"), text)
	case shellTool(name) && input["command"] != nil:
		var command *string
		if json.Unmarshal(input["command"], &command) == nil && command != nil {
			kind, text = "command", *command
		}
	}
	clipped := prefixText(text, 8000)
	return liveApproval{Tool: name, Kind: kind, Text: clipped, Truncated: clipped != text, Allow: &allow, Reason: reason}
}

func alwaysRules(req pendingTool) *string {
	if len(req.Suggestions) == 0 {
		return nil
	}
	rules := make([]string, 0)
	for _, suggestion := range req.Suggestions {
		if suggestion.Type != "addRules" || suggestion.Behavior != "allow" || len(suggestion.Rules) == 0 {
			return nil
		}
		for _, rule := range suggestion.Rules {
			text := rule.ToolName
			if rule.RuleContent != "" {
				text += "(" + rule.RuleContent + ")"
			}
			rules = append(rules, text)
		}
	}
	text := strings.Join(rules, ", ")
	if text == "" || utf16Length(text) > 300 {
		return nil
	}
	return &text
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
