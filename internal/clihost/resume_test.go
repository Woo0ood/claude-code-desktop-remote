package clihost

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
)

// Advance time directly. Only fake CLI I/O uses the existing polling helper.
const testResumeJitter = 4 * time.Second

type resumeClock struct{ seconds atomic.Int64 }

func (c *resumeClock) set(now time.Time) { c.seconds.Store(now.Unix()) }
func (c *resumeClock) now() time.Time    { return time.Unix(c.seconds.Load(), 0) }

func resumeFixture(t *testing.T) (*Manager, *resumeClock, time.Time) {
	t.Helper()
	m := fakeManager(t)
	reset := time.Now().Truncate(time.Second).Add(time.Minute)
	clock := new(resumeClock)
	clock.set(reset.Add(-time.Minute))
	m.resumeNow = clock.now
	m.resumeJitter = func() time.Duration { return testResumeJitter }
	m.resumePolicy.managedDir = ""
	t.Setenv("CCDR_FAKE_RESUME_RESET", strconv.FormatInt(reset.Unix(), 10))
	t.Setenv("CCDR_FAKE_AGENTS", "[]")
	return m, clock, reset
}

func resumeRestart(t *testing.T, old *Manager, clock *resumeClock) *Manager {
	t.Helper()
	old.close()
	t.Setenv("CCDR_HOME", old.home)
	t.Setenv("CCDR_CLAUDE_COMMAND", old.cliSettings().Command)
	t.Setenv("CLAUDE_CONFIG_DIR", old.configDir)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(cfg, old.logger)
	if err != nil {
		t.Fatal(err)
	}
	m.resumeNow = clock.now
	m.resumeJitter = func() time.Duration { return testResumeJitter }
	m.resumePolicy.managedDir = ""
	t.Cleanup(m.close)
	return m
}

func checkResumeStartup(t *testing.T, m *Manager) {
	t.Helper()
	m.scanImports(t.Context())
	m.discoverResumeWindows(t.Context(), true)
	m.checkResumeWindows(t.Context())
}

func resumeRoutes(m *Manager) map[string]http.HandlerFunc {
	reader := desktop.NewHostReader(m, m.logger)
	return httpapi.NewResumeAPI(reader, desktop.NewWriter(reader)).Routes()
}

const resumePath = "/api/ext/usage/resume"

func readResume(t *testing.T, m *Manager) resumeState {
	t.Helper()
	var reply struct{ State resumeState }
	assertGET(t, resumeRoutes(m)["GET "+resumePath], resumePath, 200, &reply)
	if !reply.State.CanChange {
		t.Fatal("CLI resume setting is unavailable")
	}
	return reply.State
}

func assertResumeWindow(t *testing.T, m *Manager, id string, reset time.Time, armed bool) {
	t.Helper()
	windows := readResume(t, m).Windows
	if want := (resumeStateItem{ID: id, ResetMs: reset.UnixMilli(), Armed: armed}); len(windows) != 1 || windows[0] != want {
		t.Fatalf("resume windows = %+v, want %+v", windows, want)
	}
}

func assertNoResume(t *testing.T, m *Manager) {
	t.Helper()
	if windows := readResume(t, m).Windows; len(windows) != 0 {
		t.Fatalf("unexpected resume windows = %+v", windows)
	}
}

func assertResumeSends(t *testing.T, m *Manager, want int) {
	t.Helper()
	const exact = "I hit my usage limit while you were working, but it has reset now. Please continue from where you left off."
	count := 0
	for _, input := range readFakeInputs(t, m) {
		if input.Type == "user" && input.Message.Content == exact {
			count++
		}
	}
	if count != want {
		t.Fatalf("fake CLI received %d exact continuation messages, want %d", count, want)
	}
}

func waitResumeSends(t *testing.T, m *Manager, want int) {
	t.Helper()
	waitRecord(t, m, "", func(*liveSession) bool {
		count := 0
		for _, input := range readFakeInputs(t, m) {
			if input.Type == "user" && input.Message.Content == resumeMessage {
				count++
			}
		}
		return count == want
	})
}

func TestCLIResumeDelivery(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startFake(t, m, "hit usage limit")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 && !s.running() })
	m.checkResumeWindows(t.Context())
	assertResumeWindow(t, m, id, reset, true)
	limitUUID := m.session(id).resume.UUID
	clock.set(reset.Add(resumeDelay + testResumeJitter - time.Second))
	m.checkResumeWindows(t.Context())
	assertResumeSends(t, m, 0)
	// Exercise the normal process-resume path after an idle reap.
	s := m.session(id)
	m.mu.Lock()
	p := s.proc
	m.mu.Unlock()
	m.reap(time.Now().Add(time.Hour))
	<-p.done
	clock.set(reset.Add(resumeDelay + testResumeJitter))
	m.checkResumeWindows(t.Context())
	waitRecord(t, m, id, func(s *liveSession) bool {
		return s.record.CompletedTurns == 2 && len(s.record.DeliveredLimits) == 1 && s.record.DeliveredLimits[0] == limitUUID
	})
	m.checkResumeWindows(t.Context())
	assertResumeSends(t, m, 1)
	assertNoResume(t, m)
	r, _ := m.historyState(s)
	transcript := m.transcripts.Transcript(transcriptSession(r), 20, nil)
	if !transcript.OK || len(transcript.Messages) == 0 {
		t.Fatalf("continuation missing from transcript: %+v", transcript.Messages)
	}
	last := transcript.Messages[len(transcript.Messages)-1]
	if last.Role != "user" || last.Text == nil || *last.Text != resumeMessage {
		t.Fatalf("continuation missing from transcript: %+v", last)
	}

	// Simulate the reservation reaching disk before Claude records the user row.
	// A restart must still deduplicate the exact rate-limit line.
	path, ok := m.transcripts.TranscriptPath(transcriptSession(r))
	if !ok {
		t.Fatal("missing transcript")
	}
	raw, _ := json.Marshal(fakeLimitRow(limitUUID, reset.Unix()))
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	restarted := resumeRestart(t, m, clock)
	checkResumeStartup(t, restarted)
	assertNoResume(t, restarted)
	assertResumeSends(t, restarted, 1)
}

func TestCLIResumeReopensForNewLimit(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startFake(t, m, "hit usage limit")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	m.checkResumeWindows(t.Context())
	old := m.session(id).resume.UUID
	if err := os.WriteFile(filepath.Join(m.configDir, "repeat-limit"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clock.set(reset.Add(resumeDelay + testResumeJitter))
	m.checkResumeWindows(t.Context())
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
	clock.set(reset)
	m.checkResumeWindows(t.Context())
	assertResumeWindow(t, m, id, reset, true)
	if m.session(id).resume.UUID == old {
		t.Fatal("reused delivered UUID")
	}
	assertResumeSends(t, m, 1)
}

func TestCLIResumeChecksStreamAndResults(t *testing.T) {
	for _, event := range []string{"assistant", "rate-event", "result", "followed"} {
		t.Run(event, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			id := startFake(t, m, "initial prompt")
			waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
			s := m.session(id)
			m.mu.Lock()
			p := s.proc
			m.mu.Unlock()
			fakeControl(t, p, "emit-limit-"+event)
			m.checkResumeWindows(t.Context())
			if event == "followed" {
				clock.set(reset.Add(resumeDelay + testResumeJitter))
				m.checkResumeWindows(t.Context())
				assertNoResume(t, m)
			} else {
				assertResumeWindow(t, m, id, reset, true)
			}
		})
	}
}

func TestCLIResumeSettingAppliesToAllWindows(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	first, second := startFake(t, m, "hit usage limit"), startFake(t, m, "hit usage limit")
	for _, id := range []string{first, second} {
		waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	}
	m.checkResumeWindows(t.Context())
	post := resumeRoutes(m)["POST "+resumePath]
	toggle := func(armed bool) {
		t.Helper()
		var reply struct{ State resumeState }
		cliPost(t, post, resumePath, map[string]any{"id": first, "armed": armed}, 200, &reply)
		if len(reply.State.Windows) != 2 || reply.State.Windows[0].Armed != armed || reply.State.Windows[1].Armed != armed {
			t.Fatalf("windows after toggle = %+v", reply.State.Windows)
		}
		var saved struct{ CLI config.CLISettings }
		if data, err := os.ReadFile(config.SettingsPath(m.home)); err != nil || json.Unmarshal(data, &saved) != nil || saved.CLI.AutoContinue != armed {
			t.Fatalf("saved autoContinue = %+v, %v", saved.CLI, err)
		}
	}
	toggle(false)
	clock.set(reset.Add(-time.Second))
	m.checkResumeWindows(t.Context())
	toggle(true)
	clock.set(reset.Add(resumeDelay + testResumeJitter))
	m.checkResumeWindows(t.Context())
	for _, delta := range []time.Duration{0, resumeSpacing - time.Second} {
		clock.set(reset.Add(resumeDelay + testResumeJitter + delta))
		m.checkResumeWindows(t.Context())
		waitResumeSends(t, m, 1)
	}
	clock.set(reset.Add(resumeDelay + testResumeJitter + resumeSpacing))
	m.checkResumeWindows(t.Context())
	for _, id := range []string{first, second} {
		waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
	}
	m.checkResumeWindows(t.Context())
	assertResumeSends(t, m, 2)
	assertNoResume(t, m)
}

func TestCLIResumeDisabledAtReset(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startFake(t, m, "hit usage limit")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	m.checkResumeWindows(t.Context())
	var reply struct{ State resumeState }
	cliPost(t, resumeRoutes(m)["POST "+resumePath], resumePath, map[string]any{"id": id, "armed": false}, 200, &reply)
	m = resumeRestart(t, m, clock)
	clock.set(reset.Add(resumeDelay + testResumeJitter))
	checkResumeStartup(t, m)
	assertResumeWindow(t, m, id, reset, false)
	assertResumeSends(t, m, 0)
}

func TestCLIResumeDefersAndRechecks(t *testing.T) {
	for _, reason := range []string{"running", "archived", "active elsewhere", "later user"} {
		t.Run(reason, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			id := startFake(t, m, "hit usage limit")
			waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
			m.checkResumeWindows(t.Context())
			s := m.session(id)
			m.mu.Lock()
			switch reason {
			case "running":
				s.turnRunning = true
			case "archived":
				s.record.IsArchived = true
			case "active elsewhere":
				s.record.Imported = true
			}
			r := s.record
			m.mu.Unlock()
			if reason == "active elsewhere" {
				t.Setenv("CCDR_FAKE_AGENTS", `[{"sessionId":"`+r.CLISessionID+`","pid":12345,"alive":true}]`)
			}
			if reason == "later user" {
				path, ok := m.transcripts.TranscriptPath(transcriptSession(r))
				if !ok {
					t.Fatal("missing transcript")
				}
				fakeAppend(path, []byte(`{"type":"user","uuid":"manual-prompt","message":{"role":"user","content":"Manual prompt"}}`))
			}

			clock.set(reset.Add(resumeDelay + testResumeJitter))
			m.checkResumeWindows(t.Context())
			assertResumeSends(t, m, 0)
			if reason == "later user" {
				assertNoResume(t, m)
				return
			}
			assertResumeWindow(t, m, id, reset, reason != "archived")
			if reason == "archived" {
				return
			}
			m.mu.Lock()
			s.turnRunning, s.record.IsArchived = false, false
			m.mu.Unlock()
			t.Setenv("CCDR_FAKE_AGENTS", "[]")
			clock.set(clock.now().Add(resumeRecheck))
			m.checkResumeWindows(t.Context())
			waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
			assertResumeSends(t, m, 1)
		})
	}
}

func TestCLIResumeStartupFromImportedTranscript(t *testing.T) {
	for _, age := range []time.Duration{-time.Minute, 2 * time.Minute, 25 * time.Hour} {
		t.Run(age.String(), func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			cliID, cwd := uuid(), t.TempDir()
			writeImport(t, filepath.Join(m.configDir, "projects", "fake"), cliID, map[string]any{
				"type": "user", "entrypoint": "cli", "cwd": cwd, "uuid": uuid(),
				"message": map[string]string{"role": "user", "content": "Original request"},
			}, fakeLimitRow(uuid(), reset.Unix()), map[string]any{"type": "summary"})
			m = resumeRestart(t, m, clock)
			clock.set(reset.Add(age))
			if age >= resumeExpiry {
				checkResumeStartup(t, m)
				assertNoResume(t, m)
				if _, err := os.Stat(filepath.Join(m.configDir, "received.jsonl")); !os.IsNotExist(err) {
					t.Fatalf("expired window wrote to CLI: %v", err)
				}
				return
			}
			id := "local_" + cliID
			checkResumeStartup(t, m)
			assertResumeWindow(t, m, id, reset, true)
			if age > 0 {
				clock.set(clock.now().Add(testResumeJitter))
				m.checkResumeWindows(t.Context())
				waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
				m.checkResumeWindows(t.Context())
				assertResumeSends(t, m, 1)
				assertNoResume(t, m)
			}
		})
	}
}

func TestCLIResumeArchiveAndSendCancelWindow(t *testing.T) {
	for _, action := range []string{"archive", "send", "fork", "rewind and undo", "queue"} {
		t.Run(action, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			prompt := "hit usage limit"
			if action == "queue" {
				prompt = "hold at usage limit"
			}
			id := startFake(t, m, prompt)
			waitRecord(t, m, id, func(s *liveSession) bool {
				if action == "queue" {
					return s.lastAssistant != ""
				}
				return s.record.CompletedTurns == 1
			})
			m.checkResumeWindows(t.Context())
			assertResumeWindow(t, m, id, reset, true)
			switch action {
			case "archive":
				script(t, m, "ccdr_archive", id)
			case "send":
				if response := script(t, m, "send_background", id, "manual"); response != `{"ok":true}` {
					t.Fatal(response)
				}
				waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
			case "queue":
				if response := script(t, m, "send_queued", id, "queued input", uuid()); response != `{"ok":true}` {
					t.Fatal(response)
				}
				assertResumeWindow(t, m, id, reset, true)
				m.mu.Lock()
				p := m.records[id].proc
				m.mu.Unlock()
				fakeControl(t, p, "release")
				waitRecord(t, m, id, func(s *liveSession) bool {
					return s.record.CompletedTurns == 2 && len(s.queue) == 0
				})
			case "fork":
				var reply struct{ SessionID string }
				if err := json.Unmarshal([]byte(script(t, m, "fork_session", id)), &reply); err != nil || reply.SessionID == "" {
					t.Fatalf("fork = %+v, %v", reply, err)
				}
			case "rewind and undo":
				for _, input := range readFakeInputs(t, m) {
					if input.Type == "user" && input.Message.Content == prompt {
						if reply := script(t, m, "rewind_session", id, input.UUID); reply != `{"prefill":"hit usage limit"}` {
							t.Fatal(reply)
						}
						break
					}
				}
				assertNoResume(t, m)
				if reply := script(t, m, "undo_rewind", id); reply != `{}` {
					t.Fatal(reply)
				}
			}
			if action == "archive" {
				clock.set(reset.Add(resumeDelay + testResumeJitter))
				m.checkResumeWindows(t.Context())
				assertResumeWindow(t, m, id, reset, false)
			} else {
				assertNoResume(t, m)
			}
			m = resumeRestart(t, m, clock)
			clock.set(reset.Add(resumeDelay + testResumeJitter))
			checkResumeStartup(t, m)
			if action == "archive" {
				clock.set(clock.now().Add(testResumeJitter))
				m.checkResumeWindows(t.Context())
				assertResumeWindow(t, m, id, reset, false)
			} else {
				assertNoResume(t, m)
			}
			assertResumeSends(t, m, 0)
		})
	}
}

func startLimited(t *testing.T, m *Manager) string {
	t.Helper()
	id := startFake(t, m, "hit usage limit")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 && !s.running() })
	m.checkResumeWindows(t.Context())
	return id
}

func resumeSignal(t *testing.T, m *Manager, id, status, kind string, reset time.Time) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"type": "rate_limit_event",
		"rate_limit_info": map[string]any{
			"status": status, "rateLimitType": kind, "resetsAt": reset.Unix(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handleResumeEvent(t, m, id, raw)
}

func handleResumeEvent(t *testing.T, m *Manager, id string, raw []byte) {
	t.Helper()
	s := m.session(id)
	var e event
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	p := s.proc
	m.mu.Unlock()
	m.handleEvent(s, p, e)
}

func TestCLIResumeSignalEligibility(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startLimited(t, m)
	assertResumeWindow(t, m, id, reset, true)
	for _, test := range []struct {
		status, kind string
		reset        time.Time
		opens        bool
	}{
		{"rejected", "seven_day", reset, false},
		{"rejected", "seven_day", reset, false},
		{"rejected", "five_hour", reset, true},
		{"allowed", "five_hour", reset, false},
		{"rejected", "other", reset, false},
		{"rejected", "five_hour", clock.now().Add(7 * time.Hour), false},
		{"rejected", "five_hour", clock.now().Add(6 * time.Hour), false},
		{"rejected", "five_hour", reset, true},
	} {
		resumeSignal(t, m, id, test.status, test.kind, test.reset)
		m.checkResumeWindows(t.Context())
		if test.opens {
			assertResumeWindow(t, m, id, test.reset, true)
		} else {
			assertNoResume(t, m)
		}
	}
	clock.set(reset.Add(6*time.Hour + time.Second))
	m.checkResumeWindows(t.Context())
	assertNoResume(t, m)
	assertResumeSends(t, m, 0)
}

func TestCLIResumeAccountWaitsForNewerReset(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startLimited(t, m)
	other := startFake(t, m, "initial prompt")
	waitRecord(t, m, other, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	newReset := reset.Add(2 * time.Hour)
	resumeSignal(t, m, other, "rejected", "seven_day", newReset.Add(time.Hour))
	assertResumeWindow(t, m, id, reset, true)
	resumeSignal(t, m, other, "rejected", "five_hour", newReset)
	resumeSignal(t, m, other, "rejected", "seven_day", newReset.Add(time.Hour))
	assertResumeWindow(t, m, id, reset, true)
	for _, raw := range []string{
		`{"type":"assistant","isApiErrorMessage":true,"message":{"model":"claude-opus-5-5"}}`,
		`{"type":"assistant","error":"overloaded","message":{"model":"claude-opus-5-5"}}`,
		`{"type":"assistant","message":{"model":"<synthetic>"}}`,
	} {
		handleResumeEvent(t, m, other, []byte(raw))
	}

	clock.set(reset.Add(resumeDelay + testResumeJitter))
	m.checkResumeWindows(t.Context())
	assertResumeSends(t, m, 0)
	assertResumeWindow(t, m, id, reset, true)
	clock.set(newReset.Add(resumeDelay + testResumeJitter - time.Second))
	m.checkResumeWindows(t.Context())
	assertResumeSends(t, m, 0)
	clock.set(newReset.Add(resumeDelay + testResumeJitter))
	m.checkResumeWindows(t.Context())
	waitResumeSends(t, m, 1)
}

func TestCLIResumeAccountClearsAfterReply(t *testing.T) {
	for _, source := range []string{"live", "transcript", "already deferred"} {
		t.Run(source, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			first := startLimited(t, m)
			later := reset.Add(5 * time.Minute)
			t.Setenv("CCDR_FAKE_RESUME_RESET", strconv.FormatInt(later.Unix(), 10))
			prompt := "hit usage limit"
			if source == "transcript" {
				prompt = "hit usage limit in transcript"
			}
			second := startFake(t, m, prompt)
			waitRecord(t, m, second, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
			m.checkResumeWindows(t.Context())
			if !m.resumeAccountReset.Equal(later) {
				t.Fatalf("account reset = %s, want %s", m.resumeAccountReset, later)
			}

			fire := reset.Add(resumeDelay + testResumeJitter)
			clock.set(reset.Add(time.Minute))
			if source == "already deferred" {
				clock.set(fire)
				m.checkResumeWindows(t.Context())
				assertResumeSends(t, m, 0)
			}
			if reply := script(t, m, "send_background", second, "manual"); reply != `{"ok":true}` {
				t.Fatal(reply)
			}
			waitRecord(t, m, second, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
			if source != "already deferred" {
				clock.set(fire.Add(-time.Second))
				m.checkResumeWindows(t.Context())
				assertResumeSends(t, m, 0)
			}
			clock.set(fire)
			m.checkResumeWindows(t.Context())
			waitRecord(t, m, first, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
			assertResumeSends(t, m, 1)
		})
	}
}

func TestCLIResumeAccountClearsOnRateLimitStatus(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"rate_limit_event", `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","rateLimitType":"seven_day"}}`},
		{"assistant error", `{"type":"assistant","isApiErrorMessage":true,"message":{"model":"<synthetic>"},"api_error_params":{"rate_limit_info":{"status":"allowed"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			first := startLimited(t, m)
			other := startFake(t, m, "initial prompt")
			waitRecord(t, m, other, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
			resumeSignal(t, m, other, "rejected", "five_hour", reset.Add(5*time.Minute))
			handleResumeEvent(t, m, other, []byte(tc.raw))
			assertResumeWindow(t, m, first, reset, true)
			clock.set(reset.Add(resumeDelay + testResumeJitter))
			m.checkResumeWindows(t.Context())
			waitRecord(t, m, first, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
			assertResumeSends(t, m, 1)
		})
	}
}

func TestCLIResumeAccountTranscriptOrderedAfterLiveReply(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	earlier := clock.now()
	clock.set(earlier.Add(time.Second))
	id := startFake(t, m, "initial prompt")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 })
	for _, tc := range []struct {
		name     string
		at, want time.Time
	}{
		{"older", earlier, time.Time{}},
		{"undated", time.Time{}, time.Time{}},
		{"newer", clock.now().Add(time.Second), reset},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cliID := uuid()
			row := fakeLimitRow(uuid(), reset.Unix())
			if !tc.at.IsZero() {
				row["timestamp"] = tc.at
			}
			writeImport(t, filepath.Join(m.configDir, "projects", "fake"), cliID, map[string]any{
				"type": "user", "entrypoint": "cli", "cwd": t.TempDir(), "uuid": uuid(),
				"message": map[string]string{"role": "user", "content": "Original request"},
			}, row)
			checkResumeStartup(t, m)
			if !m.resumeAccountReset.Equal(tc.want) {
				t.Fatalf("account reset = %s, want %s", m.resumeAccountReset, tc.want)
			}
			if s := m.session("local_" + cliID); s.resume.ResetsAt != reset.Unix() {
				t.Fatalf("imported session window = %+v, want reset %s", s.resume, reset)
			}
		})
	}
}

func TestCLIResumeAttemptCapOnNoAnswer(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startLimited(t, m)
	if err := os.WriteFile(filepath.Join(m.configDir, "ignore-resume"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fire := reset.Add(resumeDelay + testResumeJitter)
	for attempt := 1; attempt <= 3; attempt++ {
		clock.set(fire)
		m.checkResumeWindows(t.Context())
		waitResumeSends(t, m, attempt)
		clock.set(fire.Add(239 * time.Second))
		m.checkResumeWindows(t.Context())
		assertResumeWindow(t, m, id, reset, false)
		clock.set(fire.Add(240 * time.Second))
		m.checkResumeWindows(t.Context())
		assertResumeWindow(t, m, id, reset, attempt < 3)
		if attempt < 3 {
			fire = clock.now().Add(45 * time.Second)
			clock.set(fire.Add(-time.Second))
			m.checkResumeWindows(t.Context())
			assertResumeSends(t, m, attempt)
		}
	}
	r, _ := m.historyState(m.session(id))
	if r.ResumeContinues != 0 || r.ResumeAttempts != 3 {
		t.Fatalf("record after failed attempts = %+v", r)
	}
	m = resumeRestart(t, m, clock)
	checkResumeStartup(t, m)
	assertResumeWindow(t, m, id, reset, false)
	clock.set(clock.now().Add(time.Hour))
	m.checkResumeWindows(t.Context())
	assertResumeSends(t, m, 3)
}

func TestCLIResumeAttemptCountFollowsNearbyReset(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startLimited(t, m)
	if err := os.WriteFile(filepath.Join(m.configDir, "ignore-resume"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clock.set(reset.Add(resumeDelay + testResumeJitter))
	m.checkResumeWindows(t.Context())
	waitResumeSends(t, m, 1)
	clock.set(clock.now().Add(resumeTimeout))
	m.checkResumeWindows(t.Context())

	for _, test := range []struct {
		reset    time.Time
		attempts int
	}{
		{reset.Add(time.Hour), 1},
		{reset.Add(2*time.Hour + time.Second), 0},
	} {
		resumeSignal(t, m, id, "rejected", "five_hour", test.reset)
		if w := m.session(id).resume; w.attempts != test.attempts {
			t.Fatalf("attempts at %s = %d, want %d", test.reset, w.attempts, test.attempts)
		}
	}
}

func TestCLIResumeSessionCapAndManualReset(t *testing.T) {
	m, clock, reset := resumeFixture(t)
	id := startLimited(t, m)
	if err := os.WriteFile(filepath.Join(m.configDir, "repeat-limit"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clock.set(reset.Add(resumeDelay + testResumeJitter))
	for attempt := 1; attempt <= 3; attempt++ {
		m.checkResumeWindows(t.Context())
		waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == attempt+1 })
		clock.set(clock.now().Add(resumeRetry))
	}
	assertResumeSends(t, m, 3)
	windows := readResume(t, m).Windows
	if len(windows) != 1 || windows[0].ID != id || !windows[0].Capped || windows[0].Armed {
		t.Fatalf("capped API state = %+v", windows)
	}

	m = resumeRestart(t, m, clock)
	checkResumeStartup(t, m)
	windows = readResume(t, m).Windows
	if len(windows) != 1 || !windows[0].Capped || windows[0].Armed {
		t.Fatalf("capped state after restart = %+v", windows)
	}
	if reply := script(t, m, "send_background", id, "hit usage limit"); reply != `{"ok":true}` {
		t.Fatal(reply)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 5 })
	assertResumeWindow(t, m, id, reset, true)
	clock.set(clock.now().Add(testResumeJitter))
	m.checkResumeWindows(t.Context())
	waitResumeSends(t, m, 4)
}

func TestCLIResumeHardStopAndQueuedInputs(t *testing.T) {
	for _, action := range []string{"hard stop", "queued", "held"} {
		t.Run(action, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			id := startLimited(t, m)
			s := m.session(id)
			if action == "hard stop" {
				if _, err := m.haltSession(t.Context(), id, true); err != nil {
					t.Fatal(err)
				}
				m = resumeRestart(t, m, clock)
				checkResumeStartup(t, m)
				s = m.session(id)
			} else {
				m.mu.Lock()
				s.queue = []userMessage{{uuid: uuid(), body: "my message", heldOnly: action == "held"}}
				m.mu.Unlock()
			}
			clock.set(reset.Add(resumeDelay + testResumeJitter))
			m.checkResumeWindows(t.Context())
			assertResumeWindow(t, m, id, reset, false)
			assertResumeSends(t, m, 0)
			if action == "hard stop" {
				if reply := script(t, m, "send_background", id, "hit usage limit"); reply != `{"ok":true}` {
					t.Fatal(reply)
				}
				waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 2 })
				assertResumeWindow(t, m, id, reset, true)
			}
		})
	}
}

func TestCLIResumeTranscriptUnavailableAndFolderGone(t *testing.T) {
	for _, action := range []string{"transcript unavailable", "folder gone"} {
		t.Run(action, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			id := startLimited(t, m)
			s := m.session(id)
			r, _ := m.historyState(s)
			path, ok := m.transcripts.TranscriptPath(transcriptSession(r))
			if !ok {
				t.Fatal("missing transcript")
			}
			if action == "transcript unavailable" {
				if err := os.Rename(path, path+".bak"); err != nil {
					t.Fatal(err)
				}
			} else {
				m.mu.Lock()
				s.record.CWD = filepath.Join(t.TempDir(), "absent")
				m.mu.Unlock()
			}
			fire := reset.Add(resumeDelay + testResumeJitter)
			clock.set(fire)
			m.checkResumeWindows(t.Context())
			assertResumeSends(t, m, 0)
			assertResumeWindow(t, m, id, reset, action == "transcript unavailable")
			if w := s.resume; w.attempts != 0 {
				t.Fatalf("pre-send check consumed an attempt: %+v", w)
			}
			if action == "transcript unavailable" {
				if err := os.Rename(path+".bak", path); err != nil {
					t.Fatal(err)
				}
				clock.set(fire.Add(29 * time.Second))
				m.checkResumeWindows(t.Context())
				assertResumeSends(t, m, 0)
				clock.set(fire.Add(30 * time.Second))
				m.checkResumeWindows(t.Context())
				waitResumeSends(t, m, 1)
			}
		})
	}
}

func TestCLIResumeClaudeSettingsOverrides(t *testing.T) {
	const off = `{"autoContinueAtUsageLimit":false}`
	for _, managed := range []bool{false, true} {
		name := "own settings"
		if managed {
			name = "organization"
		}
		t.Run(name, func(t *testing.T) {
			m, clock, reset := resumeFixture(t)
			m.resumePolicy.managedDir = t.TempDir()
			if err := os.MkdirAll(m.configDir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(m.configDir, "settings.json")
			if err := os.WriteFile(path, []byte(off), 0o600); err != nil {
				t.Fatal(err)
			}
			if managed {
				path = filepath.Join(m.resumePolicy.managedDir, "managed-settings.json")
				if err := os.WriteFile(path, []byte(off), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			id := startLimited(t, m)
			var reply struct{ State resumeState }
			get := resumeRoutes(m)["GET "+resumePath]
			assertGET(t, get, resumePath, 200, &reply)
			state := reply.State
			if state.CanChange || state.OffByOwnSettings == managed || state.OffByOrg != managed ||
				len(state.Windows) != 1 || state.Windows[0].Armed {
				t.Fatalf("blocked CLI resume = %+v", state)
			}
			cliPost(t, resumeRoutes(m)["POST "+resumePath], resumePath, map[string]any{"id": id, "armed": true}, 200, &reply)
			if reply.State.CanChange || reply.State.Windows[0].Armed {
				t.Fatalf("blocked CLI resume after POST = %+v", reply.State)
			}
			clock.set(reset.Add(resumeDelay + testResumeJitter))
			m.checkResumeWindows(t.Context())
			assertResumeSends(t, m, 0)
			if managed {
				if err := os.Remove(filepath.Join(m.configDir, "settings.json")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			clock.set(clock.now().Add(29 * time.Second))
			m.checkResumeWindows(t.Context())
			assertResumeSends(t, m, 0)
			clock.set(clock.now().Add(time.Second))
			m.checkResumeWindows(t.Context())
			assertResumeWindow(t, m, id, reset, true)
			clock.set(clock.now().Add(testResumeJitter))
			m.checkResumeWindows(t.Context())
			waitResumeSends(t, m, 1)
		})
	}
}
