//go:build windows

package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type windowsPlatform struct {
	writeFile func(*os.File, []byte) (int, error)
}

// Current returns the platform implementation for this build.
func Current() Platform {
	return windowsPlatform{writeFile: (*os.File).Write}
}

// ShutdownContext is canceled when the OS asks the server to stop.
func ShutdownContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

// Restart starts the same executable with the same arguments and environment
// after this process exits. The replacement tolerates the brief window where
// the old process still holds the listening sockets (see listenWithRetry).
func Restart() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(executable, os.Args[1:]...)
	cmd.Env = append(os.Environ(), "CCDR_RESTART_CHILD=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}

func (windowsPlatform) DataDir() string {
	return homePath(".ccdr")
}

// ClaudeAppDir returns the Electron user-data directory of the installed
// Claude Desktop. Official accounts use %APPDATA%\Claude; third-party
// inference mode (CC Switch and Configure Third-Party Inference) runs the app
// with --user-data-dir=%LOCALAPPDATA%\Claude-3p. When both exist, the profile
// with the latest session record wins.
func (windowsPlatform) ClaudeAppDir() string {
	return activeClaudeAppDir([]string{roamingPath("Claude"), localPath("Claude-3p")})
}

func (windowsPlatform) ClaudeConfigDir() string {
	return homePath(".claude")
}

func localPath(parts ...string) string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = homePath("AppData", "Local")
	}
	if base == "" {
		return ""
	}
	return filepath.Join(append([]string{base}, parts...)...)
}

func roamingPath(parts ...string) string {
	base := os.Getenv("APPDATA")
	if base == "" {
		base = homePath("AppData", "Roaming")
	}
	if base == "" {
		return ""
	}
	return filepath.Join(append([]string{base}, parts...)...)
}

func homePath(parts ...string) string {
	home := HomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(append([]string{home}, parts...)...)
}

// HomeDir returns the user's profile directory.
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

func (windowsPlatform) Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	// gh has no native -C option. Translate the platform repository scope
	// to a process working directory before starting the native command.
	if name == "gh" && len(args) >= 2 && args[0] == "-C" {
		cmd := exec.CommandContext(ctx, name, args[2:]...)
		cmd.Dir = args[1]
		return cmd
	}
	return exec.CommandContext(ctx, name, args...)
}

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func (windowsPlatform) ValidName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `<>:"/\|?*`) {
		return false
	}
	for _, r := range name {
		if r < 0x20 {
			return false
		}
	}
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	if windowsReservedNames[strings.ToUpper(base)] {
		return false
	}
	return true
}

func (p windowsPlatform) SafeWrite(path string, data []byte) error {
	// Windows has no directory fsync and os.Rename replaces an existing file.
	return safeWriteFile(path, data, p.writeFile, func(*os.File) error { return nil })
}

func (windowsPlatform) OpenWithin(root, name string) (*os.File, error) {
	return OpenWithin(root, name)
}

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	user32                       = syscall.NewLazyDLL("user32.dll")
	procGetFinalPathNameByHandle = kernel32.NewProc("GetFinalPathNameByHandleW")
	procGetTickCount             = kernel32.NewProc("GetTickCount")
	procGetLastInputInfo         = user32.NewProc("GetLastInputInfo")
)

// FilePath returns the final path of an already opened file.
func FilePath(file *os.File) (string, error) {
	conn, err := file.SyscallConn()
	if err != nil {
		return "", err
	}
	var path string
	var callErr error
	controlErr := conn.Control(func(fd uintptr) {
		buf := make([]uint16, 512)
		for {
			n, _, errno := procGetFinalPathNameByHandle.Call(fd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
			if n == 0 {
				if errno != nil {
					callErr = errno
				} else {
					callErr = syscall.EINVAL
				}
				return
			}
			if int(n) < len(buf) {
				path = syscall.UTF16ToString(buf[:n])
				return
			}
			buf = make([]uint16, n+1)
		}
	})
	if controlErr != nil {
		return "", controlErr
	}
	if callErr != nil {
		return "", callErr
	}
	return cleanFinalPath(path), nil
}

func cleanFinalPath(path string) string {
	if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + rest
	}
	return strings.TrimPrefix(path, `\\?\`)
}

// Inspect the same handle used for I/O, even if the path is concurrently replaced.
func handleInfo(file *os.File) (syscall.ByHandleFileInformation, bool) {
	var info syscall.ByHandleFileInformation
	conn, err := file.SyscallConn()
	if err != nil {
		return info, false
	}
	var queryErr error
	err = conn.Control(func(fd uintptr) {
		queryErr = syscall.GetFileInformationByHandle(syscall.Handle(fd), &info)
	})
	return info, err == nil && queryErr == nil
}

// FileIdentity stays stable across appends. NTFS can preserve creation time
// across replacement, so include the volume and file index as well.
func FileIdentity(file *os.File, _ os.FileInfo) string {
	stat, ok := handleInfo(file)
	if !ok {
		return ""
	}
	created := uint64(stat.CreationTime.HighDateTime)<<32 | uint64(stat.CreationTime.LowDateTime)
	index := uint64(stat.FileIndexHigh)<<32 | uint64(stat.FileIndexLow)
	return fmt.Sprintf("%x:%x:%x", stat.VolumeSerialNumber, index, created)
}

func sentFilePath(path string) string { return path }

// OpenSentFile pins an authorized path and rejects redirection through a link.
func OpenSentFile(path string) (*os.File, error) {
	cleaned := filepath.Clean(path)
	if !filepath.IsAbs(cleaned) {
		return nil, ErrOutsideRoot
	}
	file, err := OpenWithin(filepath.Dir(cleaned), filepath.Base(cleaned))
	if err != nil {
		return nil, err
	}
	actual, err := FilePath(file)
	if err != nil {
		file.Close()
		return nil, err
	}
	if !strings.EqualFold(actual, cleaned) {
		file.Close()
		return nil, ErrOutsideRoot
	}
	return file, nil
}

const (
	openRootFlags     = os.O_RDONLY
	OpenNoFollowFlags = syscall.FILE_FLAG_OPEN_REPARSE_POINT
	nullDevice        = "NUL"
	falseCommand      = "ccdr-disabled-command.exe"
)

type lastInputInfo struct {
	cbSize uint32
	dwTime uint32
}

// IdleFor returns how long the user has been away from keyboard and mouse.
func (windowsPlatform) IdleFor() (time.Duration, error) {
	var info lastInputInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	if r, _, err := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0, fmt.Errorf("GetLastInputInfo: %w", err)
	}
	now, _, _ := procGetTickCount.Call()
	return idleDuration(uint32(now), info.dwTime), nil
}

// Both values are DWORDs. Unsigned subtraction handles the tick counter wrapping.
func idleDuration(now, last uint32) time.Duration {
	return time.Duration(now-last) * time.Millisecond
}

func SingleLink(file *os.File, _ os.FileInfo) bool {
	info, ok := handleInfo(file)
	return ok && info.NumberOfLinks == 1 && info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

func ProcessExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		// Access denied means the process exists but belongs to someone else.
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(handle)
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		return true
	}
	return code == stillActive
}

// SetupProcessGroup keeps child console processes from receiving this
// process's Ctrl+C; Windows has no POSIX process groups to create.
func SetupProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

// Use the same identity checks for timed-out repository commands.
func KillProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return os.ErrProcessDone
	}
	return NewProcessTree(cmd.Process).Stop(nil)
}

func IsNotDir(err error) bool { return false }

// SyncDir is a no-op on Windows: directory handles cannot be flushed with
// FlushFileBuffers (it fails with access denied), and NTFS journals metadata.
func SyncDir(dir *os.File) error { return nil }
