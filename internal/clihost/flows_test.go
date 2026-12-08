package clihost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

func script(t *testing.T, m *Manager, name string, args ...any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	raw, err := m.Script(ctx, name, args...)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(raw)
}

func startFake(t *testing.T, m *Manager, prompt string) string {
	t.Helper()
	raw := script(t, m, "start_session", startOptions{CWD: t.TempDir(), Message: prompt, PermissionMode: "plan"})
	var reply struct{ SessionID string }
	if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.SessionID == "" {
		t.Fatalf("start reply = %s, %v", raw, err)
	}
	return reply.SessionID
}

func waitFor(t *testing.T, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for CLI state")
}

func pendingFor(t *testing.T, m *Manager, id string) pendingPermission {
	t.Helper()
	var pending pendingPermission
	waitFor(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		if ps := m.records[id].pending; len(ps) == 1 {
			pending = ps[0]
			return true
		}
		return false
	})
	return pending
}

func waitRecord(t *testing.T, m *Manager, id string, condition func(*liveSession) bool) {
	t.Helper()
	waitFor(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return condition(m.records[id])
	})
}

func readFakeInputs(t *testing.T, m *Manager) []fakeInput {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.configDir, "received.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var inputs []fakeInput
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var req fakeInput
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, req)
	}
	return inputs
}

func TestPermissionFlows(t *testing.T) {
	for _, tc := range []struct {
		tool, decision string
		patch          map[string]any
		validate       func(map[string]any) bool
	}{
		{"Bash", "once", nil, func(got map[string]any) bool {
			return got["behavior"] == "allow" && got["updatedInput"].(map[string]any)["original"] == "value" && got["updatedPermissions"] == nil
		}},
		{"Bash", "always", nil, func(got map[string]any) bool {
			updates, ok := got["updatedPermissions"].([]any)
			return got["behavior"] == "allow" && ok && len(updates) == 1 && updates[0].(map[string]any)["type"] == "addRules"
		}},
		{"Bash", "deny", map[string]any{"_feedbackMessage": "Please use another command"}, func(got map[string]any) bool {
			return got["behavior"] == "deny" && got["message"] == "Please use another command"
		}},
		{"AskUserQuestion", "once", map[string]any{"answers": map[string]any{"Which?": "First"}, "_ignored": true}, func(got map[string]any) bool {
			input := got["updatedInput"].(map[string]any)
			return got["behavior"] == "allow" && input["answers"].(map[string]any)["Which?"] == "First" && input["_ignored"] == nil
		}},
		{"ExitPlanMode", "once", map[string]any{"_targetMode": "acceptEdits"}, func(got map[string]any) bool {
			updates, ok := got["updatedPermissions"].([]any)
			return got["behavior"] == "allow" && ok && len(updates) == 1 && updates[0].(map[string]any)["mode"] == "acceptEdits"
		}},
	} {
		t.Run(tc.tool+"/"+tc.decision, func(t *testing.T) {
			m := fakeManager(t)
			id := startFake(t, m, "permission "+tc.tool)
			p := pendingFor(t, m, id)
			raw, _ := json.Marshal(p)
			barrier := make(chan struct{})
			var replies [2]string
			var group sync.WaitGroup
			for i := range replies {
				group.Go(func() {
					<-barrier
					reply, err := m.Script(t.Context(), "respond_permission", id, json.RawMessage(raw), tc.decision, tc.patch)
					if err != nil {
						t.Error(err)
					}
					replies[i] = string(reply)
				})
			}
			close(barrier)
			group.Wait()
			slices.Sort(replies[:])
			if replies != [2]string{`"changed"`, `"submitted"`} {
				t.Fatal(replies)
			}
			waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 && len(s.pending) == 0 })
			count := 0
			for _, input := range readFakeInputs(t, m) {
				if input.Type == "control_response" {
					count++
					if input.Response.ID != p.RequestID || !tc.validate(input.Response.Response) {
						t.Fatalf("unexpected response %+v", input.Response)
					}
				}
			}
			if count != 1 {
				t.Fatalf("CLI received %d permission responses", count)
			}
			if tc.tool == "ExitPlanMode" {
				waitRecord(t, m, id, func(s *liveSession) bool { return s.record.PermissionMode == "acceptEdits" })
			}
		})
	}
}

func TestQueueActionsAndSwitches(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "hold")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.turnRunning })
	reader := desktop.NewHostReader(m, nil)
	bridge := desktop.NewSendBridge(desktop.NewWriter(reader))
	ctx := t.Context()
	for _, msg := range []string{"first", "cancelled", "steered"} {
		if _, err := bridge.ReserveSend(ctx, msg, time.Minute); err != nil {
			t.Fatal(err)
		}
		if err := bridge.Deliver(ctx, id, msg, msg, msg); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := bridge.Held(ctx, id); err != nil || !slices.Equal(got.UUIDs, []string{"first", "cancelled", "steered"}) {
		t.Fatalf("Held = %+v, %v", got, err)
	}
	if ok, err := bridge.Cancel(ctx, id, "cancelled"); err != nil || !ok {
		t.Fatalf("Cancel = %v, %v", ok, err)
	}
	if ok, err := bridge.Steer(ctx, id, "steered"); err != nil || !ok {
		t.Fatalf("Steer = %v, %v", ok, err)
	}
	for _, set := range []struct{ name, value, reply string }{
		{"set_session_model", "sonnet", `"OK"`},
		{"set_session_effort", "low", `"OK"`},
		{"set_permission_mode", "default", "true"},
	} {
		if raw := script(t, m, set.name, id, set.value); raw != set.reply {
			t.Fatal(raw)
		}
	}
	p := liveProcess(t, m, id)
	if err := p.control(ctx, time.Second, map[string]any{"subtype": "release"}, nil); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 3 && !s.running() && s.record.PostTurnSummary != nil && s.record.PromptSuggestion != ""
	})
	userIDs := []string{}
	for _, input := range readFakeInputs(t, m) {
		if input.Type == "user" && input.Message.Content != "hold" {
			userIDs = append(userIDs, input.UUID)
		}
	}
	if !slices.Equal(userIDs, []string{"steered", "first"}) {
		t.Fatalf("CLI received UUIDs %v", userIDs)
	}
	var tier struct{ Model, Effort, PermissionMode string }
	if err := reader.Read(ctx, "getSession", "read_tier", &tier, id, true); err != nil || tier.Model != "claude-sonnet-4-6" || tier.Effort != "low" || tier.PermissionMode != "default" {
		t.Fatalf("tier = %+v, %v", tier, err)
	}
}

func TestCrashResumeAndRecordActions(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "permission Bash")
	pendingFor(t, m, id)
	m.mu.Lock()
	old := m.records[id].proc
	m.mu.Unlock()
	err := old.control(t.Context(), time.Second, map[string]any{"subtype": "crash"}, nil)
	if err == nil {
		t.Fatal("crashed CLI returned a successful control reply")
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.proc == nil && !s.running() && len(s.pending) == 0 })
	if raw := script(t, m, "send_queued", id, "resumed", "resumed-id"); raw != `{"ok":true}` {
		t.Fatal(raw)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	cli := strings.TrimPrefix(id, "local_")
	path := filepath.Join(m.configDir, "projects", "fake", cli+".jsonl")
	body, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(body), `"startedWith":"--resume"`) {
		t.Fatalf("transcript = %s, %v", body, err)
	}
	reader := desktop.NewHostReader(m, nil)
	actions := desktop.NewSessionActions(desktop.NewWriter(reader), nil)
	wrong := "wrong"
	if err := actions.ReplayRename(t.Context(), id, "Renamed", &wrong, nil); !errors.Is(err, desktop.ErrWindowChanged) {
		t.Fatalf("rename with stale title = %v", err)
	}
	if err := actions.Rename(t.Context(), id, "  Renamed  "); err != nil {
		t.Fatal(err)
	}
	if err := actions.Archive(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	rows, err := loadRecords(m.dir, m.logger)
	if err != nil || len(rows) != 1 || rows[0].Title != "Renamed" || rows[0].TitleSource != "user" || !rows[0].IsArchived {
		t.Fatalf("persisted records = %+v, %v", rows, err)
	}
}

func TestShutdownReloadsIdleAndResumes(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "permission Bash")
	pendingFor(t, m, id)
	m.close()
	waitRecord(t, m, id, func(s *liveSession) bool { return s.proc == nil && !s.running() && len(s.pending) == 0 })
	rows, err := loadRecords(m.dir, m.logger)
	if err != nil || len(rows) != 1 {
		t.Fatalf("loaded %v: %v", rows, err)
	}
	reloaded := &liveSession{record: rows[0]}
	if reloaded.running() || len(reloaded.pending) != 0 {
		t.Fatal("runtime state persisted")
	}
	if _, ok := m.transcripts.TranscriptPath(sessions.Session{CLIID: rows[0].CLISessionID, CWD: rows[0].CWD}); !ok {
		t.Fatal("shutdown lost the transcript required to resume")
	}
}
