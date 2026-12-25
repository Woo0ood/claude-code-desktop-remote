//go:build darwin || linux

package platform

import (
	"context"
	"errors"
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
	return safeWriteFile(path, data, p.writeFile, p.syncDir)
}

func (unixPlatform) OpenWithin(root, name string) (*os.File, error) {
	return OpenWithin(root, name)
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

// unixProcessGroup starts commands in their own process group so a timeout can
// stop the whole tree, and reports which helpers differ on Unix.
const (
	openRootFlags      = os.O_RDONLY | syscall.O_NONBLOCK
	OpenNoFollowFlags  = syscall.O_NONBLOCK | syscall.O_NOFOLLOW
	nullDevice         = "/dev/null"
	falseCommand       = "/usr/bin/false"
)

func SingleLink(_ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

func ProcessExists(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func SetupProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func KillProcessGroup(cmd *exec.Cmd) error {
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if err == syscall.ESRCH {
		return os.ErrProcessDone
	}
	return err
}

func IsNotDir(err error) bool {
	return errors.Is(err, syscall.ENOTDIR)
}

// SyncDir flushes a directory entry update to disk.
func SyncDir(dir *os.File) error {
	return dir.Sync()
}
