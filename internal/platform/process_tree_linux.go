package platform

import (
	"os"
	"strconv"
	"strings"
)

func readProcesses() (map[int]processInfo, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	processes := make(map[int]processInfo, len(entries))
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue // Processes can exit during enumeration.
		}
		// comm is parenthesized and can itself contain spaces and parentheses.
		stat := string(data)
		end := strings.LastIndexByte(stat, ')')
		if end < 0 {
			continue
		}
		fields := strings.Fields(stat[end+1:])
		if len(fields) <= 19 {
			continue
		}
		parent, errParent := strconv.Atoi(fields[1])
		group, errGroup := strconv.Atoi(fields[2])
		started, errStart := strconv.ParseUint(fields[19], 10, 64)
		if errParent == nil && errGroup == nil && errStart == nil {
			processes[pid] = processInfo{parent: parent, group: group, started: started, dead: fields[0] == "Z" || fields[0] == "X"}
		}
	}
	return processes, nil
}
