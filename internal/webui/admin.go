package webui

import (
	"fmt"
	"io/fs"
	"net/http"
	"strings"
)

// Admin serves the separate control build. The caller wraps it with the
// management listener's Host guard and security headers.
func Admin(dist string) (http.Handler, error) {
	files, err := distFiles(dist)
	if err != nil {
		return nil, err
	}
	dir, err := fs.Lstat(files, "admin")
	if err != nil {
		return nil, fmt.Errorf("load control build: %w", err)
	}
	if !dir.IsDir() {
		return nil, fmt.Errorf("control build is not a directory")
	}
	index, err := fs.Lstat(files, "admin/admin.html")
	if err != nil {
		return nil, fmt.Errorf("load control page: %w", err)
	}
	if !index.Mode().IsRegular() {
		return nil, fmt.Errorf("control page is not a regular file")
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			http.NotFound(w, r)
		case r.URL.Path == "/":
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			http.ServeFileFS(w, r, files, "admin/admin.html")
		default:
			name, ok := strings.CutPrefix(r.URL.Path, "/admin/assets/")
			if !ok || !fs.ValidPath(name) || name == "." || strings.Contains(name, "/") {
				http.NotFound(w, r)
				return
			}
			assets, err := fs.Lstat(files, "admin/assets")
			if err != nil || !assets.IsDir() {
				http.NotFound(w, r)
				return
			}
			file := "admin/assets/" + name
			info, err := fs.Lstat(files, file)
			if err != nil || !info.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			http.ServeFileFS(w, r, files, file)
		}
	}), nil
}
