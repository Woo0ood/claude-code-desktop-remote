package sessions

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReportFindingsKeepsWholeInput(t *testing.T) {
	summary := strings.Repeat("x", 2000)
	input, _ := json.Marshal(map[string]any{"findings": []map[string]any{{"file": "a.go", "summary": summary, "failure_scenario": "y"}}})
	got := displayTool(ContentBlock{Type: "tool_use", ID: "toolu_1", Name: "ReportFindings", Input: input})
	if !json.Valid([]byte(got.Input)) || !strings.Contains(got.Input, summary) {
		t.Fatalf("findings input was clipped to %d bytes", len(got.Input))
	}
}
