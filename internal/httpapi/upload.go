package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"ccdr/internal/auth"
	"ccdr/internal/platform"
	"unicode/utf8"
)

const (
	uploadDir       = "uploads"
	maxUploadName   = 120
	uploadTimestamp = "2006-01-02T15-04-05"
	uploadTagPrefix = "ccdr-web-w"
	uploadClientTag = uploadTagPrefix + `[0-9a-f]{24}_`
)

var (
	unsafeUploadName   = regexp.MustCompile(`[^\w.-]`)
	clientUploadName   = regexp.MustCompile(`^` + uploadClientTag + `([\w.-]+)$`)
	temporaryUpload    = regexp.MustCompile(`^\.upload-[0-9a-f]{24}\.part$`)
	publishedUpload    = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d_` + uploadClientTag + `[\w.-]{1,120}$`)
	errUploadStopped   = errors.New("the upload stopped before the whole file arrived")
	errUploadDirectory = errors.New("uploads directory changed or is not a directory")
)

// UploadAPI stores attachments under the CCDR data directory.
type UploadAPI struct {
	home       string
	startupErr error
	mu         sync.Mutex
	usage      map[string]*uploadUsage
}

type uploadUsage struct {
	ends     time.Time
	bytes    int64
	reserved int64
	inFlight int
}

func NewUploadAPI(home string) *UploadAPI {
	a := &UploadAPI{home: absoluteFilePath(home), usage: make(map[string]*uploadUsage)}
	a.startupErr = a.sweep()
	return a
}

// Dir is the folder published uploads live in.
func (a *UploadAPI) Dir() string { return filepath.Join(a.home, uploadDir) }

// StartupError reports a failed sweep of partial uploads from a previous process.
func (a *UploadAPI) StartupError() error { return a.startupErr }

func (a *UploadAPI) sweep() error {
	home, err := os.OpenRoot(a.home)
	if err != nil {
		return err
	}
	defer home.Close()
	dir, _, err := openUploadDirectory(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && temporaryUpload.MatchString(entry.Name()) {
			if err := dir.Remove(entry.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *UploadAPI) reserve(id string, length int64) (*uploadUsage, int64, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for id, usage := range a.usage {
		if usage.inFlight == 0 && !now.Before(usage.ends) {
			delete(a.usage, id)
		}
	}
	usage := a.usage[id]
	if usage == nil {
		usage = &uploadUsage{ends: now.Add(deviceUploadWindow)}
		a.usage[id] = usage
	}
	if usage.inFlight >= deviceUploadsInFlight {
		return nil, 0, "UPLOADS_IN_FLIGHT"
	}
	available := deviceUploadBytes - usage.bytes - usage.reserved
	budget := min(available, int64(maxUploadBytes))
	if length >= 0 {
		budget = length
	}
	if available <= 0 || budget > available {
		return nil, 0, "UPLOAD_QUOTA_EXCEEDED"
	}
	usage.reserved += budget
	usage.inFlight++
	return usage, budget, ""
}

type uploadMeter struct {
	io.Reader
	bytes int64
}

func (m *uploadMeter) Read(buf []byte) (int, error) {
	n, err := m.Reader.Read(buf)
	m.bytes += int64(n)
	return n, err
}

// Routes supplies the upload route for the authenticated phone mux.
func (a *UploadAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{"POST /api/upload": a.upload}
}

func (a *UploadAPI) upload(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/octet-stream" {
		apiError(w, http.StatusBadRequest, "expected application/octet-stream")
		return
	}
	const tooLarge = "That file is over 95 MB, the most one upload can carry."
	if r.ContentLength > maxUploadBytes {
		apiError(w, http.StatusRequestEntityTooLarge, tooLarge)
		return
	}
	device, ok := auth.DeviceFromContext(r.Context())
	if !ok {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if a.startupErr != nil {
		apiError(w, http.StatusInternalServerError, "could not prepare the upload directory")
		return
	}
	usage, budget, reason := a.reserve(device.ID, r.ContentLength)
	if reason != "" {
		apiError(w, http.StatusTooManyRequests, reason)
		return
	}
	body := http.MaxBytesReader(w, r.Body, budget)
	defer body.Close()
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadReadTimeout))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	meter := &uploadMeter{Reader: body}
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		usage.inFlight--
		usage.reserved -= budget
		usage.bytes += meter.bytes
	}()
	name := sanitizedUploadName(r.Header.Get("X-Filename"))
	path, size, err := a.saveUpload(r.Context(), name, meter, r.ContentLength)
	var limit *http.MaxBytesError
	switch {
	case err == nil:
		fileJSONResponse(w, http.StatusOK, struct {
			OK    bool   `json:"ok"`
			Path  string `json:"path"`
			Bytes int64  `json:"bytes"`
		}{true, path, size})
	case errors.As(err, &limit) && r.ContentLength < 0 && budget < maxUploadBytes:
		apiError(w, http.StatusTooManyRequests, "UPLOAD_QUOTA_EXCEEDED")
	case errors.As(err, &limit) && budget == maxUploadBytes:
		apiError(w, http.StatusRequestEntityTooLarge, tooLarge)
	case errors.As(err, &limit), errors.Is(err, errUploadStopped), r.Context().Err() != nil:
		apiError(w, http.StatusBadRequest, errUploadStopped.Error())
	default:
		apiError(w, http.StatusInternalServerError, "could not save the upload")
	}
}

func sanitizedUploadName(name string) string {
	if name == "" {
		return "upload.bin"
	}
	name = unsafeUploadName.ReplaceAllString(name, "_")
	name = name[:min(len(name), maxUploadName)]
	// The client strips this tag to display the original name. Replace its tag
	// with the server's unique tag so same-name uploads still display correctly.
	if match := clientUploadName.FindStringSubmatch(name); match != nil {
		return match[1]
	}
	return name
}

func (a *UploadAPI) saveUpload(ctx context.Context, name string, body io.Reader, length int64) (string, int64, error) {
	if !validAttachmentPath(a.home) {
		return "", 0, errUploadDirectory
	}
	home, err := os.OpenRoot(a.home)
	if err != nil {
		return "", 0, err
	}
	defer home.Close()
	if err := home.Mkdir(uploadDir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", 0, err
	}
	dir, info, err := openUploadDirectory(home)
	if err != nil {
		return "", 0, err
	}
	defer dir.Close()

	var nonce [12]byte
	rand.Read(nonce[:])
	tag := fmt.Sprintf("%x", nonce)
	partName := ".upload-" + tag + ".part"
	file, err := dir.OpenFile(partName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer dir.Remove(partName)
	defer file.Close()
	size, err := io.Copy(file, body)
	if err != nil {
		return "", 0, errors.Join(errUploadStopped, err)
	}
	if length >= 0 && size != length {
		return "", 0, errUploadStopped
	}
	if err := file.Sync(); err != nil {
		return "", 0, err
	}
	written, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	if err := file.Close(); err != nil {
		return "", 0, err
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if err := checkUploadDirectory(home, info); err != nil {
		return "", 0, err
	}

	finalName := time.Now().UTC().Format(uploadTimestamp) + "_" + uploadTagPrefix + tag + "_" + name
	// Linking the closed file publishes it atomically and fails if the final
	// name already exists. Both operations use the same pinned directory.
	if err := dir.Link(partName, finalName); err != nil {
		return "", 0, err
	}
	published := false
	defer func() {
		if !published {
			_ = dir.Remove(finalName)
		}
	}()
	if err := dir.Remove(partName); err != nil {
		return "", 0, err
	}
	directory, err := dir.Open(".")
	if err != nil {
		return "", 0, err
	}
	defer directory.Close()
	if err := platform.SyncDir(directory); err != nil {
		return "", 0, err
	}
	if err := checkUploadDirectory(home, info); err != nil {
		return "", 0, err
	}
	final, err := dir.Lstat(finalName)
	if err != nil {
		return "", 0, err
	}
	if !os.SameFile(final, written) {
		return "", 0, errUploadStopped
	}
	published = true
	return filepath.Join(a.home, uploadDir, finalName), size, nil
}

// Resolve validates published upload paths for SendAPI in the supplied order.
// Call it again at each delivery attempt because paths can change on disk.
func (a *UploadAPI) Resolve(ctx context.Context, paths []string) ([]string, error) {
	if err := ctx.Err(); err != nil || len(paths) == 0 {
		return nil, err
	}
	home, err := os.OpenRoot(a.home)
	if err != nil {
		return nil, err
	}
	defer home.Close()
	dir, info, err := openUploadDirectory(home)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	fullDir := filepath.Join(a.home, uploadDir)
	resolved := make([]string, 0, len(paths))
	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := filepath.Base(path)
		if path != filepath.Join(fullDir, name) || !validAttachmentPath(path) || !publishedUpload.MatchString(name) {
			return nil, fmt.Errorf("attachment %d is not a published upload", i+1)
		}
		// Like the file viewer, scope lookup to an open directory. Lstat also
		// rejects links to other uploads because SendAPI receives a path.
		file, err := dir.Lstat(name)
		if err != nil || !file.Mode().IsRegular() {
			return nil, fmt.Errorf("attachment %d is not a regular upload file", i+1)
		}
		resolved = append(resolved, path)
	}
	if err := checkUploadDirectory(home, info); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return resolved, nil
}

func validAttachmentPath(path string) bool {
	return utf8.ValidString(path) && strings.IndexFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) == -1
}

func openUploadDirectory(home *os.Root) (*os.Root, os.FileInfo, error) {
	dir, err := home.OpenRoot(uploadDir)
	if err != nil {
		return nil, nil, err
	}
	info, err := dir.Stat(".")
	if err == nil {
		err = checkUploadDirectory(home, info)
	}
	if err != nil {
		dir.Close()
		return nil, nil, err
	}
	return dir, info, nil
}

func checkUploadDirectory(home *os.Root, expected os.FileInfo) error {
	info, err := home.Lstat(uploadDir)
	if err != nil {
		return err
	}
	if !info.IsDir() || !os.SameFile(info, expected) {
		return errUploadDirectory
	}
	return nil
}
