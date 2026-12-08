package httpapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

type attentionFixture struct {
	t          *testing.T
	m          *attentionMonitor
	snapshot   string
	record     string
	transcript string
	cwd        string
	written    time.Time
}

const fixtureSession = "local_notice"

func newAttentionFixture(t *testing.T) *attentionFixture {
	t.Helper()
	home := t.TempDir()
	app, config := filepath.Join(home, "app"), filepath.Join(home, "config")
	cwd := filepath.Join(home, "work", "acme-shop")
	records := filepath.Join(app, "claude-code-sessions", "account", "org")
	for _, dir := range []string{records, cwd, filepath.Join(config, "projects", slugForTest(cwd)), filepath.Join(home, "state")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	record := map[string]any{
		"sessionId": fixtureSession, "cliSessionId": "cli-notice", "title": "Fix the **login** bug", "cwd": cwd,
		"lastAssistantUuid": "turn-mark", "lastActivityAt": 1,
	}
	recordPath := filepath.Join(records, fixtureSession+".json")
	writeJSONFile(t, recordPath, record)
	devices, err := auth.OpenDevices(home)
	if err != nil {
		t.Fatal(err)
	}
	push, err := OpenPush(home, "", devices)
	if err != nil {
		t.Fatal(err)
	}
	read := &ReadAPI{sessions: sessions.New(app, config), snapshots: desktop.NewSnapshots(home, app, nil, true)}
	f := &attentionFixture{
		t: t, cwd: cwd, snapshot: filepath.Join(home, "state", "desktop-snapshot.json"), record: recordPath,
		m: &attentionMonitor{
			push: push, read: read, results: make(chan attentionPeek, attentionPeekLimit),
			queue: make(chan any, pushQueueLimit), announced: make(map[string]string), summarized: make(map[string]bool),
		},
	}
	transcript := filepath.Join(config, "projects", slugForTest(cwd), "cli-notice.jsonl")
	f.transcript = transcript
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-time.Second)
	if err := os.Chtimes(transcript, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	return f
}

// slugForTest is the session store's project folder name for a directory.
func slugForTest(cwd string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' || 'a' <= r && r <= 'z' || '0' <= r && r <= '9' {
			return r
		}
		return '-'
	}, cwd)
}

func writeJSONFile(t *testing.T, path string, value any) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
}

// setTurnMark records a new last message for the session, as Claude does at the end of a turn.
func (f *attentionFixture) setTurnMark(mark string) {
	f.t.Helper()
	writeJSONFile(f.t, f.record, map[string]any{
		"sessionId": fixtureSession, "cliSessionId": "cli-notice", "title": "Fix the **login** bug", "cwd": f.cwd,
		"lastAssistantUuid": mark, "lastActivityAt": 2,
	})
	f.m.read.sessions.InvalidateList()
}

func (f *attentionFixture) touchTranscript(at time.Time) {
	f.t.Helper()
	if err := os.Chtimes(f.transcript, at, at); err != nil {
		f.t.Fatal(err)
	}
}

// state publishes the session's row in Claude's sidebar, as the snapshot poller would.
func (f *attentionFixture) state(running bool, summary *desktop.TurnSummary) {
	f.t.Helper()
	row := desktop.SnapshotRow{SessionID: fixtureSession, Title: "Fix the login bug", Running: running, CWD: f.cwd, Summary: summary}
	writeJSONFile(f.t, f.snapshot, desktop.Snapshot{Sessions: []desktop.SnapshotRow{row}, Groups: []desktop.SnapshotGroup{}})
	// The file reader only reloads a changed file: give each write its own time.
	if f.written.IsZero() {
		f.written = time.Now().Add(-time.Hour)
	}
	f.written = f.written.Add(time.Second)
	if err := os.Chtimes(f.snapshot, f.written, f.written); err != nil {
		f.t.Fatal(err)
	}
}

func (f *attentionFixture) poll(at time.Time) []attentionPush {
	f.t.Helper()
	f.m.poll(f.t.Context(), at)
	var out []attentionPush
	for {
		select {
		case payload := <-f.m.queue:
			out = append(out, payload.(attentionPush))
		default:
			return out
		}
	}
}

func TestTurnEndNoticeCarriesClaudesSummaryLikeDesktop(t *testing.T) {
	f := newAttentionFixture(t)
	start := time.Now()
	f.state(false, nil)
	if got := f.poll(start); len(got) != 0 {
		t.Fatalf("the first look announced old turns: %+v", got)
	}
	f.state(true, nil)
	f.poll(start.Add(time.Second))
	f.state(false, &desktop.TurnSummary{Category: "completed", Detail: "Fixed **login** in `auth.go`; see [the PR](https://example.com/pr/1)", Turn: "t1"})
	if got := f.poll(start.Add(2 * time.Second)); len(got) != 0 {
		t.Fatalf("announced before the turn settled: %+v", got)
	}
	got := f.poll(start.Add(2*time.Second + doneSettle))
	if len(got) != 1 {
		t.Fatalf("want one notice after the turn settled, got %+v", got)
	}
	n := got[0]
	if n.Kind != "done" || n.Title != "Fix the **login** bug" || n.Detail != "Fixed login in 'auth.go'; see the PR" || n.Body != n.Detail || !n.Silent {
		t.Fatalf("turn-end notice is not Desktop's: %+v", n)
	}
	if again := f.poll(start.Add(10 * time.Second)); len(again) != 0 {
		t.Fatalf("the same turn was announced twice: %+v", again)
	}
}

func TestTurnEndNoticeThatNeedsYouUsesWhatClaudeNeeds(t *testing.T) {
	f := newAttentionFixture(t)
	start := time.Now()
	f.state(false, nil)
	f.poll(start)
	f.state(true, nil)
	f.poll(start.Add(time.Second))
	f.state(false, &desktop.TurnSummary{Category: "blocked", Detail: "Stopped at the migration", Action: "Pick the database to migrate to", Turn: "t2"})
	f.poll(start.Add(2 * time.Second))
	got := f.poll(start.Add(5 * time.Second))
	if len(got) != 1 || got[0].Kind != "awaiting" || got[0].Detail != "Pick the database to migrate to" || got[0].Silent {
		t.Fatalf("want a sounding needs-you notice with Claude's request, got %+v", got)
	}
}

func TestTurnWithoutSummaryWaitsForItThenUsesStockWords(t *testing.T) {
	f := newAttentionFixture(t)
	start := time.Now()
	f.state(false, nil)
	f.poll(start)
	f.state(true, nil)
	f.poll(start.Add(time.Second))
	f.state(false, nil)
	f.poll(start.Add(2 * time.Second))
	if got := f.poll(start.Add(2*time.Second + summaryWait - time.Millisecond)); len(got) != 0 {
		t.Fatalf("gave up on the summary early: %+v", got)
	}
	got := f.poll(start.Add(2*time.Second + summaryWait))
	// A session never seen with a summary is announced the way Desktop does: as waiting for you.
	if len(got) != 1 || got[0].Kind != "awaiting" || got[0].Body != noticeAwaiting || got[0].Detail != "" {
		t.Fatalf("want Desktop's stock notice, got %+v", got)
	}
	f.state(false, &desktop.TurnSummary{Category: "completed", Detail: "Done late", Turn: "t3"})
	if late := f.poll(start.Add(20 * time.Second)); len(late) != 0 {
		t.Fatalf("a late summary announced the turn again: %+v", late)
	}
}

func TestTurnWithoutSummaryFromSummarizingSessionIsFinished(t *testing.T) {
	f := newAttentionFixture(t)
	start := time.Now()
	f.state(false, &desktop.TurnSummary{Category: "completed", Detail: "Earlier turn", Turn: "t0"})
	f.poll(start)
	f.state(true, &desktop.TurnSummary{Category: "completed", Detail: "Earlier turn", Turn: "t0"})
	f.poll(start.Add(time.Second))
	f.state(false, &desktop.TurnSummary{Category: "completed", Detail: "Earlier turn", Turn: "t0"})
	f.poll(start.Add(2 * time.Second))
	got := f.poll(start.Add(2*time.Second + summaryWait))
	if len(got) != 1 || got[0].Kind != "done" || got[0].Body != noticeDone {
		t.Fatalf("a stale summary hid the turn's end, or it was not announced as finished: %+v", got)
	}
}

func TestShortTurnAfterStockNoticeIsStillAnnounced(t *testing.T) {
	f := newAttentionFixture(t)
	start := time.Now()
	f.state(false, nil)
	f.poll(start)
	f.state(true, nil)
	f.poll(start.Add(time.Second))
	f.state(false, nil)
	f.poll(start.Add(2 * time.Second))
	if got := f.poll(start.Add(2*time.Second + summaryWait)); len(got) != 1 {
		t.Fatalf("want the stock notice first, got %+v", got)
	}
	// A whole new turn ran between two polls: its last message and its summary are both new.
	f.setTurnMark("turn-mark-2")
	f.state(false, &desktop.TurnSummary{Category: "completed", Detail: "Second turn done", Turn: "t9"})
	f.touchTranscript(start.Add(10 * time.Second))
	got := append(f.poll(start.Add(11*time.Second)), f.poll(start.Add(14*time.Second))...)
	if len(got) != 1 || got[0].Detail != "Second turn done" {
		t.Fatalf("a short new turn was taken for the old turn's late summary: %+v", got)
	}
}

func TestApprovalNoticeIsDesktops(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "acme-shop")
	row := sessions.Session{ID: "s1", Title: "Fix the login bug", CWD: cwd}
	permission := Permission{
		Present: true, Request: "npm test", Options: []PermissionOption{{Label: "Allow once", Kind: "allow"}, {Label: "Deny", Kind: "deny"}},
		notice: describeApprovalNotice("Bash", json.RawMessage(`{"command":"npm   test","description":"Run the tests"}`)),
	}
	n := approvalAlert(row, permission)
	if n.Kind != "approval" || n.Title != "acme-shop" || n.Session != "Fix the login bug" ||
		n.Body != "Allow Claude to run npm test?\nFix the login bug" || n.Approval.Verb != "run" || n.Approval.Target != "npm test" {
		t.Fatalf("approval notice is not Desktop's: %+v %+v", n, n.Approval)
	}
	if n.Tag != "approval-s1" || !n.RequireInteraction || n.Silent {
		t.Fatalf("approval notice must stay and sound: %+v", n)
	}
}

func TestQuestionNoticeShowsTheQuestion(t *testing.T) {
	f := newAttentionFixture(t)
	row := sessions.Session{ID: "s1", Title: "Plan the move"}
	// From the pending AskUserQuestion request, and from the transcript when the request could not be read.
	for _, ask := range []struct {
		permission Permission
		question   string
	}{
		{Permission{asksQuestion: true, question: "Which database\nshould we use?"}, ""},
		{Permission{}, "Which database should we use?"},
	} {
		f.m.emitAwaiting(row, ask.permission, ask.question)
		got := f.poll(time.Now().Add(-time.Hour)) // An old time: nothing else to announce.
		if len(got) != 1 {
			t.Fatalf("want one question notice, got %+v", got)
		}
		n := got[0]
		if n.Kind != "question" || n.Title != "Plan the move" || n.Detail != "Which database should we use?" || n.Body != n.Detail ||
			n.Tag != "question-s1" || n.Silent {
			t.Fatalf("question notice is not Desktop's: %+v", n)
		}
	}
	f.m.emitAwaiting(row, Permission{asksQuestion: true}, "")
	if got := f.poll(time.Now().Add(-time.Hour)); len(got) != 1 || got[0].Body != noticeQuestion {
		t.Fatalf("a question without text needs Desktop's stock words: %+v", got)
	}
}

func TestApprovalNoticeWording(t *testing.T) {
	cases := []struct {
		tool, input, body string
	}{
		{"Edit", `{"file_path":"/repo/src/app.go","old_string":"a","new_string":"b"}`, "Allow Claude to edit /repo/src/app.go?"},
		{"WebFetch", `{"url":"https://example.com","prompt":"read it"}`, "Allow Claude to fetch https://example.com?"},
		{"mcp__claude_ai_Linear__create_issue", `{"title":"Bug","team":"ENG"}`, "Allow Claude to use “create_issue” from “claude ai Linear”: Bug?"},
		{"SomeTool", `{"zeta":"last","alpha":"first"}`, "Allow Claude to use “SomeTool”: last?"},
		{"SomeTool", `{"files":["a.go","b.go"],"n":3}`, "Allow Claude to use “SomeTool”: a.go b.go?"},
		{"ExitPlanMode", `{"plan":"# Move to Postgres\nThen migrate."}`, "Allow Claude to proceed with this plan: Move to Postgres Then migrate.?"},
		{"ExitPlanMode", `{}`, "Allow Claude to leave plan mode?"},
	}
	for _, c := range cases {
		if got := describeApprovalNotice(c.tool, json.RawMessage(c.input)).Body; got != c.body {
			t.Errorf("%s %s: got %q, want %q", c.tool, c.input, got, c.body)
		}
	}
}

func TestNoticeTextIsCutLikeDesktop(t *testing.T) {
	long := strings.Repeat("长", 150)
	if got := noticeProse(long, noticeLimit); got != strings.Repeat("长", 100)+"…" {
		t.Fatalf("not cut at 100 characters: %q", got)
	}
	if got := noticeProse("- **Done**:\n\n  shipped `v2`", noticeLimit); got != "Done: shipped 'v2'" {
		t.Fatalf("markdown left in the notice: %q", got)
	}
	if got := noticeProse("```\n```", noticeLimit); got != "" {
		t.Fatalf("nothing readable should be empty: %q", got)
	}
	if got := noticeTitle("  "); got != noticeFallback {
		t.Fatalf("untitled sessions are Claude Code: %q", got)
	}
}
