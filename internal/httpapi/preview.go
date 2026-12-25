package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

const (
	previewIdleLimit  = time.Hour
	previewAgeLimit   = 8 * time.Hour
	previewGrantLimit = 256
)

type previewGrant struct {
	session, device string
	dir, entry      string
	dirInfo         os.FileInfo
	assets          bool
	minted, used    time.Time
	order           uint64
}

func (g previewGrant) expired(now time.Time) bool {
	return !now.Before(g.used.Add(previewIdleLimit)) || !now.Before(g.minted.Add(previewAgeLimit))
}

type previewGrants struct {
	mu      sync.Mutex
	byToken map[string]previewGrant
	order   uint64
	now     func() time.Time
}

func (p *previewGrants) time() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *previewGrants) mint(grant previewGrant) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.time()
	if p.byToken == nil {
		p.byToken = make(map[string]previewGrant)
	}
	var oldest string
	for token, existing := range p.byToken {
		if existing.expired(now) {
			delete(p.byToken, token)
		} else if oldest == "" || existing.order < p.byToken[oldest].order {
			oldest = token
		}
	}
	if len(p.byToken) >= previewGrantLimit {
		delete(p.byToken, oldest)
	}
	var random [16]byte
	for {
		_, _ = rand.Read(random[:])
		token := hex.EncodeToString(random[:])
		if _, exists := p.byToken[token]; !exists {
			p.order++
			grant.minted, grant.used, grant.order = now, now, p.order
			p.byToken[token] = grant
			return token
		}
	}
}

func (p *previewGrants) lookup(token string, active func(string) bool, used bool) (previewGrant, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	grant, ok := p.byToken[token]
	if !ok {
		return previewGrant{}, false
	}
	now := p.time()
	if grant.expired(now) || !active(grant.device) {
		delete(p.byToken, token)
		return previewGrant{}, false
	}
	if used {
		p.order++
		grant.used, grant.order = now, p.order
		p.byToken[token] = grant
	}
	return grant, true
}

func htmlPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".html" || ext == ".htm"
}

func (f *FileAPI) mintPreview(w http.ResponseWriter, r *http.Request) {
	device, ok := auth.DeviceFromContext(r.Context())
	if !ok {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body struct {
		Session, Path string
		Source        json.RawMessage
	}
	if !decodeJSONObject(w, r, &body) {
		return
	}
	var source string
	if body.Source != nil && (json.Unmarshal(body.Source, &source) != nil || source != "work" && source != "sent") {
		apiError(w, http.StatusBadRequest, "INVALID_SOURCE")
		return
	}
	ctx := r.Context()
	session, found, err := f.sessions.Get(ctx, body.Session)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	if !found {
		apiError(w, http.StatusNotFound, "NO_SUCH_SESSION")
		return
	}
	ref, _ := fileReference(body.Path)
	if ref == "" {
		apiError(w, http.StatusNotFound, "NO_PATH")
		return
	}
	if strings.ContainsRune(ref, 0) {
		fileJSONResponse(w, http.StatusNotFound, scopeFailure())
		return
	}
	scope := f.fileScope()
	if failure := scope.denial(ref); failure != nil {
		fileJSONResponse(w, http.StatusNotFound, failure)
		return
	}
	if !htmlPath(ref) {
		fileJSONResponse(w, http.StatusNotFound, fileFailure{Error: "UNSUPPORTED", Path: ref})
		return
	}
	var file *os.File
	var physical string
	failure := scopeFailure()
	if source == "" || source == "work" {
		known, err := f.sessions.List(ctx, false)
		if err != nil {
			apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
			return
		}
		file, _, physical, failure = scope.resolveWorkFile(ref, session.CWD, known)
		if file != nil {
			info, err := file.Stat()
			if err != nil || !info.Mode().IsRegular() || !htmlPath(physical) {
				file.Close()
				file, failure = nil, missingFile(ref)
			}
		}
	}
	if file == nil && (source == "" || source == "sent") {
		file, _, physical, _, _ = f.resolveSentEntry(ctx, session.ID, ref)
	}
	if file == nil && source == "" {
		if tr, _ := f.openSessionTranscript(session); tr != nil {
			if name, ok := f.artifactEntry(ctx, tr, ref); ok {
				file, physical, _ = openSentEntry(scope, name)
			}
			tr.Close()
		}
	}
	if file == nil {
		fileJSONResponse(w, http.StatusNotFound, failure)
		return
	}
	defer file.Close()

	entry, dir := filepath.Base(physical), filepath.Dir(physical)
	if !htmlPath(entry) || !previewRelativePath(entry) {
		fileJSONResponse(w, http.StatusNotFound, missingFile(ref))
		return
	}
	dirInfo, err := previewDirectory(file, dir, entry)
	if err != nil {
		fileJSONResponse(w, http.StatusNotFound, missingFile(ref))
		return
	}
	assets := previewAssetsAllowed(scope, dir, f.uploadsDir)
	token := f.previews.mint(previewGrant{
		session: session.ID, device: device.ID, dir: dir, entry: entry, dirInfo: dirInfo, assets: assets,
	})
	fileJSONResponse(w, http.StatusOK, struct {
		URL    string `json:"url"`
		Assets bool   `json:"assets"`
	}{"/preview/" + token + "/" + url.PathEscape(entry), assets})
}

// Compare the initially authorized file with the entry opened from the
// directory whose identity the grant will remember.
func previewDirectory(file *os.File, dir, entry string) (os.FileInfo, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	reopened, actualDir, actual, err := platform.OpenWithinRootPaths(root, entry)
	if err != nil {
		return nil, err
	}
	defer reopened.Close()
	reopenedInfo, err := reopened.Stat()
	if err != nil {
		return nil, err
	}
	if actualDir != dir || actual != filepath.Join(dir, entry) || !os.SameFile(info, reopenedInfo) {
		return nil, platform.ErrOutsideRoot
	}
	return root.Stat(".")
}

func (f *FileAPI) artifactEntry(ctx context.Context, tr *os.File, ref string) (string, bool) {
	want := filepath.Clean(ref)
	var authorized string
	ambiguous := false
	err := walkTranscript(ctx, tr, true, func(line []byte) bool {
		row, ok := sessions.ParseRow(line)
		if !ok || row.Type != "assistant" || row.Message == nil {
			return false
		}
		for _, block := range row.Blocks() {
			if block.Type != "tool_use" || block.Name != "Artifact" {
				continue
			}
			var input struct {
				Path  string `json:"file_path"`
				Asset bool   `json:"asset"`
			}
			if json.Unmarshal(block.Input, &input) != nil || input.Asset || !htmlPath(input.Path) || strings.ContainsRune(input.Path, 0) {
				continue
			}
			name := filepath.Clean(input.Path)
			if !filepath.IsAbs(name) {
				if !filepath.IsAbs(row.CWD) || (!filepath.IsAbs(want) && name != want) {
					continue
				}
				name = filepath.Join(row.CWD, name)
			} else if !filepath.IsAbs(want) {
				continue
			}
			if filepath.IsAbs(want) && name != want {
				continue
			}
			if authorized != "" && name != authorized {
				ambiguous = true
				return true
			}
			authorized = name
			if filepath.IsAbs(want) {
				return true
			}
		}
		return false
	})
	return authorized, err == nil && authorized != "" && !ambiguous
}

func previewAssetsAllowed(scope fileScope, physicalDir, uploadsDir string) bool {
	if scope.AtOrAboveHome(physicalDir) {
		return false
	}
	for _, restricted := range []string{uploadsDir, os.TempDir(), "/tmp", "/private/tmp", "/var/tmp", "/private/var/tmp"} {
		forms := platform.FilePathForms(absoluteFilePath(restricted))
		if strings.EqualFold(physicalDir, forms.Configured) || strings.EqualFold(physicalDir, forms.Physical) {
			return false
		}
	}
	return true
}

var previewAssetTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".json": "application/json",
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".svg": "image/svg+xml", ".ico": "image/x-icon", ".woff": "font/woff", ".woff2": "font/woff2",
	".ttf": "font/ttf", ".otf": "font/otf",
}

func previewRelativePath(rel string) bool {
	if strings.ContainsAny(rel, "\\\x00") {
		return false
	}
	for segment := range strings.SplitSeq(rel, "/") {
		if segment == "" || strings.HasPrefix(segment, ".") {
			return false
		}
	}
	return true
}

func (f *FileAPI) previewHTMLPolicy() string {
	sources := f.widgetScripts
	if sources != "" {
		sources = " " + sources
	}
	return "sandbox allow-scripts allow-popups; default-src 'none'; " +
		"script-src 'self' 'unsafe-inline'" + sources + "; style-src 'self' 'unsafe-inline'" + sources + "; " +
		"img-src 'self' data: blob:; font-src 'self' data:" + sources + "; connect-src 'self'; " +
		"form-action 'none'; base-uri 'none'; frame-ancestors 'self'"
}

func (f *FileAPI) PreviewHandler(active func(deviceID string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Content-Security-Policy", "sandbox; script-src 'none'")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		path, ok := strings.CutPrefix(r.URL.EscapedPath(), "/preview/")
		token, escaped, hasFile := strings.Cut(path, "/")
		lower := strings.ToLower(escaped)
		rel, err := url.PathUnescape(escaped)
		if !ok || !hasFile || err != nil || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || !previewRelativePath(rel) {
			http.NotFound(w, r)
			return
		}
		grant, ok := f.previews.lookup(token, active, false)
		if !ok {
			http.Error(w, http.StatusText(http.StatusGone), http.StatusGone)
			return
		}
		mime := previewAssetTypes[strings.ToLower(filepath.Ext(rel))]
		if mime == "" || (!grant.assets && rel != grant.entry) {
			http.NotFound(w, r)
			return
		}
		file, info := f.openPreview(grant, rel, mime)
		if file == nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		if _, ok := f.previews.lookup(token, active, true); !ok {
			http.Error(w, http.StatusText(http.StatusGone), http.StatusGone)
			return
		}
		if htmlPath(rel) {
			h.Set("Content-Security-Policy", f.previewHTMLPolicy())
		}
		h.Set("Content-Type", mime)
		h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet && info.Size() > 0 {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
			_, _ = io.CopyN(w, file, info.Size())
		}
	})
}

func (f *FileAPI) openPreview(grant previewGrant, rel, mime string) (*os.File, os.FileInfo) {
	scope := f.fileScope()
	path := filepath.Join(grant.dir, rel)
	if scope.denial(path) != nil {
		return nil, nil
	}
	root, err := os.OpenRoot(grant.dir)
	if err != nil {
		return nil, nil
	}
	defer root.Close()
	dirInfo, err := root.Stat(".")
	if err != nil || !os.SameFile(dirInfo, grant.dirInfo) {
		return nil, nil
	}
	file, actualDir, actual, err := platform.OpenWithinRootPaths(root, rel)
	if err != nil {
		return nil, nil
	}
	actualRel, err := filepath.Rel(grant.dir, actual)
	// Keep URL validation strict. Only the filesystem result uses native separators.
	actualRel = filepath.ToSlash(actualRel)
	if err != nil || actualDir != grant.dir || !previewRelativePath(actualRel) ||
		previewAssetTypes[strings.ToLower(filepath.Ext(actualRel))] != mime ||
		(!grant.assets && actualRel != grant.entry) || scope.openedDenial(path, actual) != nil {
		file.Close()
		return nil, nil
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, nil
	}
	return file, info
}
