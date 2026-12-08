package clihost

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

type liveSession struct {
	op sync.Mutex // Serializes process startup and session mutations that wait on the CLI.

	// The manager mutex covers live state and all record writes.
	record        record
	proc          *process
	lastProcess   *process // Wait for group teardown before resuming this ID.
	turnRunning   bool
	turnDone      chan struct{}       // Set by Halt, closed on the next result or process exit.
	submitted     map[string]struct{} // Written or being written, awaiting a replay.
	tasks         map[string]cliTask
	taskOutputs   map[string]taskOutputPath
	taskOutputDir string
	taskResults   map[string]string // Tool results received before their task_started event.
	pending       []pendingPermission
	queue         []userMessage
	queuePaused   bool
	queueError    string // UUID of the held message whose write failed.
	flushing      bool
	lastActivity  time.Time
	lastAssistant string
}

func (s *liveSession) running() bool {
	return s.turnRunning || len(s.submitted) > 0
}

// Manager owns the CLI session records and child processes for one server.
type Manager struct {
	configDir, dir string
	identity       string
	defaults       func() config.NewSessionDefaults
	cliSettings    func() config.CLISettings
	logger         *log.Logger
	transcripts    *sessions.Store

	mu                  sync.Mutex
	closed              bool
	records             map[string]*liveSession
	processes           map[*process]struct{}
	catalog             *initialization
	catalogProbe        chan struct{}
	versionCheck        *cliVersionCheck
	attempts            map[string]*sendAttempt
	importStats         map[string]os.FileInfo // Owned by the import worker.
	unsupportedRequests map[string]bool

	agentsMu sync.Mutex
	agents   agentListing
}

// New opens the CLI record directory and prepares the manager for Run.
func New(cfg *config.Config, logger *log.Logger) (*Manager, error) {
	configDir, err := filepath.Abs(cfg.ClaudeConfigDir)
	if err != nil {
		return nil, err
	}
	appDir := filepath.Join(cfg.Home, "cli")
	if logger == nil {
		logger = log.Default()
	}
	dir := recordsDir(appDir)
	records, err := loadRecords(dir, logger)
	if err != nil {
		return nil, err
	}
	m := &Manager{
		configDir: configDir, dir: dir,
		logger: logger, identity: fmt.Sprintf("%d:%d", os.Getpid(), time.Now().UnixNano()),
		defaults: func() config.NewSessionDefaults { return cfg.NewSession }, attempts: make(map[string]*sendAttempt),
		cliSettings: func() config.CLISettings { return cfg.CLI },
		transcripts: sessions.New(appDir, configDir),
		records:     make(map[string]*liveSession), processes: make(map[*process]struct{}),
	}
	for _, r := range records {
		m.records[r.SessionID] = &liveSession{record: r}
	}
	return m, nil
}

// SetDefaults supplies the runtime settings before the server starts.
func (m *Manager) SetDefaults(defaults func() config.NewSessionDefaults) {
	m.defaults = defaults
}

// SetCLISettings supplies the live settings source before the server starts.
func (m *Manager) SetCLISettings(settings func() config.CLISettings) {
	m.cliSettings = settings
}

// Run initializes the catalog, reaps idle sessions, and shuts down all children on cancellation.
func (m *Manager) Run(ctx context.Context) {
	defer m.close()
	m.refreshCatalog(ctx)
	m.scanImports(ctx)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	imports := time.NewTicker(30 * time.Second)
	defer imports.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-imports.C:
			m.scanImports(ctx)
		case now := <-ticker.C:
			m.reap(now)
			m.refreshCatalog(ctx)
		}
	}
}

func (m *Manager) close() {
	m.mu.Lock()
	m.closed = true
	children := make([]*process, 0, len(m.processes))
	for p := range m.processes {
		p.stop()
		children = append(children, p)
	}
	m.mu.Unlock()
	for _, p := range children {
		<-p.done
	}
}

func (m *Manager) reap(now time.Time) {
	minutes := min(max(0, int64(m.cliSettings().IdleMinutes)), math.MaxInt64/int64(time.Minute))
	idle := time.Duration(minutes) * time.Minute
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.records {
		if s.proc != nil && !s.running() && len(s.pending) == 0 && len(s.queue) == 0 && len(s.tasks) == 0 &&
			now.Sub(s.lastActivity) >= idle {
			s.proc.stop()
		}
	}
}

func (m *Manager) refreshCatalog(ctx context.Context) {
	m.mu.Lock()
	if m.catalog != nil {
		m.mu.Unlock()
		return
	}
	done := make(chan struct{})
	m.catalogProbe = done
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.catalogProbe = nil
		close(done)
		m.mu.Unlock()
	}()
	_, err := m.Health(ctx)
	if err == nil {
		err = m.handshakeProbe(ctx)
	}
	if err != nil && ctx.Err() == nil {
		m.logger.Printf("load Claude Code catalog: %v", err)
	}
}

func (m *Manager) handshakeProbe(ctx context.Context) error {
	cwd := platform.HomeDir()
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		cwd = os.TempDir()
	}
	p, err := m.launch(record{CLISessionID: uuid(), CWD: cwd}, false, nil)
	if err != nil {
		return err
	}
	defer func() {
		p.stop()
		<-p.done
	}()
	return m.initialize(ctx, p)
}

// Probe checks the CLI version and performs a stream-json handshake.
func (m *Manager) Probe(ctx context.Context) (string, error) {
	version, err := m.cliVersion(ctx, m.cliSettings().Command)
	if err != nil {
		return "", err
	}
	if err := m.handshakeProbe(ctx); err != nil {
		return "", err
	}
	return version, nil
}

// ProbeVersion checks whether the configured command can report a version without starting a session.
func ProbeVersion(ctx context.Context, command string) (string, error) {
	cmd := exec.CommandContext(ctx, command, "--version")
	cmd.Env = cliEnv(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 250 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("Claude Code --version: %w", err)
	}
	version := strings.TrimSpace(string(out))
	if version == "" {
		return "", fmt.Errorf("Claude Code --version returned no version")
	}
	return version, nil
}

func (m *Manager) initialize(ctx context.Context, p *process) error {
	var catalog initialization
	if err := p.control(ctx, handshakeTimeout, map[string]any{"subtype": "initialize"}, &catalog); err != nil {
		return err
	}
	m.mu.Lock()
	m.catalog = &catalog
	m.mu.Unlock()
	return nil
}

type cliVersionCheck struct {
	command  string
	done     chan struct{}
	version  string
	err      error
	canceled bool
}

func (m *Manager) cliVersion(ctx context.Context, command string) (string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return "", errors.New("CLI host stopped")
		}
		if check := m.versionCheck; check != nil && check.command == command {
			m.mu.Unlock()
			select {
			case <-check.done:
				if check.canceled {
					continue
				}
				return check.version, check.err
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		check := &cliVersionCheck{command: command, done: make(chan struct{})}
		m.versionCheck = check
		m.mu.Unlock()

		versionCtx, cancel := context.WithTimeout(ctx, controlTimeout)
		check.version, check.err = ProbeVersion(versionCtx, command)
		cancel()
		check.canceled = check.err != nil && ctx.Err() != nil
		m.mu.Lock()
		if check.err != nil && m.versionCheck == check {
			m.versionCheck = nil
		}
		close(check.done)
		m.mu.Unlock()
		return check.version, check.err
	}
}

// Health reports command availability independently of the stream-json catalog.
func (m *Manager) Health(ctx context.Context) (desktop.Health, error) {
	version, err := m.cliVersion(ctx, m.cliSettings().Command)
	if err := ctx.Err(); err != nil {
		return desktop.Health{}, err
	}
	if err != nil {
		return desktop.Health{}, fmt.Errorf("%w: %w", cdp.ErrUnavailable, err)
	}
	return desktop.Health{Version: strings.TrimSuffix(version, " (Claude Code)"), Capabilities: cliCapabilities()}, nil
}

func cliCapabilities() map[string]bool {
	return map[string]bool{
		"LocalSessions": true, "sendMessage": true, "cancelQueuedMessage": true, "sendSteeredNow": true,
		"promoteQueuedMessage": true, "interrupt": true, "stop": true, "getSupportedCommands": true, "setModel": true,
		"setEffort": true, "setPermissionMode": true, "getSession": true, "getDetectedProjects": true,
		"start": true, "respondToToolPermission": true, "contextUsage": true,
		"getTaskOutput": true, "stopTask": true,
	}
}

// ensureProcess runs with the session's operation lock held.
func (m *Manager) ensureProcess(ctx context.Context, s *liveSession) (*process, error) {
	m.mu.Lock()
	p, old, r := s.proc, s.lastProcess, s.record
	m.mu.Unlock()
	if p != nil && !p.stopping() {
		select {
		case <-p.exited:
		default:
			return p, nil
		}
	}
	if old != nil {
		select {
		case <-old.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	_, resume := m.transcripts.TranscriptPath(sessions.Session{CLIID: r.CLISessionID, CWD: r.CWD})
	if r.Imported && !resume {
		return nil, fmt.Errorf("%w: CLI transcript is missing", errImportedUnavailable)
	}
	var previousPID int
	if old != nil {
		previousPID = old.cmd.Process.Pid
	}
	if err := m.checkImported(ctx, r, previousPID); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := m.launch(r, resume, s)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	s.lastProcess = p
	m.mu.Unlock()
	if err := m.initialize(ctx, p); err != nil {
		p.stop()
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || p.stopping() {
		return nil, fmt.Errorf("Claude Code process stopped during initialization")
	}
	s.proc, s.lastActivity, s.lastAssistant = p, time.Now(), ""
	return p, nil
}

func (m *Manager) updateRecord(s *liveSession, next record) error {
	if err := next.save(m.dir); err != nil {
		return err
	}
	s.record = next
	return nil
}

func (m *Manager) logRecord(s *liveSession, next record) {
	// Publish live metadata even if disk is temporarily unavailable.
	s.record = next
	if err := next.save(m.dir); err != nil {
		m.logger.Printf("save CLI record %s: %v", next.SessionID, err)
	}
}
