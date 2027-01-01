// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// A copy's kind is what made it. It shows in the copy's name after the time,
// and each kind is pruned on its own: a week of nightly copies never pushes
// out the copy a migration made, which is the way back to an older release.
type kind struct {
	suffix string // after the time in the name; none for a copy made before a migration
	kept   int    // how many of the kind are kept
}

var (
	beforeMigration = kind{"", 3}
	requested       = kind{"requested", 3}
	nightly         = kind{"nightly", 7}
)

// nightlyDue is how old the newest nightly copy has to be for another to be
// made. The nightly tick comes a day after the one before, and the server
// asks at every start too: a server that restarts, or that is off at the
// hour of the tick, still gets a copy a day, and a restart loop does not
// push the week's copies out.
const nightlyDue = 20 * time.Hour

// ErrNoRoom is wrapped by the error of a copy that was not made for want of
// room in the data directory.
var ErrNoRoom = errors.New("db: no room for a copy of the database")

// Copy is a backup that was made.
type Copy struct {
	Path   string // the file, in backup/ beside the database
	Size   int64  // in bytes
	Schema int    // the schema version it holds
}

// freeSpace is the room left for an unprivileged user on the file system
// that holds dir. Tests replace it.
var freeSpace = func(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

// RequestedBackup copies the whole database into backup/ now, for an admin
// who asked for it, and returns the copy.
func (d *DB) RequestedBackup(ctx context.Context) (c Copy, err error) {
	err = d.oneCopy(ctx, func() (err error) {
		c, err = d.backupNow(ctx, requested, time.Now())
		return err
	})
	if err == nil {
		d.copyFailed.Store(nil)
	}
	return c, err
}

// failedCopy is a nightly copy that was not made.
type failedCopy struct {
	at      time.Time
	message string
}

// CopyFailure says why the database has no new copy.
type CopyFailure struct {
	At      time.Time // when the nightly copy failed
	Message string    // why
	Newest  time.Time // when the newest copy there is was made, or zero
}

// FailedCopy is the last nightly copy's failure, while no copy has been
// made since, for an admin to be told of (docs/04-api.md, section 8.7). It
// is kept by the running server only: the next start makes a copy that is
// due, and fails again when what was wrong still is.
func (d *DB) FailedCopy(now time.Time) (CopyFailure, bool) {
	f := d.copyFailed.Load()
	if f == nil {
		return CopyFailure{}, false
	}
	dir := filepath.Join(filepath.Dir(d.path), "backup")
	out := CopyFailure{At: f.at, Message: f.message}
	for _, k := range []kind{beforeMigration, requested, nightly} {
		if at, ok := newestCopy(dir, k, now); ok && at.After(out.Newest) {
			out.Newest = at
		}
	}
	return out, true
}

// NightlyBackup copies the whole database into backup/ for the night, unless
// a nightly copy under nightlyDue old is there already, and says whether it
// made one. now is the time of the copy.
func (d *DB) NightlyBackup(ctx context.Context, now time.Time) (c Copy, made bool, err error) {
	err = d.oneCopy(ctx, func() (err error) {
		if at, ok := newestCopy(filepath.Join(filepath.Dir(d.path), "backup"), nightly, now); ok && now.Sub(at) < nightlyDue {
			return nil
		}
		if c, err = d.backupNow(ctx, nightly, now); err == nil {
			made = true
		}
		return err
	})
	switch {
	case made:
		d.copyFailed.Store(nil)
	case err != nil && ctx.Err() == nil:
		d.copyFailed.Store(&failedCopy{at: now, message: err.Error()})
	}
	return c, made, err
}

// oneCopy runs fn, which makes a copy, when no other is being made. Writes
// and reads go on meanwhile.
func (d *DB) oneCopy(ctx context.Context, fn func() error) error {
	select {
	case d.copies <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-d.copies }()
	if d.closed {
		return ErrClosed
	}
	return fn()
}

// exclusively runs fn while it holds the write lock, as a write does.
// Readers go on.
func (d *DB) exclusively(ctx context.Context, fn func() error) error {
	select {
	case d.lock <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-d.lock }()
	if d.closed {
		return ErrClosed
	}
	return fn()
}

// backupNow makes a copy of the open database, which is at the newest schema.
func (d *DB) backupNow(ctx context.Context, k kind, at time.Time) (Copy, error) {
	return d.backup(ctx, k, SchemaVersion(), at)
}

// backup copies the database, at schema version from, into backup/ beside
// it, named for the time at, and returns the copy.
//
// The copy is VACUUM INTO, which writes a consistent snapshot of the whole
// database, every table and index and what is still in the write-ahead log,
// into a new file (vacuumInto). It is written under a name ending in
// ".partial" and renamed once it is complete and on disk, so that a copy cut
// short by a crash is never taken for a backup. Without room for the copy and
// as much again, it refuses, and nothing is changed. Of each kind only a few
// are kept (pruneBackups).
func (d *DB) backup(ctx context.Context, k kind, from int, at time.Time) (Copy, error) {
	dir := filepath.Join(filepath.Dir(d.path), "backup")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Copy{}, fmt.Errorf("db: make %s for the copy of the database: %w", dir, err)
	}
	var size int64
	for _, p := range []string{d.path, d.path + "-wal"} {
		if fi, err := os.Stat(p); err == nil {
			size += fi.Size()
		}
	}
	need := uint64(2 * size)
	free, err := freeSpace(dir)
	if err != nil {
		return Copy{}, fmt.Errorf("db: how much room %s has: %w", dir, err)
	}
	if free < need {
		return Copy{}, fmt.Errorf("%w: %s has %d MB free and the copy needs about %d MB (the database's size, and as much again as room for what it does meanwhile)",
			ErrNoRoom, dir, free>>20, (need+1<<20-1)>>20)
	}

	name := fmt.Sprintf("runnel-schema%d-%s", from, at.UTC().Format("20060102-150405"))
	if k.suffix != "" {
		name += "-" + k.suffix
	}
	final := filepath.Join(dir, name+".db")
	partial := final + ".partial"
	os.Remove(partial)
	// The copy holds what the database does, password hashes and the
	// metadata key among it: readable by the server's own user only, from
	// the moment it exists. VACUUM INTO writes into a file that is not there
	// or is empty, so the file is made empty, with that mode, first.
	empty, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	empty.Close()
	if err := d.vacuumInto(ctx, partial); err != nil {
		os.Remove(partial)
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	if err := os.Chmod(partial, 0o600); err != nil {
		os.Remove(partial)
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	if err := checkCopy(ctx, partial); err != nil {
		os.Remove(partial)
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	if err := syncFile(partial); err != nil {
		os.Remove(partial)
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	if err := os.Rename(partial, final); err != nil {
		os.Remove(partial)
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	if err := syncFile(dir); err != nil {
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	fi, err := os.Stat(final)
	if err != nil {
		return Copy{}, fmt.Errorf("db: copy the database into %s: %w", dir, err)
	}
	pruneBackups(dir, name+".db")
	return Copy{Path: final, Size: fi.Size(), Schema: from}, nil
}

// vacuumInto writes the database as it is now into the file at path, which is
// empty. It runs on a connection of its own, and without the write lock:
// VACUUM INTO only reads the database, in one read transaction, and with a
// write-ahead log readers and the writer do not wait for each other (SQLite's
// pages "VACUUM" and "Write-Ahead Logging"). So what is written meanwhile is
// not in the copy, and the log grows until the copy is done. The readers'
// connections cannot make it: query_only keeps them from writing the copy.
func (d *DB) vacuumInto(ctx context.Context, path string) error {
	c, err := sql.Open("sqlite3", d.path+"?"+pragmas)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// checkCopy reads a copy back and has SQLite look it over, so that a copy
// that could not be restored is not kept as a backup (D93). quick_check
// reads every page and every row, and leaves out only the comparison of the
// indexes with their tables. Tests replace it.
var checkCopy = func(ctx context.Context, path string) error {
	c, err := sql.Open("sqlite3", path+"?_query_only=1")
	if err != nil {
		return fmt.Errorf("check the copy: %w", err)
	}
	defer c.Close()
	var result string
	if err := c.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return fmt.Errorf("check the copy: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("the copy did not pass SQLite's check: %s", result)
	}
	return nil
}

func syncFile(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// backupName is a copy's file name taken apart: the schema version it holds,
// the time it was made (UTC) and its kind's suffix.
func backupName(n string) (schema int, at time.Time, suffix string, ok bool) {
	n, ok = strings.CutSuffix(n, ".db")
	if !ok {
		return 0, time.Time{}, "", false
	}
	parts := strings.Split(n, "-")
	if len(parts) < 4 || len(parts) > 5 || parts[0] != "runnel" || !strings.HasPrefix(parts[1], "schema") {
		return 0, time.Time{}, "", false
	}
	schema, err := strconv.Atoi(strings.TrimPrefix(parts[1], "schema"))
	if err != nil {
		return 0, time.Time{}, "", false
	}
	at, err = time.Parse("20060102-150405", parts[2]+"-"+parts[3])
	if err != nil {
		return 0, time.Time{}, "", false
	}
	if len(parts) == 5 {
		suffix = parts[4]
	}
	return schema, at, suffix, true
}

// newestCopy is the time of the newest copy of a kind in dir that is not
// dated after now. A copy made while the clock was ahead says nothing of
// when the next is due.
func newestCopy(dir string, k kind, now time.Time) (at time.Time, found bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}, false
	}
	for _, e := range entries {
		if _, t, suffix, ok := backupName(e.Name()); ok && suffix == k.suffix && t.After(at) && !t.After(now) {
			at, found = t, true
		}
	}
	return at, found
}

// pruneBackups deletes what a copy cut short left, and the copies past those
// that are kept. Of those asked for and those of the night it keeps the
// newest few, by the time in their names. Of those made before a migration it
// keeps the newest of each schema version, for the few highest versions: a
// start that fails part way and is started again makes a copy each time, and
// those may not push out the one the release before can open. made, the name
// of the copy just made, is never deleted, whatever time the clock gave it.
func pruneBackups(dir, made string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type copyOf struct {
		name   string
		schema int
		at     time.Time
	}
	copies := map[string][]copyOf{} // by suffix
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, "runnel-schema") {
			continue
		}
		if strings.HasSuffix(n, ".partial") {
			os.Remove(filepath.Join(dir, n))
			continue
		}
		if schema, at, suffix, ok := backupName(n); ok {
			copies[suffix] = append(copies[suffix], copyOf{n, schema, at})
		}
	}
	for _, k := range []kind{beforeMigration, requested, nightly} {
		of := copies[k.suffix]
		sort.Slice(of, func(i, j int) bool {
			if k == beforeMigration && of[i].schema != of[j].schema {
				return of[i].schema > of[j].schema
			}
			if (of[i].name == made) != (of[j].name == made) {
				return of[i].name == made
			}
			if !of[i].at.Equal(of[j].at) {
				return of[i].at.After(of[j].at)
			}
			return of[i].name > of[j].name
		})
		kept, last := 0, -1
		for _, c := range of {
			// A second copy of a schema version adds nothing before a
			// migration.
			if kept < k.kept && !(k == beforeMigration && c.schema == last) {
				kept, last = kept+1, c.schema
				continue
			}
			if c.name != made {
				os.Remove(filepath.Join(dir, c.name))
			}
		}
	}
}
