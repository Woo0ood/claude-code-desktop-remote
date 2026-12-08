package clihost

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ccdr/internal/desktop"
)

func liveProcess(t *testing.T, m *Manager, id string) *process {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.records[id].proc
	if p == nil {
		t.Fatal("expected a live CLI process")
	}
	return p
}

func fakeControl(t *testing.T, p *process, subtype string) {
	t.Helper()
	if err := p.control(t.Context(), 2*time.Second, map[string]any{"subtype": subtype}, nil); err != nil {
		t.Fatal(err)
	}
}

func queueFake(t *testing.T, m *Manager, id, text, token string) {
	t.Helper()
	if raw := script(t, m, "send_queued", id, text, token); raw != `{"ok":true}` {
		t.Fatalf("queue %s = %s", token, raw)
	}
}

func TestBusyCLIArchiveRequiresForce(t *testing.T) {
	for _, tc := range []struct{ prompt, protection string }{
		{"hold", "running"},
		{"permission Bash", "awaiting input"},
	} {
		t.Run(tc.protection, func(t *testing.T) {
			m := fakeManager(t)
			id := startFake(t, m, tc.prompt)
			if tc.protection == "awaiting input" {
				pendingFor(t, m, id)
			}
			queueFake(t, m, id, "later", "held")
			p := liveProcess(t, m, id)
			actions := desktop.NewSessionActions(desktop.NewWriter(desktop.NewHostReader(m, nil)), nil)
			if err := actions.Archive(t.Context(), id, false); err == nil || err.Error() != "PROTECTED: "+tc.protection {
				t.Fatalf("archive = %v", err)
			}
			m.mu.Lock()
			s := m.records[id]
			unchanged := s.proc == p && !p.stopping() && !s.record.IsArchived && !s.queuePaused &&
				len(s.queue) == 1 && (len(s.pending) != 0) == (tc.protection == "awaiting input")
			m.mu.Unlock()
			if !unchanged {
				t.Fatal("unforced archive modified a live session")
			}
			if err := actions.Archive(t.Context(), id, true); err != nil {
				t.Fatal(err)
			}
			select {
			case <-p.done:
			default:
				t.Fatal("archive returned before stopping the CLI")
			}
			waitRecord(t, m, id, func(s *liveSession) bool { return s.record.IsArchived && len(s.queue) == 0 })
		})
	}
}

func TestLargeSteerDrainsStdoutAndAllowsReads(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "hold-before-read")
	queueFake(t, m, id, strings.Repeat("x", 1<<20), "large")
	done := make(chan string, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	go func() {
		raw, _ := m.Script(ctx, "send_steered_now", id, "large")
		done <- string(raw)
	}()
	reading := make(chan struct{})
	go func() {
		for ctx.Err() == nil {
			m.mu.Lock()
			_, writing := m.records[id].submitted["large"]
			m.mu.Unlock()
			if writing {
				close(reading)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	select {
	case <-reading:
	case <-ctx.Done():
		t.Fatal("the manager lock blocked a read during the large write")
	}
	if err := os.WriteFile(filepath.Join(m.configDir, "unblock-stdin"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got != `{"ok":true}` {
		t.Fatalf("steer = %s, want a successful write while draining stdout", got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.lastAssistant == "while-writing" })
}

func TestSoftInterruptLeavesHeldMessages(t *testing.T) {
	for _, action := range []string{"send_queued", "promote_queued"} {
		t.Run(action, func(t *testing.T) {
			m := fakeManager(t)
			id := startFake(t, m, "hold")
			queueFake(t, m, id, "later", "held")
			reader := desktop.NewHostReader(m, nil)
			actions := desktop.NewSessionActions(desktop.NewWriter(reader), nil)
			if unchanged, err := actions.Halt(t.Context(), id, false); unchanged || err != nil {
				t.Fatalf("Halt = %t, %v", unchanged, err)
			}
			held, err := desktop.NewSendBridge(desktop.NewWriter(reader)).Held(t.Context(), id)
			if err != nil || !slices.Equal(held.UUIDs, []string{"held"}) {
				t.Fatalf("Held = %+v, %v", held, err)
			}
			for _, input := range readFakeInputs(t, m) {
				if input.UUID == "held" {
					t.Fatal("interrupt sent a held message")
				}
			}
			args := []any{id, "held"}
			wantTurns := 2
			if action == "send_queued" {
				args = []any{id, "new message", "new"}
				wantTurns++
			}
			if got := script(t, m, action, args...); got != `{"ok":true}` {
				t.Fatal(got)
			}
			waitRecord(t, m, id, func(s *liveSession) bool {
				return s.record.CompletedTurns == wantTurns && !s.running() && len(s.queue) == 0
			})
		})
	}
}

func TestFailedResultFlushKeepsHeldHead(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "hold")
	queueFake(t, m, id, "first", "first")
	queueFake(t, m, id, "second", "second")
	fakeControl(t, liveProcess(t, m, id), "release-with-closed-stdin")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.queueError == "first" })
	if got := script(t, m, "scrape_sidebar"); !strings.Contains(got, `\"errored\":true`) {
		t.Fatalf("sidebar did not report the write failure: %s", got)
	}
	bridge := desktop.NewSendBridge(desktop.NewWriter(desktop.NewHostReader(m, nil)))
	if got, err := bridge.Held(t.Context(), id); err != nil || !slices.Equal(got.UUIDs, []string{"first", "second"}) {
		t.Fatalf("Held = %+v, %v", got, err)
	}
	if ok, err := bridge.Promote(t.Context(), id, "first"); err != nil || !ok {
		t.Fatalf("retry = %t, %v", ok, err)
	}
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 3 && s.queueError == "" && len(s.queue) == 0
	})
}

func TestMergedCLIMessagesEndWithOneResult(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "hold-merge")
	for _, key := range []string{"first", "second"} {
		queueFake(t, m, id, key, key)
		if got := script(t, m, "send_steered_now", id, key); got != `{"ok":true}` {
			t.Fatal(got)
		}
	}
	fakeControl(t, liveProcess(t, m, id), "release")
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 2 && !s.running() && len(s.queue) == 0
	})
}

func TestInterruptReconcilesCLIQueuedUUIDs(t *testing.T) {
	for _, prompt := range []string{"hold", "hold-drop"} {
		t.Run(prompt, func(t *testing.T) {
			m := fakeManager(t)
			id := startFake(t, m, prompt)
			queueFake(t, m, id, "hold", "cli-held")
			if got := script(t, m, "send_steered_now", id, "cli-held"); got != `{"ok":true}` {
				t.Fatal(got)
			}
			if got := script(t, m, "interrupt_session", id); got != `{"ok":true}` {
				t.Fatal(got)
			}
			waitRecord(t, m, id, func(s *liveSession) bool {
				return s.record.CompletedTurns == 1 && len(s.submitted) == 0 && s.turnRunning == (prompt == "hold")
			})
		})
	}
}

func TestUnsupportedControlRequestsReceiveErrors(t *testing.T) {
	m := fakeManager(t)
	var logs bytes.Buffer
	m.logger = log.New(&logs, "", 0)
	id := startFake(t, m, "unsupported")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 && !s.running() })
	m.close()
	ids := []string{}
	for _, input := range readFakeInputs(t, m) {
		if input.Type == "control_response" {
			if input.Response.Subtype != "error" || input.Response.Error != "unsupported by ccdr" {
				t.Fatalf("response = %+v", input.Response)
			}
			ids = append(ids, input.Response.ID)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"unsupported-first", "unsupported-second"}) {
		t.Fatalf("response IDs = %v", ids)
	}
	if n := strings.Count(logs.String(), `"fake_unsupported"`); n != 1 {
		t.Fatalf("subtype logged %d times", n)
	}
}
