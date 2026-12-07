// Package platform provides the operating system services used by CCDR.
package platform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

var ErrOutsideRoot = errors.New("path outside root")

type Platform interface {
	DataDir() string
	ClaudeAppDir() string
	ClaudeConfigDir() string
	IdleFor() (time.Duration, error)
	Command(ctx context.Context, name string, args ...string) *exec.Cmd
	SafeWrite(path string, data []byte) error
	ValidName(name string) bool
	OpenWithin(root, name string) (*os.File, error)
}

// Hostname returns the computer name displayed by the phone UI.
func Hostname() string {
	name, _ := os.Hostname()
	return name
}
