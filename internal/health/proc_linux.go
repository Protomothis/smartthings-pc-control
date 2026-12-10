package health

// Linux (#185): the same figures from /proc/self. Threads are the entries
// of task/, "handles" the open descriptors in fd/, CPU and start time come
// from stat (in clock ticks, USER_HZ = 100 on every architecture Go
// targets), memory from status (VmRSS, RssAnon).

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

// userHZ is USER_HZ, the unit of the times in /proc/<pid>/stat.
const userHZ = 100

func countEntries(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	return len(entries)
}

// handleCount is this process's open file descriptors, 0 when unknown.
func handleCount() int { return countEntries("/proc/self/fd") }

// liveThreads counts the threads of this process now.
func liveThreads() int { return countEntries("/proc/self/task") }

// processTimes is the CPU time (user plus system) this process has used
// and when it started.
func processTimes() (time.Duration, time.Time, error) {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0, time.Time{}, err
	}
	procStat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, time.Time{}, err
	}
	utime, stime, startTicks, err := parseStat(string(stat))
	if err != nil {
		return 0, time.Time{}, err
	}
	boot, err := parseBootTime(string(procStat))
	if err != nil {
		return 0, time.Time{}, err
	}
	cpu := ticks(utime + stime)
	return cpu, boot.Add(ticks(startTicks)), nil
}

func ticks(n uint64) time.Duration { return time.Duration(n) * time.Second / userHZ }

// parseStat reads utime, stime and starttime (fields 14, 15 and 22) of a
// /proc/<pid>/stat line. The command name (field 2) may hold spaces and
// parentheses, so the fields are counted from its last ')'.
func parseStat(s string) (utime, stime, start uint64, err error) {
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, 0, 0, errors.New("health: malformed /proc/self/stat")
	}
	f := strings.Fields(s[i+1:]) // f[0] is field 3 (state)
	if len(f) < 20 {
		return 0, 0, 0, errors.New("health: short /proc/self/stat")
	}
	vals := [3]uint64{}
	for k, idx := range [3]int{14, 15, 22} {
		v, perr := strconv.ParseUint(f[idx-3], 10, 64)
		if perr != nil {
			return 0, 0, 0, perr
		}
		vals[k] = v
	}
	return vals[0], vals[1], vals[2], nil
}

// parseBootTime reads the "btime" line of /proc/stat.
func parseBootTime(s string) (time.Time, error) {
	for _, line := range strings.Split(s, "\n") {
		if rest, ok := strings.CutPrefix(line, "btime "); ok {
			sec, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			if err != nil {
				return time.Time{}, err
			}
			return time.Unix(sec, 0), nil
		}
	}
	return time.Time{}, errors.New("health: no btime in /proc/stat")
}

// processMemory is this process's resident and anonymous resident bytes,
// zero when they cannot be read.
func processMemory() (workingSet, private uint64) {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, 0
	}
	return parseStatusMemory(string(data))
}

// parseStatusMemory reads VmRSS and RssAnon (in kB) from /proc/<pid>/status.
func parseStatusMemory(s string) (rss, anon uint64) {
	for _, line := range strings.Split(s, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(val)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "VmRSS":
			rss = n * 1024
		case "RssAnon":
			anon = n * 1024
		}
	}
	return rss, anon
}
