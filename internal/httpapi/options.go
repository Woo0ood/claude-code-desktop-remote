package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"

	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

// DesktopPageReader runs a registered read-only page script.
type DesktopPageReader interface {
	Read(ctx context.Context, capability, script string, out any, args ...any) error
}

// DiscoverySessionLister supplies the local metadata for folders and search.
type DiscoverySessionLister interface {
	List(ctx context.Context, force bool) ([]sessions.Session, error)
}

// FolderSessionStatus carries the live fields that are absent from a store record.
type FolderSessionStatus struct {
	LastActivityAt    int64
	Running, Awaiting bool
}

// DiscoveryAPI serves read-only usage, search and folder queries.
type DiscoveryAPI struct {
	desktop  DesktopPageReader
	sessions DiscoverySessionLister
	plans    planCache
	searches searchFlights

	// FolderStatus optionally supplies the live session view keyed by ID.
	// Set it before mounting Routes. A plain sessions.Store supplies record data.
	FolderStatus func(context.Context) map[string]FolderSessionStatus
}

func NewDiscoveryAPI(reader DesktopPageReader, sessions DiscoverySessionLister) *DiscoveryAPI {
	return &DiscoveryAPI{desktop: reader, sessions: sessions}
}

// Routes returns method/path patterns to mount behind the phone API middleware.
func (d *DiscoveryAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/usage/context": d.contextUsage,
		"GET /api/ext/usage/plan":    d.planUsage,
		"GET /api/ext/search":        d.search,
		"GET /api/folders":           d.folders,
	}
}

type discoveryFolder struct {
	CWD            string `json:"cwd"`
	Name           string `json:"name"`
	Count          int    `json:"count"`
	LastActivityAt int64  `json:"lastActivityAt"`
	Running        int    `json:"running"`
	Awaiting       int    `json:"awaiting"`
	Ambiguous      bool   `json:"ambiguous"`
}

// FolderSummary is one project folder, or the merged scratch sessions, for the admin page.
type FolderSummary struct {
	Name           string `json:"name"`
	CWD            string `json:"cwd"`
	Count          int    `json:"count"`
	Running        int    `json:"running"`
	Awaiting       int    `json:"awaiting"`
	LastActivityAt int64  `json:"lastActivityAt"`
	Scratch        bool   `json:"scratch,omitempty"`
}

// collectFolders groups unarchived sessions by project. Totals count every
// unarchived session, scratch and folderless ones included.
func (d *DiscoveryAPI) collectFolders(ctx context.Context) (order []*discoveryFolder, scratch *discoveryFolder, running, awaiting int, err error) {
	rows, err := d.sessions.List(ctx, false)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	var live map[string]FolderSessionStatus
	if d.FolderStatus != nil {
		live = d.FolderStatus(ctx)
	}

	byCWD := make(map[string]*discoveryFolder)
	for _, session := range rows {
		if session.Archived {
			continue
		}
		status := live[session.ID]
		if status.Running {
			running++
		}
		if status.Awaiting {
			awaiting++
		}
		// A project, not the folder a session ran in: worktrees count under their repository, and the empty
		// folders Claude makes for scratch sessions are no project to start in.
		var folder *discoveryFolder
		switch {
		case session.Scratch:
			if scratch == nil {
				scratch = &discoveryFolder{}
			}
			folder = scratch
		case session.CWD == "":
			continue
		default:
			key := session.Project
			if key == "" {
				key = session.CWD
			}
			folder = byCWD[key]
			if folder == nil {
				folder = &discoveryFolder{CWD: key, Name: filepath.Base(key)}
				byCWD[key] = folder
				order = append(order, folder)
			}
		}
		folder.Count++
		folder.LastActivityAt = max(folder.LastActivityAt, session.LastActivityAt, status.LastActivityAt)
		if status.Running {
			folder.Running++
		}
		if status.Awaiting {
			folder.Awaiting++
		}
	}
	return order, scratch, running, awaiting, nil
}

// FolderSummaries lists existing project folders by recent activity, then the scratch sessions as one row.
func (d *DiscoveryAPI) FolderSummaries(ctx context.Context) ([]FolderSummary, int, int, error) {
	order, scratch, running, awaiting, err := d.collectFolders(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	out := make([]FolderSummary, 0, len(order)+1)
	for _, f := range existingFolders(order) {
		out = append(out, FolderSummary{Name: f.Name, CWD: f.CWD, Count: f.Count, Running: f.Running, Awaiting: f.Awaiting, LastActivityAt: f.LastActivityAt})
	}
	if scratch != nil {
		out = append(out, FolderSummary{Count: scratch.Count, Running: scratch.Running, Awaiting: scratch.Awaiting, LastActivityAt: scratch.LastActivityAt, Scratch: true})
	}
	return out, running, awaiting, nil
}

// existingFolders keeps folders still on disk, newest activity first.
func existingFolders(order []*discoveryFolder) []*discoveryFolder {
	folders := make([]*discoveryFolder, 0, len(order))
	for _, folder := range order {
		if info, err := os.Stat(folder.CWD); err == nil && info.IsDir() {
			folders = append(folders, folder)
		}
	}
	sort.SliceStable(folders, func(i, j int) bool {
		return folders[i].LastActivityAt > folders[j].LastActivityAt
	})
	return folders
}

func (d *DiscoveryAPI) folders(w http.ResponseWriter, r *http.Request) {
	order, _, _, _, err := d.collectFolders(r.Context())
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	folders := existingFolders(order)
	byName := make(map[string]int)
	for _, folder := range folders {
		byName[folder.Name]++
	}
	for _, folder := range folders {
		folder.Ambiguous = byName[folder.Name] > 1
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK      bool               `json:"ok"`
		Folders []*discoveryFolder `json:"folders"`
	}{true, folders})
}

func writeModels(w http.ResponseWriter, models Models, unavailable string, labels map[string]string) {
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
		Models
		Labels      map[string]string `json:"labels,omitempty"`
		Unavailable string            `json:"unavailable,omitempty"`
	}{true, models, labels, unavailable})
}

func discoveryDesktopError(w http.ResponseWriter, err error) {
	if errors.Is(err, desktop.ErrSessionFolderMissing) {
		apiError(w, http.StatusConflict, desktop.ErrSessionFolderMissing.Error())
		return
	}
	var missing *desktop.InterfaceUnavailable
	if errors.As(err, &missing) {
		writeDiscoveryJSON(w, http.StatusServiceUnavailable, struct {
			OK      bool   `json:"ok"`
			Error   string `json:"error"`
			Message string `json:"message"`
		}{Error: "DESKTOP_INTERFACE_UNAVAILABLE", Message: missing.Error()})
		return
	}
	apiError(w, http.StatusServiceUnavailable, "CDP_UNAVAILABLE")
}

func writeDiscoveryJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
