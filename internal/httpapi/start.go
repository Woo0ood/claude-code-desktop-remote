package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

const (
	startPollInterval = 250 * time.Millisecond
	startPromptLimit  = 24_000
	chipReadbackLimit = 20
)

var noStartEffort = regexp.MustCompile(`(?i)haiku[- ]?4`)

// StartAPI creates tasks through Claude Desktop and verifies the resulting sessions.
type StartAPI struct {
	sessions  *sessions.Store
	models    *ModelsCache
	defaults  func() config.NewSessionDefaults
	system    platform.Platform
	reader    DesktopPageReader
	writer    controlWriter
	homePaths bool
	openCLI   repositoryOpener
	// resolve and uploads let a new task's first message carry files sent from the client.
	resolve AttachmentResolver
	uploads string

	starting    sync.Map // startArgs -> in-flight request
	chips       sync.Map // chipKey -> *chipAttempt, locked by activeChips
	activeChips sync.Map
}

func NewStartAPI(sessions *sessions.Store, models *ModelsCache, defaults func() config.NewSessionDefaults, system platform.Platform, reader DesktopPageReader, writer controlWriter) *StartAPI {
	return &StartAPI{sessions: sessions, models: models, defaults: defaults, system: system, reader: reader, writer: writer}
}

// AcceptUploads lets new tasks start with files from the client's uploads folder, which Claude may then read.
func (a *StartAPI) AcceptUploads(resolve AttachmentResolver, dir string) {
	a.resolve, a.uploads = resolve, dir
}

// AllowHomePaths enables ~/ paths relative to the server user's home.
func (a *StartAPI) AllowHomePaths() { a.homePaths = true }

func (a *StartAPI) SetCLIRepositoryOpener(open func(context.Context, platform.Platform, string) (*platform.Repository, error)) {
	a.openCLI = open
}

func (a *StartAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/start/options": a.options,
		"POST /api/ext/start":        a.start,
		"POST /api/chip/start":       a.startChip,
	}
}

type detectedProject struct {
	CWD  string `json:"cwd"`
	Name string `json:"name"`
}

func validStartPath(cwd string) bool {
	return filepath.IsAbs(cwd) && !strings.ContainsRune(cwd, 0)
}

func (a *StartAPI) startPath(cwd string) string {
	if a.homePaths && strings.HasPrefix(cwd, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return ""
		}
		return filepath.Join(home, cwd[2:])
	}
	return cwd
}

func (a *StartAPI) options(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cwd := a.startPath(r.URL.Query().Get("cwd"))
	if r.URL.Query().Has("cwd") && !validStartPath(cwd) {
		apiError(w, 400, "BAD_CWD")
		return
	}
	desktopOptions := struct {
		Projects         []detectedProject
		ScratchAvailable bool
	}{}
	if err := a.reader.Read(ctx, "LocalSessions", "read_detected_projects", &desktopOptions); err != nil {
		discoveryDesktopError(w, err)
		return
	}
	branches := []string{}
	var base, current *string
	if cwd != "" {
		var err error
		branches, base, current, err = a.branchOptions(ctx, cwd)
		if err != nil {
			apiError(w, 503, "START_OPTIONS_UNAVAILABLE")
			return
		}
	}
	writeDiscoveryJSON(w, 200, map[string]any{
		"ok": true, "projects": desktopOptions.Projects, "branches": branches,
		"baseBranch": base, "currentBranch": current, "scratchAvailable": desktopOptions.ScratchAvailable,
	})
}

func (a *StartAPI) openRepository(ctx context.Context, cwd string) (*platform.Repository, error) {
	if a.openCLI != nil {
		return a.openCLI(ctx, a.system, cwd)
	}
	return platform.OpenRepository(ctx, a.system, cwd)
}

func (a *StartAPI) branchOptions(ctx context.Context, cwd string) ([]string, *string, *string, error) {
	repo, err := a.openRepository(ctx, cwd)
	switch {
	case errors.Is(err, platform.ErrNoRepository), errors.Is(err, platform.ErrOutsideRoot), errors.Is(err, os.ErrNotExist):
		return []string{}, nil, nil, nil
	case err != nil:
		return nil, nil, nil, err
	}
	var current *string
	head, err := repo.Run(ctx, "git", "symbolic-ref", "--quiet", "HEAD")
	if err == nil {
		current = new(strings.TrimPrefix(strings.TrimSpace(string(head)), "refs/heads/"))
	} else if !platform.RepositoryExitCode(err, 1) {
		return nil, nil, nil, err
	}
	branches, err := repositoryBranches(ctx, repo)
	if err != nil || len(branches) == 0 {
		return branches, nil, current, err
	}
	_, base, err := changeBase(ctx, repo)
	if base != nil && !slices.Contains(branches, *base) {
		base = nil
	}
	return branches, base, current, err
}

type startArgs struct {
	CWD            string       `json:"cwd"`
	Message        string       `json:"message"`
	PermissionMode string       `json:"permissionMode"`
	GenerateTitle  bool         `json:"generateTitleViaCli,omitempty"`
	Model          string       `json:"model,omitempty"`
	Effort         string       `json:"effort,omitempty"`
	UseWorktree    *bool        `json:"useWorktree,omitempty"`
	SourceBranch   string       `json:"sourceBranch,omitempty"`
	SpawnedFrom    *spawnedTask `json:"spawnedFrom,omitempty"`
	AdditionalDirs []string     `json:"additionalDirectories,omitempty"`

	files []string // uploads to put in front of the message, checked before dispatch
}

type startReply struct {
	SessionID string
	Missing   string
	Refused   bool
	Trust     bool
}

var (
	errStartBusy          = errors.New("START_BUSY")
	errStartRefused       = errors.New("START_FAILED")
	errStartTrust         = errors.New("START_TRUST_REQUIRED")
	errStartUncertain     = errors.New("START_UNCERTAIN")
	errScratchUnavailable = errors.New("SCRATCH_UNAVAILABLE")
	errScratchPolicy      = errors.New("SCRATCH_DISABLED_BY_POLICY")
	errScratchSettings    = errors.New("SCRATCH_SETTINGS_UNREADABLE")
	errScratchFailed      = errors.New("SCRATCH_FAILED")
)

func (a *StartAPI) start(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if !readSendBody(w, r, &fields) {
		return
	}
	var scratch bool
	if !startField(fields, "scratch", &scratch) {
		apiError(w, 400, "BAD_START_OPTIONS")
		return
	}
	args, code := a.startOptions(fields, scratch)
	if code != "" {
		apiError(w, 400, code)
		return
	}
	if len(args.files) > 0 {
		resolved, err := a.resolveFiles(r.Context(), args.files)
		if err != nil {
			apiError(w, 400, "INVALID_ATTACHMENT")
			return
		}
		args.AdditionalDirs = []string{a.uploads}
		args.files = resolved
	}

	// The client has no idempotency key. Deduplicate identical resolved
	// arguments only while a request is in flight.
	key, _ := json.Marshal(args)
	if _, busy := a.starting.LoadOrStore(string(key), struct{}{}); busy {
		startError(w, errStartBusy)
		return
	}
	defer a.starting.Delete(string(key))

	ctx := r.Context()
	if scratch {
		var err error
		args.CWD, err = a.createScratch(ctx)
		if err != nil {
			startError(w, err)
			return
		}
	}
	if args.SourceBranch != "" {
		repo, err := a.openRepository(ctx, args.CWD)
		if err != nil {
			apiError(w, 400, "BAD_START_OPTIONS")
			return
		}
		branches, err := repositoryBranches(ctx, repo)
		if err != nil || !slices.Contains(branches, args.SourceBranch) {
			apiError(w, 400, "BAD_START_OPTIONS")
			return
		}
	}
	id, err := a.dispatch(ctx, args)
	if err != nil {
		startError(w, err)
		return
	}
	writeDiscoveryJSON(w, 200, map[string]any{"ok": true, "sessionId": id, "indexed": a.waitForIndex(ctx, id)})
}

func (a *StartAPI) startOptions(fields map[string]json.RawMessage, scratch bool) (startArgs, string) {
	args := startArgs{PermissionMode: "bypassPermissions", GenerateTitle: true, UseWorktree: new(bool)}
	var prompt string
	if scratch {
		if _, present := fields["cwd"]; present {
			return args, "BAD_START_OPTIONS"
		}
	} else {
		if !startField(fields, "cwd", &args.CWD) {
			return args, "BAD_CWD"
		}
		args.CWD = a.startPath(args.CWD)
		if !validStartPath(args.CWD) {
			return args, "BAD_CWD"
		}
	}
	if !startField(fields, "attachments", &args.files) || len(args.files) > maxSendAttachments {
		return args, "BAD_START_OPTIONS"
	}
	if !startField(fields, "prompt", &prompt) || (strings.TrimFunc(prompt, jsSpace) == "" && len(args.files) == 0) {
		return args, "EMPTY_PROMPT"
	}
	if !startField(fields, "mode", &args.PermissionMode) ||
		!startField(fields, "model", &args.Model) ||
		!startField(fields, "effort", &args.Effort) ||
		!startField(fields, "worktree", args.UseWorktree) ||
		!startField(fields, "branch", &args.SourceBranch) {
		return args, "BAD_START_OPTIONS"
	}
	if scratch && *args.UseWorktree {
		return args, "BAD_START_OPTIONS"
	}
	switch args.PermissionMode {
	case "bypassPermissions", "acceptEdits", "default", "plan":
	default:
		return args, "BAD_START_OPTIONS"
	}
	if _, present := fields["branch"]; present &&
		(!*args.UseWorktree || strings.TrimFunc(args.SourceBranch, jsSpace) == "" || strings.ContainsRune(args.SourceBranch, 0)) {
		return args, "BAD_START_OPTIONS"
	}
	if _, present := fields["preset"]; present {
		return args, "START_PRESET_UNAVAILABLE"
	}
	if !scratch && !startDirectoryExists(args.CWD) {
		return args, "BAD_CWD"
	}
	args.Message = strings.TrimFunc(prompt, jsSpace)
	defaults := a.defaults()
	if extra := strings.TrimFunc(defaults.Instructions, jsSpace); extra != "" {
		args.Message = strings.TrimFunc(args.Message+"\n\n"+extra, jsSpace)
	}
	args.Message = sendBody(args.Message, args.files)
	if utf16Length(args.Message) > startPromptLimit {
		return args, "PROMPT_TOO_LONG"
	}

	models := a.models.Read()
	model, err := resolveStartModel(args.Model, models)
	if err != nil {
		return args, "BAD_MODEL"
	}
	if args.Model == "" {
		// A saved default that Claude no longer offers falls back to Claude's own choice.
		model, _ = resolveStartModel(defaults.Model, models)
	}
	args.Model = model
	args.Effort = strings.ToLower(firstText(args.Effort, defaults.Effort))
	if noStartEffort.MatchString(args.Model) {
		args.Effort = ""
	}
	return args, ""
}

func (a *StartAPI) resolveFiles(ctx context.Context, paths []string) ([]string, error) {
	if a.resolve == nil || a.uploads == "" {
		return nil, errors.New("uploads are not accepted")
	}
	resolved, err := a.resolve(ctx, paths)
	if err != nil || !slices.Equal(resolved, paths) {
		return nil, errors.New("attachments do not resolve")
	}
	return resolved, nil
}

func startDirectoryExists(cwd string) bool {
	info, err := os.Stat(cwd)
	return err == nil && info.IsDir()
}

func (a *StartAPI) createScratch(ctx context.Context) (string, error) {
	var reply struct {
		CWD           string
		Missing       bool
		RefusedReason string
	}
	if err := a.writer.Write(ctx, "create_scratch", &reply); err != nil {
		if errors.Is(err, cdp.ErrUnavailable) {
			return "", err
		}
		return "", errScratchFailed
	}
	switch reply.RefusedReason {
	case "disabled_by_policy":
		return "", errScratchPolicy
	case "settings_unreadable":
		return "", errScratchSettings
	case "":
		if reply.Missing {
			return "", errScratchUnavailable
		}
		if validStartPath(reply.CWD) && startDirectoryExists(reply.CWD) {
			return reply.CWD, nil
		}
	}
	return "", errScratchFailed
}

// An absent field keeps its default. An explicit null was never valid upstream.
func startField(fields map[string]json.RawMessage, key string, out any) bool {
	raw, present := fields[key]
	return !present || (string(raw) != "null" && json.Unmarshal(raw, out) == nil)
}

func (a *StartAPI) dispatch(ctx context.Context, args startArgs) (string, error) {
	var reply startReply
	if err := a.writer.Write(ctx, "start_session", &reply, args); err != nil {
		var missing *desktop.InterfaceUnavailable
		if errors.Is(err, cdp.ErrUnavailable) || errors.As(err, &missing) || errors.Is(err, desktop.ErrSessionFolderMissing) {
			return "", err
		}
		return "", errStartUncertain
	}
	switch {
	case reply.Missing != "":
		return "", &desktop.InterfaceUnavailable{Name: reply.Missing}
	case reply.Trust:
		return "", errStartTrust
	case reply.Refused:
		return "", errStartRefused
	case reply.SessionID == "":
		return "", errStartUncertain
	default:
		return reply.SessionID, nil
	}
}

func (a *StartAPI) waitForIndex(ctx context.Context, id string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for i := range 6 {
		rows, err := a.sessions.List(ctx, true)
		if err == nil && slices.ContainsFunc(rows, func(row sessions.Session) bool { return row.ID == id }) {
			return true
		}
		if i < 5 && !waitForStartPoll(ctx) {
			break
		}
	}
	return false
}

func waitForStartPoll(ctx context.Context) bool {
	timer := time.NewTimer(startPollInterval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

type chipKey struct {
	SessionID string `json:"sessionId"`
	TaskID    string `json:"taskId"`
}

type spawnedTask struct {
	chipKey
	Title      string `json:"title"`
	PendingPop bool   `json:"pendingPop"`
}

type desktopStartChip struct {
	ID, Title, Prompt, CWD string
	UseWorktree            bool
}

type chipSession struct {
	CWD, Title, PermissionMode, Model, Effort string
	Chips                                     []desktopStartChip
	SpawnedFrom                               *spawnedTask
}

func (s *chipSession) hasChip(task string) bool {
	return s != nil && slices.ContainsFunc(s.Chips, func(c desktopStartChip) bool { return c.ID == task })
}

func (s *chipSession) matches(key chipKey) bool {
	return s != nil && s.SpawnedFrom != nil && s.SpawnedFrom.chipKey == key
}

type chipAttempt struct {
	args   startArgs
	id     string
	result *chipResult
}

type chipResult struct {
	OK        bool   `json:"ok"`
	ID        string `json:"startedSessionId"`
	Title     string `json:"title"`
	Titled    bool   `json:"titled"`
	Cleared   bool   `json:"chipCleared"`
	Linked    bool   `json:"linked"`
	CWD       string `json:"cwd"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	Owner     string `json:"owner"`
	TaskID    string `json:"taskId"`
	Transport string `json:"transport"`
}

func (a *StartAPI) startChip(w http.ResponseWriter, r *http.Request) {
	var key chipKey
	if !readSendBody(w, r, &key) {
		return
	}
	if strings.TrimSpace(key.SessionID) == "" || strings.TrimSpace(key.TaskID) == "" {
		apiError(w, 400, "BAD_ARGS")
		return
	}
	if _, busy := a.activeChips.LoadOrStore(key, struct{}{}); busy {
		startError(w, errStartBusy)
		return
	}
	defer a.activeChips.Delete(key)

	ctx := r.Context()
	var attempt *chipAttempt
	if pending, ok := a.chips.Load(key); ok {
		attempt = pending.(*chipAttempt)
		if attempt.result != nil {
			// A confirmed creation remains authoritative if cleanup failed.
			a.replyToRepeatedChip(w, ctx, key, attempt.result)
			return
		}
	} else {
		child, err := a.findChipChild(ctx, key)
		if err != nil {
			startError(w, err)
			return
		}
		if child != "" {
			attempt = a.recoverChip(w, ctx, key, child)
		} else {
			attempt = a.dispatchChip(w, ctx, key)
		}
		if attempt == nil {
			return
		}
		a.chips.Store(key, attempt)
	}

	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancel()
	if attempt.id == "" {
		attempt.id, _ = a.findChipChild(finish, key)
		if attempt.id != "" && attempt.args.SpawnedFrom.Title == "" {
			if child, _ := a.readChip(finish, attempt.id); child.matches(key) {
				attempt.args = recoveredChipArgs(key, child)
			}
		}
		if attempt.id == "" {
			startError(w, errStartUncertain)
			return
		}
	}
	result := a.finishChip(finish, attempt)
	if result.Cleared {
		a.chips.Delete(key)
	} else {
		attempt.result = &result
	}
	_, _ = a.sessions.List(finish, true)
	writeDiscoveryJSON(w, 200, result)
}

func (a *StartAPI) dispatchChip(w http.ResponseWriter, ctx context.Context, key chipKey) *chipAttempt {
	var reply struct {
		startReply
		Code     string
		Metadata startArgs
	}
	if err := a.writer.Write(ctx, "start_chip", &reply, key); err != nil {
		var missing *desktop.InterfaceUnavailable
		if errors.Is(err, cdp.ErrUnavailable) || errors.As(err, &missing) {
			startError(w, err)
			return nil
		}
		// A lost reply may still have created the child. Keep the key to recover it.
		return &chipAttempt{args: startArgs{SpawnedFrom: &spawnedTask{chipKey: key}}}
	}
	switch {
	case reply.Missing != "":
		startError(w, &desktop.InterfaceUnavailable{Name: reply.Missing})
	case reply.Code == "NO_CHIP":
		apiError(w, 410, reply.Code)
	case reply.Code != "":
		apiError(w, 409, reply.Code)
	case reply.Refused:
		apiError(w, 409, "START_FAILED")
	default:
		if reply.Metadata.SpawnedFrom == nil {
			reply.Metadata.SpawnedFrom = &spawnedTask{chipKey: key}
		}
		return &chipAttempt{args: reply.Metadata, id: reply.SessionID}
	}
	return nil
}

func (a *StartAPI) recoverChip(w http.ResponseWriter, ctx context.Context, key chipKey, id string) *chipAttempt {
	parent, err := a.readChip(ctx, key.SessionID)
	if err != nil {
		discoveryDesktopError(w, err)
		return nil
	}
	if !parent.hasChip(key.TaskID) {
		apiError(w, 410, "NO_CHIP")
		return nil
	}
	child, err := a.readChip(ctx, id)
	if err != nil || !child.matches(key) {
		startError(w, errStartUncertain)
		return nil
	}
	args := recoveredChipArgs(key, child)
	if args.Model == "" {
		args.Model = parent.Model
	}
	if args.Effort == "" {
		args.Effort = parent.Effort
	}
	for _, chip := range parent.Chips {
		if chip.ID == key.TaskID {
			args.CWD = firstText(args.CWD, chip.CWD, parent.CWD)
			args.SpawnedFrom.Title = firstText(chip.Title, args.SpawnedFrom.Title)
			break
		}
	}
	return &chipAttempt{args: args, id: id}
}

func recoveredChipArgs(key chipKey, child *chipSession) startArgs {
	title := firstText(child.SpawnedFrom.Title, child.Title)
	return startArgs{CWD: child.CWD, Model: child.Model, Effort: child.Effort, SpawnedFrom: &spawnedTask{chipKey: key, Title: title}}
}

func (a *StartAPI) readChip(ctx context.Context, id string) (*chipSession, error) {
	var result *chipSession
	err := a.reader.Read(ctx, "getSession", "read_start_chip", &result, id)
	return result, err
}

func (a *StartAPI) findChipChild(ctx context.Context, key chipKey) (string, error) {
	rows, err := a.sessions.List(ctx, true)
	if err != nil {
		return "", err
	}
	// The local index supplies candidate IDs. Claude must confirm both parts
	// of the link before any of those sessions can be used for recovery.
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.ID != key.SessionID {
			ids = append(ids, row.ID)
		}
	}
	var id *string
	if err := a.reader.Read(ctx, "getSession", "read_start_chip", &id, ids, key); err != nil {
		return "", err
	}
	if id == nil {
		return "", errStartUncertain
	}
	return *id, nil
}

func (a *StartAPI) replyToRepeatedChip(w http.ResponseWriter, ctx context.Context, key chipKey, result *chipResult) {
	parent, err := a.readChip(ctx, key.SessionID)
	if err == nil && parent != nil && !parent.hasChip(key.TaskID) {
		a.chips.Delete(key)
		apiError(w, 410, "NO_CHIP")
		return
	}
	writeDiscoveryJSON(w, 200, result)
}

func (a *StartAPI) finishChip(ctx context.Context, attempt *chipAttempt) chipResult {
	args, id := attempt.args, attempt.id
	key := args.SpawnedFrom.chipKey
	title := args.SpawnedFrom.Title
	result := chipResult{OK: true, ID: id, Title: title, CWD: args.CWD, Model: args.Model,
		Effort: args.Effort, Owner: key.SessionID, TaskID: key.TaskID, Transport: "background"}

	titleRequested := title != "" && a.writer.Write(ctx, "title_started_chip", nil, id, title) == nil
	for i := range chipReadbackLimit {
		parent, _ := a.readChip(ctx, key.SessionID)
		child, _ := a.readChip(ctx, id)
		if parent != nil {
			result.Cleared = !parent.hasChip(key.TaskID)
		}
		if child != nil {
			result.Title = firstText(child.Title, title)
			result.Titled = child.Title == title
			result.Linked = child.matches(key)
		}
		if result.Cleared && result.Linked && (result.Titled || !titleRequested) {
			break
		}
		// Give Claude time to handle pendingPop first, with one poll left
		// to verify the fallback if the chip still needs clearing.
		if i == chipReadbackLimit-2 && parent.hasChip(key.TaskID) {
			_ = a.writer.Write(ctx, "pop_started_chip", nil, key.SessionID, key.TaskID, true)
			_ = a.writer.Write(ctx, "notify_started_chip", nil, key.SessionID, key.TaskID, "local", id, title)
		}
		if i < chipReadbackLimit-1 && !waitForStartPoll(ctx) {
			break
		}
	}
	return result
}

func startError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errStartBusy):
		apiError(w, 409, errStartBusy.Error())
	case errors.Is(err, errStartRefused):
		apiError(w, 400, errStartRefused.Error())
	case errors.Is(err, errStartTrust):
		apiError(w, 409, errStartTrust.Error())
	case errors.Is(err, errScratchUnavailable):
		apiError(w, 503, err.Error())
	case errors.Is(err, errScratchPolicy), errors.Is(err, errScratchSettings):
		apiError(w, 409, err.Error())
	case errors.Is(err, errScratchFailed):
		apiError(w, 502, err.Error())
	case errors.Is(err, errStartUncertain):
		writeDiscoveryJSON(w, 504, map[string]any{
			"ok": false, "error": errStartUncertain.Error(),
			"message": "Claude may have started the task. Check the session list before starting again.",
		})
	default:
		discoveryDesktopError(w, err)
	}
}
