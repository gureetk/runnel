// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/probe"
)

// failingFFprobe is an ffprobe that says reason of every file it is asked
// to read, as ffprobe does: the path, a colon and the reason.
func failingFFprobe(t *testing.T, reason string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffprobe")
	script := "#!/bin/sh\ncase \"$*\" in *-pix_fmts*) exit 0;; esac\nfor last; do :; done\necho \"$last: " + reason + "\" >&2\nexit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAFileThatTheSystemKeepsFromBeingReadIsNotMarked: a failure that is
// the system's and not the file's is returned, so that the queue tries
// again, and nothing is written on the file; a file that ffprobe cannot
// make sense of keeps its probe_error.
func TestAFileThatTheSystemKeepsFromBeingReadIsNotMarked(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		reason string
		marked bool
	}{
		{"Input/output error", false},
		{"Permission denied", false},
		{"Stale file handle", false},
		{"Invalid data found when processing input", true},
	} {
		t.Run(c.reason, func(t *testing.T) {
			e := newEnv(t, "movies")
			e.put("A Film (2001)/A Film (2001).mkv", 4000)
			e.scan()
			p := NewProbes(e.db, probe.New(failingFFprobe(t, c.reason), 1), e.s.log)
			files, err := e.db.LibraryFiles(ctx, e.lib.ID)
			if err != nil || len(files) != 1 {
				t.Fatal(files, err)
			}
			err = p.run(ctx, db.Task{Key: db.FileKey(files[0].ID)})
			report, rerr := e.db.UnreadableFiles(ctx, e.lib.ID)
			if rerr != nil {
				t.Fatal(rerr)
			}
			if c.marked != (len(report) == 1) || c.marked != (err == nil) {
				t.Errorf("marked %+v, the run returned %v", report, err)
			}
		})
	}
}

// TestReadable: a file that can be opened and read, empty or not, is
// readable, and what opens but cannot be read is not.
func TestReadable(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	os.WriteFile(empty, nil, 0o644)
	if err := readable(empty); err != nil {
		t.Errorf("an empty file: %v", err)
	}
	if err := readable(dir); err == nil {
		t.Error("a folder reads as a file")
	}
	if err := readable(filepath.Join(dir, "gone")); err == nil {
		t.Error("a file that is not there reads")
	}
}

// TestAnAdminScanTriesUnreadableFilesAgain: a file that ffprobe could not
// read is queued again by a scan that an admin asked for, and by no other.
func TestAnAdminScanTriesUnreadableFilesAgain(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	e.put("A Film (2001)/A Film (2001).mkv", 4000)
	e.scan()
	files, err := e.db.Unprobed(ctx, probe.Version)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	target, err := e.db.ProbeTargetOf(ctx, files[0], probe.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.SaveProbeError(ctx, target, "Invalid data found", "", probe.Version, 1); err != nil {
		t.Fatal(err)
	}
	queued := func() int {
		t.Helper()
		n, err := e.db.CountTasks(ctx, "probe", "queued")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Whatever the scan before left queued is put away.
	for {
		task, ok, err := e.db.ClaimTask(ctx, "probe", 1<<62)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if err := e.db.FinishTask(ctx, task, db.Done, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	e.s.Request(e.lib.ID)
	e.s.runAsked(ctx)
	if n := queued(); n != 0 {
		t.Fatalf("a scan: %d queued", n)
	}
	e.s.RequestByAdmin(e.lib.ID)
	e.s.runAsked(ctx)
	if n := queued(); n != 1 {
		t.Errorf("an admin's scan: %d queued", n)
	}
}
