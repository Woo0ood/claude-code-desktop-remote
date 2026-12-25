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
