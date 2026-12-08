package platform

import (
	"os"
	"syscall"
	"unsafe"
)

// Darwin's proc_info calls behind proc_listallpids and proc_pidinfo. Using
// them directly keeps process enumeration available in CGO_ENABLED=0 builds.
const (
	procCallListPIDs = 1
	procCallPIDInfo  = 2
	procAllPIDs      = 1
	procPIDTBSDInfo  = 3
	procZombie       = 5
)

// The proc_bsdinfo layout from <sys/proc_info.h> is fixed on 64-bit macOS.
type procBSDInfo struct {
	_                   uint32
	status, _           uint32
	pid, parent         uint32
	_                   [7]uint32
	_                   [48]byte
	_, group            uint32
	_                   [4]uint32
	startSec, startUsec uint64
}

func readProcesses() (map[int]processInfo, error) {
	for pids := make([]int32, 2048); ; pids = make([]int32, len(pids)*2) {
		size := uintptr(len(pids)) * unsafe.Sizeof(pids[0])
		n, _, err := syscall.Syscall6(syscall.SYS_PROC_INFO, procCallListPIDs, procAllPIDs, 0, 0,
			uintptr(unsafe.Pointer(&pids[0])), size)
		if err != 0 {
			return nil, err
		}
		if n >= size {
			continue
		}
		processes := make(map[int]processInfo, int(n)/4)
		for _, pid := range pids[:n/4] {
			var info procBSDInfo
			count, _, err := syscall.Syscall6(syscall.SYS_PROC_INFO, procCallPIDInfo, uintptr(pid), procPIDTBSDInfo, 0,
				uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
			if err != 0 || count != unsafe.Sizeof(info) || info.pid != uint32(pid) {
				continue
			}
			processes[int(pid)] = processInfo{
				parent: int(info.parent), group: int(info.group), dead: info.status == procZombie,
				started: info.startSec*1_000_000 + info.startUsec,
			}
		}
		if _, ok := processes[os.Getpid()]; !ok {
			return nil, syscall.EIO
		}
		return processes, nil
	}
}
