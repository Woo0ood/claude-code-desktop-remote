// Package webui serves the phone client and its assets.
package webui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"

	"ccdr/web"
)

func New(dist string, require func(http.Handler) http.Handler) (http.Handler, error) {
	distFS, err := clientFiles(dist)
	if err != nil {
		return nil, err
	}

	files := phoneFS{distFS}
	static := http.FileServerFS(files)
	indexPage := require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		req := r.Clone(r.Context())
		req.URL.Path, req.URL.RawPath = "/", ""
		static.ServeHTTP(w, req)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if isAdminPath(name) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if name == "" {
			indexPage.ServeHTTP(w, r)
			return
		}
		if !fs.ValidPath(strings.TrimSuffix(name, "/")) || name == "." {
			http.NotFound(w, r)
			return
		}
		if name != "index.html" {
			if file, err := fs.Stat(files, name); err == nil && file.Mode().IsRegular() {
				if name == "manifest.webmanifest" {
					w.Header().Set("Content-Type", "application/manifest+json")
				}
				static.ServeHTTP(w, r)
				return
			}
			rootAsset := !strings.Contains(name, "/") && path.Ext(name) != ""
			if name == "assets" || strings.HasPrefix(name, "assets/") || rootAsset {
				http.NotFound(w, r)
				return
			}
		}
		indexPage.ServeHTTP(w, r)
	}), nil
}

type phoneFS struct{ files fs.FS }

func (f phoneFS) Open(name string) (fs.File, error) {
	if isAdminPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return f.files.Open(name)
}

func isAdminPath(name string) bool {
	root, _, _ := strings.Cut(name, "/")
	return strings.EqualFold(root, "admin")
}

func distFiles(dist string) (fs.FS, error) {
	if dist != "" {
		return os.DirFS(dist), nil
	}
	return fs.Sub(web.Dist, "dist")
}

func clientFiles(dist string) (fs.FS, error) {
	files, err := distFiles(dist)
	if err != nil {
		return nil, err
	}
	index, err := fs.Stat(files, "index.html")
	if err != nil {
		return nil, fmt.Errorf("load web client index: %w", err)
	}
	if !index.Mode().IsRegular() {
		return nil, fmt.Errorf("web client index is not a regular file")
	}
	return files, nil
}

// BuildVersion reports a digest of the served HTML, JavaScript and CSS. A disk
// build can be replaced while CCDR is running.
func BuildVersion(dist string) (func() string, error) {
	files, err := clientFiles(dist)
	if err != nil {
		return nil, err
	}
	type asset struct {
		info   fs.FileInfo
		digest []byte
	}
	var mu sync.Mutex
	var version string
	previous := make(map[string]asset)
	update := func() error {
		hash := sha256.New()
		current := make(map[string]asset)
		err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if isAdminPath(name) {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			switch strings.ToLower(path.Ext(name)) {
			case ".html", ".js", ".mjs", ".css":
			default:
				return nil
			}
			info, err := fs.Stat(files, name)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			item := previous[name]
			if item.info == nil || !os.SameFile(info, item.info) || info.Size() != item.info.Size() ||
				!info.ModTime().Equal(item.info.ModTime()) {
				file, err := files.Open(name)
				if err != nil {
					return err
				}
				content := sha256.New()
				_, err = io.Copy(content, file)
				_ = file.Close()
				if err != nil {
					return err
				}
				item = asset{info, content.Sum(nil)}
			}
			current[name] = item
			_, _ = io.WriteString(hash, name+"\x00")
			_, _ = hash.Write(item.digest)
			return nil
		})
		if err == nil {
			previous, version = current, hex.EncodeToString(hash.Sum(nil)[:5])
		}
		return err
	}
	if err := update(); err != nil {
		return nil, fmt.Errorf("hash web client build: %w", err)
	}
	if dist == "" {
		return func() string { return version }, nil
	}
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		_ = update()
		return version
	}, nil
}
