package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
	"ccdr/internal/store"
)

const (
	jobCacheTTL       = 15 * time.Second
	jobMaxAge         = 12 * time.Hour
	jobScanBudget     = 1500 * time.Millisecond
	desktopReadBudget = 4 * time.Second
)

type ReadAPI struct {
	ctx        context.Context
	cfg        *config.Config
	runtime    *config.Runtime // settings that change while ccdr runs; nil means cfg as loaded
	version    string          // the ccdr binary version, shown in the client's settings
	claude     func(context.Context) (string, error)
	sessions   *sessions.Store
	reader     *desktop.Reader
	snapshots  *desktop.Snapshots
	devices    *auth.Devices
	streams    streamHub
	logLimit   deviceBuckets
	system     platform.Platform
	build      func() string
	logger     *log.Logger
	modelCache *ModelsCache
	host       string

	pushPublicKey string

	seenMu    sync.RWMutex
	seenPath  string
	seenTurns map[string]seenTurn

	jobsMu sync.Mutex
	jobs   map[string]cachedJobs

	idleMu    sync.Mutex
	idleUntil time.Time
	idle      bool

	pendingMu sync.Mutex
	pending   *pendingRead

	defaultsMu sync.Mutex
	defaultsAt time.Time
	defaults   *startDefaults

	tierMu    sync.Mutex
	tierEdits map[string]tierProjection

	// compactTookBack is when CCDR took a queued /compact back, by session (see compacting).
	tookBackMu      sync.Mutex
	compactTookBack map[string]int64
}

type seenTurn struct {
	Mark string `json:"mark"`
	At   int64  `json:"at"`
}

type cachedJobs struct {
	at    time.Time
	stamp sessions.Stamp
	tasks []sessions.BackgroundTask
}

type SlimSession struct {
	Parent         *sessions.SessionParent `json:"parent"`
	ParentTitle    string                  `json:"parentTitle,omitempty"`
	SideChat       bool                    `json:"sideChat"`
	ID             string                  `json:"id"`
	Title          string                  `json:"title"`
	CWD            *string                 `json:"cwd"`
	Folder         *string                 `json:"folder"`
	Project        *string                 `json:"project"`
	ProjectName    *string                 `json:"projectName"`
	Scratch        bool                    `json:"scratch,omitempty"`
	Model          *string                 `json:"model"`
	Effort         *string                 `json:"effort"`
	Dot            *string                 `json:"dot"`
	Group          *string                 `json:"group"`
	Suggestion     *string                 `json:"suggestion"`
	Running        bool                    `json:"running"`
	ProcessCrashed bool                    `json:"processCrashed,omitempty"`
	Awaiting       bool                    `json:"awaiting"`
	Unread         bool                    `json:"unread"`
	Active         bool                    `json:"active"`
	Live           bool                    `json:"live"`
	Archived       bool                    `json:"archived"`
	At             int64                   `json:"at"`
	CreatedAt      int64                   `json:"createdAt,omitempty"`
	Turns          int                     `json:"turns"`
	Stalled        bool                    `json:"stalled"`
	QuietFor       int64                   `json:"quietFor"`
	BgJobs         int                     `json:"bgJobs,omitempty"`
	BgWhat         *string                 `json:"bgWhat,omitempty"`
	PermissionMode *string                 `json:"permissionMode,omitempty"`
}

// SetVersion is the ccdr version the client shows under Settings › About.
func (a *ReadAPI) SetVersion(version string) { a.version = version }

// SetClaudeVersion reports the version of Claude Desktop or Claude Code that ccdr drives, for Settings › About.
func (a *ReadAPI) SetClaudeVersion(read func(context.Context) (string, error)) { a.claude = read }

// about is asked only while Settings › About is open, since finding the Claude version can start a process.
func (a *ReadAPI) about(w http.ResponseWriter, r *http.Request) {
	var version string
	if a.claude != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if v, err := a.claude(ctx); err == nil {
			version = v
		}
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK     bool   `json:"ok"`
		Claude string `json:"claude,omitempty"`
	}{true, version})
}

// SetRuntime makes the phone read live settings saved from the admin page.
func (a *ReadAPI) SetRuntime(runtime *config.Runtime) { a.runtime = runtime }

func (a *ReadAPI) idleGateSeconds() int {
	if a.runtime != nil {
		return a.runtime.IdleGateSeconds()
	}
	return a.cfg.IdleGateSeconds
}

func (a *ReadAPI) newSession() config.NewSessionDefaults {
	if a.runtime != nil {
		return a.runtime.NewSession()
	}
	return a.cfg.NewSession
}

func NewReadAPI(ctx context.Context, cfg *config.Config, sessions *sessions.Store, reader *desktop.Reader, snapshots *desktop.Snapshots, system platform.Platform, devices *auth.Devices, build func() string, logger *log.Logger) *ReadAPI {
	modelFile := "models.json"
	if cfg.Backend == config.BackendCLI {
		modelFile = "cli-models.json"
	}
	api := &ReadAPI{
		ctx: ctx, cfg: cfg, sessions: sessions, reader: reader, snapshots: snapshots, system: system, devices: devices,
		build: build, logger: logger, modelCache: newModelsCache(cfg.Home, modelFile), host: platform.Hostname(),
		seenPath: filepath.Join(cfg.Home, "state", "dot-seen.json"), jobs: make(map[string]cachedJobs),
	}
	if cfg.Backend != config.BackendCLI {
		api.modelCache.labels = api.modelLabels
	}
	if err := store.ReadJSON(api.seenPath, &api.seenTurns); err != nil && !errors.Is(err, os.ErrNotExist) {
		api.logger.Printf("read seen turns: %v", err)
		api.seenTurns = nil
	}
	return api
}

func (a *ReadAPI) readRoutes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/bootstrap":     a.bootstrap,
		"GET /api/about":         a.about,
		"GET /api/ext/sessions":  a.sessionPage,
		"GET /api/session/{id}":  a.sessionDetail,
		"GET /api/ext/live":      a.live,
		"GET /api/ext/extras":    a.extras,
		"GET /api/ext/sidechats": a.sideChats,
		"GET /api/seen":          a.seen,
		"POST /api/clientlog":    a.clientLog,
		"GET /api/stream":        a.stream,
	}
}

// ModelsCache is shared with the discovery API.
func (a *ReadAPI) ModelsCache() *ModelsCache { return a.modelCache }

// SetPushPublicKey configures bootstrap before the phone listener starts.
func (a *ReadAPI) SetPushPublicKey(key string) { a.pushPublicKey = key }

func (a *ReadAPI) models() Models { return a.modelCache.Read() }

func (a *ReadAPI) snapshot() *desktop.Snapshot {
	if a.snapshots == nil {
		return nil
	}
	return a.snapshots.Load()
}

func (a *ReadAPI) status(ctx context.Context) (bool, desktop.DesktopState) {
	if a.reader == nil {
		return false, desktop.DesktopState{State: "link-off", At: time.Now().UTC().Format(time.RFC3339Nano)}
	}
	return a.reader.Status(context.WithoutCancel(ctx))
}

func (a *ReadAPI) sessionView(ctx context.Context) ([]SlimSession, error) {
	return a.viewAt(ctx, a.snapshot())
}

func (a *ReadAPI) viewAt(ctx context.Context, snap *desktop.Snapshot) ([]SlimSession, error) {
	records, err := a.sessions.List(ctx, false)
	if err != nil {
		return nil, err
	}
	dots := make(map[string]*desktop.SnapshotRow)
	if snap != nil {
		for i := range snap.Sessions {
			dots[snap.Sessions[i].SessionID] = &snap.Sessions[i]
		}
	}
	active := ""
	if snap != nil && snap.Active != nil {
		active = *snap.Active
	}
	now := time.Now()
	titles := make(map[string]string, len(records))
	for _, session := range records {
		titles[session.ID] = a.sessionTitle(session)
	}
	rows := make([]SlimSession, 0, len(records))
	for _, session := range records {
		// A side chat nobody has written in yet is not listed.
		if session.SideChat && !a.sessions.SideChatHasMessages(session) {
			continue
		}
		row := a.decorateSession(session, dots[session.ID], active, now)
		row.ParentTitle = titles[session.Parent.ID]
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b SlimSession) int {
		if order := cmp.Compare(attentionRank(a), attentionRank(b)); order != 0 {
			return order
		}
		if order := cmp.Compare(b.At, a.At); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return rows, nil
}

func attentionRank(row SlimSession) int {
	if row.Running {
		return 0
	}
	if row.Awaiting {
		return 1
	}
	return 2
}

func (a *ReadAPI) sessionRow(ctx context.Context, s sessions.Session, snap *desktop.Snapshot) SlimSession {
	var dot *desktop.SnapshotRow
	active := ""
	if snap != nil {
		if snap.Active != nil {
			active = *snap.Active
		}
		for i := range snap.Sessions {
			if snap.Sessions[i].SessionID == s.ID {
				dot = &snap.Sessions[i]
			}
		}
	}
	row := a.decorateSession(s, dot, active, time.Now())
	if row.Parent != nil {
		if parent, found, _ := a.sessions.Get(ctx, row.Parent.ID); found {
			row.ParentTitle = a.sessionTitle(parent)
		}
	}
	return row
}

// displayTitle is the name a session shows. Claude records a side chat with a "btw:" prefix; lists and pages
// show its own name alone.
func displayTitle(s sessions.Session) string {
	if !s.SideChat {
		return s.Title
	}
	title := strings.TrimSpace(s.Title)
	const prefix = "btw:"
	if len(title) < len(prefix) || !strings.EqualFold(title[:len(prefix)], prefix) {
		return s.Title
	}
	if name := strings.TrimSpace(title[len(prefix):]); name != "" {
		return name
	}
	return s.Title
}

const (
	untitledTitle      = "(untitled)"
	sideChatTitleLimit = 30
)

// sessionTitle is the name a session shows in lists and pages. Claude names a side chat only sometimes, so one
// still without a name takes the person's first prompt instead of a placeholder.
func (a *ReadAPI) sessionTitle(s sessions.Session) string {
	title := displayTitle(s)
	if !s.SideChat || title != "" && title != untitledTitle || a.sessions == nil {
		return title
	}
	if prompt := a.sessions.FirstPrompt(s); prompt != "" {
		return sideChatTitle(prompt)
	}
	return title
}

// sideChatTitle makes a one-line title of a side chat's first prompt, dropping the quoted lines a side chat
// opened from a selection starts with.
func sideChatTitle(prompt string) string {
	text := promptTitleText(prompt)
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > sideChatTitleLimit {
		return strings.TrimSpace(string(runes[:sideChatTitleLimit])) + "…"
	}
	return string(runes)
}

func promptTitleText(prompt string) string {
	lines := strings.Split(strings.TrimSpace(prompt), "\n")
	quoted := 0
	for quoted < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[quoted]), ">") {
		quoted++
	}
	if rest := strings.TrimSpace(strings.Join(lines[quoted:], "\n")); rest != "" {
		return rest
	}
	if quoted > 0 {
		words := make([]string, quoted)
		for i, line := range lines[:quoted] {
			words[i] = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), ">"))
		}
		return strings.Join(words, " ")
	}
	return strings.TrimSpace(prompt)
}

func (a *ReadAPI) decorateSession(s sessions.Session, dot *desktop.SnapshotRow, active string, now time.Time) SlimSession {
	row := SlimSession{
		ID: s.ID, Title: a.sessionTitle(s), CWD: optionalText(s.CWD), Model: optionalText(s.Model),
		Project: optionalText(s.Project), ProjectName: optionalText(s.ProjectName), Scratch: s.Scratch,
		Effort: optionalText(effortLabel(s.Effort)), Suggestion: optionalText(s.Suggestion),
		Archived: s.Archived, At: s.LastActivityAt, CreatedAt: s.CreatedAt, Turns: s.Turns, Active: active == s.ID,
		PermissionMode: optionalText(s.PermissionMode), SideChat: s.SideChat,
	}
	if s.Parent.ID != "" {
		row.Parent = &s.Parent
	}
	a.applyTierProjection(&row, now)
	if s.CWD != "" {
		row.Folder = optionalText(filepath.Base(s.CWD))
	}
	if dot != nil {
		row.Live, row.Running, row.Awaiting, row.Unread = true, dot.Running, dot.Awaiting, dot.Unread
		row.ProcessCrashed = dot.ProcessCrashed
		row.Group, row.Dot = optionalText(dot.Group), dot.StatusDot
		if row.Dot == nil || *row.Dot == "" {
			switch {
			case row.Running:
				row.Dot = optionalText("Running")
			case row.Awaiting:
				row.Dot = optionalText("Awaiting input")
			default:
				row.Dot = nil
			}
		}
		if !row.Running && (row.Awaiting || row.Unread) && a.turnSeen(s) {
			row.Dot, row.Awaiting, row.Unread = nil, false, false
		}
	}
	if row.Running {
		if stamp, found := a.sessions.Stamp(s); found {
			row.At = max(row.At, stamp.Modified.UnixMilli())
		}
		if row.At != 0 {
			row.QuietFor = max(0, now.UnixMilli()-row.At)
			row.Stalled = row.QuietFor > (10 * time.Minute).Milliseconds()
		}
	} else if jobs, fresh := a.recentCachedJobs(s, now); fresh && len(jobs) > 0 {
		row.BgJobs = len(jobs)
		last := jobs[len(jobs)-1]
		name := last.Description
		if name == "" {
			name = last.Name
		}
		row.BgWhat = &name
	}
	return row
}

type projectedValue struct {
	value string
	until time.Time
}

type tierProjection struct {
	model, effort, mode projectedValue
}

func (a *ReadAPI) projectTier(id, field, value string) {
	a.tierMu.Lock()
	defer a.tierMu.Unlock()
	if a.tierEdits == nil {
		a.tierEdits = make(map[string]tierProjection)
	}
	edit := a.tierEdits[id]
	valueUntil := projectedValue{value, time.Now().Add(10 * time.Minute)}
	switch field {
	case "model":
		edit.model = valueUntil
	case "effort":
		edit.effort = valueUntil
	case "mode":
		edit.mode = valueUntil
	}
	a.tierEdits[id] = edit
}

func (a *ReadAPI) applyTierProjection(row *SlimSession, now time.Time) {
	a.tierMu.Lock()
	defer a.tierMu.Unlock()
	edit, exists := a.tierEdits[row.ID]
	if !exists {
		return
	}
	apply := func(field **string, edit *projectedValue) {
		if !edit.until.After(now) || (*field != nil && **field == edit.value) {
			*edit = projectedValue{}
			return
		}
		*field = &edit.value
	}
	apply(&row.Model, &edit.model)
	apply(&row.Effort, &edit.effort)
	apply(&row.PermissionMode, &edit.mode)
	if edit == (tierProjection{}) {
		delete(a.tierEdits, row.ID)
	} else {
		a.tierEdits[row.ID] = edit
	}
}

func (a *ReadAPI) FolderStatus(ctx context.Context) map[string]FolderSessionStatus {
	rows, _ := a.sessionView(ctx)
	out := make(map[string]FolderSessionStatus, len(rows))
	for _, row := range rows {
		out[row.ID] = FolderSessionStatus{LastActivityAt: row.At, Running: row.Running, Awaiting: row.Awaiting}
	}
	return out
}

// Run keeps the store index and recent background job summaries warm.
func (a *ReadAPI) Run() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for a.ctx.Err() == nil {
		a.refreshJobs(a.ctx)
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *ReadAPI) refreshJobs(ctx context.Context) {
	list, err := a.sessions.List(ctx, false)
	if err != nil {
		return
	}
	running := map[string]bool{}
	if snap := a.snapshot(); snap != nil {
		for _, row := range snap.Sessions {
			running[row.SessionID] = row.Running
		}
	}
	now := time.Now()
	eligible := 0
	for _, row := range list {
		if row.Archived || running[row.ID] || now.Sub(time.UnixMilli(row.LastActivityAt)) >= jobMaxAge {
			continue
		}
		if eligible == 40 || ctx.Err() != nil {
			return
		}
		eligible++
		if _, fresh := a.recentCachedJobs(row, now); !fresh {
			a.scanJobs(ctx, row)
		}
	}
}

func (a *ReadAPI) recentCachedJobs(s sessions.Session, now time.Time) ([]sessions.BackgroundTask, bool) {
	a.jobsMu.Lock()
	entry, ok := a.jobs[s.ID]
	a.jobsMu.Unlock()
	if !ok || now.Sub(entry.at) >= jobCacheTTL {
		return nil, false
	}
	stamp, _ := a.sessions.Stamp(s)
	if stamp != entry.stamp {
		return nil, false
	}
	return entry.tasks, true
}

func (a *ReadAPI) scanJobs(ctx context.Context, row sessions.Session) []sessions.BackgroundTask {
	stamp, exists := a.sessions.Stamp(row)
	jobs := []sessions.BackgroundTask{}
	if exists {
		scan, cancel := context.WithTimeout(ctx, jobScanBudget)
		jobs = a.sessions.RecentJobs(scan, row)
		if scan.Err() != nil {
			cancel()
			// A timeout can leave a partial scan. Keep any complete result for the
			// same version, and let the incremental scanner resume next time.
			a.jobsMu.Lock()
			prior := a.jobs[row.ID]
			a.jobsMu.Unlock()
			if prior.stamp == stamp && prior.tasks != nil {
				return prior.tasks
			}
			return []sessions.BackgroundTask{}
		}
		cancel()
	}
	if current, _ := a.sessions.Stamp(row); current == stamp {
		now := time.Now()
		a.jobsMu.Lock()
		for id, entry := range a.jobs {
			if now.Sub(entry.at) >= jobCacheTTL {
				delete(a.jobs, id)
			}
		}
		a.jobs[row.ID] = cachedJobs{at: now, stamp: stamp, tasks: jobs}
		a.jobsMu.Unlock()
	}
	return jobs
}

func (a *ReadAPI) sessionPage(w http.ResponseWriter, r *http.Request) {
	snap := a.snapshot()
	rows, err := a.viewAt(r.Context(), snap)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	q := r.URL.Query()
	folder, search, archived := q.Get("folder"), strings.ToLower(q.Get("q")), q.Get("archived") == "1"
	rows = slices.DeleteFunc(rows, func(row SlimSession) bool {
		cwd := ""
		if row.CWD != nil {
			cwd = *row.CWD
		}
		return row.Archived != archived || (folder != "" && folder != cwd && (row.Project == nil || folder != *row.Project)) ||
			(search != "" && !strings.Contains(strings.ToLower(row.Title), search) && !strings.Contains(strings.ToLower(cwd), search))
	})
	offset := min(readNumber(q.Get("offset"), 0), len(rows))
	limit := clampReadLimit(q.Get("limit"), 50, 100)
	if q.Get("all") == "1" {
		limit = len(rows) - offset
	}
	end := min(offset+limit, len(rows))
	var next *int
	if end < len(rows) {
		next = &end
	}
	var blocker *desktop.Blocker
	if snap != nil {
		blocker = snap.Blocker
	}
	cdp, state := a.status(r.Context())
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK         bool                 `json:"ok"`
		Total      int                  `json:"total"`
		NextOffset *int                 `json:"nextOffset"`
		Sessions   []SlimSession        `json:"sessions"`
		Blocker    *desktop.Blocker     `json:"blocker"`
		Desktop    desktop.DesktopState `json:"desktop"`
		CDP        bool                 `json:"cdp"`
		Build      string               `json:"build"`
	}{true, len(rows), next, rows[offset:end], blocker, state, cdp, a.build()})
}

func (a *ReadAPI) getSession(w http.ResponseWriter, ctx context.Context, id, missing string) (sessions.Session, bool) {
	row, found, err := a.sessions.Get(ctx, id)
	switch {
	case err != nil:
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
	case !found:
		apiError(w, http.StatusNotFound, missing)
	}
	return row, err == nil && found
}

func (a *ReadAPI) sessionDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	row, found := a.getSession(w, ctx, r.PathValue("id"), "no such session")
	if !found {
		return
	}
	q := r.URL.Query()
	var before *int64
	if q.Has("before") {
		if value, err := strconv.ParseInt(q.Get("before"), 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
			before = &value
		}
	}
	running, chips := []sessions.BackgroundTask{}, []sessions.PendingChip{}
	var question *sessions.PendingQuestion
	// The conversation already gets tasks, questions and chips via the live
	// and extras endpoints. Don't make the first page wait for a full job scan
	// or a Desktop bridge round trip. Keep the full response for other clients.
	if !q.Has("before") && q.Get("view") != "messages" {
		cached, fresh := a.recentCachedJobs(row, time.Now())
		if fresh {
			running = cached
		} else {
			running = a.scanJobs(ctx, row)
		}
		asks := a.pendingAsks(ctx, []string{row.ID})
		if direct := asks[row.ID]; direct != nil {
			question = directQuestion(direct)
		} else {
			question = a.sessions.PendingQuestion(row)
		}
		all, _ := a.sessions.List(ctx, false)
		chips = a.sessions.PendingChips(row, all)
	}
	transcript := a.sessions.TranscriptContext(ctx, row, clampReadLimit(q.Get("limit"), 60, 200), before)
	meta := a.sessionRow(ctx, row, a.snapshot())
	transcript.Compacting = a.compacting(row.ID, transcript.Compacting, meta.Running, time.Now())
	type detailTranscript struct {
		sessions.Transcript
		PendingQuestion *sessions.PendingQuestion `json:"pendingQuestion"`
		Chips           []sessions.PendingChip    `json:"chips"`
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK         bool                      `json:"ok"`
		Meta       SlimSession               `json:"meta"`
		Running    []sessions.BackgroundTask `json:"running"`
		Transcript detailTranscript          `json:"transcript"`
	}{true, meta, running, detailTranscript{transcript, question, chips}})
}

func (a *ReadAPI) turnSeen(row sessions.Session) bool {
	a.seenMu.RLock()
	defer a.seenMu.RUnlock()
	seen, ok := a.seenTurns[row.ID]
	return ok && row.TurnMark != "" && seen.Mark == row.TurnMark
}

func (a *ReadAPI) seen(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		apiError(w, http.StatusBadRequest, "id required")
		return
	}
	row, found := a.getSession(w, r.Context(), id, "NO_SUCH_SESSION")
	if !found {
		return
	}
	if row.TurnMark != "" {
		if err := a.recordSeen(row); err != nil {
			a.logger.Printf("write seen turns: %v", err)
			apiError(w, http.StatusInternalServerError, "SEEN_UNAVAILABLE")
			return
		}
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK       bool    `json:"ok"`
		TurnMark *string `json:"turnMark"`
	}{row.TurnMark != "", optionalText(row.TurnMark)})
}

func (a *ReadAPI) recordSeen(row sessions.Session) error {
	a.seenMu.Lock()
	defer a.seenMu.Unlock()
	if a.seenTurns[row.ID].Mark == row.TurnMark {
		return nil
	}
	now := time.Now()
	cutoff := now.Add(-14 * 24 * time.Hour).UnixMilli()
	next := make(map[string]seenTurn, len(a.seenTurns)+1)
	for id, seen := range a.seenTurns {
		if seen.At >= cutoff {
			next[id] = seen
		}
	}
	next[row.ID] = seenTurn{row.TurnMark, now.UnixMilli()}
	if err := os.MkdirAll(filepath.Dir(a.seenPath), 0o700); err != nil {
		return err
	}
	if err := store.WriteJSON(a.seenPath, next); err != nil {
		return err
	}
	a.seenTurns = next
	return nil
}

type startDefaults struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

func (a *ReadAPI) startOptions(ctx context.Context) *startDefaults {
	a.defaultsMu.Lock()
	defer a.defaultsMu.Unlock()
	if a.reader != nil && time.Since(a.defaultsAt) >= time.Minute && ctx.Err() == nil {
		var defaults *startDefaults
		err := a.readDesktop(ctx, "LocalSessions", "read_start_defaults", &defaults)
		a.defaultsAt = time.Now()
		if err == nil && defaults != nil {
			if defaults.Effort == "" {
				defaults.Effort = "medium"
			}
			a.defaults = defaults
		}
	}
	var options startDefaults
	if a.defaults != nil {
		options = *a.defaults
	}
	saved := a.newSession()
	// A saved default that Claude no longer offers is dropped, so the phone follows Claude instead of failing.
	if saved.Model != "" && catalogModel(saved.Model, a.models()) != "" {
		options.Model = saved.Model
	}
	if saved.Effort != "" {
		options.Effort = saved.Effort
	}
	options.Effort = effortLabel(options.Effort)
	if options == (startDefaults{}) {
		return nil
	}
	return &options
}

func (a *ReadAPI) bootstrap(w http.ResponseWriter, r *http.Request) {
	cdp, state := a.status(r.Context())
	build := a.build()
	if client := r.URL.Query().Get("build"); client != "" && client != build && a.allowPhoneLog(r) {
		a.logger.Printf("phone build %q differs from served build %q", prefixText(client, 80), build)
	}
	models := a.models()
	backend := config.BackendDesktop
	if a.cfg != nil && a.cfg.Backend != "" {
		backend = a.cfg.Backend
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK            bool                 `json:"ok"`
		Host          string               `json:"host"`
		Backend       string               `json:"backend"`
		Build         string               `json:"build"`
		CDP           bool                 `json:"cdp"`
		Desktop       desktop.DesktopState `json:"desktop"`
		Models        []string             `json:"models"`
		MoreModels    []string             `json:"moreModels"`
		StartDefaults *startDefaults       `json:"startDefaults"`
		VAPID         string               `json:"vapid,omitempty"`
		Version       string               `json:"version,omitempty"`
	}{true, a.host, backend, build, cdp, state, models.Models, models.More, a.startOptions(r.Context()), a.pushPublicKey, a.version})
}

func (a *ReadAPI) clientLog(w http.ResponseWriter, r *http.Request) {
	if a.allowPhoneLog(r) {
		var body struct {
			Msg string
			UA  string
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
		if err != nil || json.Unmarshal(raw, &body) != nil {
			body.Msg, body.UA = "", ""
		}
		ua := strings.NewReplacer("\n", " ", "\r", " ").Replace(prefixText(body.UA, 80))
		a.logger.Printf("phone: %s [%s]", prefixText(singleLine(body.Msg), 400), ua)
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{true})
}

func (a *ReadAPI) readDesktop(ctx context.Context, capability, script string, out any, args ...any) error {
	if a.reader == nil {
		return errors.New("desktop reader unavailable")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), desktopReadBudget)
	defer cancel()
	err := a.reader.ReadJSON(ctx, capability, script, out, args...)
	if err != nil {
		a.logger.Printf("read Desktop %s: %v", script, err)
	}
	return err
}

func effortLabel(effort string) string {
	if effort == "xhigh" {
		return "extra"
	}
	return effort
}

func optionalText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func prefixText(s string, limit int) string {
	for i, char := range s {
		limit--
		if char > 0xffff {
			limit--
		}
		if limit < 0 {
			return s[:i]
		}
	}
	return s
}

func singleLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, jsSpace), " ")
}

func readNumber(s string, fallback int) int {
	if s == "" || strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return fallback
	}
	value, _ := strconv.ParseUint(s, 10, strconv.IntSize-1)
	return int(value)
}

func clampReadLimit(s string, fallback, limit int) int {
	return min(max(readNumber(s, fallback), 1), limit)
}
