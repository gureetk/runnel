// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/tasks"
)

// TestBackupCommand: runnel backup asks the running server for a copy of its
// database, and answers where it is and how large.
func TestBackupCommand(t *testing.T) {
	srv := startServer(t)
	t.Setenv("RUNNEL_DATA", srv.data)
	t.Setenv("RUNNEL_LISTEN", srv.addr)

	var out, errOut bytes.Buffer
	if code := run([]string{"backup"}, os.Stdin, &out, &errOut); code != 0 {
		t.Fatalf("runnel backup: %d\n%s%s", code, out.String(), errOut.String())
	}
	copies, _ := filepath.Glob(filepath.Join(srv.data, "backup", "runnel-schema*-requested.db"))
	if len(copies) != 1 {
		t.Fatalf("backup/ holds %q", copies)
	}
	fi, err := os.Stat(copies[0])
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Copied the database to %s (%d bytes).\n", copies[0], fi.Size())
	if out.String() != want || fi.Size() == 0 {
		t.Errorf("the answer %q, want %q", out.String(), want)
	}
	if !strings.Contains(srv.logs.String(), "database copied on request") {
		t.Errorf("the log does not say it:\n%s", srv.logs.String())
	}

	// It takes no arguments, says what it does, and is in the list of
	// commands.
	out.Reset()
	errOut.Reset()
	if code := run([]string{"backup", "now"}, os.Stdin, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "Usage: runnel backup") ||
		!strings.Contains(errOut.String(), "RUNNEL_NIGHTLY_BACKUP") {
		t.Errorf("an argument: %d %q", code, errOut.String())
	}
	out.Reset()
	if run([]string{"help"}, os.Stdin, &out, &errOut); !strings.Contains(out.String(), "  backup ") {
		t.Errorf("the list of commands does not name backup:\n%s", out.String())
	}

	// Without the server, it says so.
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	errOut.Reset()
	if code := run([]string{"backup"}, os.Stdin, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "cannot reach the server") {
		t.Errorf("a server that is stopped: %d %q", code, errOut.String())
	}
}

// openData opens the database of a data directory, for a test of the
// nightly copy.
func openData(t *testing.T) (*db.DB, string) {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(context.Background(), filepath.Join(dir, "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, filepath.Join(dir, "backup")
}

// TestNightlyCopy: the cleanup that opens each night copies the database
// first, unless RUNNEL_NIGHTLY_BACKUP turned it off, and waits at the
// playback gate.
func TestNightlyCopy(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(&logBuffer{}, nil))
	nightly := func(dir string) []string {
		m, _ := filepath.Glob(filepath.Join(dir, "runnel-schema*-nightly.db"))
		return m
	}

	d, dir := openData(t)
	nightlyCopy(ctx, d, tasks.NewGate(), false, log)
	if got := nightly(dir); len(got) != 0 {
		t.Fatalf("with the setting off, a copy was made: %q", got)
	}
	nightlyCopy(ctx, d, tasks.NewGate(), true, log)
	if got := nightly(dir); len(got) != 1 {
		t.Fatalf("with the setting on: %q", got)
	}
	// At the server's start the same day: no second copy.
	nightlyCopy(ctx, d, tasks.NewGate(), true, log)
	if got := nightly(dir); len(got) != 1 {
		t.Fatalf("a second start the same day: %q", got)
	}

	// A playback that is starting holds the copy back until it has started.
	d, dir = openData(t)
	gate := tasks.NewGate()
	release := gate.Hold()
	done := make(chan struct{})
	go func() {
		defer close(done)
		nightlyCopy(ctx, d, gate, true, log)
	}()
	select {
	case <-done:
		t.Fatal("the copy was made while a playback was starting")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the copy was not made once the playback had started")
	}
	if got := nightly(dir); len(got) != 1 {
		t.Fatalf("after the gate opened: %q", got)
	}
}

// TestTheServerCopiesForTheNight: a server that starts with the setting on
// has copied its database before its walk.
func TestTheServerCopiesForTheNight(t *testing.T) {
	srv := startServer(t, func(c *config.Config) { c.NightlyBackup = true })
	srv.waitFor(t, `msg="database copied for the night" copy=\S+-nightly\.db bytes=\d+ schema=\d+`)
	if m, _ := filepath.Glob(filepath.Join(srv.data, "backup", "runnel-schema*-nightly.db")); len(m) != 1 {
		t.Fatalf("backup/ holds %q", m)
	}
}
