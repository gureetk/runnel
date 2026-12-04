// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The change feed's epoch (D60; docs/03-data-model.md, section 5).
//
// A client's copy of the library carries on from a sequence value. That is
// sound only while this database's sequence carries on from the one the
// client saw, and there are two ordinary ways for it not to, with the
// instance id unchanged: a copy of the database put back (section 7), and
// the last transactions lost when the power goes, since a commit in WAL
// mode with synchronous=NORMAL is not synced. Once the sequence has passed
// the client's value again, the sequence alone cannot tell.
//
// So the server keeps an epoch, a random value, and at every start makes a
// new one unless it can vouch for the sequence: the stop before was clean,
// and the database is where that stop left it. What says so is a record in
// a small file beside the database and not in it, so that a copy put back
// does not bring the record with it.

// StateFile is the name of the record's file, in the database's directory.
const StateFile = "sync.state"

// The two states a record can be in.
const (
	stateRunning = "running" // a server has the database open, or stopped without closing it
	stateStopped = "stopped" // the database was closed, with the sequence at Seq
)

// record is what the file holds: one line of JSON.
type record struct {
	// Epoch is the epoch of the server that wrote the record.
	Epoch string `json:"epoch"`
	State string `json:"state"`
	// Seq is where the sequence stood when the database was closed. A
	// record that says running has none: nothing is written to the file
	// while the server runs.
	Seq int64 `json:"seq,omitempty"`
}

// EpochReason is why a start made a new epoch.
type EpochReason string

const (
	// EpochKept: the epoch of the run before carries on.
	EpochKept EpochReason = ""
	// EpochFirst: the database has had no epoch, and no record is beside
	// it: a new database, or one that a release before the epoch made.
	EpochFirst EpochReason = "first"
	// EpochNoRecord: no record is beside the database. It was moved to
	// another directory or another machine, or the file was deleted.
	EpochNoRecord EpochReason = "no_record"
	// EpochBadRecord: the record cannot be read.
	EpochBadRecord EpochReason = "bad_record"
	// EpochUnclean: the server that wrote the record did not close the
	// database. It was killed, or it crashed, or the machine lost power,
	// and the server cannot tell which.
	EpochUnclean EpochReason = "unclean_stop"
	// EpochOtherDatabase: the record is of another epoch than the
	// database: a copy made in an earlier epoch was put back.
	EpochOtherDatabase EpochReason = "other_database"
	// EpochSequence: the sequence is not where the stop left it: a copy
	// of the database was put back.
	EpochSequence EpochReason = "sequence"
)

// Epoch is the change feed's epoch for one run of the server.
type Epoch struct {
	// ID is the epoch: 16 hexadecimal digits.
	ID string
	// Why is why this start made a new one, or EpochKept.
	Why EpochReason
	// Seq is where the sequence stands, and StoppedAt where the record
	// says a clean stop left it, for the reasons that compare the two.
	Seq, StoppedAt int64
}

// StartEpoch is the start-up check of the change feed's epoch: it returns
// the epoch of the run before, when the record beside the database says
// that run closed the database and the database is as that left it, and
// otherwise makes a new one and says why. Then it records, in the file and
// on disk before it returns, that a server is running, which Close replaces
// with the sequence's value. So a server that never reaches Close leaves a
// record that says it was running, and the next start makes a new epoch.
//
// The server calls it once, right after Open and before anything can take
// a sequence value. Only a process that serves the database may call it:
// the record is of one server, and a second caller would take the first
// for one that stopped uncleanly.
func (d *DB) StartEpoch(ctx context.Context) (Epoch, error) {
	path := filepath.Join(filepath.Dir(d.path), StateFile)
	rec, recErr := readRecord(path)

	var e Epoch
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var have sql.NullString
		var seq int64
		if err := tx.tx.QueryRowContext(ctx, `SELECT (SELECT value FROM meta WHERE key = 'epoch'),
			  (SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq')`).Scan(&have, &seq); err != nil {
			return err
		}
		e = Epoch{ID: have.String, Seq: seq}
		switch {
		case errors.Is(recErr, fs.ErrNotExist) && !have.Valid:
			e.Why = EpochFirst
		case errors.Is(recErr, fs.ErrNotExist):
			e.Why = EpochNoRecord
		case recErr != nil:
			e.Why = EpochBadRecord
		case rec.State == stateRunning:
			e.Why = EpochUnclean
		case !have.Valid || rec.Epoch != have.String:
			e.Why = EpochOtherDatabase
		case rec.Seq != seq:
			// Behind is a copy put back. Ahead cannot come of this
			// server, which is the only thing that writes the database,
			// so it is another database too.
			e.Why, e.StoppedAt = EpochSequence, rec.Seq
		}
		if e.Why == EpochKept {
			return nil
		}
		e.ID = newEpoch()
		_, err := tx.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('epoch', ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, e.ID)
		return err
	})
	if err != nil {
		return Epoch{}, fmt.Errorf("db: the change feed's epoch: %w", err)
	}
	// From here to a clean stop the record says running. It is on disk
	// before any client is handed a sequence value of this run: a record
	// that still said "stopped" after a power cut would vouch for a
	// sequence that had gone back.
	err = d.exclusively(ctx, func() error {
		if err := writeRecord(path, record{Epoch: e.ID, State: stateRunning}); err != nil {
			return err
		}
		d.epoch, d.statePath = e.ID, path
		return nil
	})
	if err != nil {
		return Epoch{}, fmt.Errorf("db: record that the server is running, beside the database: %w", err)
	}
	return e, nil
}

// stopEpoch reads where the sequence stands as the database closes, for
// the record of a clean stop. Close calls it while it holds the write
// lock, after the last write.
func (d *DB) stopEpoch() (record, error) {
	rec := record{Epoch: d.epoch, State: stateStopped}
	err := d.w.QueryRowContext(context.Background(),
		`SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'`).Scan(&rec.Seq)
	if err != nil {
		return record{}, fmt.Errorf("db: read sequence: %w", err)
	}
	return rec, nil
}

// newEpoch returns a new epoch: eight random bytes in hexadecimal.
func newEpoch() string {
	var b [8]byte
	rand.Read(b[:]) // never fails (crypto/rand, Go 1.24)
	return hex.EncodeToString(b[:])
}

// readRecord reads the record at path. fs.ErrNotExist: there is none.
// Any other error: there is one, and it does not read as a record.
func readRecord(path string) (record, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return record{}, err
	}
	var rec record
	if err := json.Unmarshal(b, &rec); err != nil {
		return record{}, fmt.Errorf("%s: %w", path, err)
	}
	if rec.Epoch == "" || (rec.State != stateRunning && rec.State != stateStopped) {
		return record{}, fmt.Errorf("%s: not a record of the change feed's epoch", path)
	}
	return rec, nil
}

// writeRecord replaces the record at path, and returns once the new one is
// on disk: it is written under another name and synced, renamed over the
// old one, and the directory is synced, as fsync(2) asks for a new name.
// After a crash the file is the old record or the new one, whole.
func writeRecord(path string, rec record) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	partial := path + ".partial"
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(partial, path)
	}
	if err != nil {
		os.Remove(partial)
		return err
	}
	return syncFile(filepath.Dir(path))
}
