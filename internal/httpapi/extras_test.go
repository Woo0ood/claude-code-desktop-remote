package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

func TestPlanOfReplaysCLIUpdates(t *testing.T) {
	configDir := t.TempDir()
	project := filepath.Join(configDir, "projects", "cli-project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	session := sessions.Session{CLIID: "cli-session"}
	path := filepath.Join(project, session.CLIID+".jsonl")
	transcript := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__ccdr__update_plan","input":{"items":[{"content":"Read source","status":"in_progress"},{"content":"Run tests","status":"pending"},{"content":"Update docs","status":"pending"}]}}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__ccdr__update_plan","input":{"advance":true}}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"ccdr__update_plan","input":{"done":[2],"start":3}}]}}
`
	if err := os.WriteFile(path, []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &ReadAPI{sessions: sessions.New(t.TempDir(), configDir)}
	want := []planItem{
		{Text: "Read source", Status: "completed"},
		{Text: "Run tests", Status: "completed"},
		{Text: "Update docs", Status: "in_progress"},
	}
	if got := a.planOf(t.Context(), session); !slices.Equal(got, want) {
		t.Fatalf("planOf = %+v, want %+v", got, want)
	}
}

type planStateHost struct{ state json.RawMessage }

func (h planStateHost) Health(context.Context) (desktop.Health, error) {
	return desktop.Health{Capabilities: map[string]bool{"getSession": true}}, nil
}

func (h planStateHost) Script(_ context.Context, name string, _ ...any) (json.RawMessage, error) {
	if name != "read_send_state" || h.state == nil {
		return nil, errors.New("session state unavailable")
	}
	return h.state, nil
}

func TestPlanOfFinishesOnlyIdleCLIPlanAfterFinalAssistant(t *testing.T) {
	const plan = `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__ccdr__update_plan","input":{"items":[{"content":"First","status":"completed"},{"content":"Second","status":"in_progress"},{"content":"Third","status":"pending"}]}}]}}` + "\n"
	const text = `{"type":"assistant","message":{"content":[{"type":"text","text":"Finished."}]}}` + "\n"
	const tool = `{"type":"assistant","message":{"content":[{"type":"text","text":"Checking."},{"type":"tool_use","name":"Bash","input":{}}]}}` + "\n"
	const result = `{"type":"user","message":{"content":[{"type":"tool_result","content":"ok"}]}}` + "\n"
	const idle = `{"exists":true,"running":false}`
	const running = `{"exists":true,"running":true}`
	const stopped = `{"exists":true,"turnStopped":true}`
	const prompt = `{"type":"user","message":{"content":"Next prompt"}}` + "\n"
	const interrupt = `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}` + "\n"
	unmatched := strings.Replace(tool, `"name":"Bash"`, `"name":"Bash","id":"tool-1"`, 1)
	matched := strings.Replace(result, `"type":"tool_result"`, `"type":"tool_result","tool_use_id":"tool-1"`, 1)
	for _, tc := range []struct {
		name, transcript, state string
		outcome                 string
	}{
		{"idle after final reply", plan + tool + result + text, idle, "completed"},
		{"still running", plan + text, running, ""},
		{"turn still running", plan + text, `{"exists":true,"turn":true}`, ""},
		{"unknown state", plan + text, "", ""},
		{"missing session", plan + text, `{"exists":false}`, ""},
		{"tool result only", plan + result, idle, ""},
		{"forced stop after a result", plan + unmatched + matched, stopped, "hidden"},
		{"crash after final text", plan + text, stopped, "hidden"},
		{"interrupted transcript", plan + unmatched + matched + interrupt, idle, "hidden"},
		{"interrupted while running", plan + interrupt, `{"exists":true,"running":true,"turnStopped":true}`, ""},
		{"waiting for approval", plan + unmatched, `{"exists":true,"awaiting":true}`, ""},
		{"older crash with dangling call", plan + unmatched, idle, "hidden"},
		{"older turn with dangling call", plan + unmatched + prompt + text, idle, "completed"},
		{"completed tool only", plan + unmatched + matched, idle, ""},
		{"new turn after interruption", plan + interrupt + prompt + text, idle, "completed"},
		{"later tool call", plan + text + tool + result, idle, ""},
		{"sidechain reply", plan + strings.Replace(text, `"type":"assistant"`, `"type":"assistant","isSidechain":true`, 1), idle, ""},
		{"later plan update", plan + text + `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"ccdr__update_plan","input":{"done":[1]}}]}}` + "\n", idle, ""},
		{"desktop plan", strings.Replace(plan, "mcp__ccdr__update_plan", "mcp__ccd_turn__update_plan", 1) + text, idle, ""},
		{"desktop replaces CLI plan", plan + strings.Replace(plan, "mcp__ccdr__update_plan", "mcp__ccd_turn__update_plan", 1) + text, idle, ""},
		{"desktop wrap-up", strings.Replace(plan, "mcp__ccdr__update_plan", "mcp__ccd_turn__update_plan", 1) + strings.Replace(tool, `"Bash"`, `"mcp__ccd_turn__wrap_up"`, 1), running, "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configDir := t.TempDir()
			project := filepath.Join(configDir, "projects", "cli-project")
			if err := os.MkdirAll(project, 0o700); err != nil {
				t.Fatal(err)
			}
			row := sessions.Session{ID: "local_cli-session", CLIID: "cli-session"}
			if err := os.WriteFile(filepath.Join(project, row.CLIID+".jsonl"), []byte(tc.transcript), 0o600); err != nil {
				t.Fatal(err)
			}
			a := &ReadAPI{
				sessions: sessions.New(t.TempDir(), configDir),
				reader:   desktop.NewHostReader(planStateHost{state: json.RawMessage(tc.state)}, nil),
			}
			want := []planItem{{"First", "completed"}, {"Second", "in_progress"}, {"Third", "pending"}}
			switch tc.outcome {
			case "completed":
				want[1].Status, want[2].Status = "completed", "completed"
			case "hidden":
				want = nil
			}
			if got := a.planOf(t.Context(), row); !slices.Equal(got, want) {
				t.Fatalf("planOf = %+v, want %+v", got, want)
			}
		})
	}
}
