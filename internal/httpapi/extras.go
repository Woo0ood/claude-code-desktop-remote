package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"ccdr/internal/sessions"
)

type planItem struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

type pullRequest struct {
	Number int    `json:"number"`
	Repo   string `json:"repo"`
	URL    string `json:"url"`
	State  string `json:"state"`
	Branch string `json:"branch,omitempty"`
}

type suggestedChip struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	About    string `json:"about"`
	Prompt   string `json:"prompt"`
	Worktree bool   `json:"worktree"`
	Fork     bool   `json:"fork"`
}

type publishedArtifact struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	UpdatedAt int64  `json:"updatedAt"`
}

type sessionLoop struct {
	ID        string `json:"id"`
	Prompt    string `json:"prompt"`
	Cron      string `json:"cron"`
	Schedule  string `json:"schedule"`
	NextRunAt int64  `json:"nextRunAt"`
	Recurring bool   `json:"recurring"`
}

// peerReceipt says whether a message this session sent to another session arrived and was read.
type peerReceipt struct {
	ToolUseID string `json:"toolUseId"`
	Delivery  string `json:"delivery"`
	ReadAt    int64  `json:"readAt"`
}

type desktopExtras struct {
	PRs               []pullRequest       `json:"prs"`
	Chips             []suggestedChip     `json:"chips"`
	PermissionMode    *string             `json:"permissionMode"`
	RetryStart        bool                `json:"retryStart"`
	ImportUnconfirmed bool                `json:"importUnconfirmed"`
	Error             string              `json:"error"`
	Artifacts         []publishedArtifact `json:"artifacts"`
	Loops             []sessionLoop       `json:"loops"`
	Receipts          []peerReceipt       `json:"receipts"`
}

func (a *ReadAPI) extras(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, found := a.getSession(w, ctx, r.URL.Query().Get("id"), "NO_SUCH_SESSION")
	if !found {
		return
	}
	plan := a.planOf(ctx, row)
	var extra desktopExtras
	if a.reader != nil {
		if err := a.readDesktop(ctx, "getSession", "read_extras", &extra, row.ID); err != nil {
			extra = desktopExtras{}
		}
	}
	extra.PRs = slices.DeleteFunc(extra.PRs, func(pr pullRequest) bool {
		return !strings.HasPrefix(pr.URL, "https://")
	})
	if extra.PRs == nil {
		extra.PRs = []pullRequest{}
	}
	if extra.Chips == nil {
		extra.Chips = []suggestedChip{}
	}
	extra.Artifacts = slices.DeleteFunc(extra.Artifacts, func(a publishedArtifact) bool {
		return !strings.HasPrefix(a.URL, "https://claude.ai/")
	})
	if extra.Artifacts == nil {
		extra.Artifacts = []publishedArtifact{}
	}
	if extra.Loops == nil {
		extra.Loops = []sessionLoop{}
	}
	if extra.Receipts == nil {
		extra.Receipts = []peerReceipt{}
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK   bool       `json:"ok"`
		Plan []planItem `json:"plan"`
		desktopExtras
	}{true, plan, extra})
}

type planInputItem struct {
	Content *string
	Subject string
	Status  string
}

func (i planInputItem) item() planItem {
	text := i.Subject
	if i.Content != nil {
		text = *i.Content
	}
	status := i.Status
	if !validPlanStatus(status) {
		status = "pending"
	}
	return planItem{Text: prefixText(text, 300), Status: status}
}

func validPlanStatus(status string) bool {
	return status == "pending" || status == "in_progress" || status == "completed"
}

type planTask struct {
	ID   string
	Item planItem
}

const cliPlanTool = "ccdr__update_plan"

type planReplay struct {
	list              []planItem
	tasks             []planTask
	waiting           int
	cliPlan           bool
	assistantFinished bool
	interrupted       bool
	openTools         map[string]struct{}
}

func (a *ReadAPI) planOf(ctx context.Context, row sessions.Session) []planItem {
	replay := planReplay{}
	err := a.sessions.VisitTranscriptTail(ctx, row, 6*1024*1024, replay.feed)
	if err != nil {
		return []planItem{}
	}
	if replay.list == nil {
		return []planItem{}
	}
	if replay.cliPlan && a.reader != nil {
		var state struct{ Exists, Running, Turn, Awaiting, TurnStopped bool }
		check, cancel := context.WithTimeout(ctx, desktopReadBudget)
		defer cancel()
		if err := a.reader.Read(check, "getSession", "read_send_state", &state, row.ID); err == nil && state.Exists && !state.Running && !state.Turn && !state.Awaiting {
			if state.TurnStopped || replay.interrupted || (!replay.assistantFinished && len(replay.openTools) != 0) {
				return []planItem{}
			}
			if replay.assistantFinished {
				replay.completeList()
			}
		}
	}
	return replay.list
}

func (p *planReplay) feed(line []byte) {
	if !bytes.Contains(line, []byte("ccd_turn__update_plan")) && !bytes.Contains(line, []byte("ccd_turn__wrap_up")) &&
		!bytes.Contains(line, []byte(cliPlanTool)) &&
		!bytes.Contains(line, []byte("TodoWrite")) && !bytes.Contains(line, []byte("TaskCreate")) &&
		!bytes.Contains(line, []byte("TaskUpdate")) && !(p.waiting > 0 && bytes.Contains(line, []byte(`"task"`))) &&
		!(p.cliPlan && (bytes.Contains(line, []byte(`"assistant"`)) || bytes.Contains(line, []byte(`"user"`)))) {
		return
	}
	var row struct {
		Type        string
		IsSidechain bool
		Message     struct {
			Content json.RawMessage
		}
		ToolUseResult struct {
			Task struct {
				planInputItem
				ID json.RawMessage
			}
		}
	}
	if json.Unmarshal(line, &row) != nil || row.IsSidechain {
		return
	}
	task := row.ToolUseResult.Task
	if id := planScalar(task.ID); id != "" && id != "null" && p.waiting > 0 {
		p.waiting--
		if at := p.taskIndex(id); at >= 0 {
			p.tasks[at].Item = task.item()
		} else {
			p.tasks = append(p.tasks, planTask{id, task.item()})
		}
		p.showTasks()
	}
	if p.cliPlan && row.Type == "user" {
		p.observeUser(line, row.Message.Content)
	}
	if row.Type != "assistant" {
		return
	}
	var blocks []sessions.ContentBlock
	if err := json.Unmarshal(row.Message.Content, &blocks); err != nil || blocks == nil {
		p.assistantFinished = false
		return
	}
	// Tool calls and the final reply can be separate assistant rows. Only
	// the latest main-conversation assistant message can close a CLI plan.
	p.assistantFinished = !slices.ContainsFunc(blocks, func(block sessions.ContentBlock) bool { return block.Type == "tool_use" })
	for _, call := range blocks {
		if call.Type != "tool_use" {
			continue
		}
		switch {
		case planTool(call.Name, "ccd_turn__update_plan"):
			p.updateList(call.Input)
			p.cliPlan = false
		case planTool(call.Name, cliPlanTool):
			p.updateList(call.Input)
			p.cliPlan = true
		case planTool(call.Name, "ccd_turn__wrap_up"):
			if p.tasks == nil {
				p.completeList()
			}
		case call.Name == "TodoWrite":
			var input struct{ Todos json.RawMessage }
			_ = json.Unmarshal(call.Input, &input)
			p.replaceList(input.Todos)
		case call.Name == "TaskCreate":
			if p.tasks == nil {
				p.tasks = []planTask{}
			}
			p.waiting++
		case call.Name == "TaskUpdate" && p.tasks != nil:
			p.updateTask(call.Input)
			p.showTasks()
		}
		if p.cliPlan && call.ID != "" {
			if p.openTools == nil {
				p.openTools = make(map[string]struct{})
			}
			p.openTools[call.ID] = struct{}{}
		}
	}
}

func (p *planReplay) observeUser(line []byte, content json.RawMessage) {
	var text string
	var blocks []sessions.ContentBlock
	if json.Unmarshal(content, &text) == nil && interruptedText(text) {
		p.interrupted = true
		return
	}
	if json.Unmarshal(content, &blocks) == nil {
		for _, block := range blocks {
			switch block.Type {
			case "text":
				if interruptedText(block.Text) {
					p.interrupted = true
					return
				}
			case "tool_result":
				delete(p.openTools, block.ToolUseID)
				var resultText string
				_ = json.Unmarshal(block.Content, &resultText)
				if block.IsError && interruptedText(resultText) {
					p.interrupted = true
				}
			}
		}
	}
	if sessions.TranscriptSpokenText(line) != "" && !slices.ContainsFunc(blocks, func(block sessions.ContentBlock) bool { return block.Type == "tool_result" }) {
		p.interrupted = false
		clear(p.openTools)
	}
}

func interruptedText(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "[Request interrupted by user")
}

func (p *planReplay) completeList() {
	for i := range p.list {
		p.list[i].Status = "completed"
	}
}

func planTool(name, tool string) bool {
	return name == tool || strings.HasSuffix(name, "__"+tool)
}

func (p *planReplay) updateList(raw json.RawMessage) {
	var input struct {
		Items, Done, Advance, Start json.RawMessage
	}
	_ = json.Unmarshal(raw, &input)
	p.replaceList(input.Items)
	if p.list == nil {
		return
	}
	for _, done := range planArray[json.RawMessage](input.Done) {
		if n := planIndex(done); n >= 0 && n < len(p.list) {
			p.list[n].Status = "completed"
		}
	}
	if planScalar(input.Advance) == "true" {
		if at := slices.IndexFunc(p.list, func(item planItem) bool { return item.Status == "in_progress" }); at >= 0 {
			p.list[at].Status = "completed"
		}
		if at := slices.IndexFunc(p.list, func(item planItem) bool { return item.Status == "pending" }); at >= 0 {
			p.list[at].Status = "in_progress"
		}
	}
	if next := planIndex(input.Start); next >= 0 && next < len(p.list) {
		for i := range p.list {
			if p.list[i].Status == "in_progress" {
				p.list[i].Status = "pending"
			}
		}
		p.list[next].Status = "in_progress"
	}
}

func (p *planReplay) replaceList(raw json.RawMessage) {
	items := planArray[planInputItem](raw)
	if items == nil {
		return
	}
	p.list = make([]planItem, 0, len(items))
	p.tasks, p.waiting = nil, 0
	p.cliPlan = false
	for _, item := range items {
		p.list = append(p.list, item.item())
	}
}

func (p *planReplay) showTasks() {
	p.cliPlan = false
	p.list = make([]planItem, 0, len(p.tasks))
	for _, task := range p.tasks {
		p.list = append(p.list, task.Item)
	}
}

func (p *planReplay) taskIndex(id string) int {
	return slices.IndexFunc(p.tasks, func(task planTask) bool { return task.ID == id })
}

func (p *planReplay) updateTask(raw json.RawMessage) {
	var input struct {
		TaskID json.RawMessage
		Status string
	}
	_ = json.Unmarshal(raw, &input)
	if i := p.taskIndex(planScalar(input.TaskID)); i >= 0 {
		if input.Status == "deleted" {
			p.tasks = slices.Delete(p.tasks, i, i+1)
		} else if validPlanStatus(input.Status) {
			p.tasks[i].Item.Status = input.Status
		}
	}
}

func planArray[T any](raw json.RawMessage) []T {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		raw = json.RawMessage(text)
	}
	var items []T
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	return items
}

func planScalar(raw json.RawMessage) string {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

func planIndex(raw json.RawMessage) int {
	n, err := strconv.Atoi(strings.TrimSpace(planScalar(raw)))
	if err != nil || n < 1 {
		return -1
	}
	return n - 1
}
