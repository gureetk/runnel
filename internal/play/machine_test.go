// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestThePackageBuildsOffLinux: what reads the machine from /proc is
// Linux's alone, and elsewhere reads nothing (machine_other.go), so the
// package and its tests type-check for other systems, as on main. Only a
// type check: a whole build there needs a C cross-compiler for SQLite.
func TestThePackageBuildsOffLinux(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go tool")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool on PATH")
	}
	for _, target := range [][2]string{{"darwin", "arm64"}, {"freebsd", "amd64"}} {
		cmd := exec.Command("go", "vet", ".")
		cmd.Env = append(os.Environ(), "GOOS="+target[0], "GOARCH="+target[1], "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go vet for %s/%s: %v\n%s", target[0], target[1], err, out)
		}
	}
}

// TestTheProcessorsNotThere: /proc/stat read for processors it does not
// list, as an affinity read at the start that no longer matches them, or
// for none, gives no idle time, and the processors are not judged; nor is
// the time of a process that is not there.
func TestTheProcessorsNotThere(t *testing.T) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("no /proc here")
	}
	if _, ok := idleTicks(nil); !ok {
		t.Error("no idle time read for every processor")
	}
	if _, ok := idleTicks(map[int]bool{4000: true}); ok {
		t.Error("idle time read for a processor that is not there")
	}
	if _, ok := idleTicks(map[int]bool{}); ok {
		t.Error("idle time read for no processor")
	}
	if _, ok := cpuTicks(os.Getpid()); !ok {
		t.Error("no processor time read for this process")
	}
	if _, ok := cpuTicks(1 << 30); ok {
		t.Error("processor time read for no process")
	}
}

// blind is a machine of which nothing can be read, as one without /proc.
type blind struct{}

func (blind) IdleTicks() (int64, bool)    { return 0, false }
func (blind) CPUTicks(int) (int64, bool)  { return 0, false }
func (blind) MemAvailable() (int64, bool) { return 0, false }

// TestABlindMachine: with nothing of the machine readable, its memory and
// its processors are not judged. The streams still are, by what they
// relay: one is let in every 10 seconds while none is behind, up to 16.
func TestABlindMachine(t *testing.T) {
	clk := &clock{now: time.Unix(1_800_000_000, 0)}
	tr := NewTranscoder(TranscoderConfig{FFmpeg: "ffmpeg", Machine: blind{}}, softwareOnly)
	tr.now = clk.Now
	var streams []*Child
	for i := 0; i < MaxSlots; i++ {
		if why, after := busy(t, tr, false); why != "" {
			t.Fatalf("stream %d: %q, after %v", i+1, why, after)
		}
		c := tr.stand(clk.Now())
		streams = append(streams, c)
		moves(&c.meter, clk.Now(), 0, 10*time.Second, 1, 0.9)
		want := FullStarting
		if i == MaxSlots-1 {
			want = FullSlots
		}
		if why, _ := busy(t, tr, false); why != want {
			t.Errorf("just after stream %d: %q", i+1, why)
		}
		clk.advance(10 * time.Second)
		c.meter.waits(clk.Now()) // its player holds it from here
	}
	if why, _ := busy(t, tr, false); why != FullSlots {
		t.Errorf("sixteen: %q", why)
	}
	tr.leave(streams[0].place)
	tr.leave(streams[1].place)
	behind := tr.stand(clk.Now().Add(-15 * time.Second))
	moves(&behind.meter, clk.Now().Add(-15*time.Second), 0, 15*time.Second, 0.5, 0)
	if why, _ := busy(t, tr, false); why != FullBehind {
		t.Errorf("one behind: %q", why)
	}
}

// TestTheMemoryLeft: what a transcode could have is what the machine has to
// spare, or what is left of the limit of the server's own control group or
// of one above it, whichever is less, the files it has read left out of its
// use. Where a limit cannot be read there is none.
func TestTheMemoryLeft(t *testing.T) {
	const mb = 1 << 20
	stat := func(inactive, active string) string {
		return "anon 1\nfile 2\n" + inactive + " 104857600\n" + active + " 52428800\n"
	}
	v2 := func(limit, used string) map[string]string {
		return map[string]string{"memory.max": limit, "memory.current": used, "memory.stat": stat("inactive_file", "active_file")}
	}
	v1 := func(limit, used string) map[string]string {
		return map[string]string{"memory.limit_in_bytes": limit, "memory.usage_in_bytes": used,
			"memory.stat": stat("inactive_file", "active_file") + stat("total_inactive_file", "total_active_file")}
	}
	const gb3, gb1, none = "3221225472\n", "1073741824\n", "9223372036854771712\n"
	type groups map[string]map[string]string
	for _, c := range []struct {
		name       string
		membership string
		groups     groups
		want       int64
	}{
		{"no limit", "0::/\n", nil, 8192 * mb},
		{"no control groups", "", nil, 8192 * mb},
		{"a container", "0::/\n", groups{"": v2(gb3, gb1)}, (3072 - 1024 + 150) * mb},
		{"a unit without a limit", "0::/system.slice/runnel.service\n", groups{"system.slice/runnel.service": v2("max\n", gb1)}, 8192 * mb},
		{"a unit's limit", "0::/system.slice/runnel.service\n", groups{"system.slice/runnel.service": v2(gb3, gb1)}, (3072 - 1024 + 150) * mb},
		{"a slice's limit", "0::/system.slice/runnel.service\n",
			groups{"system.slice/runnel.service": v2(gb3, gb1), "system.slice": v2(gb3, "2147483648\n")}, (3072 - 2048 + 150) * mb},
		{"a limit above what the machine has", "0::/\n", groups{"": v2("34359738368\n", gb1)}, 8192 * mb},
		{"a limit that is used up", "0::/\n", groups{"": v2(gb1, gb3)}, 0},
		{"a limit, and use that cannot be read", "0::/\n", groups{"": {"memory.max": gb3}}, 8192 * mb},
		{"a limit, and no account of the files read", "0::/\n", groups{"": {"memory.max": gb3, "memory.current": gb1}}, 2048 * mb},
		{"version 1, its path not in the container", "5:cpu,cpuacct:/docker/ab\n4:memory:/docker/ab\n0::/docker/ab\n",
			groups{"memory": v1(gb3, gb1)}, (3072 - 1024 + 150) * mb},
		{"version 1 without a limit", "4:memory:/\n", groups{"memory": v1(none, gb1)}, 8192 * mb},
		{"lines that say nothing", "memory\n::\n0:\n", groups{"": v2(gb1, gb1)}, 8192 * mb},
		{"a path that climbs", "0::/../..\n", groups{"": v2(gb3, gb1)}, (3072 - 1024 + 150) * mb},
	} {
		dir := t.TempDir()
		write := func(name, text string) string {
			p := filepath.Join(dir, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		}
		for group, files := range c.groups {
			for name, text := range files {
				write(filepath.Join("cgroup", group, name), text)
			}
		}
		meminfo := write("meminfo", "MemTotal:       16777216 kB\nMemAvailable:    8388608 kB\n")
		if got, ok := leastMemory(meminfo, write("self", c.membership), filepath.Join(dir, "cgroup")); !ok || got != c.want {
			t.Errorf("%s: %d MB, %v, want %d MB", c.name, got/mb, ok, c.want/mb)
		}
	}
	if got, ok := leastMemory("/nowhere", "/nowhere", "/nowhere"); ok {
		t.Errorf("nothing to read gave %d", got)
	}
}
