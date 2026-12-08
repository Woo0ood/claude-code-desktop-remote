package clihost

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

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
	if err := p.control(t.Context(), fakeWaitLimit, map[string]any{"subtype": subtype}, nil); err != nil {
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
	ctx, cancel := context.WithTimeout(t.Context(), fakeWaitLimit)
	defer cancel()
	go func() {
		raw, _ := m.Script(ctx, "send_steered_now", id, "large")
		done <- string(raw)
	}()
	waitRecord(t, m, id, func(s *liveSession) bool {
		return slices.ContainsFunc(s.submitted, func(msg userMessage) bool { return msg.uuid == "large" })
	})
	if err := os.WriteFile(filepath.Join(m.configDir, "unblock-stdin"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got != `{"ok":true}` {
			t.Fatalf("steer = %s, want a successful write while draining stdout", got)
		}
	case <-ctx.Done():
		t.Fatal("large write did not finish after opening the gate")
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.lastAssistant == "while-writing" })
}

func TestSoftInterruptFlushesHeldMessages(t *testing.T) {
	for _, action := range []string{"interrupt_session", "Halt"} {
		t.Run(action, func(t *testing.T) {
			m := fakeManager(t)
			id := startFake(t, m, "hold")
			p := liveProcess(t, m, id)
			queueFake(t, m, id, "hold", "first")
			queueFake(t, m, id, "after the follow-up", "second")
			if action == "Halt" {
				actions := desktop.NewSessionActions(desktop.NewWriter(desktop.NewHostReader(m, nil)), nil)
				if unchanged, err := actions.Halt(t.Context(), id, false); unchanged || err != nil {
					t.Fatalf("Halt = %t, %v", unchanged, err)
				}
			} else if got := script(t, m, action, id); got != `{"ok":true}` {
				t.Fatalf("%s = %s", action, got)
			}
			waitRecord(t, m, id, func(s *liveSession) bool {
				return s.proc == p && s.record.CompletedTurns == 1 && s.turnRunning &&
					len(s.submitted) == 0 && len(s.queue) == 1 && s.queue[0].uuid == "second"
			})
			fakeControl(t, p, "release")
			waitRecord(t, m, id, func(s *liveSession) bool {
				return s.proc == p && s.record.CompletedTurns == 3 && !s.running() && len(s.queue) == 0
			})
			var order []string
			for _, input := range readFakeInputs(t, m) {
				if input.Request.Subtype == "interrupt" || input.Request.Subtype == "release" {
					order = append(order, input.Request.Subtype)
				} else if input.UUID == "first" || input.UUID == "second" {
					order = append(order, input.UUID)
				}
			}
			if !slices.Equal(order, []string{"interrupt", "first", "release", "second"}) {
				t.Fatalf("interrupt and queue input order = %v", order)
			}
		})
	}
}

func TestSoftHaltWithLateInterruptReply(t *testing.T) {
	for _, prompt := range []string{"hold", "hold-drop"} {
		t.Run(prompt, func(t *testing.T) {
			m := fakeManager(t)
			t.Setenv("CCDR_FAKE_LATE_INTERRUPT_REPLY", "1")
			id := startFake(t, m, prompt)
			p := liveProcess(t, m, id)
			queueFake(t, m, id, "hold", "submitted")
			if got := script(t, m, "send_steered_now", id, "submitted"); got != `{"ok":true}` {
				t.Fatal(got)
			}
			queueFake(t, m, id, "hold", "held")
			actions := desktop.NewSessionActions(desktop.NewWriter(desktop.NewHostReader(m, nil)), nil)
			if unchanged, err := actions.Halt(t.Context(), id, false); unchanged || err != nil {
				t.Fatalf("Halt = %t, %v", unchanged, err)
			}
			if prompt == "hold" {
				// The CLI replayed its queued message before acknowledging the interrupt.
				waitRecord(t, m, id, func(s *liveSession) bool {
					return s.record.CompletedTurns == 1 && s.turnRunning && len(s.submitted) == 0 && len(s.queue) == 1
				})
				fakeControl(t, p, "release")
			}
			// The result alone cannot schedule a flush while a dropped UUID is still outstanding.
			wantTurns := 1
			if prompt == "hold" {
				wantTurns++
			}
			waitRecord(t, m, id, func(s *liveSession) bool {
				return s.proc == p && s.record.CompletedTurns == wantTurns && s.turnRunning &&
					len(s.submitted) == 0 && len(s.queue) == 0
			})
		})
	}
}

func TestHardHaltRecoversUnstartedMessages(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "hold")
	p := liveProcess(t, m, id)
	for _, msg := range []string{"held", "first", "second"} {
		queueFake(t, m, id, "body for "+msg, msg)
		if msg != "held" && script(t, m, "send_steered_now", id, msg) != `{"ok":true}` {
			t.Fatalf("failed to steer %s", msg)
		}
	}
	// A control round trip ensures the fake read both messages into its own queue.
	fakeControl(t, p, "get_context_usage")
	reader := desktop.NewHostReader(m, nil)
	writer := desktop.NewWriter(reader)
	actions, bridge := desktop.NewSessionActions(writer, nil), desktop.NewSendBridge(writer)
	if unchanged, err := actions.Halt(t.Context(), id, true); unchanged || err != nil {
		t.Fatalf("hard stop = %t, %v", unchanged, err)
	}
	if err := syscall.Kill(p.cmd.Process.Pid, 0); err != syscall.ESRCH {
		t.Fatalf("old process %d is still present: %v", p.cmd.Process.Pid, err)
	}
	held, err := bridge.Held(t.Context(), id)
	if err != nil || !slices.Equal(held.UUIDs, []string{"first", "second", "held"}) {
		t.Fatalf("held after stop = %+v, %v", held, err)
	}
	queueFake(t, m, id, "a new turn", "new")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 && !s.running() })
	if ok, err := bridge.Cancel(t.Context(), id, "second"); err != nil || !ok {
		t.Fatalf("cancel recovered message = %t, %v", ok, err)
	}
	if ok, err := bridge.Steer(t.Context(), id, "first"); err != nil || !ok {
		t.Fatalf("send recovered message = %t, %v", ok, err)
	}
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 2 && !s.running() && len(s.queue) == 1 && s.queue[0].uuid == "held"
	})
	var ids, bodies []string
	for _, input := range readFakeInputs(t, m) {
		if input.Type == "user" && input.Message.Content != "hold" {
			ids = append(ids, input.UUID)
			bodies = append(bodies, input.Message.Content)
		}
		if input.Request.Subtype == "interrupt" {
			t.Fatal("hard stop sent a soft interrupt that could start another turn")
		}
	}
	if !slices.Equal(ids, []string{"first", "second", "new", "first"}) ||
		!slices.Equal(bodies, []string{"body for first", "body for second", "a new turn", "body for first"}) {
		t.Fatalf("received messages %v with bodies %v", ids, bodies)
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
