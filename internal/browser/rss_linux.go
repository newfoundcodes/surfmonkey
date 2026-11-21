//go:build linux

package browser

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// processTreeRSS sums the resident set size of pid and all its descendants.
func processTreeRSS(pid int) int64 {
	rss, _ := processTreeStats(pid)
	return rss
}

// clockTicks is the kernel's USER_HZ; Linux fixes it at 100 for userspace.
const clockTicks = 100

// processTreeStats sums the resident set size and the CPU time (user plus
// system, in seconds) of pid and all its descendants by walking /proc. It
// returns zeros when the information is unavailable.
func processTreeStats(pid int) (rss int64, cpu float64) {
	if pid <= 0 {
		return 0, 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, 0
	}
	type proc struct {
		ppid  int
		rss   int64
		ticks int64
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
		// utime and stime are fields 14 and 15 of the full line: indices 11
		// and 12 here, in clock ticks.
		utime, _ := strconv.ParseInt(fields[11], 10, 64)
		stime, _ := strconv.ParseInt(fields[12], 10, 64)
		procs[id] = proc{ppid: ppid, rss: rssPages * pageSize, ticks: utime + stime}
	}
	children := map[int][]int{}
	for id, p := range procs {
		children[p.ppid] = append(children[p.ppid], id)
	}
	var total, ticks int64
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
		ticks += procs[id].ticks
		stack = append(stack, children[id]...)
	}
	return total, float64(ticks) / clockTicks
}
