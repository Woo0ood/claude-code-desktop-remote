package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/store"
)

const snapshotInterval = 30 * time.Second

type Snapshot struct {
	At       string          `json:"at"`
	Sessions []SnapshotRow   `json:"sessions"`
	Groups   []SnapshotGroup `json:"groups"`
	Active   *string         `json:"active"`
	Blocker  *Blocker        `json:"blocker"`
}

type SnapshotRow struct {
	SessionID      string  `json:"sessionId"`
	Title          string  `json:"title"`
	Group          string  `json:"group,omitempty"`
	Running        bool    `json:"running"`
	ProcessCrashed bool    `json:"processCrashed,omitempty"`
	Awaiting       bool    `json:"awaiting"`
	Unread         bool    `json:"unread,omitempty"`
	StatusDot      *string `json:"statusDot"`
	IsArchived     bool    `json:"isArchived,omitempty"`
	CWD            string  `json:"cwd,omitempty"`
	State          string  `json:"state,omitempty"`
	// Summary is what Claude Code wrote when the session's last turn ended (nil before one, or from an
	// older Claude). Claude Desktop builds its own notices from it.
	Summary *TurnSummary `json:"summary,omitempty"`
}

// TurnSummary is Claude Code's post-turn summary: a category (completed, blocked, need_input, failed, ...),
// a one-line status, what it needs from the user, and the message it summarizes.
type TurnSummary struct {
	Category string `json:"category"`
	Detail   string `json:"detail,omitempty"`
	Action   string `json:"action,omitempty"`
	Turn     string `json:"turn"`
	AsksUser bool   `json:"asksUser,omitempty"`
}

type SnapshotGroup struct {
	Group    string         `json:"group"`
	Sessions []SnapshotRow  `json:"sessions"`
	Counts   SnapshotCounts `json:"counts"`
}

type SnapshotCounts struct {
	Running  int `json:"running"`
	Awaiting int `json:"awaiting"`
	Idle     int `json:"idle"`
	Archived int `json:"archived"`
}

type Blocker struct {
	Text    string   `json:"text"`
	Buttons []string `json:"buttons"`
	Hash    string   `json:"hash,omitempty"`
}

// Snapshots serves the most recent valid snapshot from the configured source.
type Snapshots struct {
	path     string
	appDir   string
	reader   *Reader
	fileOnly bool

	refreshing chan struct{} // Serializes live refreshes, including attention history.
	attention  map[string]string

	mu       sync.Mutex
	current  *Snapshot
	fileInfo os.FileInfo
}

func NewSnapshots(dataDir, appDir string, reader *Reader, fileOnly bool) *Snapshots {
	return &Snapshots{
		path: filepath.Join(dataDir, "state", "desktop-snapshot.json"), appDir: appDir,
		reader: reader, fileOnly: fileOnly, refreshing: make(chan struct{}, 1),
	}
}

// Run refreshes periodically until ctx is canceled.
func (s *Snapshots) Run(ctx context.Context) {
	interval := snapshotInterval
	if s.reader != nil && s.reader.host != nil {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		_ = s.Refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Load returns an independent copy, or nil before the first valid snapshot.
func (s *Snapshots) Load() *Snapshot {
	return s.latest().clone()
}

// Published snapshots are immutable. Refresh can use the previous generation
// while callers copy it, without holding the lock during CDP or disk writes.
func (s *Snapshots) latest() *Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if (s.reader == nil || s.reader.host == nil) && (s.fileOnly || s.current == nil) {
		s.readFile()
	}
	return s.current
}

func (s *Snapshots) readFile() {
	info, err := os.Stat(s.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || sameSnapshotFile(info, s.fileInfo) {
		return
	}
	var snap Snapshot
	if err := store.ReadJSON(s.path, &snap); err != nil || snap.Sessions == nil {
		return
	}
	// The fixture writer may truncate or replace the file during the read.
	after, err := os.Stat(s.path)
	if err != nil || !sameSnapshotFile(info, after) {
		return
	}
	if snap.Groups == nil {
		snap.Groups = []SnapshotGroup{}
	}
	if snap.Blocker != nil && snap.Blocker.Buttons == nil {
		snap.Blocker.Buttons = []string{}
	}
	for i := range snap.Groups {
		if snap.Groups[i].Sessions == nil {
			snap.Groups[i].Sessions = []SnapshotRow{}
		}
	}
	s.current, s.fileInfo = &snap, after
}

func sameSnapshotFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

// Refresh publishes a complete generation after both the scrape and the write succeed.
func (s *Snapshots) Refresh(ctx context.Context) error {
	if s.fileOnly {
		s.latest()
		return nil
	}
	select {
	case s.refreshing <- struct{}{}:
		defer func() { <-s.refreshing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	previous := s.latest()
	sidebar, err := s.scrape(ctx)
	if err != nil {
		return err
	}

	groups := s.customGroups(sidebar)
	rows := make([]SnapshotRow, 0, len(sidebar.Sessions))
	attention := make(map[string]string, len(sidebar.Sessions))
	seen := make(map[string]bool, len(sidebar.Sessions))
	for _, row := range sidebar.Sessions {
		if row.ID == "" || seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		group := row.Group
		if groups != nil {
			group = cmp.Or(groups[row.ID], "(none)")
		}
		state := row.state()
		attention[row.ID] = state
		if last := s.attention[row.ID]; isAttention(state) && last != state {
			state = last
			if state == "" || isAttention(state) {
				state = "running"
			}
		}
		entry := SnapshotRow{
			SessionID: row.ID, Title: row.Title, Group: group, Running: row.Running, ProcessCrashed: row.ProcessCrashed,
			Awaiting: row.Awaiting, Unread: row.Unread, IsArchived: row.Archived, State: state, Summary: row.Summary,
		}
		if row.Status != "" {
			entry.StatusDot = new(row.Status)
		}
		rows = append(rows, entry)
	}
	if previous != nil {
		for _, row := range previous.Sessions {
			if !seen[row.SessionID] {
				rows = append(rows, row)
			}
		}
	}
	snap := &Snapshot{At: desktopTimestamp(time.Now()), Sessions: rows, Groups: groupRows(rows)}
	if blocker := sidebar.Blocker; blocker != nil {
		snap.Blocker = &blocker.Blocker
		if blocker.Identity != "" {
			snap.Blocker.Hash = DialogHash(blocker.Identity)
		}
	}
	if sidebar.Active != "" {
		snap.Active = new(sidebar.Active)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The managed host is the source of truth after each restart.
	if s.reader.host == nil {
		if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
			return err
		}
		if err := store.WriteJSON(s.path, snap); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.current = snap
	s.mu.Unlock()
	s.attention = attention
	return nil
}

type sidebarSnapshot struct {
	Sessions []sidebarRow
	Groups   []struct{ Key string }
	Active   string
	Blocker  *struct {
		Blocker
		Identity string
	}
}

type sidebarRow struct {
	ID, Title, Group, Status                     string
	Running, Awaiting, Unread, Archived, Errored bool
	ProcessCrashed                               bool
	Summary                                      *TurnSummary `json:"-"`
}

func (row sidebarRow) state() string {
	switch {
	case row.Archived:
		return "archived"
	case row.Awaiting:
		return "awaiting_input"
	case row.Unread:
		return "unread"
	case row.Running:
		return "running"
	case row.Errored:
		return "error"
	default:
		return "idle"
	}
}

func isAttention(state string) bool { return state == "unread" || state == "awaiting_input" }

func (s *Snapshots) scrape(ctx context.Context) (sidebarSnapshot, error) {
	var sidebar sidebarSnapshot
	if s.reader == nil {
		return sidebar, cdp.ErrUnavailable
	}
	var result string
	if err := s.reader.Read(ctx, "", "scrape_sidebar", &result); err != nil {
		return sidebar, err
	}
	if err := json.Unmarshal([]byte(result), &sidebar); err != nil {
		return sidebar, fmt.Errorf("decode sidebar snapshot: %w", err)
	}
	ids := make([]string, 0, len(sidebar.Sessions))
	for _, row := range sidebar.Sessions {
		if row.ID != "" {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) == 0 {
		return sidebar, nil
	}
	err := s.reader.Read(ctx, "getSession", "read_running_all", &result, ids)
	if errors.Is(err, cdp.ErrUnavailable) {
		return sidebar, err
	}
	// Missing session data leaves the individual sidebar flags intact.
	if err == nil {
		var sessions map[string]struct {
			Running bool
			Summary *TurnSummary
			Asks    bool
		}
		if json.Unmarshal([]byte(result), &sessions) == nil {
			for i, row := range sidebar.Sessions {
				if value, ok := sessions[row.ID]; ok {
					sidebar.Sessions[i].Running = value.Running
					sidebar.Sessions[i].Summary = value.Summary
					sidebar.Sessions[i].Awaiting = sidebar.Sessions[i].Awaiting || value.Asks
				}
			}
		}
	}
	return sidebar, nil
}

type groupScope struct {
	Assignments map[string]string `json:"assignments"`
	Groups      []struct{ ID, Name string }
}

// customGroups uses Desktop's configured assignments when the visible sidebar
// is grouped by a different view. A custom view already shows the live names.
func (s *Snapshots) customGroups(sidebar sidebarSnapshot) map[string]string {
	if s.reader != nil && s.reader.host != nil {
		return nil
	}
	for _, label := range sidebar.Groups {
		if strings.HasPrefix(label.Key, "label:custom-") {
			return nil
		}
	}
	var cfg struct {
		Preferences struct {
			EpitaxyPrefs struct {
				Scopes map[string]json.RawMessage `json:"dframe-group-scopes"`
			}
		}
	}
	if err := store.ReadJSON(filepath.Join(s.appDir, "claude_desktop_config.json"), &cfg); err != nil {
		return nil
	}
	scopes := make(map[string]groupScope)
	for key, raw := range cfg.Preferences.EpitaxyPrefs.Scopes {
		var scope groupScope
		if json.Unmarshal(raw, &scope) == nil && (scope.Assignments != nil || scope.Groups != nil) {
			scopes[key] = scope
			continue
		}
		var nested map[string]groupScope
		if json.Unmarshal(raw, &nested) == nil {
			for org, group := range nested {
				if group.Assignments != nil || group.Groups != nil {
					scopes[key+"/"+org] = group
				}
			}
		}
	}
	var live struct{ Scope string }
	_ = store.ReadJSON(filepath.Join(filepath.Dir(s.path), "sidebar-scope.json"), &live)
	if scope, ok := scopes[live.Scope]; ok {
		scopes = map[string]groupScope{live.Scope: scope}
	}
	names, assignments := make(map[string]string), make(map[string]string)
	for _, key := range slices.Sorted(maps.Keys(scopes)) {
		scope := scopes[key]
		for _, group := range scope.Groups {
			if group.ID != "" {
				names[group.ID] = cmp.Or(group.Name, group.ID)
			}
		}
		for key, group := range scope.Assignments {
			if id, ok := strings.CutPrefix(key, "code:"); ok && group != "" {
				assignments[id] = group
			}
		}
	}
	for id, group := range assignments {
		assignments[id] = cmp.Or(names[group], group)
	}
	return assignments
}

func groupRows(rows []SnapshotRow) []SnapshotGroup {
	groups := []SnapshotGroup{}
	index := make(map[string]int)
	for _, row := range rows {
		i, ok := index[row.Group]
		if !ok {
			i = len(groups)
			index[row.Group] = i
			groups = append(groups, SnapshotGroup{Group: row.Group})
		}
		group := &groups[i]
		group.Sessions = append(group.Sessions, row)
		switch {
		case row.IsArchived:
			group.Counts.Archived++
		case row.Awaiting:
			group.Counts.Awaiting++
		case row.Running && !row.Unread:
			group.Counts.Running++
		default:
			group.Counts.Idle++
		}
	}
	slices.SortFunc(groups, func(a, b SnapshotGroup) int {
		return cmp.Or(cmp.Compare(b.Counts.Awaiting, a.Counts.Awaiting),
			cmp.Compare(b.Counts.Running, a.Counts.Running), strings.Compare(a.Group, b.Group))
	})
	return groups
}

func (s *Snapshot) clone() *Snapshot {
	if s == nil {
		return nil
	}
	copy := *s
	copy.Sessions = cloneRows(s.Sessions)
	copy.Groups = slices.Clone(s.Groups)
	for i := range copy.Groups {
		copy.Groups[i].Sessions = cloneRows(copy.Groups[i].Sessions)
	}
	if s.Active != nil {
		copy.Active = new(*s.Active)
	}
	if s.Blocker != nil {
		copy.Blocker = &Blocker{Text: s.Blocker.Text, Hash: s.Blocker.Hash, Buttons: slices.Clone(s.Blocker.Buttons)}
	}
	return &copy
}

func cloneRows(rows []SnapshotRow) []SnapshotRow {
	copy := slices.Clone(rows)
	for i := range copy {
		if copy[i].StatusDot != nil {
			copy[i].StatusDot = new(*copy[i].StatusDot)
		}
		if copy[i].Summary != nil {
			copy[i].Summary = new(*copy[i].Summary)
		}
	}
	return copy
}
