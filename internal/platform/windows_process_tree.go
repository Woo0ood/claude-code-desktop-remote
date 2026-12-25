//go:build windows

package platform

import (
	"errors"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type processInfo struct {
	parent, group int
	started       uint64
	dead          bool
}

// ProcessSnapshot can be shared by all session trees for one poll.
type ProcessSnapshot struct {
	at        time.Time
	processes map[int]processInfo
	children  map[int][]int
}

func SnapshotProcesses() (ProcessSnapshot, error) {
	snapshot := ProcessSnapshot{at: time.Now()}
	processes, err := readProcesses()
	if err != nil {
		return snapshot, err
	}
	snapshot.processes, snapshot.children = processes, make(map[int][]int)
	for pid, info := range processes {
		snapshot.children[info.parent] = append(snapshot.children[info.parent], pid)
	}
	return snapshot, nil
}

// Running reports whether the snapshot shows a live process.
func (s ProcessSnapshot) Running(pid int) bool {
	info, found := s.processes[pid]
	return found && !info.dead
}

func readProcesses() (map[int]processInfo, error) {
	const th32csSnapProcess = 0x00000002
	handle, err := syscall.CreateToolhelp32Snapshot(th32csSnapProcess, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(handle)
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := syscall.Process32First(handle, &entry); err != nil {
		return nil, err
	}
	processes := make(map[int]processInfo, 256)
	for {
		if entry.ProcessID != 0 {
			processes[int(entry.ProcessID)] = processInfo{
				parent:  int(entry.ParentProcessID),
				started: processStartTime(entry.ProcessID),
			}
		}
		if err := syscall.Process32Next(handle, &entry); err != nil {
			break
		}
	}
	return processes, nil
}

func processStartTime(pid uint32) uint64 {
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return 0
	}
	defer syscall.CloseHandle(handle)
	return handleStartTime(handle)
}

func handleStartTime(handle syscall.Handle) uint64 {
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return 0
	}
	return uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime)
}

// ProcessTree remembers descendants of a started child.
type ProcessTree struct {
	mu       sync.Mutex
	root     *os.Process
	started  uint64
	lastScan time.Time
	known    map[int]processInfo
}

func NewProcessTree(root *os.Process) *ProcessTree {
	t := &ProcessTree{root: root}
	// Pin the identity from the original process handle, even if its PID has
	// already disappeared from the process table by the first snapshot.
	if root != nil {
		_ = root.WithHandle(func(h uintptr) { t.started = handleStartTime(syscall.Handle(h)) })
	}
	return t
}

func (t *ProcessTree) Observe(snapshot ProcessSnapshot) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.observe(snapshot)
}

func (t *ProcessTree) observe(snapshot ProcessSnapshot) {
	if !snapshot.at.After(t.lastScan) {
		return
	}
	t.lastScan = snapshot.at
	known := make(map[int]processInfo)
	var todo []int
	add := func(pid int, info processInfo) {
		known[pid] = info
		todo = append(todo, pid)
	}
	for pid, old := range t.known {
		if info, ok := snapshot.processes[pid]; ok && old.started != 0 && info.started == old.started {
			add(pid, info)
		}
	}
	if t.root != nil && t.started != 0 {
		if root, ok := snapshot.processes[t.root.Pid]; ok && root.started == t.started {
			if _, seen := known[t.root.Pid]; !seen {
				add(t.root.Pid, root)
			}
		}
	}
	for len(todo) > 0 {
		pid := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, child := range snapshot.children[pid] {
			info := snapshot.processes[child]
			if _, seen := known[child]; !seen && info.started >= known[pid].started {
				add(child, info)
			}
		}
	}
	t.known = known
}

// Never resolve a verified PID a second time to terminate it. The handle
// remains bound to that process even if it exits during the check.
func stopDescendant(pid int, started uint64) error {
	if started == 0 {
		return nil
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation|syscall.PROCESS_TERMINATE, false, uint32(pid))
	const invalidParameter = syscall.Errno(87) // The process no longer exists.
	if errors.Is(err, invalidParameter) {
		return nil
	}
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	if handleStartTime(h) != started {
		return nil
	}
	return syscall.TerminateProcess(h, 1)
}

// Stop terminates the original child and surviving, verified descendants.
func (t *ProcessTree) Stop(exited <-chan struct{}) error {
	snapshot, err := SnapshotProcesses()
	if err == nil {
		t.Observe(snapshot)
	}
	if t.root != nil {
		if killErr := t.root.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			err = errors.Join(err, killErr)
		}
	}
	t.mu.Lock()
	for pid, info := range t.known {
		if pid == 0 || (t.root != nil && pid == t.root.Pid) {
			continue
		}
		err = errors.Join(err, stopDescendant(pid, info.started))
	}
	t.mu.Unlock()
	if exited != nil {
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
		}
	}
	return err
}
