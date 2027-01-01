// SPDX-License-Identifier: GPL-3.0-or-later

// Package db owns the SQLite database: opening it with its pragmas, the
// migrations, the one writer and the change sequence. SQL lives in this
// package and nowhere else (docs/02-architecture.md, section 4).
//
// The rules are in docs/03-data-model.md, sections 2, 5 and 7.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gureetk/runnel/internal/away"
	"github.com/gureetk/runnel/internal/contain"

	_ "github.com/mattn/go-sqlite3" // registers "sqlite3"; built with -tags sqlite_fts5
)

// readers is the most connections that read at once.
const readers = 4

// pragmas are set on every connection, writer and readers alike
// (docs/03-data-model.md, section 2). The driver applies them as it opens
// each connection.
const pragmas = "_journal_mode=WAL&_synchronous=NORMAL&_foreign_keys=1&_busy_timeout=5000&_cache_size=-1000"

// DB is the server's database: one connection that writes, used by one
// goroutine at a time, and a few that read.
type DB struct {
	w *sql.DB // one connection; every transaction is BEGIN IMMEDIATE
	r *sql.DB // up to readers connections, each with query_only set

	// lock is the write lock. Writers queue on it, in the process, so that
	// SQLite never has two of this process's writers waiting on each other.
	lock chan struct{}

	// copies is held while a copy of the database is made, so that there is
	// one at a time and Close waits for it. Who takes lock too takes it after
	// this one.
	copies chan struct{}

	closed bool // set by Close while it holds lock and copies, read while holding either

	// Links is the rule for a file of a library that is reached through a
	// link (D78). The server sets it once, before anything else uses the
	// database. The zero value follows no link out of its folder. The
	// functions here that hand back a path to open apply it.
	Links contain.Policy

	// Away is the work on folders that may never answer: the links that
	// folderLinks follows, and what the API opens and lists. One for both, so
	// that one bound holds for the server.
	Away *away.Folders
	// followLinks is filepath.EvalSymlinks and linksLimit LinksLimit: others
	// in tests.
	followLinks func(string) (string, error)
	linksLimit  time.Duration

	// Backup is the copy of the database that opening it made in backup/
	// before the migrations it applied, or "" when none was made.
	Backup string
	path   string

	// Loose is the files of the database that could not be made readable by
	// the server's own user only, and what stopped it: empty when they are
	// all private. The server logs it as a warning.
	Loose []string

	// epoch is set by StartEpoch, for the server: the change feed's epoch
	// of this run, whose clean stop Close records. Read and written only
	// while holding lock.
	epoch string

	// builds holds one lock for each library that was built: a channel of
	// one place, taken by LockBuild.
	builds sync.Map

	// secret is the one images' keys are made with, once it was read.
	secret atomic.Pointer[[]byte]

	// copyFailed is why the last nightly copy was not made, and nil once a
	// copy has been made since (FailedCopy).
	copyFailed atomic.Pointer[failedCopy]
}

// ErrClosed is returned by a write after Close.
var ErrClosed = errors.New("db: the database is closed")

// Open opens the database at path, creating it if needed, checks that the
// driver was built with FTS5, and applies the migrations it is missing.
func Open(ctx context.Context, path string) (*DB, error) {
	// The driver reads what follows a '?' as its own options.
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("db: %q: a database path must not contain '?'", path)
	}

	loose, err := private(path)
	if err != nil {
		return nil, err
	}

	w, err := sql.Open("sqlite3", path+"?"+pragmas+"&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("db: open writer: %w", err)
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	w.SetConnMaxIdleTime(0)

	d := &DB{w: w, lock: make(chan struct{}, 1), copies: make(chan struct{}, 1), path: path, Loose: loose,
		Away: away.New(), followLinks: filepath.EvalSymlinks, linksLimit: LinksLimit}

	if err := checkFTS5(ctx, w); err != nil {
		w.Close()
		return nil, err
	}
	if err := d.migrate(ctx); err != nil {
		w.Close()
		return nil, err
	}

	// Readers are opened after the writer has put the file in WAL mode.
	r, err := sql.Open("sqlite3", path+"?"+pragmas+"&_query_only=1")
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("db: open readers: %w", err)
	}
	r.SetMaxOpenConns(readers)
	r.SetMaxIdleConns(readers)
	d.r = r
	if err := r.PingContext(ctx); err != nil {
		d.Close()
		return nil, fmt.Errorf("db: open readers: %w", err)
	}
	return d, nil
}

// private makes the database's files readable by the server's own user
// only, before SQLite opens them: the file is made with mode 0600, and one
// that exists is tightened to it. SQLite gives its -wal and -shm files the
// mode of the database file, so the one file makes all three private
// wherever the data directory's own mode came from: a directory made by
// hand, or a bind mount, is as its maker left it. The -wal and -shm that an
// older server left, made 0644, are tightened too. A file that cannot be
// tightened is named in the result, with the reason.
func private(path string) (loose []string, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	defer f.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		fi, err := os.Stat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil && fi.Mode().Perm()&^0o600 == 0 {
			continue
		}
		if err == nil {
			err = os.Chmod(p, 0o600)
		}
		if err != nil {
			loose = append(loose, p+": "+err.Error())
		}
	}
	return loose, nil
}

// Close waits for a write and a copy in progress to finish, then closes every
// connection. A write after Close returns ErrClosed. Closing twice is
// harmless.
//
// For a server, one that called StartEpoch, this is the clean stop: its
// last write records where the sequence stands, and the next start's epoch
// carries on from this one. If that write fails, or is lost with the power
// before a checkpoint has put it in the database file, the database says
// that a server was running, and the next start carries on from nothing.
func (d *DB) Close() error {
	d.copies <- struct{}{}
	defer func() { <-d.copies }()
	d.lock <- struct{}{}
	defer func() { <-d.lock }()
	if d.closed {
		return nil
	}
	d.closed = true
	var errs []error
	if d.epoch != "" {
		// No write follows this one: closed is set, and the lock is held.
		errs = append(errs, d.stopEpoch())
	}
	if d.r != nil {
		errs = append(errs, d.r.Close())
	}
	errs = append(errs, d.w.Close())
	return errors.Join(errs...)
}

// checkFTS5 fails with an explanation when the driver was built without
// the sqlite_fts5 tag. The search table of migration 0001 needs FTS5.
func checkFTS5(ctx context.Context, w *sql.DB) error {
	var used int
	if err := w.QueryRowContext(ctx, `SELECT sqlite_compileoption_used('ENABLE_FTS5')`).Scan(&used); err != nil {
		return fmt.Errorf("db: %w", err)
	}
	if used != 1 {
		return errors.New("db: this binary was built without FTS5; build it with -tags sqlite_fts5")
	}
	return nil
}
