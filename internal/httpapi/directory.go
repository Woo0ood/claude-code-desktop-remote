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

	"ccdr/internal/cdp"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

// DirEntry is a row returned by Claude Desktop's listSessionDirectory.
type DirEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDirectory bool   `json:"isDirectory"`
	Link        bool   `json:"link"`
}

type DirectoryLister interface {
	ListSessionDirectory(ctx context.Context, id, dir string) ([]DirEntry, error)
}

// ErrDirectoryInterfaceUnavailable marks a missing listSessionDirectory
// capability. A DirectoryLister can wrap the underlying reader error with it.
var ErrDirectoryInterfaceUnavailable = errors.New("Claude Desktop interface unavailable: listSessionDirectory")

type listedEntry struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Path       string   `json:"path"`
	Size       *int64   `json:"size"`
	Modified   *float64 `json:"modified"`
	ViewerPath *string  `json:"viewerPath"`
}

func (f *FileAPI) directory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if id == "" {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	row, found, err := f.sessions.Get(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	if !found {
		apiError(w, http.StatusNotFound, "NO_SUCH_SESSION")
		return
	}
	dir, valid := sessionRelativeDir(row.CWD, q.Get("path"))
	if !valid {
		apiError(w, http.StatusBadRequest, "FILES_SCOPE")
		return
	}
	if row.CWD == "" {
		apiError(w, http.StatusNotFound, "FILES_NO_FOLDER")
		return
	}
	scope := f.fileScope()
	path := filepath.Join(row.CWD, dir)
	physical := path
	if filepath.IsAbs(row.CWD) {
		if failure := scope.directoryDenial(row.CWD, path); failure != nil {
			fileJSONResponse(w, http.StatusNotFound, failure)
			return
		}
		physical = filePathForms(path).physical
	}
	if f.directories == nil {
		apiError(w, http.StatusServiceUnavailable, "FILES_UNAVAILABLE")
		return
	}
	entries, err := f.directories.ListSessionDirectory(r.Context(), id, dir)
	if err != nil {
		switch {
		case errors.Is(err, cdp.ErrUnavailable):
			apiError(w, http.StatusServiceUnavailable, "CDP_UNAVAILABLE")
		case errors.Is(err, ErrDirectoryInterfaceUnavailable):
			fileJSONResponse(w, http.StatusServiceUnavailable, fileFailure{
				Error: "DESKTOP_INTERFACE_UNAVAILABLE", Message: ErrDirectoryInterfaceUnavailable.Error(),
			})
		default:
			apiError(w, http.StatusServiceUnavailable, "FILES_UNAVAILABLE")
		}
		return
	}

	var local string
	if len(entries) > 0 {
		local = localDirectory(row, dir)
	}
	out := make([]listedEntry, 0, len(entries))
	p := platform.Current()
	for _, entry := range entries {
		if !p.ValidName(entry.Name) || strings.ContainsRune(entry.Name, '\\') {
			continue
		}
		if !scope.visibleEntry(path, physical, entry.Name, entry.Link) || scope.denial(entry.Path) != nil {
			continue
		}
		kind := "file"
		if entry.IsDirectory {
			kind = "folder"
		}
		item := listedEntry{Name: entry.Name, Kind: kind, Path: filepath.Join(dir, entry.Name)}
		if local != "" && !entry.Link {
			addLocalMetadata(&item, entry, row.CWD, local)
		}
		out = append(out, item)
	}
	fileJSONResponse(w, http.StatusOK, struct {
		OK      bool          `json:"ok"`
		Entries []listedEntry `json:"entries"`
	}{true, out})
}

func sessionRelativeDir(cwd, dir string) (string, bool) {
	if strings.ContainsAny(dir, "\\\x00") || driveName.MatchString(dir) || slices.Contains(strings.Split(dir, "/"), "..") {
		return "", false
	}
	if filepath.IsAbs(dir) {
		rel, err := platform.RelativeWithin(cwd, dir)
		if err != nil {
			return "", false
		}
		return rel, true
	}
	return filepath.Clean(dir), true
}

func localDirectory(session sessions.Session, dir string) string {
	if session.RecordPath == "" || !filepath.IsAbs(session.CWD) {
		return ""
	}
	data, err := os.ReadFile(session.RecordPath)
	if err != nil {
		return ""
	}
	var record struct {
		SessionID, CWD, OriginCWD          string
		SSHConfig, WSLConfig, RemoteTarget any
	}
	if json.Unmarshal(data, &record) != nil || record.SessionID != session.ID {
		return ""
	}
	recordCWD := record.CWD
	if recordCWD == "" {
		recordCWD = record.OriginCWD
	}
	if recordCWD != session.CWD || recordRemote(record.SSHConfig) || recordRemote(record.WSLConfig) || recordRemote(record.RemoteTarget) {
		return ""
	}
	file, err := platform.OpenWithin(session.CWD, dir)
	if err != nil {
		return ""
	}
	defer file.Close()
	if info, err := file.Stat(); err == nil && info.IsDir() {
		path, _ := platform.FilePath(file)
		return path
	}
	return ""
}

func recordRemote(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case float64:
		return value != 0
	default:
		return true
	}
}

var ambiguousViewerName = regexp.MustCompile(`:[0-9]+$|[\p{Z}\t\n\v\f\r'"\x60\x{FEFF}]$`)

func addLocalMetadata(item *listedEntry, entry DirEntry, cwd, local string) {
	physical := filepath.Join(local, entry.Name)
	if filepath.IsAbs(entry.Path) {
		listed := filepath.Clean(entry.Path)
		if listed != physical && listed != filepath.Join(cwd, item.Path) {
			return
		}
	} else if entry.Path != item.Path {
		return
	}
	file, err := platform.OpenWithin(cwd, item.Path)
	if err != nil {
		return
	}
	defer file.Close()
	path, err := platform.FilePath(file)
	if err != nil || path != physical {
		return
	}
	info, err := file.Stat()
	if err != nil || info.IsDir() != entry.IsDirectory {
		return
	}
	modified := float64(info.ModTime().UnixNano()) / 1e6
	item.Modified = &modified
	if entry.IsDirectory {
		return
	}
	size := info.Size()
	item.Size = &size
	if !ambiguousViewerName.MatchString(entry.Name) {
		item.ViewerPath = &path
	}
}
