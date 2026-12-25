//go:build darwin

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// ClaudeAppDir returns the Claude Desktop user-data directory: official
// accounts use "Claude", third-party inference mode (CC Switch) uses
// "Claude-3p"; the latest session record decides between them.
func (unixPlatform) ClaudeAppDir() string {
	return activeClaudeAppDir([]string{
		homePath("Library", "Application Support", "Claude"),
		homePath("Library", "Application Support", "Claude-3p"),
	})
}

func (p unixPlatform) IdleFor() (time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := p.Command(ctx, "/usr/sbin/ioreg", "-c", "IOHIDSystem", "-d", "4").Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return 0, fmt.Errorf("read idle time with ioreg: %w", err)
	}
	return parseIoreg(output)
}

var hidIdleTime = regexp.MustCompile(`(?m)"HIDIdleTime"\s*=\s*([0-9]+)[ \t\r]*$`)

func parseIoreg(output []byte) (time.Duration, error) {
	match := hidIdleTime.FindSubmatch(output)
	if match == nil {
		return 0, errors.New("ioreg output has no valid HIDIdleTime")
	}
	nanos, err := strconv.ParseInt(string(match[1]), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid HIDIdleTime: %w", err)
	}
	return time.Duration(nanos), nil
}

// FilePath returns the kernel's path for an already opened file.
func FilePath(file *os.File) (string, error) {
	var buf [1024]byte // macOS MAXPATHLEN
	conn, err := file.SyscallConn()
	if err != nil {
		return "", err
	}
	var callErr syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		_, _, callErr = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
	}); err != nil {
		return "", err
	}
	if callErr != 0 {
		return "", callErr
	}
	if end := bytes.IndexByte(buf[:], 0); end > 0 {
		return string(buf[:end]), nil
	}
	return "", errors.New("invalid file descriptor path")
}

// FileIdentity identifies a file across CCDR restarts and atomic replacement.
func FileIdentity(_ *os.File, info os.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d", stat.Dev, stat.Ino, stat.Birthtimespec.Sec, stat.Birthtimespec.Nsec)
}

// macOS stores its top-level system directories under /private.
func sentFilePath(path string) string {
	if first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/"); first == "tmp" || first == "var" || first == "etc" {
		return "/private" + path
	}
	return path
}
