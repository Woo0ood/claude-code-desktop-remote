package httpapi

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"ccdr/internal/platform"
)

// Notification text follows Claude Desktop's own notices: the same sources, the same fallbacks and the same lengths.
const (
	noticeLimit       = 100 // Titles and bodies of turn-end and question notices.
	noticeTargetLimit = 160 // What an approval is about ("Allow Claude to run …?").
	noticeFallback    = "Claude Code"
)

// The stock English bodies Claude Desktop shows when Claude wrote nothing about the turn.
const (
	noticeDone     = "Claude finished a task"
	noticeAwaiting = "Claude is waiting for your input"
	noticeQuestion = "Claude is asking you a question"
)

var (
	noticeFence    = regexp.MustCompile("`{3,}\\w*")
	noticeCode     = regexp.MustCompile("`([^`]*)`")
	noticeBold     = regexp.MustCompile(`\*\*([^*]+?)\*\*`)
	noticeLink     = regexp.MustCompile(`\[([^\]]+)\]\([^)\s]+\)`)
	noticeSpaces   = regexp.MustCompile(` {2,}`)
	noticeLeader   = regexp.MustCompile(`^(?:[-*] |#{1,6} )+`)
	noticeHeading  = regexp.MustCompile(`^#{1,6}\s+`)
	noticeMCPTool  = regexp.MustCompile(`^mcp__([A-Za-z\d-]+(?:_[A-Za-z\d-]+)*)__([A-Za-z\d-]+(?:_[A-Za-z\d-]+)*_?)$`)
	noticeUnderbar = regexp.MustCompile(`_+`)
)

// noticeLine is Claude Desktop's plain-text pass for a banner: no invisible characters, one line, cut to limit
// characters with an ellipsis. Empty when nothing readable is left.
func noticeLine(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		// Joiners stay: emoji are built with them.
		if unicode.Is(unicode.Cf, r) && r != '‌' && r != '‍' || r == '⠀' || r == '￼' {
			return -1
		}
		return r
	}, text)
	text = singleLine(text)
	if strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	}) < 0 {
		return ""
	}
	return clipNotice(text, limit)
}

// noticeProse is noticeLine for Claude's own words, which are Markdown: code marks, bold and links are dropped
// for the text they hold, and a leading list or heading mark goes.
func noticeProse(text string, limit int) string {
	text = noticeFence.ReplaceAllString(text, " ")
	text = noticeCode.ReplaceAllString(text, "'$1'")
	text = noticeBold.ReplaceAllString(text, "$1")
	text = noticeLink.ReplaceAllString(text, "$1")
	text = noticeLeader.ReplaceAllString(strings.TrimSpace(noticeSpaces.ReplaceAllString(singleLine(text), " ")), "")
	if strings.IndexFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) < 0 {
		return ""
	}
	return noticeLine(text, limit)
}

func clipNotice(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimRightFunc(string(runes[:limit]), unicode.IsSpace) + "…"
}

// noticeTitle is a session's banner title, as Claude Desktop shows it.
func noticeTitle(title string) string {
	if title = noticeLine(title, noticeLimit); title != "" {
		return title
	}
	return noticeFallback
}

// noticeProject is the project an approval belongs to: the repository a worktree belongs to, else the folder.
func noticeProject(cwd string) string {
	if cwd == "" {
		return noticeFallback
	}
	if main := platform.MainWorktree(cwd); main != "" {
		cwd = main
	}
	if name := noticeLine(filepath.Base(filepath.Clean(cwd)), noticeLimit); name != "" && name != "." && name != string(filepath.Separator) {
		return name
	}
	return noticeFallback
}

// approvalVerbs are the tools Claude Desktop names by what they do ("Allow Claude to run …?").
var approvalVerbs = map[string]string{
	"Bash": "run", "PowerShell": "run", "Read": "read", "Write": "write", "Edit": "edit", "NotebookEdit": "edit",
	"Glob": "search", "Grep": "search", "Task": "run task", "WebFetch": "fetch", "WebSearch": "search",
}

// approvalNotice is what an approval banner says: Claude Desktop's "Allow Claude to run npm test?", in parts so
// the client can say it in the reader's language. Body is the English sentence.
type approvalNotice struct {
	Verb   string `json:"verb,omitempty"`   // run, read, write, edit, search, run task or fetch
	Tool   string `json:"tool,omitempty"`   // the tool's name, when Verb is empty: "Allow Claude to use …"
	Server string `json:"server,omitempty"` // the connector a tool comes from: "“tool” from “server”"
	Target string `json:"target,omitempty"` // the command, file, pattern or address
	Plan   bool   `json:"plan,omitempty"`   // "Allow Claude to proceed with this plan: …?"
	Body   string `json:"-"`
}

func describeApprovalNotice(tool string, raw json.RawMessage) approvalNotice {
	if tool == "ExitPlanMode" {
		var input struct{ Plan string }
		_ = json.Unmarshal(raw, &input)
		target := noticeProse(noticeHeading.ReplaceAllString(strings.TrimSpace(input.Plan), ""), noticeLimit)
		n := approvalNotice{Plan: true, Target: target, Body: "Allow Claude to leave plan mode?"}
		if strings.TrimSpace(input.Plan) != "" {
			n.Body = "Allow Claude to proceed with this plan" + suffix(": ", target) + "?"
		}
		return n
	}
	target := noticeLine(approvalSubject(raw), noticeTargetLimit)
	if verb, ok := approvalVerbs[tool]; ok {
		return approvalNotice{Verb: verb, Target: target, Body: "Allow Claude to " + verb + " " + target + "?"}
	}
	n := approvalNotice{Tool: noticeLine(tool, 80), Target: target}
	if m := noticeMCPTool.FindStringSubmatch(tool); m != nil {
		n.Tool, n.Server = noticeLine(m[2], 40), noticeLine(noticeUnderbar.ReplaceAllString(m[1], " "), 40)
	}
	n.Body = "Allow Claude to use " + n.toolName() + suffix(": ", target) + "?"
	return n
}

func suffix(sep, text string) string {
	if text == "" {
		return ""
	}
	return sep + text
}

// toolName is how Claude Desktop names a tool in a banner: “tool” from “server” for a connector's tools.
func (n approvalNotice) toolName() string {
	if n.Server != "" {
		return "“" + n.Tool + "” from “" + n.Server + "”"
	}
	return "“" + n.Tool + "”"
}

// approvalSubject is the input Claude Desktop puts in an approval banner: the first of the usual fields, else
// the first other text field in the order Claude wrote it, else the first list.
func approvalSubject(raw json.RawMessage) string {
	fields := orderedFields(raw)
	if len(fields) == 0 {
		return ""
	}
	value := func(v json.RawMessage) string {
		var text string
		if json.Unmarshal(v, &text) == nil {
			return text
		}
		var list []any
		if json.Unmarshal(v, &list) == nil {
			parts := make([]string, 0, len(list))
			for _, item := range list {
				if s, ok := item.(string); ok && s != "" {
					parts = append(parts, s)
				}
			}
			return strings.Join(parts, " ")
		}
		return ""
	}
	lookup := make(map[string]json.RawMessage, len(fields))
	for _, f := range fields {
		lookup[f.key] = f.value
	}
	for _, key := range []string{"command", "file_path", "path", "pattern", "query", "url", "prompt", "description"} {
		if text := value(lookup[key]); strings.TrimSpace(text) != "" {
			return text
		}
	}
	for _, wantList := range []bool{false, true} {
		for _, f := range fields {
			if f.key == "_host" || f.key == "device" || isJSONList(f.value) != wantList {
				continue
			}
			if text := value(f.value); strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return ""
}

type jsonField struct {
	key   string
	value json.RawMessage
}

// orderedFields reads a JSON object's top-level fields in the order they were written.
func orderedFields(raw json.RawMessage) []jsonField {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	var fields []jsonField
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return fields
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return fields
		}
		fields = append(fields, jsonField{key, value})
	}
	return fields
}

func isJSONList(value json.RawMessage) bool {
	trimmed := bytes.TrimSpace(value)
	return len(trimmed) > 0 && trimmed[0] == '['
}
