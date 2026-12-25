package platform

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var directoryDrive = regexp.MustCompile(`^[A-Za-z]:`)

// SessionDirectory resolves relative names under cwd and absolute names under
// one of the session's roots. The caller still needs to check physical scope.
func SessionDirectory(cwd string, additional []string, path string) (root, relative string, ok bool) {
	path = filepath.ToSlash(path)
	if strings.ContainsAny(path, "\\\x00") || (directoryDrive.MatchString(path) && !filepath.IsAbs(path)) ||
		(filepath.Separator == '\\' && strings.HasPrefix(path, "/")) ||
		slices.Contains(strings.Split(path, "/"), "..") {
		return "", "", false
	}
	if !filepath.IsAbs(path) {
		return cwd, filepath.Clean(path), true
	}
	if relative, err := RelativeWithin(cwd, path); err == nil {
		return cwd, relative, true
	}
	for _, dir := range additional {
		if relative, err := RelativeWithin(dir, path); err == nil {
			return dir, relative, true
		}
	}
	return "", "", false
}

type DirectoryEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDirectory bool   `json:"isDirectory"`
	Link        bool   `json:"link"`
}

// ListProjectDirectory checks the opened directory and each symlink against
// the same root descriptor so entries cannot refer to a sibling project.
func ListProjectDirectory(ctx context.Context, root, relative, uploads, claude string) ([]DirectoryEntry, error) {
	scope := NewFileScope(uploads, claude)
	name := filepath.Join(root, relative)
	for _, path := range []string{root, name} {
		if err := scope.Denial(path); err != nil {
			return nil, err
		}
		if scope.AtOrAboveHome(path) {
			return nil, ErrOutsideRoot
		}
	}
	if !filepath.IsAbs(root) {
		return nil, ErrOutsideRoot
	}
	scoped, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer scoped.Close()
	dir, physicalRoot, physical, err := OpenWithinRootPaths(scoped, relative)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err := scope.OpenedDenial(root, physicalRoot); err != nil {
		return nil, err
	}
	if err := scope.OpenedDenial(name, physical); err != nil {
		return nil, err
	}
	out := []DirectoryEntry{}
	system := Current()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := dir.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, entry := range entries {
			path := filepath.Join(name, entry.Name())
			link := entry.Type()&os.ModeSymlink != 0
			if !system.ValidName(entry.Name()) || strings.ContainsRune(entry.Name(), '\\') ||
				scope.Denial(path) != nil || scope.Denial(filepath.Join(physical, entry.Name())) != nil {
				continue
			}
			isDir := entry.IsDir()
			if link {
				target, _, actual, err := OpenWithinRootPaths(scoped, filepath.Join(relative, entry.Name()))
				if err != nil {
					continue
				}
				info, err := target.Stat()
				target.Close()
				if err != nil || scope.OpenedDenial(path, actual) != nil {
					continue
				}
				isDir = info.IsDir()
			} else if !isDir && !entry.Type().IsRegular() {
				continue
			}
			out = append(out, DirectoryEntry{entry.Name(), path, isDir, link})
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	slices.SortFunc(out, func(a, b DirectoryEntry) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}
