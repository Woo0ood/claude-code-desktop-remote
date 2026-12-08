package clihost

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"ccdr/internal/desktop"
	"ccdr/internal/platform"
)

const (
	handshakeTimeout = 30 * time.Second
	controlTimeout   = 10 * time.Second
	stopGrace        = 5 * time.Second
	planToolName     = "mcp__ccdr__update_plan"
	planPrompt       = "When a request takes more than one step, keep a task list with " + planToolName +
		". On your first tool call, send the whole plan as items with short imperative phrases. " +
		"Mark the step you are starting in_progress and the rest pending. " +
		`After that, send {"advance":true} when you finish a step and start the next, or {"done":[n],"start":m} for an out-of-order update. ` +
		`Before ending the turn, make one final update marking every finished step completed. Send {"done":[1,2,3]} (using the positions of the finished steps) or send items with status completed. Use 1-based positions. ` +
		"Send items again if the plan changes. Skip the tool for single-step requests."
)

var planExecutableWarning sync.Once

type process struct {
	cmd         *exec.Cmd
	stdin       *os.File
	exited      chan struct{}
	done        chan struct{}
	terminating chan struct{}
	treeDone    chan struct{}
	stopOnce    sync.Once
	tree        *platform.ProcessTree
	logger      *log.Logger

	hardStopped bool // Guarded by the manager mutex.

	writeMu sync.Mutex
	waitMu  sync.Mutex
	waiters map[string]chan controlResponse

	fast          fastStatus // Guarded by the manager mutex.
	fastRevision  uint64
	fastReady     bool
	initSessionID string // Guarded by the manager mutex.
	rewindID      string // Expected active ID until the pending rewind is confirmed.
}

func cliEnv(cmd *exec.Cmd) []string {
	// Keep CLAUDE_CONFIG_DIR exactly as the user set it: Claude Code keys its keychain credentials
	// on whether the variable is set, so adding it (even with the default path) loses the login.
	return slices.DeleteFunc(cmd.Environ(), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SDK_HAS_HOST_AUTH_REFRESH",
			"CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ATTENDED",
			"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "CLAUDE_CODE_HOST_SESSION_ID",
			"CLAUDE_CODE_HOST_SHORT_SCRATCHPAD", "CLAUDE_CODE_HOST_SHORT_TEMP_DIRS", "CLAUDE_CODE_EXECPATH",
			"CLAUDE_PID", "CLAUDE_CODE_CHILD_NOTES_DIR", "CLAUDE_AGENT_SDK_VERSION",
			"CLAUDE_AGENT_SDK_MCP_NO_PREFIX", "CLAUDE_CODE_DESKTOP_APP_VERSION",
			"CLAUDE_CODE_STARTUP_FAILURE_RESULTS", "CLAUDE_CODE_EMIT_STARTUP_TIMING", "CLAUDE_EFFORT":
			return true
		}
		return false
	})
}

type resumeOptions struct{ id, at string }

func forkResume(parent, point string) resumeOptions {
	return resumeOptions{id: parent, at: point}
}

func processArgs(r record, resume resumeOptions) []string {
	cliID := r.activeCLI()
	args := []string{
		"--output-format", "stream-json", "--verbose", "--input-format", "stream-json",
		"--permission-prompt-tool=stdio", "--include-partial-messages", "--replay-user-messages",
		"--prompt-suggestions", "--allow-dangerously-skip-permissions",
	}
	if r.Model != "" {
		args = append(args, "--model", r.Model)
	}
	if r.Effort != "" {
		args = append(args, "--effort", r.Effort)
	}
	if r.PermissionMode != "" {
		args = append(args, "--permission-mode", r.PermissionMode)
	}
	for _, dir := range r.AdditionalDirs {
		args = append(args, "--add-dir", dir)
	}
	if resume.id != "" {
		args = append(args, "--resume", resume.id)
		if resume.at != "" {
			args = append(args, "--resume-session-at", resume.at)
		}
		if resume.id != cliID {
			args = append(args, "--fork-session", "--session-id", cliID)
		}
		return args
	}
	return append(args, "--session-id", cliID)
}

func planArgs(logger *log.Logger) []string {
	executable, err := os.Executable()
	if err != nil {
		planExecutableWarning.Do(func() { logger.Printf("CLI plan tool unavailable: %v", err) })
		return nil
	}
	config, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"ccdr": map[string]any{"type": "stdio", "command": executable, "args": []string{"mcp-plan"}},
		},
	})
	return []string{"--mcp-config", string(config), "--allowedTools", planToolName, "--append-system-prompt", planPrompt}
}

// launch registers the process before shutdown can collect the process set.
func (m *Manager) launch(r record, resume resumeOptions, session *liveSession) (*process, error) {
	if err := checkWorkingDirectory(r.CWD); err != nil {
		return nil, err
	}
	configured := m.cliSettings().Command
	command, err := claudeCommandPath(configured)
	if err != nil {
		return nil, err
	}
	args := append(processArgs(r, resume), planArgs(m.logger)...)
	cmd := exec.Command(command, args...)
	cmd.Dir, cmd.SysProcAttr = r.CWD, &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = append(cliEnv(cmd), "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, childOut, err := os.Pipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	defer childOut.Close()
	stderr, childErr, err := os.Pipe()
	if err != nil {
		input.Close()
		stdout.Close()
		return nil, err
	}
	defer childErr.Close()
	cmd.Stdout, cmd.Stderr = childOut, childErr
	p := &process{
		cmd: cmd, stdin: input.(*os.File), exited: make(chan struct{}), done: make(chan struct{}),
		waiters:     make(map[string]chan controlResponse),
		terminating: make(chan struct{}), treeDone: make(chan struct{}),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		err = fmt.Errorf("CLI host stopped")
	} else {
		err = cmd.Start()
		if err != nil && m.versionCheck != nil && m.versionCheck.command == configured {
			// A failed launch makes the cached version stale. Health will probe again.
			m.versionCheck = nil
		}
	}
	if err != nil {
		input.Close()
		stdout.Close()
		stderr.Close()
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			if cwdErr := checkWorkingDirectory(r.CWD); errors.Is(cwdErr, desktop.ErrSessionFolderMissing) {
				return nil, cwdErr
			}
		}
		return nil, err
	}
	p.tree, p.logger = platform.NewProcessTree(cmd.Process), m.logger
	m.processes[p] = struct{}{}
	if !m.trackingProcesses {
		m.trackingProcesses = true
		go m.trackProcesses()
	}
	go m.watchProcess(p, stdout, stderr, session, r.activeCLI()[:8])
	return p, nil
}

func checkWorkingDirectory(cwd string) error {
	info, err := os.Stat(cwd)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || (err == nil && !info.IsDir()) {
		return fmt.Errorf("%w: working folder %q no longer exists", desktop.ErrSessionFolderMissing, cwd)
	}
	return err
}

// A relative executable path is resolved before setting the session's working directory.
func claudeCommandPath(command string) (string, error) {
	if !filepath.IsAbs(command) && strings.ContainsRune(command, filepath.Separator) {
		return filepath.Abs(command)
	}
	return command, nil
}

func (m *Manager) watchProcess(p *process, stdout, stderr *os.File, session *liveSession, shortID string) {
	var readers sync.WaitGroup
	readers.Go(func() {
		readLines(stdout, maxLine, func(line []byte) bool {
			var e event
			if json.Unmarshal(line, &e) != nil {
				return true
			}
			if e.Type == "control_response" {
				p.reply(e.Response)
			} else if e.Type == "control_request" && e.Request.Subtype != "can_use_tool" && e.RequestID != "" {
				m.rejectControlRequest(p, e)
			} else {
				if e.Type == "system" && e.Subtype == "init" && e.fastStatus.State != "" {
					m.mu.Lock()
					p.fast, p.fastRevision = e.fastStatus, p.fastRevision+1
					m.mu.Unlock()
				}
				if session != nil {
					m.handleEvent(session, p, e)
				}
			}
			return true
		})
	})
	readers.Go(func() {
		var window time.Time
		count := 0
		readLines(stderr, 4096, func(line []byte) bool {
			if now := time.Now(); now.Sub(window) >= time.Minute {
				window, count = now, 0
			}
			if count < 10 && len(line) != 0 {
				m.logger.Printf("claude [%s]: %s", shortID, line)
				count++
			}
			return true
		})
	})
	err := p.cmd.Wait()
	close(p.exited)
	requestedStop := p.stopping()
	// A descendant may still own stdout or stderr after the CLI exits.
	_ = stdout.SetReadDeadline(time.Now().Add(time.Second))
	_ = stderr.SetReadDeadline(time.Now().Add(time.Second))
	p.stop()
	readers.Wait()
	stdout.Close()
	stderr.Close()
	m.mu.Lock()
	crashed := false
	if session != nil && session.proc == p {
		crashed = !requestedStop && session.running()
		if crashed {
			session.processCrashed = true
		}
		if session.running() || len(session.pending) != 0 {
			r := session.record
			r.TurnStopped = true
			m.logRecord(session, r)
		}
		if delivery := session.resumeDelivery; delivery != nil && delivery.process == p && !m.closed {
			m.finishResumeDelivery(session, false, "process_exited")
		}
		session.interruptRequested = false
		session.endTurn()
		if p.hardStopped {
			// Stdout has drained. A replay marks an input that already started.
			for i := range session.submitted {
				session.submitted[i].heldOnly = true
			}
			session.queue = slices.Concat(session.submitted, session.queue)
		}
		session.proc, session.submitted, session.pending = nil, nil, nil
		session.tasks, session.taskResults = nil, nil
		session.lastActivity = time.Now()
	}
	m.mu.Unlock()
	if !requestedStop && (err != nil || crashed) {
		m.logger.Printf("claude [%s] exited: %s", shortID, p.cmd.ProcessState)
	}
	<-p.treeDone
	m.mu.Lock()
	delete(m.processes, p)
	close(p.done)
	m.mu.Unlock()
}

func (p *process) stopping() bool {
	select {
	case <-p.terminating:
		return true
	default:
		return false
	}
}

func (p *process) stop() {
	p.stopOnce.Do(func() {
		close(p.terminating)
		go func() {
			defer close(p.treeDone)
			if err := p.tree.Stop(p.exited); err != nil {
				p.logger.Printf("stop Claude Code process tree %d: %v", p.cmd.Process.Pid, err)
			}
		}()
	})
}

func (m *Manager) trackProcesses() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		m.mu.Lock()
		if len(m.processes) == 0 {
			m.trackingProcesses = false
			m.mu.Unlock()
			return
		}
		children := make([]*process, 0, len(m.processes))
		for p := range m.processes {
			if !p.stopping() {
				children = append(children, p)
			}
		}
		m.mu.Unlock()
		if len(children) > 0 {
			if snapshot, err := platform.SnapshotProcesses(); err == nil {
				for _, p := range children {
					p.tree.Observe(snapshot)
				}
			}
		}
		<-ticker.C
	}
}
