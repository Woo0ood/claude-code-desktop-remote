//go:build darwin || linux

package platform

import (
	"errors"
	"os"
	"sync"
	"syscall"
	"time"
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

// Running reports whether the snapshot shows a live, non-zombie process.
func (s ProcessSnapshot) Running(pid int) bool {
	info, found := s.processes[pid]
	return found && !info.dead
}

// ProcessTree remembers descendants of a child started with Setpgid. A PID's
// start time distinguishes an orphan we know from an unrelated process reusing
// its PID. Snapshots taken while the child runs also support crash cleanup.
type ProcessTree struct {
	mu       sync.Mutex
	root     *os.Process
	lastScan time.Time
	leader   processInfo
	known    map[int]processInfo
}

func NewProcessTree(root *os.Process) *ProcessTree {
	return &ProcessTree{root: root}
}

func (t *ProcessTree) Observe(snapshot ProcessSnapshot) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.observe(snapshot)
}

// observe runs under t.mu.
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
		if info, ok := snapshot.processes[pid]; ok && info.started == old.started {
			add(pid, info)
		}
	}
	root := t.root.Pid
	leader, exists := snapshot.processes[root]
	if exists && t.leader.started == 0 && leader.parent == os.Getpid() && leader.group == root {
		t.leader = leader
	}
	// The original group can still contain children after the leader exits.
	if !exists || (t.leader.started != 0 && t.leader.started == leader.started) {
		for pid, info := range snapshot.processes {
			if info.group == root {
				if _, seen := known[pid]; !seen {
					add(pid, info)
				}
			}
		}
	}
	for len(todo) > 0 {
		pid := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, child := range snapshot.children[pid] {
			if _, seen := known[child]; !seen {
				add(child, snapshot.processes[child])
			}
		}
	}
	t.known = known
}

const (
	processPoll = 100 * time.Millisecond
	leaderGrace = 3 * time.Second
	groupGrace  = 500 * time.Millisecond
)

// Stop gives the leader a chance to clean up, then terminates any surviving
// descendants. exited may be nil for a command whose caller is still in Wait.
func (t *ProcessTree) Stop(exited <-chan struct{}) error {
	snapshot, err := SnapshotProcesses()
	if err == nil {
		t.Observe(snapshot)
	}
	termErr := t.root.Signal(syscall.SIGTERM)
	if termErr == nil {
		err = errors.Join(err, t.wait(leaderGrace, exited, true))
	} else if !errors.Is(termErr, os.ErrProcessDone) && !errors.Is(termErr, syscall.ESRCH) {
		err = errors.Join(err, termErr)
	}
	err = errors.Join(err, t.signal(syscall.SIGTERM), t.wait(groupGrace, nil, false))
	err = errors.Join(err, t.signal(syscall.SIGKILL))
	if killErr := t.root.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) && !errors.Is(killErr, syscall.ESRCH) {
		err = errors.Join(err, killErr)
	}
	return errors.Join(err, t.wait(groupGrace, nil, false))
}

func (t *ProcessTree) wait(grace time.Duration, exited <-chan struct{}, leaderOnly bool) error {
	until := time.NewTimer(grace)
	defer until.Stop()
	poll := time.NewTicker(processPoll)
	defer poll.Stop()
	for {
		snapshot, err := SnapshotProcesses()
		if err != nil {
			if leaderOnly {
				select {
				case <-exited:
				case <-until.C:
				}
			}
			return err
		}
		t.Observe(snapshot)
		t.mu.Lock()
		alive := false
		for pid, info := range t.known {
			if !info.dead && (!leaderOnly || pid == t.root.Pid) {
				alive = true
				break
			}
		}
		t.mu.Unlock()
		if !alive {
			return nil
		}
		select {
		case <-exited:
			return nil
		case <-until.C:
			return nil
		case <-poll.C:
		}
	}
}

func (t *ProcessTree) signal(sig syscall.Signal) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	snapshot, err := SnapshotProcesses()
	if err != nil {
		return err
	}
	t.observe(snapshot)
	groups := make(map[int]bool)
	ownGroup := syscall.Getpgrp()
	for pid, info := range t.known {
		if !info.dead && pid != t.root.Pid && info.group > 1 && info.group != ownGroup {
			groups[info.group] = true
		}
	}
	// A descendant can share a group with an unrelated process. In that case
	// signal only the descendants individually, as for CCDR's own group.
	for pid, info := range snapshot.processes {
		if _, known := t.known[pid]; !known && !info.dead {
			delete(groups, info.group)
		}
	}
	send := func(pid int) {
		if signalErr := syscall.Kill(pid, sig); signalErr != nil && signalErr != syscall.ESRCH {
			err = errors.Join(err, signalErr)
		}
	}
	for group := range groups {
		send(-group)
	}
	for pid, info := range t.known {
		if !info.dead && pid != t.root.Pid && pid > 1 && pid != os.Getpid() && !groups[info.group] {
			send(pid)
		}
	}
	return err
}
