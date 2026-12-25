package httpapi

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

type fileScope struct{ platform.FileScope }

func (f *FileAPI) fileScope() fileScope {
	return fileScope{platform.NewFileScope(f.uploadsDir, f.claudeConfigDir)}
}

func scopeDenial(err error) *fileFailure {
	var private platform.PrivatePathError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &private):
		return privateFile(string(private))
	default:
		return scopeFailure()
	}
}

func (s fileScope) denial(path string) *fileFailure {
	return scopeDenial(s.Denial(path))
}

func (s fileScope) openedDenial(path, actual string) *fileFailure {
	return scopeDenial(s.OpenedDenial(path, actual))
}

type fileRoots struct {
	order  []string
	exact  map[string]bool
	folded map[string][]string
}

func (r *fileRoots) add(root string) {
	if !filepath.IsAbs(root) {
		return
	}
	root = filepath.Clean(root)
	if r.exact[root] {
		return
	}
	if r.exact == nil {
		r.exact = make(map[string]bool)
		r.folded = make(map[string][]string)
	}
	r.order = append(r.order, root)
	r.exact[root] = true
	key := strings.ToLower(root)
	r.folded[key] = append(r.folded[key], root)
}

// containing searches the candidate's prefixes once. A filesystem identity
// check is only needed for a prefix with the spelling of a known root.
func (r fileRoots) containing(path string) (root, rel string, caseMismatch bool) {
	for ancestor := path; ; ancestor = filepath.Dir(ancestor) {
		if r.exact[ancestor] {
			rel, _ = filepath.Rel(ancestor, path)
			return ancestor, rel, false
		}
		for _, candidate := range r.folded[strings.ToLower(ancestor)] {
			if platform.SameFilePath(candidate, ancestor) {
				rel, _ = filepath.Rel(ancestor, path)
				return candidate, rel, false
			}
			caseMismatch = true
		}
		if filepath.Dir(ancestor) == ancestor {
			return "", "", caseMismatch
		}
	}
}

// absoluteAlias covers alternate directory spellings, including a known
// working folder reached through a symlink. Resolve each root once, and keep
// the requested leaf for OpenWithin to check.
func (s fileScope) absoluteAlias(roots fileRoots, path string) (root, rel string) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", ""
	}
	alternate := filepath.Join(parent, filepath.Base(path))
	for _, candidate := range roots.order {
		actual, err := filepath.EvalSymlinks(candidate)
		if err != nil || s.denial(candidate) != nil || s.openedDenial(candidate, actual) != nil {
			continue
		}
		name, err := filepath.Rel(actual, alternate)
		if err == nil && filepath.IsLocal(name) && (root == "" || len(name) < len(rel)) {
			root, rel = candidate, name
		}
	}
	return root, rel
}

func (s fileScope) nearRoots(working []string) (ancestors, parents fileRoots) {
	if s.Home.Configured == "" {
		return ancestors, parents
	}
	for _, root := range working {
		physical := platform.FilePathForms(root).Physical
		if s.AtOrAboveHome(root) || s.AtOrAboveHome(physical) ||
			s.denial(root) != nil || s.denial(physical) != nil ||
			s.Data.Contains(root) || s.Data.Contains(physical) ||
			s.Claude.Contains(root) || s.Claude.Contains(physical) {
			continue
		}
		for i := range 2 {
			parent := filepath.Dir(root)
			actual := platform.FilePathForms(parent).Physical
			if filepath.Dir(parent) == parent || s.AtOrAboveHome(parent) || s.AtOrAboveHome(actual) ||
				s.denial(parent) != nil || s.openedDenial(parent, actual) != nil {
				break
			}
			ancestors.add(parent)
			if i == 0 {
				parents.add(parent)
			}
			root = parent
		}
	}
	return ancestors, parents
}

func (s fileScope) open(root, rel, path string) (*os.File, string, *fileFailure) {
	if failure := s.denial(path); failure != nil {
		return nil, "", failure
	}
	if s.AtOrAboveHome(root) || s.AtOrAboveHome(path) {
		return nil, "", scopeFailure()
	}
	file, actualRoot, actual, err := platform.OpenWithinPaths(root, rel)
	if errors.Is(err, platform.ErrOutsideRoot) {
		return nil, "", scopeFailure()
	}
	if err != nil {
		return nil, "", missingFile(path)
	}
	if failure := s.openedDenial(root, actualRoot); failure != nil {
		file.Close()
		return nil, "", failure
	}
	if failure := s.openedDenial(path, actual); failure != nil {
		file.Close()
		return nil, "", failure
	}
	return file, actual, nil
}

func (s fileScope) resolveWorkFile(ref, cwd string, known []sessions.Session) (*os.File, string, string, *fileFailure) {
	var roots fileRoots
	roots.add(cwd)
	for _, row := range known {
		roots.add(row.CWD)
	}
	return s.resolve(ref, roots)
}

func (s fileScope) resolve(ref string, roots fileRoots) (*os.File, string, string, *fileFailure) {
	working := roots.order
	roots.add(s.Uploads.Configured)
	roots.add(s.Plans.Configured)
	roots.add(s.Projects.Configured)
	// Support the canonical spelling of configured paths such as /var.
	for _, special := range []platform.PathForms{s.Uploads, s.Plans, s.Projects} {
		roots.add(special.Physical)
	}
	absolute := filepath.IsAbs(ref)
	candidates := []string{filepath.Clean(ref)}
	if !absolute {
		if failure := s.denial(ref); failure != nil {
			return nil, "", "", failure
		}
		candidates = make([]string, 0, len(roots.order))
		for _, root := range roots.order {
			if s.AtOrAboveHome(root) || s.denial(root) != nil {
				continue
			}
			candidates = append(candidates, filepath.Join(root, ref))
		}
	}
	var missing, denied *fileFailure
	for _, path := range candidates {
		root, rel, mismatch := roots.containing(path)
		if root == "" && absolute && !mismatch {
			root, rel = s.absoluteAlias(roots, path)
		}
		if root == "" {
			if mismatch {
				denied = scopeFailure()
			}
			if absolute {
				if failure := s.denial(path); failure != nil {
					denied = failure
				}
			}
			continue
		}
		file, actual, failure := s.open(root, rel, path)
		if failure == nil {
			return file, path, actual, nil
		}
		if failure.Error != "NOT_FOUND" {
			denied = failure
		} else if missing == nil {
			missing = failure
		}
	}
	if denied != nil {
		return nil, "", "", denied
	}
	ancestors, parents := s.nearRoots(working)
	if absolute && missing == nil {
		path := candidates[0]
		if root, rel, _ := ancestors.containing(path); root != "" {
			file, actual, failure := s.open(root, rel, path)
			if failure != nil && failure.Error != "NOT_FOUND" {
				return nil, "", "", failure
			}
			if file != nil {
				child, _, nested := strings.Cut(filepath.ToSlash(rel), "/")
				if !nested || fileBelowSibling(actual, root, child) {
					return file, path, actual, nil
				}
				file.Close()
			}
		}
	} else if !absolute && filepath.IsLocal(ref) {
		if file, path, failure := s.siblingFile(ref, roots, ancestors, parents); file != nil || failure != nil {
			return file, path, path, failure
		}
	}
	if missing != nil {
		return nil, "", "", missing
	}
	return nil, "", "", scopeFailure()
}

func (s fileScope) siblingFile(ref string, roots, ancestors, parents fileRoots) (*os.File, string, *fileFailure) {
	var winner *os.File
	var paths []string
	try := func(root, relative, child string) {
		if len(paths) == 10 {
			return
		}
		file, actual, _ := s.open(root, relative, filepath.Join(root, relative))
		if file == nil {
			return
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || slices.Contains(paths, actual) {
			file.Close()
			return
		}
		if knownRoot, _, mismatch := roots.containing(actual); knownRoot == "" && mismatch {
			file.Close()
			return
		}
		if child != "" && !fileBelowSibling(actual, root, child) {
			file.Close()
			return
		}
		paths = append(paths, actual)
		if winner == nil {
			winner = file
		} else {
			file.Close()
		}
	}
	relative := filepath.Clean(ref)
	child, _, nested := strings.Cut(filepath.ToSlash(relative), "/")
	if !nested {
		child = ""
	}
	for _, root := range ancestors.order {
		try(root, relative, child)
	}
	for _, parent := range parents.order {
		dir, _, _ := s.open(parent, ".", parent)
		if dir == nil {
			continue
		}
		entries, _ := dir.ReadDir(maxPreviewItems)
		dir.Close()
		for _, entry := range entries {
			if entry.IsDir() {
				try(parent, filepath.Join(entry.Name(), relative), entry.Name())
			}
		}
	}
	switch len(paths) {
	case 0:
		return nil, "", nil
	case 1:
		return winner, paths[0], nil
	default:
		winner.Close()
		return nil, "", &fileFailure{Error: "AMBIGUOUS", Path: ref, Candidates: paths,
			Message: "More than one project has a file at that path; open it by its full path."}
	}
}

// A sibling discovered under a search root cannot redirect to another child.
func fileBelowSibling(actual, root, child string) bool {
	parent, err := platform.OpenWithin(root, ".")
	if err != nil {
		return false
	}
	defer parent.Close()
	parentPath, err := platform.FilePath(parent)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(filepath.Join(parentPath, child), actual)
	return err == nil && filepath.IsLocal(rel)
}

func (s fileScope) directoryDenial(root, path string) *fileFailure {
	for _, name := range []string{root, path} {
		if failure := s.denial(name); failure != nil {
			return failure
		}
		if s.AtOrAboveHome(name) {
			return scopeFailure()
		}
	}
	actualRoot := platform.FilePathForms(root).Physical
	actual := platform.FilePathForms(path).Physical
	if failure := s.openedDenial(root, actualRoot); failure != nil {
		return failure
	}
	if failure := s.openedDenial(path, actual); failure != nil {
		return failure
	}
	if rel, err := filepath.Rel(actualRoot, actual); err != nil || !filepath.IsLocal(rel) {
		return scopeFailure()
	}
	return nil
}
