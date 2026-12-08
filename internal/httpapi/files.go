package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

const (
	maxPreviewText  = 2 << 20
	maxPreviewImage = 8 << 20
	maxPreviewItems = 300
)

// FileSessions is the read-only session lookup used by FileAPI.
type FileSessions interface {
	Get(context.Context, string) (sessions.Session, bool, error)
	List(context.Context, bool) ([]sessions.Session, error)
	TranscriptPath(sessions.Session) (string, bool)
}

var _ FileSessions = (*sessions.Store)(nil)

type FileAPI struct {
	sessions                    FileSessions
	directories                 DirectoryLister
	uploadsDir, claudeConfigDir string
	previews                    previewGrants
	widgetScripts               string // validated CDN origins for widget scripts, styles and fonts
}

const (
	widgetJSDelivr = "https://cdn.jsdelivr.net"
	widgetUnpkg    = "https://unpkg.com"
)

// DefaultWidgetScriptSources are the script hosts upstream lets a Claude widget load from (the same ones
// Claude Desktop allows). The page loads them in the phone's browser, inside a sandbox with no origin of its
// own; the server never contacts them. Settings can narrow the list, or empty it.
var DefaultWidgetScriptSources = []string{"https://cdnjs.cloudflare.com", widgetJSDelivr, widgetUnpkg, "https://esm.sh"}

// SetWidgetScriptSources replaces the widget script hosts; nil keeps the defaults. Each entry must be a
// plain https origin, so nothing can be added to the policy but a host.
func (f *FileAPI) SetWidgetScriptSources(sources []string) error {
	if sources == nil {
		sources = DefaultWidgetScriptSources
	}
	list := make([]string, 0, len(sources))
	for _, s := range sources {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil ||
			strings.ContainsAny(s, " ;'\"\t\n\r,") {
			return fmt.Errorf("widget script source %q must be a plain https origin", s)
		}
		list = append(list, u.Scheme+"://"+u.Host)
	}
	f.widgetScripts = strings.Join(list, " ")
	return nil
}

// NewFileAPI takes the resolved uploads and Claude config directories.
func NewFileAPI(store FileSessions, directories DirectoryLister, uploadsDir, claudeConfigDir string) *FileAPI {
	f := &FileAPI{
		sessions: store, directories: directories,
		uploadsDir: absoluteFilePath(uploadsDir), claudeConfigDir: absoluteFilePath(claudeConfigDir),
	}
	_ = f.SetWidgetScriptSources(nil)
	return f
}

func absoluteFilePath(path string) string {
	if path == "" {
		return ""
	}
	absolute, _ := filepath.Abs(path)
	return absolute
}

// Routes provides method and path patterns for the authenticated phone mux.
func (f *FileAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/file":       f.file,
		"GET /api/sent-file":  f.sentFile,
		"POST /api/preview":   f.mintPreview,
		"GET /api/ext/image":  f.image,
		"GET /api/ext/widget": f.widget,
		"GET /api/ext/files":  f.directory,
	}
}

var (
	fileLine  = regexp.MustCompile(`^(.*?):([0-9]+)(?::[0-9]+)?$`)
	driveName = regexp.MustCompile(`^[A-Za-z]:`)
)

var previewImageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".svg": "image/svg+xml", ".bmp": "image/bmp", ".ico": "image/x-icon",
}

var previewTextExtensions = strings.Fields(".md .markdown .txt .log .json .jsonl .yaml .yml .toml .ini .cfg" +
	" .csv .tsv .js .mjs .cjs .ts .tsx .jsx .py .rb .go .rs .java .c .h .cpp .cs .php .sh .bash" +
	" .ps1 .bat .sql .html .htm .css .scss .xml .env .gitignore .diff .patch")

type fileFailure struct {
	OK         bool     `json:"ok"`
	Error      string   `json:"error"`
	Path       string   `json:"path,omitempty"`
	Message    string   `json:"message,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	Bytes      *int64   `json:"bytes,omitempty"`
}

func fileJSONResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func privateFile(path string) *fileFailure {
	return &fileFailure{Error: "PRIVATE", Path: path, Message: "That looks like a sign-in or key file, so it is not shown here."}
}

func missingFile(path string) *fileFailure {
	return &fileFailure{Error: "NOT_FOUND", Path: path, Message: "No such file. It may not have been written yet."}
}

func scopeFailure() *fileFailure {
	return &fileFailure{Error: "OUT_OF_SCOPE", Message: "That path is outside every folder this machine has worked in."}
}

func fileReference(input string) (string, *int64) {
	input = strings.TrimSpace(input)
	if len(input) > 0 && strings.ContainsRune("\"'`", rune(input[0])) {
		input = input[1:]
	}
	if len(input) > 0 && strings.ContainsRune("\"'`", rune(input[len(input)-1])) {
		input = input[:len(input)-1]
	}
	var line *int64
	if match := fileLine.FindStringSubmatch(input); match != nil && !(len(match[1]) == 2 && driveName.MatchString(match[1])) {
		input = match[1]
		if n, err := strconv.ParseInt(match[2], 10, 64); err == nil {
			line = &n
		}
	}
	if input == "~" || strings.HasPrefix(input, "~/") {
		if home := platform.HomeDir(); home != "" {
			input = filepath.Join(home, input[1:])
		}
	}
	return input, line
}

func (f *FileAPI) file(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ref, line := fileReference(q.Get("path"))
	if ref == "" {
		apiError(w, http.StatusNotFound, "NO_PATH")
		return
	}
	if strings.ContainsRune(ref, 0) {
		fileJSONResponse(w, http.StatusNotFound, scopeFailure())
		return
	}
	known, err := f.sessions.List(r.Context(), false)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	scope := f.fileScope()
	var cwd string
	if id := q.Get("session"); id != "" {
		row, found, err := f.sessions.Get(r.Context(), id)
		if err != nil {
			apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
			return
		}
		if found {
			cwd = row.CWD
		}
	}
	file, path, physical, failure := scope.resolveWorkFile(ref, cwd, known)
	if failure != nil {
		fileJSONResponse(w, http.StatusNotFound, failure)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		fileJSONResponse(w, http.StatusNotFound, missingFile(path))
		return
	}
	if info.IsDir() {
		entries, _ := file.ReadDir(maxPreviewItems)
		type dirItem struct {
			Name string `json:"name"`
			Dir  bool   `json:"dir"`
		}
		items := make([]dirItem, 0, len(entries))
		for _, entry := range entries {
			if !scope.VisibleEntry(path, physical, entry.Name(), entry.Type()&os.ModeSymlink != 0) {
				continue
			}
			items = append(items, dirItem{entry.Name(), entry.IsDir()})
		}
		fileJSONResponse(w, http.StatusOK, struct {
			OK      bool      `json:"ok"`
			Kind    string    `json:"kind"`
			Path    string    `json:"path"`
			Entries []dirItem `json:"entries"`
		}{true, "dir", path, items})
		return
	}
	if q.Get("raw") == "1" {
		streamFile(w, r, file, info, filepath.Base(path), q.Get("dl") == "1")
		return
	}
	previewFile(w, file, path, info.Size(), line)
}

func previewFile(w http.ResponseWriter, file *os.File, path string, size int64, line *int64) {
	ext := strings.ToLower(filepath.Ext(path))
	if mime := previewImageTypes[ext]; mime != "" {
		if size > maxPreviewImage {
			fileJSONResponse(w, http.StatusNotFound, fileFailure{Error: "TOO_LARGE", Path: path, Bytes: &size})
			return
		}
		data, err := io.ReadAll(io.LimitReader(file, maxPreviewImage+1))
		if err != nil {
			fileJSONResponse(w, http.StatusNotFound, missingFile(path))
			return
		}
		if len(data) > maxPreviewImage {
			size = int64(len(data))
			fileJSONResponse(w, http.StatusNotFound, fileFailure{Error: "TOO_LARGE", Path: path, Bytes: &size})
			return
		}
		fileJSONResponse(w, http.StatusOK, struct {
			OK      bool   `json:"ok"`
			Kind    string `json:"kind"`
			Path    string `json:"path"`
			Bytes   int64  `json:"bytes"`
			DataURL string `json:"dataUrl"`
		}{true, "image", path, size, "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)})
		return
	}
	if ext != "" && !slices.Contains(previewTextExtensions, ext) {
		fileJSONResponse(w, http.StatusNotFound, fileFailure{Error: "UNSUPPORTED", Path: path, Bytes: &size,
			Message: ext + " cannot be shown here."})
		return
	}
	start := max(0, size-maxPreviewText)
	text, err := io.ReadAll(io.NewSectionReader(file, start, size-start))
	if err != nil {
		fileJSONResponse(w, http.StatusNotFound, missingFile(path))
		return
	}
	fileJSONResponse(w, http.StatusOK, struct {
		OK        bool   `json:"ok"`
		Kind      string `json:"kind"`
		Path      string `json:"path"`
		Bytes     int64  `json:"bytes"`
		Line      *int64 `json:"line"`
		Text      string `json:"text"`
		Truncated bool   `json:"truncated,omitempty"`
	}{true, "text", path, size, line, string(text), start != 0})
}
