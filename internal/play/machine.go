// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bufio"
	"bytes"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// What the machine has to spare, read from /proc, for the transcodes let
// in by measure (D76): the time the processors this server may run on
// were idle, the time each ffmpeg child used, and the memory available.
// Where /proc is not there, nothing is read, and nothing is refused for it.

// cpus are the processors this process may run on, which its children
// inherit: those of its affinity, as taskset or a container's cpuset sets
// it. nil for all of them. A container's quota of CPU time is not seen.
func cpus() map[int]bool {
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err != nil {
		return nil
	}
	in := map[int]bool{}
	for i := 0; i < len(set)*64; i++ {
		if set.IsSet(i) {
			in[i] = true
		}
	}
	return in
}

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

// memAvailable is the memory the kernel says can be had without swapping,
// in bytes, from MemAvailable in /proc/meminfo.
func memAvailable() (int64, bool) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "MemAvailable:"); ok {
			f := strings.Fields(rest)
			if len(f) == 0 {
				return 0, false
			}
			kb, err := strconv.ParseInt(f[0], 10, 64)
			if err != nil {
				return 0, false
			}
			return kb << 10, true
		}
	}
	return 0, false
}

// ticks are readings of a counter of clock ticks over time, oldest first,
// kept for a window and one reading before it.
// ticksPerSecond is the unit of the CPU times in /proc: USER_HZ, which is
// 100 on the architectures the server is built for. It is not read at run
// time. Admission compares figures in the same unit, so only what is logged
// depends on it.
const ticksPerSecond = 100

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

// rate is how many ticks a second the counter rose, from its last reading
// at or before now-w to its newest, and false when the readings do not
// reach back w.
func (t *ticks) rate(now time.Time, w time.Duration) (float64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	from := -1
	for i, at := range t.at {
		if now.Sub(at) >= w {
			from = i
		}
	}
	last := len(t.at) - 1
	if from < 0 || from == last || now.Sub(t.at[from]) > 2*w {
		// Too few readings, or none since a pause in the reading.
		return 0, false
	}
	span := t.at[last].Sub(t.at[from]).Seconds()
	if span <= 0 {
		return 0, false
	}
	return float64(t.v[last]-t.v[from]) / span, true
}
