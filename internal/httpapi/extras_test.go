package httpapi

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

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
