//go:build darwin || linux

package platform

import (
	"os"
	"slices"
	"syscall"
	"testing"
)

func TestShutdownSignals(t *testing.T) {
	want := []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
	if got := shutdownSignals(); !slices.Equal(got, want) {
		t.Fatalf("shutdown signals = %v, want %v", got, want)
	}
}
