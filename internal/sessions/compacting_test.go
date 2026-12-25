package sessions

import (
	"testing"
	"time"
)

const (
	compactQueueRow    = `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-25T12:28:51.795Z","sessionId":"s1","content":"/compact"}`
	compactDequeueRow  = `{"type":"queue-operation","operation":"dequeue","timestamp":"2026-12-25T12:28:51.796Z","sessionId":"s1"}`
	compactMetaRow     = `{"type":"last-prompt","lastPrompt":"hello","sessionId":"s1"}`
	compactBoundaryRow = `{"type":"system","subtype":"compact_boundary","isMeta":false,"timestamp":"2026-12-25T12:29:42.379Z","content":"Conversation compacted","uuid":"b1"}`
	compactSummaryRow  = `{"type":"user","isVisibleInTranscriptOnly":true,"isCompactSummary":true,"uuid":"u2","timestamp":"2026-12-25T12:29:42.375Z","message":{"role":"user","content":"summary"}}`
	compactCommandRow  = `{"type":"user","uuid":"u3","timestamp":"2026-12-25T12:28:51.806Z","message":{"role":"user","content":"<command-name>/compact</command-name>\n<command-message>compact</command-message>\n<command-args></command-args>"}}`
	compactStdoutRow   = `{"type":"user","uuid":"u4","timestamp":"2026-12-25T12:29:42.522Z","message":{"role":"user","content":"<local-command-stdout>Compacted </local-command-stdout>"}}`
	compactAttachment  = `{"type":"attachment","uuid":"x1","timestamp":"2026-12-25T12:29:42.388Z","attachment":{"type":"compact_file_reference","path":"/tmp/a"}}`
)

func TestTranscriptReportsCompactingWhileCompactRuns(t *testing.T) {
	home := t.TempDir()
	row := Session{CWD: "demo", CLIID: "s1"}
	store := New(home, home)
	writeTranscriptRows(t, home, row, promptRow, replyRow, compactQueueRow, compactDequeueRow, compactMetaRow)
	got := store.Transcript(row, 60, nil)
	if got.Compacting == nil {
		t.Fatal("no compacting time while /compact runs")
	}
	want, _ := time.Parse(time.RFC3339Nano, "2026-12-25T12:28:51.795Z")
	if *got.Compacting != want.UnixMilli() {
		t.Fatalf("compacting = %d, want %d", *got.Compacting, want.UnixMilli())
	}

	// A message queued while Claude compacts does not end it.
	queued := `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-25T12:29:10.000Z","sessionId":"s1","content":"next question"}`
	writeTranscriptRows(t, home, row, promptRow, replyRow, compactQueueRow, compactDequeueRow, compactMetaRow, queued)
	if got := store.Transcript(row, 60, nil); got.Compacting == nil {
		t.Fatal("a queued message cleared compacting")
	}

	// Completion writes the boundary, summary, command row and its output together.
	writeTranscriptRows(t, home, row, promptRow, replyRow, compactQueueRow, compactDequeueRow, compactMetaRow,
		compactBoundaryRow, compactSummaryRow, compactCommandRow, compactStdoutRow, compactAttachment)
	if got := store.Transcript(row, 60, nil); got.Compacting != nil {
		t.Fatalf("still compacting after completion: %d", *got.Compacting)
	}
}

func TestTranscriptCompactingNeedsTheCompactCommand(t *testing.T) {
	home := t.TempDir()
	row := Session{CWD: "demo", CLIID: "s1"}
	store := New(home, home)
	other := `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-25T12:28:51.795Z","sessionId":"s1","content":"/context"}`
	writeTranscriptRows(t, home, row, promptRow, replyRow, other, compactDequeueRow, compactMetaRow)
	if got := store.Transcript(row, 60, nil); got.Compacting != nil {
		t.Fatalf("another command read as compacting: %d", *got.Compacting)
	}
	// Older pages are not the conversation's latest state.
	writeTranscriptRows(t, home, row, promptRow, replyRow, compactQueueRow, compactDequeueRow, compactMetaRow)
	latest := store.Transcript(row, 60, nil)
	older := store.Transcript(row, 60, latest.Size)
	if older.Compacting != nil {
		t.Fatalf("older page reported compacting: %d", *older.Compacting)
	}
}
