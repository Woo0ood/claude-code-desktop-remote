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
	"ccdr/internal/store"
)

type liveSession struct {
	op sync.Mutex // Serializes process startup and session mutations that wait on the CLI.

	// The manager mutex covers live state and all record writes.
	record               record
	proc                 *process
	lastProcess          *process // Wait for process tree teardown before resuming this ID.
	turnRunning          bool
	processCrashed       bool
	interruptRequested   bool
	turnDone             chan struct{} // Set by Halt, closed on the next result or process exit.
	submitted            []userMessage // Written or being written, awaiting a replay, in submission order.
	tasks                map[string]cliTask
	taskOutputs          map[string]taskOutputPath
	taskOutputDir        string
	taskResults          map[string]string // Tool results received before their task_started event.
	pending              []pendingPermission
	queue                []userMessage
	queuePaused          bool
	queueError           string // UUID of the held message whose write failed.
	flushing             bool
	lastActivity         time.Time
	lastAssistant        string
	resume               resumeWindow
	resumeDirty          bool
	resumeHintUntil      time.Time
	resumeScanAt         time.Time
	resumeStreamSignal   bool
	resumeStreamRevision uint64
	resumeDelivery       *resumeDelivery
}

func (s *liveSession) running() bool {
	return s.turnRunning || len(s.submitted) > 0
}

// Manager owns the CLI session records and child processes for one server.
type Manager struct {
	configDir, dir, home string
	identity             string
	defaults             func() config.NewSessionDefaults
	cliSettings          func() config.CLISettings
	logger               *log.Logger
	transcripts          *sessions.Store

	mu                                                     sync.Mutex
	closed                                                 bool
	records                                                map[string]*liveSession
	processes                                              map[*process]struct{}
	trackingProcesses                                      bool
	catalog                                                *initialization
	catalogProbe                                           chan struct{}
	versionCheck                                           *cliVersionCheck
	attempts                                               map[string]*sendAttempt
	importStats                                            map[string]os.FileInfo // Owned by the import worker.
	importsIncludedSDK                                     bool                   // Settings used by the last scan.
	importChanges                                          <-chan struct{}
	saveAutoContinue                                       func(bool) error
	resumeWake                                             chan struct{}
	resumeNow                                              func() time.Time
	resumeJitter                                           func() time.Duration
	resumeEnabled                                          bool
	resumePolicy                                           resumePolicy
	resumeAccountReset, resumeAccountReady, resumeLastSend time.Time
	resumeAccountClearedAt                                 time.Time
	unsupportedRequests                                    map[string]bool
	planLimits                                             map[string]planWindow // nil until the CLI confirms plan availability.

	fastMu      sync.Mutex // Serializes global changes with process setup.
	fastSetting *bool
	worktrees   platform.RepositoryWriteLocks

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
		configDir: configDir, dir: dir, home: cfg.Home,
		logger: logger, identity: fmt.Sprintf("%d:%d", os.Getpid(), time.Now().UnixNano()),
		defaults: func() config.NewSessionDefaults { return cfg.NewSession }, attempts: make(map[string]*sendAttempt),
		records: make(map[string]*liveSession), processes: make(map[*process]struct{}),
		resumeWake: make(chan struct{}, 1), resumeNow: time.Now, resumeJitter: randomResumeJitter,
		resumePolicy: resumePolicy{managedDir: claudeManagedSettingsDir()},
	}
	m.UseCLISettings(config.NewRuntime(cfg))
	m.transcripts = sessions.NewFiltered(appDir, configDir, m.importHidden)
	var fast struct{ Enabled *bool }
	if err := store.ReadJSON(m.fastSettingsPath(), &fast); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	m.fastSetting = fast.Enabled
	for _, r := range records {
		m.records[r.SessionID] = &liveSession{record: r}
	}
	m.classifyLegacyImports()
	return m, nil
}

// Sessions supplies the shared record and transcript store for the CLI backend.
func (m *Manager) Sessions() *sessions.Store { return m.transcripts }

// SetDefaults supplies the runtime settings before the server starts.
func (m *Manager) SetDefaults(defaults func() config.NewSessionDefaults) {
	m.defaults = defaults
}

// UseCLISettings shares runtime CLI settings with the control page.
func (m *Manager) UseCLISettings(runtime *config.Runtime) {
	m.cliSettings = runtime.CLI
	m.importChanges = runtime.CLIImportChanges()
	m.saveAutoContinue = func(armed bool) error {
		return runtime.SaveAdminSettings(m.home, nil, nil, &config.CLIPatch{AutoContinue: &armed})
	}
}

// Run initializes the catalog, reaps idle sessions, and shuts down all children on cancellation.
func (m *Manager) Run(ctx context.Context) {
	defer m.close()
	m.scanImports(ctx)
	m.discoverResumeWindows(ctx, true)
	resumeDone := make(chan struct{})
	go func() {
		defer close(resumeDone)
		m.runResumeWorker(ctx)
	}()
	defer func() { <-resumeDone }()
	m.refreshCatalog(ctx)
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
			m.discoverResumeWindows(ctx, false)
		case <-m.importChanges:
			m.scanImports(ctx)
			m.discoverResumeWindows(ctx, false)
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
		elapsed := now.Sub(s.lastActivity)
		if p := s.liveProcess(); p != nil && !s.running() && len(s.pending) == 0 && len(s.queue) == 0 && len(s.tasks) == 0 && elapsed >= idle {
			p.stop()
			m.logger.Printf("stopped idle Claude Code process for %s after %d min", s.record.activeCLI()[:8], elapsed/time.Minute)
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
	p, err := m.launch(record{CLISessionID: uuid(), CWD: cwd}, resumeOptions{}, nil)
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
		var missing *commandNotFound
		if errors.As(err, &missing) {
			m.logger.Printf("probe Claude Code: %v", missing.err)
		}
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
		return platform.NewProcessTree(cmd.Process).Stop(nil)
	}
	cmd.WaitDelay = 250 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return "", &commandNotFound{command, err}
		}
		return "", fmt.Errorf("Claude Code --version: %w", err)
	}
	version := strings.TrimSpace(string(out))
	if version == "" {
		return "", fmt.Errorf("Claude Code --version returned no version")
	}
	return version, nil
}

type commandNotFound struct {
	command string
	err     error
}

func (e *commandNotFound) Error() string {
	if strings.ContainsRune(e.command, filepath.Separator) {
		return "Claude Code was not found at " + e.command
	}
	return "Claude Code was not found on PATH"
}

func (e *commandNotFound) Unwrap() error { return e.err }

func (m *Manager) initialize(ctx context.Context, p *process) error {
	var catalog initialization
	if err := p.control(ctx, handshakeTimeout, map[string]any{"subtype": "initialize"}, &catalog); err != nil {
		return err
	}
	m.mu.Lock()
	if p.fastRevision == 0 {
		p.fast = catalog.fastStatus
	}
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
	return desktop.Health{Version: strings.TrimSuffix(version, " (Claude Code)"), Capabilities: m.Capabilities()}, nil
}

// Capabilities describes the scripts the CLI host can answer without probing the binary.
func (m *Manager) Capabilities() map[string]bool {
	return map[string]bool{
		"LocalSessions": true, "sendMessage": true, "cancelQueuedMessage": true, "sendSteeredNow": true,
		"promoteQueuedMessage": true, "interrupt": true, "stop": true, "getSupportedCommands": true, "setModel": true,
		"setEffort": true, "setPermissionMode": true, "getSession": true, "getDetectedProjects": true,
		"start": true, "respondToToolPermission": true, "contextUsage": true,
		"getTaskOutput": true, "stopTask": true,
		"listSessionDirectory": true, "searchSessions": true, "planUsage": true, "addDirectories": true,
		"getSessionCliMcpServers": true, "mcpReconnect": true, "mcpEnableServer": true,
		"getAll": true, "setFastMode": true, "canRewindTo": true, "rewindV2": true, "undoRewind": true, "forkSession": true,
		"getLimitAutoResumeState": true, "setLimitAutoResumeArmed": true,
	}
}

// liveProcess returns the session process while m.mu is held.
func (s *liveSession) liveProcess() *process {
	p := s.proc
	if p == nil || p.stopping() {
		return nil
	}
	select {
	case <-p.exited:
		return nil
	default:
		return p
	}
}

// ensureProcess runs with the session's operation lock held.
func (m *Manager) ensureProcess(ctx context.Context, s *liveSession) (*process, error) {
	return m.ensureProcessForSend(ctx, s, false)
}

func (m *Manager) ensureProcessForSend(ctx context.Context, s *liveSession, automatic bool) (*process, error) {
	m.mu.Lock()
	p, old, r := s.liveProcess(), s.lastProcess, s.record
	if p != nil {
		s.lastActivity = time.Now()
		m.mu.Unlock()
		return p, nil
	}
	m.mu.Unlock()
	if old != nil {
		select {
		case <-old.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r.Imported {
		// The active-session check also executes the CLI in this directory.
		if err := checkWorkingDirectory(r.CWD); err != nil {
			return nil, err
		}
	}
	_, exists := m.transcripts.TranscriptPath(transcriptSession(r))
	var resume resumeOptions
	if exists {
		resume.id = r.activeCLI()
	} else {
		resume = r.pendingFork()
	}
	if (automatic && !exists) || (r.Imported && resume.id == "") {
		return nil, fmt.Errorf("%w: CLI transcript is missing", errImportedUnavailable)
	}
	var previousPID int
	if old != nil {
		previousPID = old.cmd.Process.Pid
	}
	if !automatic {
		if err := m.checkImported(ctx, r, previousPID, false); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.startProcess(ctx, s, r, resume)
}

// startProcess runs with s.op held, or before a new session is published.
func (m *Manager) startProcess(ctx context.Context, s *liveSession, r record, resume resumeOptions) (*process, error) {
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
	m.fastMu.Lock()
	defer m.fastMu.Unlock()
	if m.fastSetting != nil {
		if err := m.applyFast(ctx, p, *m.fastSetting); err != nil {
			p.stop()
			return nil, fmt.Errorf("apply global fast mode: %w", err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || p.stopping() {
		return nil, fmt.Errorf("Claude Code process stopped during initialization")
	}
	p.fastReady = true
	if r.activeCLI() != r.CLISessionID {
		p.rewindID = r.activeCLI()
		m.confirmRewindID(s, p)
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
