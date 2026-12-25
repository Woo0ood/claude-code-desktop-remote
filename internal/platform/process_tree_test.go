//go:build darwin || linux

package platform

import (
	"os"
	"syscall"
	"testing"
)

func TestProcessSnapshotIncludesSelf(t *testing.T) {
	snapshot, err := SnapshotProcesses()
	if err != nil {
		t.Fatal(err)
	}
	info, found := snapshot.processes[os.Getpid()]
	if !found || info.parent != os.Getppid() || info.group != syscall.Getpgrp() || info.started == 0 || info.dead {
		t.Fatalf("self in process snapshot = %+v, found = %v", info, found)
	}
}
