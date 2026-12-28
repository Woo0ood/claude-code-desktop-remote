package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"ccdr/internal/sessions"
)

func TestCompactingSinceNeedsRunningOrRecentCommand(t *testing.T) {
	now := time.UnixMilli(1_000_000)
	recent := now.Add(-10 * time.Second).UnixMilli()
	if got := compactingSince(&recent, false, now); got == nil {
		t.Fatal("recent /compact hidden before the session list catches up")
	}
	if got := compactingSince(&recent, true, now); got == nil {
		t.Fatal("running /compact hidden")
	}
	old := now.Add(-2 * time.Minute).UnixMilli()
	if got := compactingSince(&old, false, now); got != nil {
		t.Fatalf("stale /compact shown without a running session: %d", *got)
	}
	if got := compactingSince(nil, true, now); got != nil {
		t.Fatal("no /compact reported")
	}
}

func TestCompactingIgnoresACompactTakenBackOfTheQueue(t *testing.T) {
	a := &ReadAPI{}
	now := time.UnixMilli(1_000_000)
	dequeue := now.Add(-2 * time.Second).UnixMilli()
	if got := a.compacting("s1", &dequeue, true, now); got == nil {
		t.Fatal("a running compacting time hidden without a cancellation")
	}
	a.noteCompactTookBack("s1", now.UnixMilli())
	if got := a.compacting("s1", &dequeue, true, now); got != nil {
		t.Fatalf("the compacting time of a taken-back /compact shown: %d", *got)
	}
	if got := a.compacting("s2", &dequeue, true, now); got == nil {
		t.Fatal("another session's compacting hidden")
	}
	later := now.Add(10 * time.Second).UnixMilli()
	if got := a.compacting("s1", &later, true, now.Add(10*time.Second)); got == nil {
		t.Fatal("a later /compact hidden by an old cancellation")
	}
}

func TestLiveRowCompactingStartsAtTheCommandWithNoTokens(t *testing.T) {
	since := int64(1_000_000)
	ts := "2026-12-25T12:20:00.000Z"
	messages := []sessions.Message{
		{Role: "user", TS: &ts},
		{Role: "assistant", Usage: &sessions.Usage{In: 100, Out: 95}},
	}
	row := makeLiveRow(SlimSession{Running: true}, messages, nil, nil, []pendingTool{}, &since)
	if row.Phase != "compacting" || row.StartedAt == nil || *row.StartedAt != since || row.OutTokens != 0 || row.Step != nil {
		t.Fatalf("row = %+v", row)
	}
	approval := pendingTool{RequestID: "p1", ToolName: "Bash", Input: json.RawMessage(`{"command":"ls"}`)}
	if got := makeLiveRow(SlimSession{Running: true}, messages, nil, nil, []pendingTool{approval}, &since); got.Phase != "approval" {
		t.Fatalf("approval lost to compacting: %+v", got)
	}
}
