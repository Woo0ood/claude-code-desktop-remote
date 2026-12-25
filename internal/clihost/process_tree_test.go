//go:build darwin || linux

package clihost

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"ccdr/internal/platform"
)

func fakeToolCommand(mode, dir string) *exec.Cmd {
	cmd := exec.Command(os.Getenv("CCDR_FAKE_EXECUTABLE"), "-test.run=^TestFakeClaude$", "--", mode, dir)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd
}

func startFakeToolTree(dir string) {
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	go func() {
		<-term
		fakeAppend(filepath.Join(dir, "leader-term"), []byte("TERM"))
		if os.Getenv("CCDR_FAKE_STUBBORN_LEADER") != "1" {
			os.Exit(0)
		}
	}()
	cmd := fakeToolCommand("fake-tool", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(22)
	}
	go func() { _ = cmd.Wait() }()
}

func runFakeTool(mode, dir string) {
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	if mode == "fake-tool" {
		cmd := fakeToolCommand("fake-tool-leaf", dir)
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(23)
		}
		go func() { _ = cmd.Wait() }()
	}
	pid := []byte(strconv.Itoa(os.Getpid()))
	fakeAppend(filepath.Join(dir, mode+"-pid"), pid)
	for range term {
		fakeAppend(filepath.Join(dir, mode+"-term"), pid)
	}
}

func TestCLITeardownCleansToolProcessGroups(t *testing.T) {
	for _, path := range []string{"hard stop", "archive", "idle reaper", "shutdown or restart", "rewind", "undo rewind", "fork restart", "crash"} {
		t.Run(path, func(t *testing.T) {
			m := fakeManager(t)
			t.Setenv("CCDR_FAKE_HISTORY", "1")
			if path == "hard stop" {
				t.Setenv("CCDR_FAKE_STUBBORN_LEADER", "1")
			}
			prompt := "tool tree active"
			if path == "idle reaper" || path == "rewind" || path == "undo rewind" || path == "fork restart" {
				prompt = "tool tree idle"
			}
			id := startFake(t, m, "first prompt")
			idle := func(s *liveSession) bool { return !s.running() }
			waitRecord(t, m, id, idle)
			send := func(id, prompt string) {
				t.Helper()
				if got := script(t, m, "send_background", id, prompt); got != `{"ok":true}` {
					t.Fatal(got)
				}
			}
			target := uuid()
			if path == "rewind" || path == "undo rewind" {
				if got := script(t, m, "send_queued", id, "checkpoint", target); got != `{"ok":true}` {
					t.Fatal(got)
				}
				waitRecord(t, m, id, idle)
			}
			rewind := func() {
				t.Helper()
				result, err := m.rewind(t.Context(), id, target)
				if err != nil || result["prefill"] != "checkpoint" {
					t.Fatalf("rewind = %v, %v", result, err)
				}
			}
			if path == "undo rewind" {
				rewind()
			}
			if path == "fork restart" {
				forked, err := m.fork(t.Context(), id, "")
				if err != nil || forked["sessionId"] == nil {
					t.Fatalf("fork = %v, %v", forked, err)
				}
				id = forked["sessionId"].(string)
			}
			send(id, prompt)
			var p *process
			waitRecord(t, m, id, func(s *liveSession) bool {
				p = s.proc
				return p != nil && s.running() == (prompt == "tool tree active")
			})
			pids := []int{p.cmd.Process.Pid}
			for _, name := range []string{"fake-tool", "fake-tool-leaf"} {
				var pid int
				waitFor(t, func() bool {
					data, _ := os.ReadFile(filepath.Join(m.configDir, name+"-pid"))
					_, err := fmt.Sscan(string(data), &pid)
					return err == nil && pid > 1
				})
				t.Cleanup(func() {
					select {
					case <-p.treeDone:
					default:
						_ = syscall.Kill(pid, syscall.SIGKILL)
					}
				})
				pids = append(pids, pid)
			}
			group, err := syscall.Getpgid(pids[1])
			leafGroup, leafErr := syscall.Getpgid(pids[2])
			if err != nil || leafErr != nil || group != pids[1] || group != leafGroup || group == syscall.Getpgrp() {
				t.Fatalf("fake tool process groups = %d (%v), %d (%v), pids = %v", group, err, leafGroup, leafErr, pids)
			}

			switch path {
			case "hard stop", "fork restart":
				if _, err := m.haltSession(t.Context(), id, true); err != nil {
					t.Fatal(err)
				}
			case "archive":
				if err := m.archive(t.Context(), id, true); err != nil {
					t.Fatal(err)
				}
			case "idle reaper":
				m.reap(time.Now().Add(time.Hour))
			case "shutdown or restart":
				m.close() // Run waits for this same teardown before the server execs its replacement.
			case "rewind":
				rewind()
			case "undo rewind":
				result, err := m.undoRewind(t.Context(), id)
				if err != nil || result["error"] != nil {
					t.Fatalf("undo = %v, %v", result, err)
				}
			case "crash":
				// Give the watcher time to see a live tool before killing its parent.
				time.Sleep(600 * time.Millisecond)
				if err := p.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			}

			if err := waitForHalt(t.Context(), p.done, stopGrace+time.Second); err != nil {
				t.Fatal(err)
			}
			for _, pid := range pids {
				if processAlive(t, pid) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Errorf("process %d survived %s", pid, path)
				}
			}
			for _, name := range []string{"leader", "fake-tool", "fake-tool-leaf"} {
				if name == "leader" && path == "crash" {
					continue
				}
				if _, err := os.Stat(filepath.Join(m.configDir, name+"-term")); err != nil {
					t.Errorf("%s did not receive SIGTERM: %v", name, err)
				}
			}
			if path == "fork restart" {
				send(id, "continue fork")
				waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && s.proc != p })
			}
			if prompt == "tool tree active" {
				var state struct{ TurnStopped bool }
				if err := json.Unmarshal([]byte(script(t, m, "read_send_state", id)), &state); err != nil || !state.TurnStopped {
					t.Fatalf("stopped turn state = %+v, %v", state, err)
				}
			}
		})
	}
}

func processAlive(t *testing.T, pid int) bool {
	t.Helper()
	snapshot, err := platform.SnapshotProcesses()
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.Running(pid)
}

func TestCLIInterruptedTurnState(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "hold")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.turnRunning })
	if _, err := m.haltSession(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	if s := m.session(id); s == nil {
		t.Fatal("interrupted session is missing")
	}
	records, err := loadRecords(m.dir, m.logger)
	if err != nil || len(records) != 1 || !records[0].TurnStopped {
		t.Fatalf("saved stopped turn = %+v, %v", records, err)
	}
	if _, err := m.haltSession(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	if got := script(t, m, "send_background", id, "new turn"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, id, func(s *liveSession) bool { return !s.running() && !s.record.TurnStopped })
}
