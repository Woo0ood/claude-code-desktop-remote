package httpapi

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

const (
	transcriptBlock   = 4 << 20
	maxTranscriptLine = 64 << 20
)

func (f *FileAPI) openTranscript(w http.ResponseWriter, r *http.Request, id string, sent bool) *os.File {
	session, found, err := f.sessions.Get(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return nil
	}
	if !found && !sent {
		apiError(w, http.StatusNotFound, "NO_SUCH_SESSION")
		return nil
	}
	if found {
		file, failure := f.openSessionTranscript(session)
		if file != nil {
			return file
		}
		fileJSONResponse(w, http.StatusNotFound, failure)
		return nil
	}
	apiError(w, http.StatusNotFound, "NO_TRANSCRIPT")
	return nil
}

func (f *FileAPI) openSessionTranscript(session sessions.Session) (*os.File, *fileFailure) {
	if path, ok := f.sessions.TranscriptPath(session); ok {
		path = absoluteFilePath(path)
		scope := f.fileScope()
		if failure := scope.denial(path); failure != nil {
			return nil, failure
		}
		if file, _, physical, err := platform.OpenWithinPaths(filepath.Dir(path), filepath.Base(path)); err == nil {
			if failure := scope.openedDenial(path, physical); failure != nil {
				file.Close()
				return nil, failure
			}
			if info, err := file.Stat(); err == nil && info.Mode().IsRegular() {
				return file, nil
			}
			file.Close()
		}
	}
	return nil, &fileFailure{Error: "NO_TRANSCRIPT"}
}

// walkTranscript visits bounded lines newest first. A line across blocks is
// assembled once, and oversized lines are skipped up to their next boundary.
func walkTranscript(ctx context.Context, file *os.File, completeOnly bool, visit func([]byte) bool) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	block := make([]byte, min(info.Size(), transcriptBlock))
	var chunks [][]byte
	var carried int
	skip := completeOnly
	visitLine := func(prefix []byte) bool {
		if skip || len(prefix)+carried > maxTranscriptLine {
			return false
		}
		if len(chunks) == 0 {
			return visit(prefix)
		}
		line := make([]byte, 0, len(prefix)+carried)
		line = append(line, prefix...)
		for i := len(chunks) - 1; i >= 0; i-- {
			line = append(line, chunks[i]...)
		}
		return visit(line)
	}
	for end := info.Size(); end > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := max(0, end-transcriptBlock)
		data := block[:end-start]
		if _, err := file.ReadAt(data, start); err != nil {
			return err
		}
		for {
			i := bytes.LastIndexByte(data, '\n')
			if i < 0 {
				break
			}
			if visitLine(data[i+1:]) {
				return nil
			}
			chunks, carried, skip = nil, 0, false
			data = data[:i]
		}
		if !skip && len(data) > 0 {
			if carried+len(data) > maxTranscriptLine {
				chunks, carried, skip = nil, 0, true
			} else {
				chunks = append(chunks, bytes.Clone(data))
				carried += len(data)
			}
		}
		end = start
	}
	visitLine(nil)
	return nil
}

func (f *FileAPI) sentFile(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, ref := q.Get("session"), q.Get("path")
	if id == "" || ref == "" {
		apiError(w, http.StatusBadRequest, "session and path required")
		return
	}
	file, logical, _, status, failure := f.resolveSentEntry(r.Context(), id, ref)
	if failure != nil {
		fileJSONResponse(w, status, failure)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		fileJSONResponse(w, http.StatusNotFound, goneSentFile())
		return
	}
	if q.Get("view") == "1" {
		previewFile(w, file, logical, info.Size(), nil)
		return
	}
	streamFile(w, r, file, info, filepath.Base(ref), q.Get("dl") == "1")
}

// resolveSentEntry leaves response handling to the caller so preview minting
// can try other authorization rules if this one fails.
func (f *FileAPI) resolveSentEntry(ctx context.Context, session, ref string) (file *os.File, logical, physical string, status int, failure *fileFailure) {
	scope := f.fileScope()
	if failure := scope.denial(ref); failure != nil {
		return nil, "", "", http.StatusNotFound, failure
	}
	row, found, err := f.sessions.Get(ctx, session)
	if err != nil {
		return nil, "", "", http.StatusInternalServerError, &fileFailure{Error: "SESSIONS_UNAVAILABLE"}
	}
	if !found {
		return nil, "", "", http.StatusNotFound, &fileFailure{Error: "NO_TRANSCRIPT"}
	}
	tr, failure := f.openSessionTranscript(row)
	if failure != nil {
		return nil, "", "", http.StatusNotFound, failure
	}
	defer tr.Close()

	var authorized string
	absolute := filepath.IsAbs(ref)
	want := filepath.Clean(ref)
	ambiguous := false
	err = walkTranscript(ctx, tr, true, func(line []byte) bool {
		if !bytes.Contains(line, []byte("SendUserFile")) {
			return false
		}
		row, ok := sessions.ParseRow(line)
		if !ok || row.Message == nil {
			return false
		}
		for _, block := range row.Blocks() {
			if block.Type != "tool_use" || !strings.HasSuffix(block.Name, "SendUserFile") {
				continue
			}
			var input struct{ Files []json.RawMessage }
			if json.Unmarshal(block.Input, &input) != nil {
				continue
			}
			for _, rawPath := range input.Files {
				var path string
				if json.Unmarshal(rawPath, &path) != nil || path == "" || strings.ContainsRune(path, 0) {
					continue
				}
				if !filepath.IsAbs(path) {
					if !filepath.IsAbs(row.CWD) || (!absolute && filepath.Clean(path) != want) {
						continue
					}
					path = filepath.Join(row.CWD, path)
				} else if !absolute {
					continue
				}
				path = filepath.Clean(path)
				if absolute && path != want {
					continue
				}
				if authorized != "" && authorized != path {
					ambiguous = true
					return true
				}
				authorized = path
				if absolute {
					return true
				}
			}
		}
		return false
	})
	if err != nil {
		return nil, "", "", http.StatusNotFound, &fileFailure{Error: "NO_TRANSCRIPT"}
	}
	if authorized == "" || ambiguous {
		return nil, "", "", http.StatusForbidden, &fileFailure{Error: "NOT_SENT", Message: "This session did not send that file."}
	}
	file, physical, failure = openSentEntry(scope, authorized)
	if failure != nil {
		return nil, "", "", http.StatusNotFound, failure
	}
	return file, authorized, physical, http.StatusOK, nil
}

func goneSentFile() *fileFailure {
	return &fileFailure{Error: "GONE", Message: "The file is no longer on the desktop."}
}

func openSentEntry(scope fileScope, authorized string) (*os.File, string, *fileFailure) {
	if failure := scope.denial(authorized); failure != nil {
		return nil, "", failure
	}
	if failure := scope.openedDenial(authorized, platform.FilePathForms(authorized).Physical); failure != nil {
		return nil, "", failure
	}
	file, err := platform.OpenSentFile(authorized)
	if err != nil {
		return nil, "", goneSentFile()
	}
	physical, err := platform.FilePath(file)
	if err != nil {
		file.Close()
		return nil, "", missingFile(authorized)
	}
	if failure := scope.openedDenial(authorized, physical); failure != nil {
		file.Close()
		return nil, "", failure
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, "", goneSentFile()
	}
	return file, physical, nil
}

var streamTypes = map[string]string{
	".wav": "audio/wav", ".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
	".m4a": "audio/mp4", ".aac": "audio/aac", ".flac": "audio/flac", ".webm": "video/webm", ".mp4": "video/mp4",
	".mov": "video/quicktime", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".svg": "image/svg+xml", ".pdf": "application/pdf", ".html": "text/html; charset=utf-8",
	".htm": "text/html; charset=utf-8", ".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8",
	".markdown": "text/plain; charset=utf-8", ".json": "application/json; charset=utf-8", ".csv": "text/csv; charset=utf-8",
	".log": "text/plain; charset=utf-8", ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".xls": "application/vnd.ms-excel", ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".ppt": "application/vnd.ms-powerpoint", ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".doc": "application/msword", ".zip": "application/zip",
}

var (
	byteRange     = regexp.MustCompile(`^bytes=([0-9]*)-([0-9]*)$`)
	filenameASCII = regexp.MustCompile(`[^\w.\- ]`)
)

func streamFile(w http.ResponseWriter, r *http.Request, file *os.File, info os.FileInfo, name string, download bool) {
	size := info.Size()
	tag := "\"" + strconv.FormatInt(size, 36) + "-" + strconv.FormatInt(info.ModTime().UnixMilli(), 36) + "\""
	h := w.Header()
	h.Set("ETag", tag)
	h.Set("Cache-Control", "private, no-cache")
	rangeHeader := r.Header.Get("Range")
	if !download && rangeHeader == "" && r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	h.Set("Accept-Ranges", "bytes")
	status := http.StatusOK
	start, end := int64(0), size-1
	if parts := byteRange.FindStringSubmatch(strings.TrimSpace(rangeHeader)); parts != nil && (parts[1] != "" || parts[2] != "") {
		if parts[1] != "" {
			start, _ = strconv.ParseInt(parts[1], 10, 64)
			if parts[2] != "" {
				last, _ := strconv.ParseInt(parts[2], 10, 64)
				end = min(end, last)
			}
		} else {
			suffix, _ := strconv.ParseInt(parts[2], 10, 64)
			start = max(0, size-suffix)
		}
		if start > end {
			h.Set("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		h.Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(size, 10))
		status = http.StatusPartialContent
	}

	contentType := streamTypes[strings.ToLower(filepath.Ext(name))]
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	disposition := "inline"
	if download {
		disposition = "attachment"
	}
	asciiName := filenameASCII.ReplaceAllString(name, "_")
	disposition += "; filename=" + strconv.Quote(asciiName)
	if asciiName != name {
		encoded := mime.FormatMediaType("attachment", map[string]string{"filename": name})
		if _, extension, ok := strings.Cut(encoded, "; filename*="); ok {
			disposition += "; filename*=UTF-8" + strings.TrimPrefix(extension, "utf-8")
		}
	}
	switch contentType {
	case "text/html; charset=utf-8":
		h.Set("Content-Security-Policy", "sandbox allow-scripts allow-popups allow-forms")
	case "image/svg+xml":
		h.Set("Content-Security-Policy", "sandbox; script-src 'none'")
	}
	length := end - start + 1
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", disposition)
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	if r.Method != http.MethodHead && length > 0 {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead && length > 0 {
		_, _ = io.Copy(w, io.NewSectionReader(file, start, length))
	}
}

var (
	imageRowID   = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	widgetToolID = regexp.MustCompile(`^toolu_[A-Za-z0-9_-]{1,74}$`)
)

// Match the field before decoding the row. UUID and tool IDs contain no
// characters that need JSON escaping.
func hasTranscriptField(line, key, quotedValue []byte) bool {
	for {
		_, rest, ok := bytes.Cut(line, key)
		if !ok {
			return false
		}
		line = rest
		if value, ok := bytes.CutPrefix(bytes.TrimLeft(rest, " \t\r"), []byte{':'}); ok &&
			bytes.HasPrefix(bytes.TrimLeft(value, " \t\r"), quotedValue) {
			return true
		}
	}
}

func (f *FileAPI) image(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	row, rawIndex := q.Get("row"), q.Get("n")
	var index int
	var err error
	if rawIndex != "" {
		index, err = strconv.Atoi(rawIndex)
	}
	if err != nil || index < 0 || !imageRowID.MatchString(row) {
		apiError(w, http.StatusNotFound, "NO_SUCH_IMAGE")
		return
	}
	file := f.openTranscript(w, r, q.Get("id"), false)
	if file == nil {
		return
	}
	defer file.Close()

	needle := []byte(strconv.Quote(row))
	var image sessions.ContentBlock
	err = walkTranscript(r.Context(), file, false, func(line []byte) bool {
		if !hasTranscriptField(line, []byte(`"uuid"`), needle) {
			return false
		}
		parsed, ok := sessions.ParseRow(line)
		if !ok || parsed.UUID != row {
			return false
		}
		if pictures := parsed.Pictures(); index < len(pictures) {
			image = pictures[index]
		}
		return true
	})
	if err != nil || image.Source == nil {
		apiError(w, http.StatusNotFound, "NO_SUCH_IMAGE")
		return
	}
	body, err := base64.StdEncoding.DecodeString(image.Source.Data)
	if err != nil {
		body, err = base64.RawStdEncoding.DecodeString(image.Source.Data)
		if err != nil {
			apiError(w, http.StatusNotFound, "NO_SUCH_IMAGE")
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", image.Source.MediaType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Cache-Control", "private, max-age=604800, immutable")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

//go:embed widget.css
var widgetCSS string

//go:embed widget-light.css
var widgetLightCSS string

//go:embed widget-dark.css
var widgetDarkCSS string

func widgetIconStylesheet(sources string) string {
	const iconPath = "/@tabler/icons-webfont@3.34.1/dist/tabler-icons.min.css"
	hosts := strings.Fields(sources)
	switch {
	case slices.Contains(hosts, widgetJSDelivr):
		return widgetJSDelivr + "/npm" + iconPath
	case slices.Contains(hosts, widgetUnpkg):
		return widgetUnpkg + iconPath
	default:
		return ""
	}
}

const widgetResize = `<script>(function(){var t=function(){parent.postMessage({ccdrTall:document.body.scrollHeight},'*')};new ResizeObserver(t).observe(document.body);t()})()</script>`

const widgetActions = `<script>
window.sendPrompt = function(text) {
  if (navigator.userActivation?.isActive !== false) parent.postMessage({type: 'ccdr:sendPrompt', text}, '*');
};
window.openLink = function(url) {
  parent.postMessage({type: 'ccdr:openLink', url}, '*');
};
document.addEventListener('click', function(event) {
  const anchor = event.target.closest?.('a[href]');
  const href = anchor?.getAttribute('href');
  if (href && /^https?:\/\//i.test(href)) {
    event.preventDefault();
    if (event.isTrusted) window.openLink(href);
  }
}, true);
</script>`

func (f *FileAPI) widget(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tool := q.Get("tool")
	if !widgetToolID.MatchString(tool) {
		apiError(w, http.StatusNotFound, "NO_SUCH_WIDGET")
		return
	}
	file := f.openTranscript(w, r, q.Get("id"), false)
	if file == nil {
		return
	}
	defer file.Close()

	needle := []byte(strconv.Quote(tool))
	var code *string
	err := walkTranscript(r.Context(), file, false, func(line []byte) bool {
		if !hasTranscriptField(line, []byte(`"id"`), needle) {
			return false
		}
		row, ok := sessions.ParseRow(line)
		if !ok {
			return false
		}
		for _, b := range row.Blocks() {
			if b.Type != "tool_use" || b.ID != tool {
				continue
			}
			if b.Name == "visualize__show_widget" || strings.HasSuffix(b.Name, "__visualize__show_widget") {
				var input struct {
					Code *string `json:"widget_code"`
				}
				if json.Unmarshal(b.Input, &input) == nil {
					code = input.Code
				}
			}
			return true
		}
		return false
	})
	if err != nil || code == nil {
		apiError(w, http.StatusNotFound, "NO_SUCH_WIDGET")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	var sources string
	if f.widgetScripts != "" {
		sources = " " + f.widgetScripts
	}
	h.Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'"+sources+
		"; style-src 'unsafe-inline'"+sources+"; img-src data: blob:; font-src data:"+sources+
		"; connect-src 'none'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	if r.Method != http.MethodHead {
		theme := widgetLightCSS
		if q.Get("theme") == "dark" {
			theme = widgetDarkCSS
		}
		_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>`)
		_, _ = io.WriteString(w, theme)
		_, _ = io.WriteString(w, widgetCSS)
		_, _ = io.WriteString(w, "</style>")
		if href := widgetIconStylesheet(f.widgetScripts); href != "" {
			// A pending CDN request must not hold up the widget's inline scripts or resize observer.
			_, _ = io.WriteString(w, `<link rel="stylesheet" href="`+href+`" media="print" onload="this.media='all'">`)
		}
		_, _ = io.WriteString(w, "<body>")
		_, _ = io.WriteString(w, widgetActions)
		_, _ = io.WriteString(w, *code)
		_, _ = io.WriteString(w, widgetResize)
	}
}
