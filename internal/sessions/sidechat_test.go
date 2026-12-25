package sessions

import (
	"testing"
	"time"
)

func TestSideChatHasMessagesNeedsOwnRowsAfterCreation(t *testing.T) {
	home := t.TempDir()
	row := Session{CWD: "demo", CLIID: "s1"}
	created, _ := time.Parse(time.RFC3339Nano, "2026-12-25T12:28:51.000Z")
	row.CreatedAt = created.UnixMilli()
	store := New(home, home)

	// A side chat only opened holds the copied parent history, all older than its creation.
	writeTranscriptRows(t, home, row, promptRow, replyRow)
	if store.SideChatHasMessages(row) {
		t.Fatal("copied parent rows read as the side chat's own turns")
	}
	if store.SideChatHasMessages(Session{CWD: "demo", CLIID: "missing", CreatedAt: row.CreatedAt}) {
		t.Fatal("a side chat without a transcript read as having messages")
	}

	// Its own turn is appended after the copied rows.
	own := `{"type":"user","uuid":"u9","timestamp":"2026-12-25T12:29:00.000Z","message":{"role":"user","content":"quick question"}}`
	writeTranscriptRows(t, home, row, promptRow, replyRow, own)
	if !store.SideChatHasMessages(row) {
		t.Fatal("side chat turn not recognized")
	}

	// Records of older Claude versions without a creation time stay listed.
	if !store.SideChatHasMessages(Session{CWD: "demo", CLIID: "missing", CreatedAt: 0}) {
		t.Fatal("a record without createdAt must not be hidden")
	}
}

func TestFirstPromptSkipsForkedHistoryAndFindsTheEarliestOwnPrompt(t *testing.T) {
	home := t.TempDir()
	row := Session{CWD: "demo", CLIID: "s2"}
	created, _ := time.Parse(time.RFC3339Nano, "2026-12-25T12:28:51.000Z")
	row.CreatedAt = created.UnixMilli()
	store := New(home, home)

	// The fork copies the parent's prompts; none of them is the side chat's first words.
	writeTranscriptRows(t, home, row, promptRow, replyRow)
	if got := store.FirstPrompt(row); got != "" {
		t.Fatalf("copied parent rows gave %q", got)
	}

	// The first own row carries a system reminder ahead of the person's words; tool results and a
	// reminder-only row around it are not prompts.
	first := `{"type":"user","uuid":"u9","timestamp":"2026-12-25T12:29:00.000Z","message":{"role":"user","content":[{"type":"text","text":"<system-reminder>\nThe user forked this session\n</system-reminder>"},{"type":"text","text":"first question"}]}}`
	result := `{"type":"user","uuid":"u10","timestamp":"2026-12-25T12:29:02.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`
	onlyReminder := `{"type":"user","uuid":"u11","timestamp":"2026-12-25T12:29:05.000Z","message":{"role":"user","content":[{"type":"text","text":"<system-reminder>quiet</system-reminder>"}]}}`
	second := `{"type":"user","uuid":"u12","timestamp":"2026-12-25T12:29:09.000Z","message":{"role":"user","content":"second question"}}`
	writeTranscriptRows(t, home, row, promptRow, replyRow, first, result, onlyReminder, second)
	if got := store.FirstPrompt(row); got != "first question" {
		t.Fatalf("first prompt = %q", got)
	}

	// The answer is kept for the session, and a fork without a transcript has none.
	if got := store.FirstPrompt(Session{CWD: "demo", CLIID: "missing", CreatedAt: row.CreatedAt}); got != "" {
		t.Fatalf("missing transcript gave %q", got)
	}
}
