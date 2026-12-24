// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An update with several migrations pending, of which a later one fails, is
// started again and again, as systemd and docker do. The copy that the
// release before can open stays.
func TestAFailingUpdateKeepsTheCopyOfTheOldRelease(t *testing.T) {
	ctx := context.Background()
	path := oldDatabase(t, 9)
	// Something in the database that migration 0012 cannot get past.
	raw := openRaw(t, path)
	if _, err := raw.Exec(`ALTER TABLE pairings ADD COLUMN approved_scope TEXT`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	for i := 1; i <= 5; i++ {
		d, err := Open(ctx, path)
		if err == nil {
			d.Close()
			t.Fatal("the update went through")
		}
		time.Sleep(1100 * time.Millisecond)
	}
	for _, n := range namesIn(t, backupDir(path)) {
		if schema, _, _, _ := backupName(n); schema == 9 {
			return
		}
	}
	t.Error("no copy at schema version 9 is left: the release before the update knows nothing newer")
}

// An update on a machine whose clock is behind, as one without a battery
// has until it has asked for the time: backup/ holds three copies of earlier
// updates, with later times in their names.
func TestTheCopyJustMadeIsKeptWhenTheClockIsBehind(t *testing.T) {
	ctx := context.Background()
	path := oldDatabase(t, 9)
	dir := backupDir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	year := time.Now().UTC().Year() + 1
	for i, schema := range []int{2, 5, 8} {
		name := fmt.Sprintf("runnel-schema%d-%d0%d01-120000.db", schema, year, i+1)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("an older copy"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	for _, n := range namesIn(t, dir) {
		if schema, _, _, _ := backupName(n); schema == 9 {
			return
		}
	}
	t.Error("the copy made before this update was pruned at once: there is none at schema 9")
}

// The same for a copy that an admin asks for: the answer may not name a
// file that is not there.
func TestARequestedCopyIsThereWhenTheClockIsBehind(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "runnel.db")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	later := time.Now().Add(400 * 24 * time.Hour)
	for i := range 3 {
		if _, err := d.backupNow(ctx, requested, later.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	c, err := d.RequestedBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.Path); err != nil {
		t.Errorf("answered %s, %d bytes: %v", filepath.Base(c.Path), c.Size, err)
	}
}

// A nightly copy made while the clock was years ahead, and then the clock is
// right again: the nights after it get their copies.
func TestNightlyCopiesGoOnAfterAClockThatWasAhead(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "runnel.db")
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now()
	if _, made, err := d.NightlyBackup(ctx, now.AddDate(3, 0, 0)); err != nil || !made {
		t.Fatal(made, err)
	}
	nights := 0
	for i := range 30 {
		_, made, err := d.NightlyBackup(ctx, now.AddDate(0, 0, i))
		if err != nil {
			t.Fatal(err)
		}
		if made {
			nights++
		}
	}
	if nights != 30 {
		t.Errorf("a copy was made on %d of the 30 nights after the clock was put right", nights)
	}
}
