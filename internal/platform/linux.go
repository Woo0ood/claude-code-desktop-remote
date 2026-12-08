//go:build linux

package platform

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"
)

func (unixPlatform) ClaudeAppDir() string {
	return homePath(".config", "Claude")
}

func (unixPlatform) IdleFor() (time.Duration, error) {
	return 0, errors.New("desktop idle time is unavailable on Linux")
}

// FilePath returns the kernel's path for an already opened file.
func FilePath(file *os.File) (string, error) {
	conn, err := file.SyscallConn()
	if err != nil {
		return "", err
	}
	var path string
	var readErr error
	if err := conn.Control(func(fd uintptr) {
		path, readErr = os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(fd), 10))
	}); err != nil {
		return "", err
	}
	return path, readErr
}

// FileIdentity identifies a file across CCDR restarts and atomic replacement.
func FileIdentity(info os.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
}

func sentFilePath(path string) string { return path }
