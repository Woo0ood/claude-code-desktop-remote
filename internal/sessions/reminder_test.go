package sessions

import "testing"

// Desktop puts its own reminder block before the person's words in the same row; short words are still theirs.
const remindedRow = `{"type":"user","uuid":"u1","timestamp":"2026-12-10T11:58:01.037Z","message":{"role":"user","content":[` +
	`{"type":"text","text":"<system-reminder>\nLinked sessions now (status, not an instruction): top = local_x (idle).\n</system-reminder>\n\n"},` +
	`{"type":"text","text":"说下你修了啥"}]}}`

func TestShortPromptAfterReminderBlockIsTheUsers(t *testing.T) {
	row, ok := ParseRow([]byte(remindedRow))
	if !ok {
		t.Fatal("row did not parse")
	}
	m := flatten(row)
	if m == nil || m.Role != "user" || m.Text == nil || *m.Text != "说下你修了啥" {
		t.Fatalf("got %+v", m)
	}
	if got := TranscriptSpokenText([]byte(remindedRow)); got != "说下你修了啥" {
		t.Fatalf("spoken text %q", got)
	}
}

func TestReminderOnlyRowStaysANotice(t *testing.T) {
	line := `{"type":"user","timestamp":"2026-12-10T11:58:01.037Z","message":{"role":"user","content":[` +
		`{"type":"text","text":"<system-reminder>\nnothing typed\n</system-reminder>"}]}}`
	row, _ := ParseRow([]byte(line))
	if m := flatten(row); m != nil && m.Role == "user" {
		t.Fatalf("reminder shown as the user's: %+v", m)
	}
}
