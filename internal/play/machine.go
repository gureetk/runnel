// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What the machine has to spare, read from /proc, for the transcodes let
// in by measure (D76): the time the processors this server may run on
// were idle, the time each ffmpeg child used, and the memory available,
// which a container's or a unit's own limit can make less.
// Where /proc is not there, nothing is read, and nothing is refused for it.

// idleTicks is the time the processors in set were idle, waits for the
// disk included, in clock ticks, from /proc/stat: all of them when set is
// nil.
func idleTicks(set map[int]bool) (int64, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var idle int64
	found := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu") || strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		n, err := strconv.Atoi(strings.TrimPrefix(fields[0], "cpu"))
		if err != nil || len(fields) < 6 || set != nil && !set[n] {
			continue
		}
		for _, v := range fields[4:6] { // idle, iowait
			t, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return 0, false
			}
			idle += t
		}
		found = true
	}
	return idle, found
}

// cpuTicks is the time a process has run, in clock ticks, from
// /proc/<pid>/stat: its user and system time.
func cpuTicks(pid int) (int64, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return 0, false
	}
	f := bytes.Fields(b[i+1:])
	if len(f) < 13 {
		return 0, false
	}
	user, err1 := strconv.ParseInt(string(f[11]), 10, 64)
	system, err2 := strconv.ParseInt(string(f[12]), 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return user + system, true
}

// memAvailable is the memory that one more child could have, in bytes:
// what the machine has to spare, or what is left of the memory limit that
// the server and its children run under, where that is less.
func memAvailable() (int64, bool) {
	return leastMemory("/proc/meminfo", "/proc/self/cgroup", "/sys/fs/cgroup")
}

// leastMemory is memAvailable, read from the files given.
func leastMemory(meminfo, membership, groups string) (int64, bool) {
	machine, ok := machineMemory(meminfo)
	own, limited := groupMemory(membership, groups)
	if !limited || ok && machine < own {
		return machine, ok
	}
	return own, true
}

// machineMemory is the memory the kernel says can be had without swapping,
// in bytes, from MemAvailable in /proc/meminfo.
func machineMemory(meminfo string) (int64, bool) {
	kb, ok := keyed(readSmall(meminfo), "MemAvailable:")
	return kb << 10, ok
}

// groupMemory is what is left of the memory limit of the control group the
// server runs in, in bytes: a container's, or a service unit's. Its
// children are in the same group. A limit on a group above it holds for it
// too, so the least of them all counts. false where there is no limit, or
// it cannot be read.
//
// /proc/self/cgroup names the group of each hierarchy, "0::/path" for
// version 2 and "4:memory:/path" for version 1's memory controller (the
// kernel's Documentation/admin-guide/cgroup-v2.rst, "Processes", and
// cgroup-v1/memory.rst). Seen from inside a container the path is its own
// "/", or one of the machine's that is not there: its limit is then found
// at the top of what is mounted.
func groupMemory(membership, groups string) (int64, bool) {
	var least int64
	found := false
	for _, line := range strings.Split(readSmall(membership), "\n") {
		f := strings.SplitN(line, ":", 3)
		if len(f) != 3 {
			continue
		}
		var mount string
		var v groupFiles
		switch {
		case f[0] == "0" && f[1] == "":
			mount, v = groups, version2
		case slices.Contains(strings.Split(f[1], ","), "memory"):
			mount, v = path.Join(groups, "memory"), version1
		default:
			continue
		}
		for at := path.Clean("/" + f[2]); ; at = path.Dir(at) {
			if left, ok := v.left(mount + at); ok && (!found || left < least) {
				least, found = left, true
			}
			if at == "/" {
				break
			}
		}
	}
	return least, found
}

// groupFiles are the names one version of control groups gives a group's
// memory limit, what it uses, and the page cache in that.
type groupFiles struct{ limit, usage, inactive, active string }

var (
	version2 = groupFiles{"memory.max", "memory.current", "inactive_file", "active_file"}
	version1 = groupFiles{"memory.limit_in_bytes", "memory.usage_in_bytes", "total_inactive_file", "total_active_file"}
)

// noLimit is where a limit stands for none: version 1 writes the largest
// number of pages there is, in bytes, and version 2 "max".
const noLimit = 1 << 60

// left is what the group at dir has left of its limit. The files it read
// count as its use until the kernel wants their memory back, as the films
// it sends soon fill the whole limit with them, so they are left out of
// it, as MemAvailable leaves out the machine's.
func (g groupFiles) left(dir string) (int64, bool) {
	limit, ok := number(readSmall(path.Join(dir, g.limit)))
	if !ok || limit >= noLimit {
		return 0, false
	}
	used, ok := number(readSmall(path.Join(dir, g.usage)))
	if !ok {
		return 0, false
	}
	stat := readSmall(path.Join(dir, "memory.stat"))
	inactive, _ := keyed(stat, g.inactive)
	active, _ := keyed(stat, g.active)
	return min(max(limit-used+inactive+active, 0), limit), true
}

// readSmall is what a file of the kernel's holds, up to 64 KiB, and ""
// where it cannot be read.
func readSmall(name string) string {
	f, err := os.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return ""
	}
	return string(b)
}

func number(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n, err == nil
}

// keyed is the number on the line of s whose first word is key.
func keyed(s, key string) (int64, bool) {
	for _, line := range strings.Split(s, "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == key {
			return number(f[1])
		}
	}
	return 0, false
}

// ticksPerSecond is the unit of the CPU times in /proc: USER_HZ, which is
// 100 on the architectures the server is built for. It is not read at run
// time. Admission compares figures in the same unit, so only what is logged
// depends on it.
const ticksPerSecond = 100

// ticks are readings of a counter of clock ticks over time, oldest first,
// kept for a window and one reading before it.
type ticks struct {
	mu   sync.Mutex
	at   []time.Time
	v    []int64
	last time.Time
}

// add keeps a reading, unless the last was kept less than every ago.
func (t *ticks) add(now time.Time, v int64, every, keep time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.last.IsZero() && now.Sub(t.last) < every {
		return
	}
	t.last = now
	t.at = append(t.at, now)
	t.v = append(t.v, v)
	drop := 0
	for drop+1 < len(t.at) && now.Sub(t.at[drop+1]) >= keep {
		drop++
	}
	t.at, t.v = t.at[drop:], t.v[drop:]
}

// due reports whether a reading taken now would be kept.
func (t *ticks) due(now time.Time, every time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last.IsZero() || now.Sub(t.last) >= every
}

// some reports whether the counter has been read at all: it is not where
// /proc cannot be read.
func (t *ticks) some() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.at) > 0
}

// span is how much the counter rose from its last reading at or before
// now-w to its newest, and the times of the two; false when the readings do
// not reach back w.
func (t *ticks) span(now time.Time, w time.Duration) (from, to time.Time, rise int64, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	first := -1
	for i, at := range t.at {
		if now.Sub(at) >= w {
			first = i
		}
	}
	last := len(t.at) - 1
	if first < 0 || first == last || now.Sub(t.at[first]) > 2*w || !t.at[last].After(t.at[first]) {
		// Too few readings, or none since a pause in the reading.
		return from, to, 0, false
	}
	return t.at[first], t.at[last], t.v[last] - t.v[first], true
}

// rate is how many ticks a second the counter rose over span, and false
// when the readings do not reach back w.
func (t *ticks) rate(now time.Time, w time.Duration) (float64, bool) {
	from, to, rise, ok := t.span(now, w)
	if !ok {
		return 0, false
	}
	return float64(rise) / to.Sub(from).Seconds(), true
}
