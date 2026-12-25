package platform

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SameFilePath compares two paths using the volume's file identity.
func SameFilePath(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

// RelativeWithin maps an absolute path to a root-relative name. The returned
// name must still be opened through OpenWithin to enforce containment.
func RelativeWithin(root, path string) (string, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return "", ErrOutsideRoot
	}
	if relative, err := scopedRelative(root, path); err == nil {
		return relative, nil
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	// Let the filesystem compare ancestor names, including case and mount aliases.
	for ancestor := filepath.Clean(path); ; ancestor = filepath.Dir(ancestor) {
		if found, err := os.Stat(ancestor); err == nil && os.SameFile(info, found) {
			return filepath.Rel(ancestor, path)
		}
		if filepath.Dir(ancestor) == ancestor {
			return "", ErrOutsideRoot
		}
	}
}

func scopedRelative(root, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", ErrOutsideRoot
	}
	return rel, nil
}

// OpenWithin returns a descriptor for a regular file or directory under root.
func OpenWithin(root, name string) (*os.File, error) {
	file, _, _, err := OpenWithinPaths(root, name)
	return file, err
}

// OpenWithinPaths also returns the kernel's paths for the opened root and file.
func OpenWithinPaths(root, name string) (*os.File, string, string, error) {
	if !filepath.IsAbs(root) || !validRootName(name) {
		return nil, "", "", ErrOutsideRoot
	}
	scoped, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", "", err
	}
	defer scoped.Close()

	return openWithinRootPaths(scoped, name)
}

// OpenWithinRootPaths uses a caller's open root so any directory identity
// checks apply to the same descriptor used to open the file.
func OpenWithinRootPaths(scoped *os.Root, name string) (*os.File, string, string, error) {
	if !validRootName(name) {
		return nil, "", "", ErrOutsideRoot
	}
	return openWithinRootPaths(scoped, name)
}

func validRootName(name string) bool {
	if !filepath.IsLocal(name) || strings.ContainsRune(name, 0) {
		return false
	}
	for part := range strings.SplitSeq(filepath.ToSlash(name), "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func openWithinRootPaths(scoped *os.Root, name string) (*os.File, string, string, error) {
	rootFile, err := scoped.Open(".")
	if err != nil {
		return nil, "", "", err
	}
	defer rootFile.Close()

	file, err := scoped.OpenFile(name, openRootFlags, 0)
	// os.Root rejects absolute symlinks. An absolute link with a target inside
	// the same root can be reopened by its resolved relative path.
	if rootEscape(err) {
		real, resolveErr := filepath.EvalSymlinks(filepath.Join(scoped.Name(), name))
		if resolveErr != nil {
			return nil, "", "", ErrOutsideRoot
		}
		realRoot, rootErr := FilePath(rootFile)
		if rootErr != nil {
			return nil, "", "", rootErr
		}
		rel, relErr := scopedRelative(realRoot, real)
		if relErr != nil {
			return nil, "", "", relErr
		}
		file, err = scoped.OpenFile(rel, openRootFlags, 0)
		if rootEscape(err) {
			return nil, "", "", ErrOutsideRoot
		}
	}
	if err != nil {
		return nil, "", "", err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, "", "", err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		file.Close()
		return nil, "", "", errors.New("path is not a regular file or directory")
	}

	realRoot, rootErr := FilePath(rootFile)
	realFile, fileErr := FilePath(file)
	if err := errors.Join(rootErr, fileErr); err != nil {
		file.Close()
		return nil, "", "", err
	}
	if _, err := scopedRelative(realRoot, realFile); err != nil {
		file.Close()
		return nil, "", "", err
	}
	return file, realRoot, realFile, nil
}

// os.Root does not export its path escape error.
func rootEscape(err error) bool {
	var pathErr *os.PathError
	return errors.As(err, &pathErr) && pathErr.Err.Error() == "path escapes from parent"
}

// SafeWriteFile atomically replaces path with data through a temporary file in
// the same directory.
func safeWriteFile(path string, data []byte, writeFile func(*os.File, []byte) (int, error), syncDir func(*os.File) error) error {
	dirPath := filepath.Dir(path)
	dir, err := os.Open(dirPath)
	if err != nil {
		return err
	}
	defer dir.Close()

	tmp, err := os.CreateTemp(dirPath, ".ccdr-write-*")
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()

	n, err := writeFile(tmp, data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	renamed = true
	if syncDir == nil {
		syncDir = (*os.File).Sync
	}
	if err := syncDir(dir); err != nil {
		// The rename already published the data. Callers must publish it in memory too.
		log.Printf("sync directory %q after replacing %q: %v", dirPath, path, err)
	}
	return nil
}

// samePath compares two cleaned paths, ignoring case on Windows.
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	return runtime.GOOS == "windows" && strings.EqualFold(a, b)
}
