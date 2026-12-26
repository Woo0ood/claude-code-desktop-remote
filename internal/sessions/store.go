// Package sessions reads Claude Desktop records and Claude Code transcripts.
package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/platform"
)

const (
	listTTL     = 12 * time.Second
	missScanTTL = time.Second
	pathTTL     = 30 * time.Second
)

type SessionParent struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type Session struct {
	ID, Title, CLIID, CWD, Model, Effort, PermissionMode string
	Suggestion, TurnMark, BlockedNeed                    string
	Project, ProjectName                                 string
	CreatedAt, LastActivityAt                            int64
	Turns                                                int
	Archived                                             bool
	Scratch                                              bool
	RecordPath                                           string
	Parent                                               SessionParent
	SideChat                                             bool
	rewindParent, rewindForkPoint                        string
}

// Stamp is comparable, including across an atomic replacement with the same size and mtime.
type Stamp struct {
	Path       string
	Size       int64
	Modified   time.Time
	identity   uint64
	rewindView string
}

type Store struct {
	records, projects, scratch string
	hidden                     func(string) bool

	listMu     sync.Mutex
	listAt     time.Time
	missScanAt time.Time
	list       []Session
	byID       map[string]Session
	parsed     map[string]recordEntry

	pathMu    sync.Mutex
	paths     map[string]pathEntry
	dirs      map[string]projectDir
	byCLI     map[string]string
	stampID   uint64
	stampInfo map[string]fileIdentity

	tailMu sync.Mutex
	tails  map[string]*scanEntry

	// sideMu guards the side chat transcript caches: first-prompt titles and whether a side chat has written a turn.
	sideMu  sync.Mutex
	prompts map[promptKey]promptEntry
	turns   map[promptKey]turnsEntry
}

type recordEntry struct {
	info fs.FileInfo
	row  Session
}

type pathEntry struct {
	file string
	at   time.Time
}

type projectDir struct {
	info  fs.FileInfo
	names []string
}

type fileIdentity struct {
	info fs.FileInfo
	id   uint64
}

func New(appDir, configDir string) *Store {
	return NewFiltered(appDir, configDir, nil)
}

// NewFiltered applies a live visibility rule on reads, including cached records.
func NewFiltered(appDir, configDir string, hidden func(string) bool) *Store {
	return &Store{
		records: filepath.Join(appDir, "claude-code-sessions"), projects: filepath.Join(configDir, "projects"),
		scratch: filepath.Join(appDir, "scratch"),
		hidden:  hidden,
		paths:   make(map[string]pathEntry), stampInfo: make(map[string]fileIdentity), tails: make(map[string]*scanEntry),
		prompts: make(map[promptKey]promptEntry), turns: make(map[promptKey]turnsEntry),
	}
}

// InvalidateList refreshes the record index on the next read.
func (s *Store) InvalidateList() {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	s.listAt, s.missScanAt = time.Time{}, time.Time{}
}

func (s *Store) List(ctx context.Context, force bool) ([]Session, error) {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	if err := s.refresh(ctx, force); err != nil {
		return nil, err
	}
	rows := slices.Clone(s.list)
	if s.hidden != nil {
		rows = slices.DeleteFunc(rows, func(row Session) bool { return s.hidden(row.ID) })
	}
	return rows, nil
}

func (s *Store) Get(ctx context.Context, id string) (Session, bool, error) {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	previousScan := s.listAt
	if err := s.refresh(ctx, false); err != nil {
		return Session{}, false, err
	}
	if row, ok := s.byID[id]; ok {
		if s.hidden != nil && s.hidden(id) {
			return Session{}, false, nil
		}
		return row, true, nil
	}
	// One scan refreshes the negative result for every absent ID. A burst
	// of distinct misses therefore costs the same as repeated misses for one ID.
	if time.Since(s.missScanAt) < missScanTTL {
		return Session{}, false, nil
	}
	if s.listAt == previousScan {
		if err := s.refresh(ctx, true); err != nil {
			return Session{}, false, err
		}
	}
	s.missScanAt = s.listAt
	row, ok := s.byID[id]
	if ok && s.hidden != nil && s.hidden(id) {
		return Session{}, false, nil
	}
	return row, ok, nil
}

func readDir(path string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

func (s *Store) refresh(ctx context.Context, force bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !force && time.Since(s.listAt) < listTTL {
		return nil
	}
	accounts, err := readDir(s.records)
	if err != nil {
		return err
	}
	parsed := make(map[string]recordEntry, len(s.parsed))
	// Many records belong to the same worktree. Limit Git metadata probes to
	// one per distinct working directory in this refresh.
	worktrees := make(map[string]string)
	list := make([]Session, 0, len(s.list))
	positions := make(map[string]int, len(s.byID))
	for _, account := range accounts {
		if !account.IsDir() {
			continue
		}
		accountPath := filepath.Join(s.records, account.Name())
		orgs, err := readDir(accountPath)
		if err != nil {
			return err
		}
		for _, org := range orgs {
			if !org.IsDir() {
				continue
			}
			orgPath := filepath.Join(accountPath, org.Name())
			files, err := readDir(orgPath)
			if err != nil {
				return err
			}
			for _, file := range files {
				if err := ctx.Err(); err != nil {
					return err
				}
				name := file.Name()
				if !file.Type().IsRegular() || !strings.HasPrefix(name, "local_") || !strings.HasSuffix(name, ".json") {
					continue
				}
				path := filepath.Join(orgPath, name)
				info, err := file.Info()
				if err != nil {
					continue
				}
				entry, ok := s.parsed[path]
				if !ok || !sameVersion(entry.info, info) {
					entry = recordEntry{info: info, row: s.readRecord(path, worktrees)}
				}
				parsed[path] = entry
				row := entry.row
				if row.ID == "" {
					continue
				}
				if i, ok := positions[row.ID]; ok {
					if row.LastActivityAt > list[i].LastActivityAt {
						list[i] = row
					}
					continue
				}
				positions[row.ID] = len(list)
				list = append(list, row)
			}
		}
	}
	slices.SortStableFunc(list, func(a, b Session) int {
		if a.LastActivityAt > b.LastActivityAt {
			return -1
		}
		if a.LastActivityAt < b.LastActivityAt {
			return 1
		}
		return 0
	})
	projects := make(map[string]string)
	ambiguous := make(map[string]bool)
	for _, row := range list {
		if row.Project == "" {
			continue
		}
		if prior, ok := projects[row.ProjectName]; ok && prior != row.Project {
			ambiguous[row.ProjectName] = true
		}
		projects[row.ProjectName] = row.Project
	}
	byID := make(map[string]Session, len(list))
	for i := range list {
		row := &list[i]
		if ambiguous[row.ProjectName] {
			row.ProjectName = row.Project
		}
		byID[row.ID] = *row
	}
	s.listAt, s.parsed, s.list, s.byID = time.Now(), parsed, list, byID
	return nil
}

func (s *Store) IsScratch(cwd string) bool {
	if cwd == "" {
		return false
	}
	if strings.Contains("/"+filepath.ToSlash(filepath.Clean(cwd))+"/", "/scratch-workspaces/") {
		return true
	}
	rel, err := filepath.Rel(s.scratch, cwd)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func (s *Store) readRecord(path string, worktrees map[string]string) Session {
	var raw struct {
		SessionID, CLISessionID, Title, CWD, OriginCWD, Model, Effort string
		PermissionMode, PromptSuggestion, LastAssistantUUID           string
		CreatedAt, LastActivityAt, LastFocusedAt                      int64
		CompletedTurns                                                *int
		IsArchived                                                    bool
		ForkedFromSessionID, DisplayParentSessionID                   string
		LineageDetached                                               bool
		RewindHistory                                                 []struct{ Parent, Child, ForkPoint string }
		Lineage                                                       struct{ SessionID, Kind string }
		SpawnedFrom                                                   struct {
			SessionID                  string
			SideSession, UserFork, Btw bool
		}
		PostTurnSummary struct {
			StatusCategory string          `json:"status_category"`
			NeedsAction    json.RawMessage `json:"needs_action"`
		}
	}
	body, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(body, &raw) != nil {
		return Session{}
	}
	row := Session{
		ID: raw.SessionID, CLIID: raw.CLISessionID, Title: firstString(raw.Title, "(untitled)"),
		CWD: firstString(raw.CWD, raw.OriginCWD), Model: raw.Model, Effort: raw.Effort,
		PermissionMode: raw.PermissionMode, Suggestion: raw.PromptSuggestion, TurnMark: raw.LastAssistantUUID,
		CreatedAt: raw.CreatedAt, LastActivityAt: raw.LastActivityAt, Archived: raw.IsArchived, RecordPath: path,
	}
	if n := len(raw.RewindHistory); n != 0 {
		edge := raw.RewindHistory[n-1]
		if edge.Parent != "" && edge.Child != "" {
			row.CLIID, row.rewindParent, row.rewindForkPoint = edge.Child, edge.Parent, edge.ForkPoint
		}
	}
	if !raw.LineageDetached {
		spawn := raw.SpawnedFrom
		row.SideChat = spawn.Btw && spawn.SideSession && spawn.UserFork
		switch {
		case raw.Lineage.SessionID != "":
			row.Parent = SessionParent{raw.Lineage.SessionID, raw.Lineage.Kind}
		case spawn.SideSession && spawn.SessionID != "":
			row.Parent = SessionParent{spawn.SessionID, "side_session"}
		case raw.ForkedFromSessionID != "":
			row.Parent = SessionParent{raw.ForkedFromSessionID, "fork"}
		}
		if raw.DisplayParentSessionID != "" {
			row.Parent.ID = raw.DisplayParentSessionID
		}
		switch row.Parent.Kind {
		case "fork", "side_session", "suggested_task":
		default:
			row.Parent.Kind = "fork"
		}
		if row.Parent.ID == row.ID || row.Parent.ID == "" {
			row.Parent = SessionParent{}
		}
	}
	if row.CWD != "" {
		row.Scratch = s.IsScratch(row.CWD)
		if !row.Scratch {
			row.Project = raw.OriginCWD
			if row.Project == "" {
				main, found := worktrees[row.CWD]
				if !found {
					main = firstString(platform.MainWorktree(row.CWD), row.CWD)
					worktrees[row.CWD] = main
				}
				row.Project = main
			}
			row.Project = filepath.Clean(row.Project)
			row.ProjectName = filepath.Base(row.Project)
		}
	}
	if row.LastActivityAt == 0 {
		row.LastActivityAt = raw.LastFocusedAt
	}
	if row.LastActivityAt == 0 {
		row.LastActivityAt = row.CreatedAt
	}
	if raw.CompletedTurns != nil {
		row.Turns = *raw.CompletedTurns
		if row.TurnMark == "" {
			row.TurnMark = fmt.Sprintf("turns:%d", row.Turns)
		}
	}
	if raw.PostTurnSummary.StatusCategory == "blocked" {
		row.BlockedNeed = prefix(jsText(raw.PostTurnSummary.NeedsAction), 200)
	}
	return row
}

func sameVersion(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func slugFor(cwd string) string {
	var slug strings.Builder
	for _, r := range cwd {
		switch {
		case 'A' <= r && r <= 'Z', 'a' <= r && r <= 'z', '0' <= r && r <= '9':
			slug.WriteRune(r)
		case r > 0xffff:
			slug.WriteString("--")
		default:
			slug.WriteByte('-')
		}
	}
	return slug.String()
}

// lookupTranscript returns file metadata from the same lookup, so callers can
// invalidate a memoized path that has disappeared.
func (s *Store) lookupTranscript(row Session) (string, fs.FileInfo) {
	if row.CLIID == "" || !filepath.IsLocal(row.CLIID) || filepath.Base(row.CLIID) != row.CLIID {
		return "", nil
	}
	name := row.CLIID + ".jsonl"
	direct := filepath.Join(s.projects, slugFor(row.CWD), name)
	now := time.Now()
	if hit, ok := s.paths[direct]; ok && now.Sub(hit.at) < pathTTL {
		if info := regularFile(hit.file); info != nil {
			return hit.file, info
		}
	}
	delete(s.paths, direct)

	path := direct
	info := regularFile(path)
	if info == nil {
		s.indexProjects()
		path = s.byCLI[name]
		info = regularFile(path)
		if info == nil {
			return "", nil
		}
	}
	if len(s.paths) >= 2000 {
		for key := range s.paths {
			delete(s.paths, key)
			break
		}
	}
	s.paths[direct] = pathEntry{file: path, at: now}
	return path, info
}

func regularFile(path string) fs.FileInfo {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return info
}

func (s *Store) indexProjects() {
	entries, err := os.ReadDir(s.projects)
	if err != nil {
		return
	}
	dirs := make(map[string]projectDir, len(entries))
	changed := false
	for _, d := range entries {
		if !d.IsDir() {
			continue
		}
		path := filepath.Join(s.projects, d.Name())
		// On Windows, directory enumeration can return an older timestamp
		// than a direct stat right after the first transcript is created.
		var info fs.FileInfo
		if runtime.GOOS == "windows" {
			info, err = os.Stat(path)
		} else {
			info, err = d.Info()
		}
		if err != nil {
			continue
		}
		prev, ok := s.dirs[path]
		// A directory and its first file can share a timestamp. Never treat an
		// empty list as proof of absence, or reuse a still-changing directory.
		if ok && len(prev.names) > 0 && time.Since(info.ModTime()) >= time.Second &&
			prev.info.ModTime().Equal(info.ModTime()) && os.SameFile(prev.info, info) {
			dirs[path] = prev
			continue
		}
		files, err := os.ReadDir(path)
		if err != nil {
			continue
		}
		var names []string
		for _, file := range files {
			if strings.HasSuffix(file.Name(), ".jsonl") && !file.IsDir() {
				names = append(names, file.Name())
			}
		}
		dirs[path] = projectDir{info: info, names: names}
		changed = true
	}
	if !changed && len(dirs) == len(s.dirs) {
		return
	}
	ids := make(map[string]string)
	for _, entry := range entries {
		path := filepath.Join(s.projects, entry.Name())
		for _, name := range dirs[path].names {
			if _, seen := ids[name]; !seen {
				ids[name] = filepath.Join(path, name)
			}
		}
	}
	s.dirs, s.byCLI = dirs, ids
}

func (s *Store) TranscriptPath(row Session) (string, bool) {
	s.pathMu.Lock()
	defer s.pathMu.Unlock()
	path, info := s.lookupTranscript(row)
	return path, info != nil
}

func (s *Store) Stamp(row Session) (Stamp, bool) {
	s.pathMu.Lock()
	defer s.pathMu.Unlock()
	path, info := s.lookupTranscript(row)
	if info == nil {
		return Stamp{}, false
	}
	identity, ok := s.stampInfo[path]
	if !ok || !os.SameFile(identity.info, info) {
		// os.Stat on Windows defers loading the file ID until SameFile.
		// Pin it now so a later replacement cannot change the cached ID.
		if runtime.GOOS == "windows" {
			file, err := os.Open(path)
			if err != nil {
				return Stamp{}, false
			}
			info, err = file.Stat()
			file.Close()
			if err != nil || !info.Mode().IsRegular() {
				return Stamp{}, false
			}
		}
		s.stampID++
		identity = fileIdentity{info: info, id: s.stampID}
		s.stampInfo[path] = identity
	}
	return Stamp{Path: path, Size: info.Size(), Modified: info.ModTime().UTC(), identity: identity.id}, true
}

// TranscriptStamp includes the read-only rewind view while Claude has yet to
// write its new transcript.
func (s *Store) TranscriptStamp(row Session) (Stamp, bool) {
	if stamp, ok := s.Stamp(row); ok {
		return stamp, true
	}
	if row.rewindParent == "" {
		return Stamp{}, false
	}
	stamp := Stamp{}
	if row.rewindForkPoint != "" {
		rowForParent := Session{CLIID: row.rewindParent, CWD: row.CWD}
		var ok bool
		stamp, ok = s.Stamp(rowForParent)
		if !ok {
			return Stamp{}, false
		}
	}
	stamp.rewindView = row.CLIID
	return stamp, true
}
