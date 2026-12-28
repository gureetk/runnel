// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/probe"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// countingFFprobe is an ffprobe that writes each run's arguments to a log
// and then runs the real one. It returns its path and a function that
// counts the runs that read path.
func countingFFprobe(t *testing.T, real string) (string, func(path string) int) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "runs.log")
	wrapper := filepath.Join(dir, "ffprobe")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + log + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return wrapper, func(path string) int {
		b, _ := os.ReadFile(log)
		n := 0
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasSuffix(line, " "+path) {
				n++
			}
		}
		return n
	}
}

// start does what the server does at start (Scanner.Run): it queues the
// probes that a newer probe version needs, and scans every root, which
// queues the probes of what changed. The queue runs while the scan does,
// as it does in the server, and is then let run until it is idle.
func (e *env) start(q interface{ Drain(context.Context) error }) {
	e.t.Helper()
	ctx := context.Background()
	e.s.queueProbes(ctx, 0)
	done := make(chan error, 1)
	go func() { done <- q.Drain(ctx) }()
	e.scan()
	if err := <-done; err != nil {
		e.t.Fatal(err)
	}
	if err := q.Drain(ctx); err != nil {
		e.t.Fatal(err)
	}
}

// TestUpgradeProbesOnce: after an upgrade that raises the probe's version,
// an unchanged library is probed again once, file by file, and the facts
// the new version keeps are there; a second start probes nothing.
func TestUpgradeProbesOnce(t *testing.T) {
	_, real := tm.Tools(t)
	ffprobe, runs := countingFFprobe(t, real)
	e := newEnv(t, "movies")
	q := e.queue(probe.New(ffprobe, 2))

	phone := filepath.Join(e.root, "Phone Clip (2024)", "Phone Clip (2024).mov")
	files := map[string][]string{
		filepath.Join(e.root, "A Film (2001)", "A Film (2001).mkv"): tm.Join(tm.Video("1"), tm.Tone("440", "1"),
			[]string{"-c:v", "libx264", "-c:a", "aac"}),
		filepath.Join(e.root, "B Film (2002)", "B Film (2002).mp4"): tm.Join(tm.Video("1"), tm.Tone("440", "1"), tm.Tone("660", "1"),
			[]string{"-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-c:a", "aac", "-disposition:a:1", "comment"}),
		// A phone's clip: its rotation is set on a copy, as a phone writes
		// it, and not applied to the picture.
		phone: {"-display_rotation", "-90", "-i", filepath.Join(t.TempDir(), "plain.mp4"), "-c", "copy"},
	}
	tm.Make(t, files[phone][3], tm.Join(tm.Video("1"), []string{"-c:v", "libx264"})...)
	for path, args := range files {
		os.MkdirAll(filepath.Dir(path), 0o755)
		tm.Make(t, path, args...)
	}
	e.scan()

	// The database as the server before the upgrade left it: every file
	// probed, by the version before this one, which kept none of the new
	// facts.
	ctx := context.Background()
	for _, k := range e.known() {
		p := filepath.Join(e.root, filepath.FromSlash(k.RelPath))
		fp, err := Fingerprint(p)
		if err != nil {
			t.Fatal(err)
		}
		old := model.Probe{Container: "matroska", DurationMS: 1000, Streams: []model.Stream{{Index: 0, Kind: "video", Codec: "h264", Width: 320, Height: 180}}}
		target := db.ProbeTarget{FileID: k.ID, Path: p, Size: k.Size, MtimeNS: k.MtimeNS}
		if saved, err := e.db.SaveProbe(ctx, target, old, fp, probe.Version-1, 1); err != nil || !saved {
			t.Fatalf("%s: saved %v, %v", k.RelPath, saved, err)
		}
	}
	if n := len(e.toProbe()); n != len(files) {
		t.Fatalf("%d files behind the probe's version, want %d", n, len(files))
	}

	// The first start after the upgrade.
	e.start(q)
	for path := range files {
		if n := runs(path); n != 1 {
			b, _ := os.ReadFile(filepath.Join(filepath.Dir(ffprobe), "runs.log"))
			t.Errorf("%s: probed %d times at the first start, want once\n%s", filepath.Base(path), n, b)
		}
	}
	if left := e.toProbe(); len(left) != 0 {
		t.Fatalf("left to probe: %v", left)
	}
	if ts, _ := e.db.Tasks(ctx); len(ts) != 0 {
		t.Fatalf("tasks left: %+v", ts)
	}
	phoneID := e.known()["Phone Clip (2024)/Phone Clip (2024).mov"].ID
	d, err := e.db.FileDetailOf(ctx, phoneID, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Streams) != 1 || d.Streams[0].Rotation != 90 || d.Container != "mov" {
		t.Fatalf("the phone's clip after the upgrade: %s %+v", d.Container, d.Streams)
	}

	// A second start probes nothing.
	e.start(q)
	for path := range files {
		if n := runs(path); n != 1 {
			t.Errorf("%s: probed %d times after a second start, want once in all", filepath.Base(path), n)
		}
	}
}
