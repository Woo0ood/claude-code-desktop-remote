package platform

import (
	"path/filepath"
	"regexp"
	"strings"
)

var secretName = regexp.MustCompile(`(?i)(^|[._-])(credentials?|secrets?|tokens?)([._-]|$)|^\.env(\..*)?$|^\.(envrc|npmrc|pypirc|pgpass|netrc)$|\.(keychain-db|pem|key|p12|pfx)$|^id_|_(rsa|ed25519)$|^credentials|^hosts\.yml$`)

type PathForms struct{ Configured, Physical string }

func FilePathForms(path string) PathForms {
	if path == "" {
		return PathForms{}
	}
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		physical = path
	}
	return PathForms{path, physical}
}

// foldedRelative is used for privacy checks on both case-sensitive and
// case-insensitive volumes. It does not grant filesystem access.
func foldedRelative(root, path string) (string, bool) {
	if root == "" || path == "" {
		return "", false
	}
	root = filepath.ToSlash(filepath.Clean(root))
	path = filepath.ToSlash(filepath.Clean(path))
	if strings.EqualFold(root, path) {
		return ".", true
	}
	return strings.CutPrefix(strings.ToLower(path), strings.ToLower(strings.TrimSuffix(root, "/"))+"/")
}

func (p PathForms) Contains(path string) bool {
	_, lexical := foldedRelative(p.Configured, path)
	_, physical := foldedRelative(p.Physical, path)
	return lexical || physical
}

type FileScope struct {
	Home, Data, Uploads, Claude PathForms
	Plans, Projects             PathForms
}

func NewFileScope(uploads, claude string) FileScope {
	home := HomeDir()
	if home != "" {
		home, _ = filepath.Abs(home)
	}
	s := FileScope{Home: FilePathForms(home), Claude: FilePathForms(claude)}
	if uploads != "" {
		s.Data = FilePathForms(filepath.Dir(uploads))
		s.Uploads = PathForms{uploads, filepath.Join(s.Data.Physical, filepath.Base(uploads))}
	}
	if claude != "" {
		s.Plans = PathForms{filepath.Join(s.Claude.Configured, "plans"), filepath.Join(s.Claude.Physical, "plans")}
		s.Projects = PathForms{filepath.Join(s.Claude.Configured, "projects"), filepath.Join(s.Claude.Physical, "projects")}
	}
	return s
}

type PrivatePathError string

func (e PrivatePathError) Error() string { return "private path: " + string(e) }

func (s FileScope) Denial(path string) error {
	clean := filepath.Clean(path)
	parts := strings.TrimPrefix(clean, filepath.VolumeName(clean))
	for part := range strings.SplitSeq(filepath.ToSlash(parts), "/") {
		// Windows aliases trailing dots/spaces and uses ':' for data streams.
		if secretName.MatchString(part) || (filepath.Separator == '\\' && part != "." && part != ".." &&
			(strings.ContainsRune(part, ':') || strings.TrimRight(part, ". ") != part)) {
			return PrivatePathError(path)
		}
	}
	if s.Claude.Contains(path) && !s.Plans.Contains(path) && !s.Projects.Contains(path) {
		return PrivatePathError(path)
	}
	if s.Data.Contains(path) && !s.Uploads.Contains(path) {
		return PrivatePathError(path)
	}
	for _, home := range []string{s.Home.Configured, s.Home.Physical} {
		if rel, ok := foldedRelative(home, path); ok {
			first, _, _ := strings.Cut(rel, "/")
			switch first {
			case ".ssh", ".gnupg", ".aws", ".config", ".docker", ".kube", "library", ".claude.json":
				return PrivatePathError(path)
			}
			if (first == ".ccdr" || strings.HasPrefix(first, ".ccdr-")) && !s.Uploads.Contains(path) {
				return PrivatePathError(path)
			}
		}
	}
	return nil
}

func (s FileScope) AtOrAboveHome(path string) bool {
	_, lexical := foldedRelative(path, s.Home.Configured)
	_, physical := foldedRelative(path, s.Home.Physical)
	return lexical || physical || filepath.Dir(path) == path
}

func (s FileScope) OpenedDenial(path, actual string) error {
	if failure := s.Denial(actual); failure != nil {
		return failure
	}
	if s.AtOrAboveHome(actual) {
		return ErrOutsideRoot
	}
	for _, restricted := range []PathForms{s.Uploads, s.Plans, s.Projects} {
		if restricted.Contains(path) {
			if _, ok := foldedRelative(restricted.Physical, actual); !ok {
				return ErrOutsideRoot
			}
		}
	}
	return nil
}

func (s FileScope) VisibleEntry(dir, physicalDir, name string, link bool) bool {
	path := filepath.Join(dir, name)
	actual := filepath.Join(physicalDir, name)
	if s.Denial(path) != nil || s.Denial(actual) != nil {
		return false
	}
	if link {
		target, err := filepath.EvalSymlinks(actual)
		return err == nil && s.OpenedDenial(path, target) == nil
	}
	return true
}
