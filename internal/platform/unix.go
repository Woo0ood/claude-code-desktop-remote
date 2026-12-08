//go:build darwin || linux

package platform

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
)

type unixPlatform struct {
	// The crash test can interrupt this write after a real partial write.
	writeFile func(*os.File, []byte) (int, error)
	syncDir   func(*os.File) error
}

// Current returns the platform implementation for this build.
func Current() Platform {
	return unixPlatform{writeFile: (*os.File).Write}
}

// ShutdownContext is canceled when the OS asks the server to stop.
func ShutdownContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), shutdownSignals()...)
}

func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}

// Restart replaces the running process with the same executable, arguments and environment.
func Restart() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(executable, os.Args, os.Environ())
}

func (unixPlatform) DataDir() string {
	return homePath(".ccdr")
}

func (unixPlatform) ClaudeConfigDir() string {
	return homePath(".claude")
}

func homePath(parts ...string) string {
	home := HomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(append([]string{home}, parts...)...)
}

// HomeDir returns the user's configured home even in a launch environment without HOME.
func HomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		account, err := user.Current()
		if err != nil || account.HomeDir == "" {
			return ""
		}
		home = account.HomeDir
	}
	return home
}

func (unixPlatform) Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	// gh has no native -C option. Translate the platform repository scope
	// to a process working directory before starting the native command.
	if name == "gh" && len(args) >= 2 && args[0] == "-C" {
		cmd := exec.CommandContext(ctx, name, args[2:]...)
		cmd.Dir = args[1]
		return cmd
	}
	return exec.CommandContext(ctx, name, args...)
}

func (unixPlatform) ValidName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

func (p unixPlatform) SafeWrite(path string, data []byte) error {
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

	n, err := p.writeFile(tmp, data)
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
	syncDir := p.syncDir
	if syncDir == nil {
		syncDir = (*os.File).Sync
	}
	if err := syncDir(dir); err != nil {
		// The rename already published the data. Callers must publish it in memory too.
		log.Printf("sync directory %q after replacing %q: %v", dirPath, path, err)
	}
	return nil
}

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

func (unixPlatform) OpenWithin(root, name string) (*os.File, error) {
	return OpenWithin(root, name)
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
	for part := range strings.SplitSeq(name, "/") {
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

	file, err := scoped.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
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
		file, err = scoped.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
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

// OpenSentFile pins an authorized path and rejects redirection through a link.
func OpenSentFile(path string) (*os.File, error) {
	file, err := OpenWithin("/", strings.TrimPrefix(path, "/"))
	if err != nil {
		return nil, err
	}
	actual, err := FilePath(file)
	if err != nil {
		file.Close()
		return nil, err
	}
	if actual != sentFilePath(path) {
		file.Close()
		return nil, ErrOutsideRoot
	}
	return file, nil
}
