// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"os"
	"os/exec"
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
