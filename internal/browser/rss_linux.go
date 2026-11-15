//go:build linux

package browser

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// processTreeRSS sums the resident set size of pid and all its descendants
// by walking /proc. It returns 0 when the information is unavailable.
func processTreeRSS(pid int) int64 {
	if pid <= 0 {
		return 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	type proc struct {
		ppid int
		rss  int64
	}
	procs := map[int]proc{}
	pageSize := int64(os.Getpagesize())
	for _, e := range entries {
		id, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// The command name may contain spaces; fields start after ") ".
		end := bytes.LastIndexByte(stat, ')')
		if end < 0 || end+2 >= len(stat) {
			continue
		}
		fields := strings.Fields(string(stat[end+2:]))
		// fields[0]=state, [1]=ppid, ... rss is field 24 of the full stat
		// line, i.e. index 21 here.
		if len(fields) < 22 {
			continue
		}
		ppid, _ := strconv.Atoi(fields[1])
		rssPages, _ := strconv.ParseInt(fields[21], 10, 64)
		procs[id] = proc{ppid: ppid, rss: rssPages * pageSize}
	}
	children := map[int][]int{}
	for id, p := range procs {
		children[p.ppid] = append(children[p.ppid], id)
	}
	var total int64
	stack := []int{pid}
	seen := map[int]bool{}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		total += procs[id].rss
		stack = append(stack, children[id]...)
	}
	return total
}
