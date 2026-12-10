package sessions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Question struct {
	Header      *string          `json:"header,omitempty"`
	Question    string           `json:"question"`
	MultiSelect *bool            `json:"multiSelect,omitempty"`
	Options     []QuestionOption `json:"options,omitzero"`
}

type QuestionOption struct {
	Label       string  `json:"label"`
	Description *string `json:"description,omitempty"`
	Preview     *string `json:"preview,omitempty"`
}

type PendingQuestion struct {
	ID        string     `json:"id"`
	Questions []Question `json:"questions"`
	Direct    bool       `json:"direct,omitempty"`
}

type AnswerPair struct {
	Q string `json:"q"`
	A string `json:"a"`
}

type Ask struct {
	ID        *string      `json:"id"`
	Questions []Question   `json:"questions"`
	Answers   []AnswerPair `json:"answers,omitzero"`
	Dismissed *bool        `json:"dismissed,omitempty"`
}

type ToolUse struct {
	ID      *string   `json:"id"`
	Name    string    `json:"name"`
	Input   string    `json:"input"`
	Done    bool      `json:"done"`
	Label   ToolLabel `json:"label"`
	Files   []string  `json:"files,omitzero"`
	Caption *string   `json:"caption,omitempty"`
	Box     *NextBox  `json:"box,omitempty"`
	Title   *string   `json:"title,omitempty"`
}

type ToolLabel struct {
	Done    string  `json:"done"`
	Running string  `json:"running"`
	Meta    string  `json:"meta"`
	To      *string `json:"to,omitempty"`
}

type NextBox struct {
	Ask     string       `json:"ask"`
	Recap   string       `json:"recap"`
	Actions []NextAction `json:"actions"`
}

type NextAction struct {
	Label  string  `json:"label"`
	Action *string `json:"action"`
}

type Usage struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

type ToolResult struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Error bool   `json:"error"`
}

type Message struct {
	Role        string       `json:"role"`
	TS          *string      `json:"ts"`
	Text        *string      `json:"text,omitempty"`
	Images      int          `json:"images,omitempty"`
	Row         string       `json:"row,omitempty"`
	Queued      *bool        `json:"queued,omitempty"`
	MidTurn     bool         `json:"midTurn,omitempty"`
	Tools       []ToolUse    `json:"tools,omitzero"`
	Thinking    *string      `json:"thinking,omitempty"`
	Usage       *Usage       `json:"usage,omitempty"`
	Error       *bool        `json:"error,omitempty"`
	Name        *string      `json:"name,omitempty"`
	Names       []string     `json:"names,omitzero"`
	From        *string      `json:"from,omitempty"`
	Kind        string       `json:"kind,omitempty"`
	MsgID       *string      `json:"msgId,omitempty"`
	Ask         *Ask         `json:"ask,omitempty"`
	Pairs       []AnswerPair `json:"pairs,omitzero"`
	Dismissed   bool         `json:"dismissed,omitempty"`
	ForTools    []string     `json:"forTools,omitzero"`
	ToolResults []ToolResult `json:"toolResults,omitempty"`
	ForAsk      *string      `json:"forAsk,omitempty"`
	UUID        string       `json:"uuid,omitempty"`
	Model       *string      `json:"model,omitempty"`
	Stop        *string      `json:"stop,omitempty"`
}

// Some fields are nullable on a particular role and omitted on every other role.
func (m Message) MarshalJSON() ([]byte, error) {
	type fields Message
	switch m.Role {
	case "assistant":
		return json.Marshal(struct {
			fields
			Model *string `json:"model"`
			Stop  *string `json:"stop"`
		}{fields(m), m.Model, m.Stop})
	case "peer":
		return json.Marshal(struct {
			fields
			Name  *string `json:"name"`
			From  *string `json:"from"`
			MsgID *string `json:"msgId"`
		}{fields(m), m.Name, m.From, m.MsgID})
	case "answered":
		return json.Marshal(struct {
			fields
			ForAsk *string `json:"forAsk"`
		}{fields(m), m.ForAsk})
	default:
		return json.Marshal(fields(m))
	}
}

// TranscriptRow exposes original content for tool and media lookups. Text and
// input here are independent of display clipping in Message.
type TranscriptRow struct {
	Type, Timestamp, UUID, CWD, Subtype, Operation string
	// ThinkingDisplay "updates": the row's thinking is a short note to the user between steps, which Claude
	// Desktop shows as text.
	ThinkingDisplay string
	Content         json.RawMessage
	Message         *struct {
		Content    json.RawMessage
		Model      string
		StopReason string `json:"stop_reason"`
		Usage      *struct {
			Input    int64 `json:"input_tokens"`
			Read     int64 `json:"cache_read_input_tokens"`
			Creation int64 `json:"cache_creation_input_tokens"`
			Output   int64 `json:"output_tokens"`
		}
	}
	Attachment *struct {
		Type, Path, Name, Filename string
		Prompt                     json.RawMessage
		Origin                     rowOrigin
	}
	Origin           rowOrigin
	IsCompactSummary bool
	Error            struct{ Formatted, Message string }
	RetryAttempt     int
	MaxRetries       int
}

type rowOrigin struct {
	Kind, Name, From, Body string
	MsgID                  string `json:"msg_id"`
}

type ContentBlock struct {
	Type, Text, Thinking, ID, Name string
	Input, Content                 json.RawMessage
	ToolUseID                      string `json:"tool_use_id"`
	IsError                        bool   `json:"is_error"`
	Source                         *struct {
		Type, Data string
		MediaType  string `json:"media_type"`
	}
}

func ParseRow(line []byte) (TranscriptRow, bool) {
	var row TranscriptRow
	err := json.Unmarshal(line, &row)
	return row, err == nil && row.Type != ""
}

// TranscriptSpokenText returns searchable text from a main-conversation message.
func TranscriptSpokenText(line []byte) string {
	var row struct {
		TranscriptRow
		IsSidechain, IsMeta bool
		ParentToolUseID     string `json:"parent_tool_use_id"`
	}
	if json.Unmarshal(line, &row) != nil || row.IsSidechain || row.IsMeta || row.IsCompactSummary ||
		row.ParentToolUseID != "" || row.Origin.Kind == "peer" || row.Message == nil {
		return ""
	}
	switch row.Type {
	case "user":
		text, notice := unwrap(caveat.ReplaceAllString(promptText(row.Message.Content), ""))
		if notice {
			return ""
		}
		return text
	case "assistant":
		return partText(row.Message.Content)
	default:
		return ""
	}
}

func (row TranscriptRow) Blocks() []ContentBlock {
	switch {
	case row.Message != nil:
		return contentBlocks(row.Message.Content)
	case row.Attachment != nil:
		return contentBlocks(row.Attachment.Prompt)
	default:
		return nil
	}
}

func (row TranscriptRow) Pictures() []ContentBlock {
	var pictures []ContentBlock
	add := func(b ContentBlock) {
		if b.Type != "image" || b.Source == nil || b.Source.Type != "base64" {
			return
		}
		switch b.Source.MediaType {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			pictures = append(pictures, b)
		}
	}
	for _, b := range row.Blocks() {
		if b.Type == "tool_result" {
			for _, nested := range contentBlocks(b.Content) {
				add(nested)
			}
		} else {
			add(b)
		}
	}
	return pictures
}

func contentBlocks(raw json.RawMessage) []ContentBlock {
	var blocks []ContentBlock
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	return blocks
}

func rawString(raw json.RawMessage) (string, bool) {
	var text string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &text) != nil {
		return "", false
	}
	return text, true
}

func partText(raw json.RawMessage) string {
	if text, ok := rawString(raw); ok {
		return text
	}
	var texts []string
	for _, b := range contentBlocks(raw) {
		if b.Type == "text" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

var reminderBlock = regexp.MustCompile(`(?s)^\s*<system-reminder>.*</system-reminder>\s*$`)

// promptText is what a person sent: Desktop can put its own reminder block before their words in the same row,
// and those words are theirs however short they are.
func promptText(raw json.RawMessage) string {
	if text, ok := rawString(raw); ok {
		return text
	}
	var all, own []string
	for _, b := range contentBlocks(raw) {
		if b.Type == "text" {
			all = append(all, b.Text)
			if !reminderBlock.MatchString(b.Text) {
				own = append(own, b.Text)
			}
		}
	}
	if len(own) == 0 {
		return strings.Join(all, "\n")
	}
	return strings.Join(own, "\n")
}

func jsText(raw json.RawMessage) string {
	if text, ok := rawString(raw); ok {
		return text
	}
	switch string(raw) {
	case "", "null", "false", "0":
		return ""
	}
	if raw[0] == '{' {
		return "[object Object]"
	}
	if raw[0] == '[' {
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) == nil {
			parts := make([]string, len(values))
			for i, v := range values {
				parts[i] = jsText(v)
			}
			return strings.Join(parts, ",")
		}
	}
	return string(raw)
}

func firstString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func nullable(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func textValue(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

const (
	textLimit   = 4000
	spokenLimit = 40000
	pageBudget  = 600 * 1024
)

func textLength(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

func prefix(s string, limit int) string {
	n := 0
	for i, r := range s {
		n++
		if r > 0xffff {
			n++
		}
		if n > limit {
			return s[:i]
		}
	}
	return s
}

func clip(s string, limit int) string {
	length := textLength(s)
	if length <= limit {
		return s
	}
	return fmt.Sprintf("%s\n… [%d more characters]", prefix(s, limit), length-limit)
}

var (
	injected = regexp.MustCompile(`(?i)^(?:\s*(?:<task-notification>|\[SYSTEM NOTIFICATION|\[Image: original \d+x\d+|<command-(?:name|message|args)>|<local-command-std(?:out|err)>|<system-reminder>|Caveat: The messages below were generated|Base directory for this skill:|\[Request interrupted by user|\[Request cancelled|\[User dismissed|Stop hook feedback:|<user-prompt-submit-hook>|<cross-session-message|<side-sessions-event>|<ci-monitor-event)|A session-scoped Stop hook is now active)`)
	frameRX  = regexp.MustCompile(`(?i)<system-reminder>|<side-sessions-event>|<ci-monitor-event`)
	sideName = regexp.MustCompile(`The session "([^"]{1,80})" you started`)
	peerName = regexp.MustCompile(`(?:^|\s)(?:from-)?name="([^"]*)"`)
	peerNote = regexp.MustCompile(`<cross-session-message[^>]*\bname="([^"]{1,60})"`)
	peerTag  = regexp.MustCompile(`(?i)^\s*<cross-session-message`)
	reminder = regexp.MustCompile(`(?i)^\s*<system-reminder>`)
	caveat   = regexp.MustCompile(`(?s)\s*<local-command-caveat>.*?</local-command-caveat>\s*`)
	cmdName  = regexp.MustCompile(`<command-name>\s*([^<]+?)\s*</command-name>`)
	cmdArgs  = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
	answered = regexp.MustCompile(`(?i)^\s*(?:Your questions have been answered|The user answered:)`)
	dismiss  = regexp.MustCompile(`(?i)^\s*The user did not answer the questions`)
	pairRX   = regexp.MustCompile(`(?s)"(.+?)"="(.*?)"(?:\s*,\s*|\s*[^"]*$)`)
)

func stripFrames(text string) string {
	for _, frame := range [][2]string{
		{"<system-reminder>", "</system-reminder>"},
		{"<side-sessions-event>", "</side-sessions-event>"},
		{"<ci-monitor-event", "</ci-monitor-event>"},
	} {
		for range 8 {
			start := strings.Index(text, frame[0])
			if start < 0 {
				break
			}
			end := strings.Index(text[start:], frame[1])
			if end < 0 {
				break
			}
			text = text[:start] + text[start+end+len(frame[1]):]
		}
	}
	return strings.TrimSpace(text)
}

func unwrap(text string) (string, bool) {
	auto := injected.MatchString(text)
	if !frameRX.MatchString(text) {
		return text, auto
	}
	bare := stripFrames(text)
	if !auto {
		return firstString(bare, text), false
	}
	if textLength(bare) > 12 && !injected.MatchString(bare) {
		return bare, false
	}
	return text, true
}

func commandAsTyped(text string) string {
	name := cmdName.FindStringSubmatch(text)
	if name == nil {
		return ""
	}
	command := name[1]
	if !strings.HasPrefix(command, "/") {
		command = "/" + command
	}
	if args := cmdArgs.FindStringSubmatch(text); args != nil {
		command += " " + args[1]
	}
	return strings.TrimSpace(command)
}

func peerMessage(origin rowOrigin, ts *string, raw string) *Message {
	name, body := origin.Name, origin.Body
	if strings.TrimSpace(body) == "" {
		body = ""
	}
	if start := strings.Index(raw, "<cross-session-message"); start >= 0 {
		tag := raw[start:]
		if i := strings.IndexByte(tag, '>'); i >= 0 {
			if name == "" {
				if match := peerName.FindStringSubmatch(tag[:i]); match != nil {
					name = match[1]
				}
			}
			if body == "" {
				content, _, _ := strings.Cut(tag[i+1:], "</cross-session-message>")
				body = strings.TrimSpace(content)
			}
		}
	}
	text := clip(firstString(body, raw), spokenLimit)
	return &Message{Role: "peer", TS: ts, Text: &text, From: nullable(origin.From), Name: nullable(name), MsgID: nullable(origin.MsgID)}
}

func injectedMessage(raw string, ts *string) *Message {
	names := make([]string, 0)
	for _, match := range sideName.FindAllStringSubmatch(raw, -1) {
		if !slices.Contains(names, match[1]) {
			names = append(names, match[1])
		}
		if len(names) == 12 {
			break
		}
	}
	kind := ""
	lower := strings.ToLower(raw)
	switch {
	case len(names) > 0 || strings.Contains(lower, "<side-sessions-event>"):
		kind = "side"
	case strings.Contains(lower, "<ci-monitor-event"):
		kind = "ci"
	case peerTag.MatchString(raw):
		kind = "peer"
		if match := peerNote.FindStringSubmatch(raw); match != nil {
			names = append(names, match[1])
		}
	case reminder.MatchString(raw) && stripFrames(raw) == "":
		kind = "reminder"
	}
	if kind != "" {
		text := clip(raw, textLimit)
		return &Message{Role: "notice", TS: ts, Text: &text, Kind: kind, Names: names}
	}
	text := clip(raw, 600)
	return &Message{Role: "system", TS: ts, Text: &text}
}

func markPictures(m *Message, row TranscriptRow) {
	if row.UUID != "" {
		if count := len(row.Pictures()); count > 0 {
			m.Images, m.Row = count, row.UUID
		}
	}
}

func userMessage(row TranscriptRow, raw string, ts *string, midTurn bool) *Message {
	// The uuid lets the client rewind or fork at this very message.
	m := &Message{Role: "user", TS: ts, MidTurn: midTurn, UUID: row.UUID}
	markPictures(m, row)
	if strings.TrimSpace(raw) == "" {
		if m.Images == 0 {
			return nil
		}
		raw = ""
	}
	text, auto := unwrap(raw)
	if auto {
		if midTurn {
			return nil
		}
		return injectedMessage(raw, ts)
	}
	text = clip(text, spokenLimit)
	m.Text = &text
	return m
}

func resultMessage(row TranscriptRow, results []ContentBlock, ts *string) *Message {
	parts := make([]string, 0, len(results))
	ids := make([]string, 0, len(results))
	for _, b := range results {
		if b.ToolUseID != "" {
			ids = append(ids, b.ToolUseID)
		}
		if text, ok := rawString(b.Content); ok {
			parts = append(parts, text)
		} else {
			var nested []string
			for _, item := range contentBlocks(b.Content) {
				text := ""
				if item.Type == "text" {
					text = item.Text
				}
				nested = append(nested, text)
			}
			parts = append(parts, strings.Join(nested, "\n"))
		}
	}
	body := strings.Join(parts, "\n")
	pairs := make([]AnswerPair, 0)
	if answered.MatchString(body) {
		for _, p := range pairRX.FindAllStringSubmatch(body, -1) {
			pairs = append(pairs, AnswerPair{Q: p[1], A: p[2]})
		}
	}
	dismissed := dismiss.MatchString(body)
	if len(pairs) > 0 || dismissed {
		id := nullable(results[0].ToolUseID)
		forTools := []string{}
		if id != nil {
			forTools = append(forTools, *id)
		}
		return &Message{Role: "answered", TS: ts, Pairs: pairs, Dismissed: dismissed, ForAsk: id, ForTools: forTools}
	}
	text := clip(body, 1500)
	m := &Message{Role: "result", TS: ts, Text: &text, Error: &results[0].IsError, ForTools: ids}
	// Preserve individual results for cards when several calls complete in one row.
	if len(results) > 1 {
		for i, b := range results {
			if b.ToolUseID != "" {
				m.ToolResults = append(m.ToolResults, ToolResult{ID: b.ToolUseID, Text: clip(parts[i], 1500), Error: b.IsError})
			}
		}
	}
	markPictures(m, row)
	return m
}

func flatten(row TranscriptRow) *Message {
	ts := nullable(row.Timestamp)
	switch row.Type {
	case "user":
		if row.Message == nil {
			return nil
		}
		content := row.Message.Content
		if row.IsCompactSummary {
			text := clip(partText(content), spokenLimit)
			return &Message{Role: "compact", TS: ts, Text: &text}
		}
		if row.Origin.Kind == "peer" {
			raw, _ := rawString(content)
			return peerMessage(row.Origin, ts, raw)
		}
		var results []ContentBlock
		for _, b := range row.Blocks() {
			if b.Type == "tool_result" {
				results = append(results, b)
			}
		}
		if len(results) > 0 {
			return resultMessage(row, results, ts)
		}
		text := promptText(content)
		// Claude Code's note before a local command (such as /context) is plumbing nobody typed.
		if bare := caveat.ReplaceAllString(text, ""); bare != text {
			if strings.TrimSpace(bare) == "" && len(row.Blocks()) <= 1 {
				return nil
			}
			text = bare
		}
		return userMessage(row, text, ts, false)
	case "assistant":
		return assistantMessage(row, ts)
	case "attachment":
		if row.Attachment == nil {
			return nil
		}
		a := row.Attachment
		if a.Type == "queued_command" {
			switch a.Origin.Kind {
			case "peer":
				raw, _ := rawString(a.Prompt)
				return peerMessage(a.Origin, ts, raw)
			case "human":
				return userMessage(row, promptText(a.Prompt), ts, true)
			}
		}
		switch a.Type {
		case "file", "image", "pasted_text", "pasted_image", "selected_lines", "screenshot":
			text := clip(firstString(a.Path, a.Name, a.Filename, a.Type), 300)
			return &Message{Role: "attachment", TS: ts, Kind: a.Type, Text: &text}
		}
	case "system":
		if row.Subtype == "api_error" {
			text := firstString(row.Error.Formatted, row.Error.Message, "API error")
			if row.RetryAttempt != 0 {
				attempts := "?"
				if row.MaxRetries != 0 {
					attempts = fmt.Sprint(row.MaxRetries)
				}
				text += fmt.Sprintf(" · %d/%s", row.RetryAttempt, attempts)
			}
			text = clip(text, 300)
			return &Message{Role: "system", TS: ts, Kind: "retry", Text: &text}
		}
		if raw := jsText(row.Content); raw != "" {
			text := clip(raw, 800)
			return &Message{Role: "system", TS: ts, Text: &text}
		}
	}
	return nil
}

func questions(raw json.RawMessage) []Question {
	var input struct{ Questions []Question }
	if json.Unmarshal(raw, &input) != nil {
		return nil
	}
	return input.Questions
}

func displayAsk(block ContentBlock) *Ask {
	qs := questions(block.Input)
	out := make([]Question, 0, min(6, len(qs)))
	for _, q := range qs[:min(6, len(qs))] {
		header := prefix(textValue(q.Header), 40)
		multi := q.MultiSelect != nil && *q.MultiSelect
		options := make([]QuestionOption, 0, min(8, len(q.Options)))
		for _, o := range q.Options[:min(8, len(q.Options))] {
			desc := prefix(textValue(o.Description), 200)
			options = append(options, QuestionOption{Label: prefix(o.Label, 80), Description: &desc})
		}
		out = append(out, Question{Header: &header, Question: prefix(q.Question, 400), MultiSelect: &multi, Options: options})
	}
	return &Ask{ID: nullable(block.ID), Questions: out}
}

func assistantMessage(row TranscriptRow, ts *string) *Message {
	if row.Message == nil {
		return nil
	}
	m := &Message{Role: "assistant", TS: ts, UUID: row.UUID, Model: nullable(row.Message.Model), Stop: nullable(row.Message.StopReason), Tools: []ToolUse{}}
	var text, thinking strings.Builder
	add := func(dst *strings.Builder, value string) {
		if dst.Len() > 0 {
			dst.WriteByte('\n')
		}
		dst.WriteString(value)
	}
	for _, b := range row.Blocks() {
		switch b.Type {
		case "text":
			add(&text, b.Text)
		case "thinking":
			if row.ThinkingDisplay == "updates" {
				if note := strings.TrimSpace(b.Thinking); note != "" {
					add(&text, note)
				}
			} else {
				add(&thinking, b.Thinking)
			}
		case "tool_use":
			if b.Name == "AskUserQuestion" {
				m.Ask = displayAsk(b)
			} else {
				m.Tools = append(m.Tools, displayTool(b))
			}
		}
	}
	if text.Len() == 0 && thinking.Len() == 0 && len(m.Tools) == 0 && m.Ask == nil {
		return nil
	}
	words, thoughts := clip(text.String(), spokenLimit), clip(thinking.String(), 2000)
	m.Text, m.Thinking = &words, &thoughts
	if u := row.Message.Usage; u != nil {
		m.Usage = &Usage{In: u.Input + u.Read + u.Creation, Out: u.Output}
	}
	return m
}

type toolInput map[string]json.RawMessage

func inputOf(raw json.RawMessage) toolInput {
	var input toolInput
	_ = json.Unmarshal(raw, &input)
	return input
}

func (i toolInput) string(key string) string {
	text, _ := rawString(i[key])
	return strings.TrimSpace(text)
}

func displayTool(b ContentBlock) ToolUse {
	i := inputOf(b.Input)
	var compact bytes.Buffer
	input := "{}"
	if len(b.Input) > 0 && !bytes.Equal(b.Input, []byte("null")) && json.Compact(&compact, b.Input) == nil {
		input = compact.String()
	}
	t := ToolUse{ID: nullable(b.ID), Name: b.Name, Input: clip(input, 600), Label: stepLabel(b.Name, i)}
	if len(t.Input) != len(input) && artifactPublisher.MatchString(b.Name) {
		t.Title = nullable(prefix(i.string("title"), 300))
	}
	if b.Name == "mcp__easel__chart" {
		// Chart data needs complete JSON. Above the budget, keep the spec for the summary card.
		const chartInputLimit = 32 * 1024
		if len(input) > chartInputLimit {
			delete(i, "data")
			if spec, err := json.Marshal(i); err == nil {
				input = string(spec)
			}
		}
		t.Input = clip(input, chartInputLimit)
	}
	if b.Name == "ReportFindings" {
		// The findings card needs the whole list; a clipped one falls back to a plain step.
		t.Input = clip(input, 32*1024)
	}
	if b.Name == "ccd_turn__wrap_up" || strings.HasSuffix(b.Name, "__ccd_turn__wrap_up") {
		raw := i["actions"]
		if str, ok := rawString(raw); ok {
			raw = json.RawMessage(str)
		}
		var list []toolInput
		_ = json.Unmarshal(raw, &list)
		actions := make([]NextAction, 0, min(len(list), 4))
		for _, a := range list[:min(len(list), 4)] {
			label, action := prefix(a.string("label"), 80), prefix(a.string("action"), 40)
			if label != "" || action != "" {
				actions = append(actions, NextAction{Label: label, Action: nullable(action)})
			}
		}
		t.Box = &NextBox{Ask: prefix(i.string("ask"), 400), Recap: prefix(i.string("recap"), 1500), Actions: actions}
	}
	if strings.HasSuffix(b.Name, "SendUserFile") {
		var files []json.RawMessage
		if json.Unmarshal(i["files"], &files) == nil && files != nil {
			t.Files = make([]string, 0, min(20, len(files)))
			for _, f := range files {
				if text, ok := rawString(f); ok {
					t.Files = append(t.Files, text)
					if len(t.Files) == 20 {
						break
					}
				}
			}
			caption, _ := rawString(i["caption"])
			caption = clip(caption, 600)
			t.Caption = &caption
		}
	}
	return t
}

var artifactPublisher = regexp.MustCompile(`^mcp__.*artifacts.*__(publish_files|publish_version|edit_version)$`)

var stepVerbs = map[string][2]string{
	"Bash": {"Ran", "Running"}, "BashTool": {"Ran", "Running"}, "PowerShell": {"Ran", "Running"},
	"Read": {"Read", "Reading"}, "Edit": {"Edited", "Editing"}, "MultiEdit": {"Edited", "Editing"},
	"NotebookEdit": {"Edited", "Editing"}, "Write": {"Created", "Creating"},
	"Grep": {"Searched", "Searching"}, "Glob": {"Searched", "Searching"}, "LS": {"Listed", "Listing"},
	"WebFetch": {"Fetched", "Fetching"}, "WebSearch": {"Searched web", "Searching web"},
	"Task": {"Ran agent", "Running agent"}, "Agent": {"Ran agent", "Running agent"}, "Skill": {"Ran skill", "Running skill"},
	"TaskGet": {"Read task", "Reading task"}, "TaskList": {"Listed tasks", "Listing tasks"},
	"TaskCreate": {"Added task", "Adding task"}, "TaskStop": {"Stopped task", "Stopping task"},
	"TodoWrite":     {"Updated todos", "Updating todos"},
	"EnterPlanMode": {"Started planning", "Making a plan"}, "ExitPlanMode": {"Proposed plan", "Proposing plan"},
	"AskUserQuestion": {"Asked", "Asking"}, "SendUserFile": {"Sent", "Sending"}, "SendUserMessage": {"Sent", "Sending"},
}

func stepLabel(name string, input toolInput) ToolLabel {
	str := input.string
	if to := str("to"); name == "SendMessage" && to != "" {
		return ToolLabel{Done: "Messaged @" + to, Running: "Messaging @" + to, Meta: clip(str("message"), 200)}
	}
	if name == "mcp__ccd_session_mgmt__send_message" || name == "SendMessage" {
		to := firstString(str("session_id"), str("to"))
		return ToolLabel{Done: "Messaged teammate", Running: "Messaging teammate", Meta: clip(str("message"), 200), To: &to}
	}
	if v, ok := stepVerbs[name]; ok {
		var meta string
		switch name {
		case "Bash", "BashTool", "PowerShell":
			meta = firstString(str("description"), str("command"), "a command")
		case "Read", "Edit", "MultiEdit", "NotebookEdit", "Write":
			path := firstString(str("file_path"), str("notebook_path"))
			meta = path[strings.LastIndexAny(path, "/\\")+1:]
		case "Grep", "Glob":
			meta = str("pattern")
		case "WebFetch":
			meta = str("url")
		case "WebSearch":
			meta = str("query")
		case "Task", "Agent":
			meta = str("description")
		case "Skill":
			if skill := str("skill"); skill != "" {
				meta = "/" + skill
			}
		}
		return ToolLabel{Done: v[0], Running: v[1], Meta: clip(meta, 160)}
	}
	if strings.HasPrefix(name, "mcp__") {
		parts := strings.Split(name, "__")
		label := parts[1]
		if len(parts) > 2 {
			label = firstString(parts[2], label)
		}
		name = strings.ReplaceAll(firstString(label, name), "_", " ")
	}
	return ToolLabel{Done: "Used " + name, Running: "Using " + name}
}
