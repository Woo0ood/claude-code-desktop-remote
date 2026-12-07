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

func (d *DiscoveryAPI) folders(w http.ResponseWriter, r *http.Request) {
	rows, err := d.sessions.List(r.Context(), false)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	var live map[string]FolderSessionStatus
	if d.FolderStatus != nil {
		live = d.FolderStatus(r.Context())
	}

	byCWD := make(map[string]*discoveryFolder)
	order := make([]*discoveryFolder, 0)
	for _, session := range rows {
		// A project, not the folder a session ran in: worktrees count under their repository, and the empty
		// folders Claude makes for scratch sessions are no project to start in.
		if session.Archived || session.CWD == "" || session.Scratch {
			continue
		}
		key := session.Project
		if key == "" {
			key = session.CWD
		}
		folder := byCWD[key]
		if folder == nil {
			folder = &discoveryFolder{CWD: key, Name: filepath.Base(key)}
			byCWD[key] = folder
			order = append(order, folder)
		}
		status := live[session.ID]
		folder.Count++
		folder.LastActivityAt = max(folder.LastActivityAt, session.LastActivityAt, status.LastActivityAt)
		if status.Running {
			folder.Running++
		}
		if status.Awaiting {
			folder.Awaiting++
		}
	}

	byName := make(map[string]int)
	folders := make([]*discoveryFolder, 0, len(order))
	for _, folder := range order {
		if info, err := os.Stat(folder.CWD); err == nil && info.IsDir() {
			byName[folder.Name]++
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		folder.Ambiguous = byName[folder.Name] > 1
	}
	sort.SliceStable(folders, func(i, j int) bool {
		return folders[i].LastActivityAt > folders[j].LastActivityAt
	})
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK      bool               `json:"ok"`
		Folders []*discoveryFolder `json:"folders"`
	}{true, folders})
}

func writeModels(w http.ResponseWriter, models Models, unavailable string) {
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
		Models
		Unavailable string `json:"unavailable,omitempty"`
	}{true, models, unavailable})
}

func discoveryDesktopError(w http.ResponseWriter, err error) {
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
