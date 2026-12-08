package clihost

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"ccdr/internal/desktop"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

const sdkEntrypoint = "sdk-cli"

type importMode int

const (
	importInteractive importMode = iota
	importAll
	classifyImport
)

func (r record) hiddenImport() bool {
	return r.Imported && r.ImportEntrypoint == sdkEntrypoint
}

func (m *Manager) importHidden(id string) bool {
	if m.cliSettings().ImportSDKSessions {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.records[id]
	return s != nil && s.record.hiddenImport()
}

func (m *Manager) classifyLegacyImports() {
	for _, s := range m.records {
		r := s.record
		if !r.Imported || r.ImportEntrypoint != "" {
			continue
		}
		path, ok := m.transcripts.TranscriptPath(transcriptSession(r))
		if !ok {
			continue
		}
		if metadata, err := readImport(context.Background(), path, r.CLISessionID, time.Time{}, classifyImport); err == nil && metadata.ImportEntrypoint != "" {
			r.ImportEntrypoint = metadata.ImportEntrypoint
			m.logRecord(s, r)
		}
	}
}

// scanImports runs only on the manager worker. Known records are left to the
// manager, and rejected files are retried when their stat changes.
func (m *Manager) scanImports(ctx context.Context) {
	includeSDK := m.cliSettings().ImportSDKSessions
	if includeSDK != m.importsIncludedSDK {
		m.importStats = nil
		m.importsIncludedSDK = includeSDK
	}
	root := filepath.Join(m.configDir, "projects")
	projects, err := os.ReadDir(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			m.logger.Printf("scan CLI transcripts: %v", err)
		}
		return
	}
	m.mu.Lock()
	rewound := make(map[string]bool)
	for _, s := range m.records {
		for _, edge := range s.record.RewindHistory {
			rewound[edge.Parent], rewound[edge.Child] = true, true
		}
	}
	m.mu.Unlock()
	stats := make(map[string]os.FileInfo)
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		dir := filepath.Join(root, project.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, file := range files {
			if ctx.Err() != nil {
				return
			}
			cliID, ok := strings.CutSuffix(file.Name(), ".jsonl")
			if !ok || !file.Type().IsRegular() || !validUUID(cliID) || rewound[cliID] {
				continue
			}
			needed, existing := m.needsImport("local_" + cliID)
			if !needed {
				continue
			}
			path := filepath.Join(dir, file.Name())
			info, err := file.Info()
			if err != nil {
				continue
			}
			stats[path] = info
			if prior := m.importStats[path]; prior != nil && os.SameFile(prior, info) &&
				prior.Size() == info.Size() && prior.ModTime().Equal(info.ModTime()) {
				continue
			}
			mode := importInteractive
			if includeSDK || existing {
				mode = importAll
			}
			r, err := readImport(ctx, path, cliID, info.ModTime(), mode)
			if err == nil && r.CWD != "" {
				err = m.addImport(r)
			}
			if err != nil {
				delete(stats, path)
				m.logger.Printf("import CLI transcript %s: %v", file.Name(), err)
			}
		}
	}
	m.importStats = stats
}

func (m *Manager) addImport(r record) error {
	changed := false
	defer func() {
		if changed {
			m.transcripts.InvalidateList()
		}
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	if s := m.records[r.SessionID]; s != nil {
		next := s.record
		if next.Imported && next.ImportEntrypoint == "" {
			next.ImportEntrypoint = r.ImportEntrypoint
		}
		if legacyImportTitle(next) {
			next.Title = r.Title
		}
		if next.ImportEntrypoint != s.record.ImportEntrypoint || next.Title != s.record.Title {
			err := m.updateRecord(s, next)
			changed = err == nil
			return err
		}
		return nil
	}
	for _, s := range m.records {
		if s.record.ownsCLI(r.CLISessionID) {
			return nil
		}
	}
	if err := r.save(m.dir); err != nil {
		return err
	}
	m.records[r.SessionID] = &liveSession{record: r}
	changed = true
	return nil
}

func (m *Manager) needsImport(id string) (needed, existing bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.records[id]
	if s == nil {
		return true, false
	}
	return s.record.Imported && (s.record.ImportEntrypoint == "" || legacyImportTitle(s.record)), true
}

var commandOpening = regexp.MustCompile(`<(?:command-name|command-message|command-args|local-command-stdout|local-command-stderr)>`)

func legacyImportTitle(r record) bool {
	return r.Imported && r.TitleSource == "import" && commandOpening.MatchString(r.Title)
}

func readImport(ctx context.Context, path, cliID string, modified time.Time, mode importMode) (record, error) {
	file, err := os.Open(path)
	if err != nil {
		return record{}, err
	}
	defer file.Close()
	r := record{
		SessionID: "local_" + cliID, CLISessionID: cliID, Imported: true, TitleSource: "import",
		CreatedAt: modified.UnixMilli(), LastActivityAt: modified.UnixMilli(),
	}
	var title, summary, prompt, entrypoint string
	var lines int
	var rejected, haveCreated bool
	readLines(file, maxLine, func(line []byte) bool {
		lines++
		if ctx.Err() != nil || (lines > 64 && (r.CWD == "" || entrypoint == "")) {
			return false
		}
		var row struct {
			Type, CWD, Entrypoint, CustomTitle, Summary, Timestamp string
			IsSidechain, IsMeta, IsCompactSummary                  bool
		}
		if json.Unmarshal(line, &row) != nil {
			return true
		}
		if row.IsSidechain {
			if r.CWD == "" || entrypoint == "" {
				rejected = true
				return false
			}
			return true
		}
		if entrypoint == "" && row.Entrypoint != "" {
			entrypoint = row.Entrypoint
			if entrypoint != "cli" && (entrypoint != sdkEntrypoint || mode == importInteractive) {
				rejected = true
				return false
			}
		}
		if r.CWD == "" && filepath.IsAbs(row.CWD) {
			r.CWD, r.OriginCWD = row.CWD, row.CWD
		}
		if mode == classifyImport && entrypoint != "" && r.CWD != "" {
			return false
		}
		if ts, err := time.Parse(time.RFC3339Nano, row.Timestamp); !haveCreated && err == nil {
			r.CreatedAt, haveCreated = ts.UnixMilli(), true
		}
		switch row.Type {
		case "custom-title":
			if strings.TrimSpace(row.CustomTitle) != "" {
				title = row.CustomTitle
			}
		case "summary":
			if strings.TrimSpace(row.Summary) != "" {
				summary = row.Summary
			}
		case "user":
			if prompt == "" && !row.IsMeta && !row.IsCompactSummary {
				prompt = importPrompt(line)
			}
		}
		return true
	})
	if err := ctx.Err(); err != nil {
		return record{}, err
	}
	if rejected || entrypoint == "" || r.CWD == "" {
		return record{}, nil
	}
	r.ImportEntrypoint = entrypoint
	r.Title = cmp.Or(strings.TrimSpace(title), strings.TrimSpace(summary), promptTitle(prompt))
	return r, nil
}

func importPrompt(line []byte) string {
	user, ok := sessions.ParseRow(line)
	if !ok || user.Message == nil {
		return ""
	}
	var text string
	if json.Unmarshal(user.Message.Content, &text) == nil {
		return cleanImportPrompt(text)
	}
	for _, block := range user.Blocks() {
		if block.Type == "text" {
			if text := cleanImportPrompt(block.Text); text != "" {
				return text
			}
		}
	}
	return ""
}

var commandWrappers = regexp.MustCompile(`(?s)<command-name>.*?</command-name>|<command-message>.*?</command-message>|<command-args>.*?</command-args>|<local-command-stdout>.*?</local-command-stdout>|<local-command-stderr>.*?</local-command-stderr>`)

func cleanImportPrompt(text string) string {
	return strings.TrimSpace(commandWrappers.ReplaceAllString(text, ""))
}

var errImportedUnavailable = errors.New("imported session is unavailable")

type cliAgent struct {
	SessionID string `json:"sessionId"`
	PID       int    `json:"pid"`
	Status    string `json:"status"`
	Alive     *bool  `json:"alive"`
}

const (
	agentListingTTL  = 3 * time.Second
	agentListTimeout = 2 * time.Second
)

type agentListing struct {
	command string
	expires time.Time
	agents  []cliAgent
}

func (m *Manager) checkImported(ctx context.Context, r record, previousPID int, automatic bool) error {
	if !r.Imported {
		return nil
	}
	command, err := claudeCommandPath(m.cliSettings().Command)
	var agents []cliAgent
	if err == nil {
		cwd := r.CWD
		if automatic {
			cwd = "" // Account-wide lookup must work even if the session folder is gone.
		}
		agents, err = m.listAgents(ctx, command, cwd, automatic)
	}
	if err != nil {
		if automatic {
			return fmt.Errorf("check active imported session: %w", err)
		}
		m.logger.Printf("warning: list active Claude Code sessions before resuming %s: %v", r.SessionID, err)
		return nil
	}
	if slices.ContainsFunc(agents, func(a cliAgent) bool {
		// A cached listing may still contain the ccdr child we just reaped.
		return a.SessionID == r.activeCLI() && (previousPID == 0 || a.PID != previousPID) && a.live()
	}) {
		return fmt.Errorf("%w: imported session is unavailable: the conversation is active in another Claude Code process", desktop.ErrSessionActiveElsewhere)
	}
	return nil
}

func (a cliAgent) live() bool {
	status := strings.ToLower(strings.TrimSpace(a.Status))
	switch status {
	case "dead", "exited", "stopped", "completed", "done", "failed":
		return false
	}
	if a.Alive != nil {
		return *a.Alive
	}
	switch status {
	case "active", "running", "idle", "busy", "waiting", "awaiting input", "starting":
		return true
	}
	if a.PID > 0 {
		err := syscall.Kill(a.PID, 0)
		return err == nil || errors.Is(err, syscall.EPERM)
	}
	return false
}

func (m *Manager) listAgents(ctx context.Context, command, cwd string, fresh bool) ([]cliAgent, error) {
	m.agentsMu.Lock()
	cached := m.agents
	m.agentsMu.Unlock()
	if !fresh && cached.command == command && time.Now().Before(cached.expires) {
		return cached.agents, nil
	}
	ctx, cancel := context.WithTimeout(ctx, agentListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, "agents", "--json")
	cmd.Dir, cmd.Env = cwd, cliEnv(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return platform.NewProcessTree(cmd.Process).Stop(nil) }
	cmd.WaitDelay = 250 * time.Millisecond
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	agents, err := decodeAgents(data)
	if err != nil {
		return nil, err
	}
	m.agentsMu.Lock()
	m.agents = agentListing{command: command, expires: time.Now().Add(agentListingTTL), agents: agents}
	m.agentsMu.Unlock()
	return agents, nil
}

func decodeAgents(data []byte) ([]cliAgent, error) {
	var agents []cliAgent
	if err := json.Unmarshal(data, &agents); err == nil && agents != nil {
		return agents, nil
	}
	var envelope struct {
		Agents   []cliAgent
		Sessions []cliAgent
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, err
	}
	if envelope.Agents != nil {
		return envelope.Agents, nil
	}
	if envelope.Sessions != nil {
		return envelope.Sessions, nil
	}
	return nil, errors.New("missing Claude Code agent list")
}
