// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// The change feed's epoch (D60, D73; docs/03-data-model.md, section 4).
//
// A client's copy of the library carries on from a sequence value. That is
// sound only while this database's sequence carries on from the one the
// client saw, and there are ordinary ways for it not to, with the instance
// id unchanged: a copy of the database put back, a whole data directory or
// a machine set back to an earlier state, and the last transactions lost
// when the power goes, since a commit in WAL mode with synchronous=NORMAL
// is not synced. Once the sequence has passed the client's value again, the
// sequence alone cannot tell.
//
// So every start of the server makes a new epoch, a random value, and
// writes in the database which epochs before it this one carries on from,
// each with the sequence value its clean stop left. The one before is
// among them only when the database says that it was closed cleanly and is
// still where that left it. A client names the epoch its copy is of, and is
// carried on when it names the server's own or one of those, at or below
// where that one stopped.
//
// All of it is rows of meta, in the database and not beside it, and that is
// the point. Whatever state the database is in after a copy was put back or
// commits were lost, it is a state it once was in, and it holds the epochs
// that state can answer for and no other. An epoch made after that state
// is in no row of it, and its name is random, so the start that follows
// cannot make it again: a copy of such an epoch is told to start again.
// Nothing here depends on what is on disk when: a start whose rows are
// lost with the power is an epoch that no later start has heard of.
//
// All of that rests on the start that follows. A machine set back to a
// snapshot that holds its memory has none: the server that ran then runs
// again, in the epoch it made, and a copy that synced after the snapshot
// is not told. Killed, and not stopped, that server leaves no record of a
// stop, and the next start carries on from none.

// EpochsKept is how many epochs before its own a start keeps, the newest:
// a copy that last synced more clean starts ago than this starts again. It
// is what bounds the row. At a start a day, 256 is over eight months; the
// row is then under 12 KiB [each entry is 40 to 50 bytes of JSON].
const EpochsKept = 256

// EpochReason is why an epoch carries on from none before it, so that
// every copy starts again.
type EpochReason string

const (
	// EpochCarriesOn: the epoch carries on from the one before.
	EpochCarriesOn EpochReason = ""
	// EpochFirst: the database has had no epoch: a new database, or one
	// that a release before the epoch made.
	EpochFirst EpochReason = "first"
	// EpochNotStopped: the database holds no record that the server of the
	// epoch before closed it. That server was killed, or crashed, or lost
	// power, or the database is a copy made while it ran, as a backup is,
	// and the server cannot tell which.
	EpochNotStopped EpochReason = "not_stopped"
	// EpochSequence: the sequence is not where the clean stop left it:
	// something wrote to the database after the server closed it.
	EpochSequence EpochReason = "sequence"
)

// idCounters are the rows of meta that hold the highest id given to a kind
// of row that a client keeps the id of (newID), each with that kind's table.
var idCounters = []struct{ key, table string }{
	{"last_item_id", "items"}, {"last_file_id", "files"}, {"last_library_id", "libraries"},
	{"last_root_id", "roots"}, {"last_user_id", "users"}, {"last_token_id", "tokens"},
	{"last_person_id", "people"},
}

// passIDs raises each counter to now, in milliseconds, at a start whose
// epoch carries on from none. The database may then be an earlier state of
// one that gave ids since, as a copy put back is: its counters went back
// with it, and an id given since would be given again, to something else.
// Counting on from the time, it never is, and an id a client kept names the
// same thing or nothing (D92). No run of the server counts past the time:
// that would take a thousand new rows of a kind every millisecond.
// A database that has had no epoch and given no id is new, and counts
// from 1.
func (t *Tx) passIDs(ctx context.Context, why EpochReason, now int64) error {
	for _, c := range idCounters {
		var highest int64
		if err := t.tx.QueryRowContext(ctx, `SELECT max(COALESCE((SELECT max(id) FROM `+c.table+`), 0),
			  COALESCE((SELECT CAST(value AS INTEGER) FROM meta WHERE key = ?), 0))`, c.key).Scan(&highest); err != nil {
			return fmt.Errorf("db: the ids given of %s: %w", c.table, err)
		}
		if why == EpochFirst && highest == 0 {
			continue
		}
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, c.key, max(highest, now)); err != nil {
			return fmt.Errorf("db: pass the ids given of %s: %w", c.table, err)
		}
	}
	return nil
}

// Stopped is an epoch that ended with a clean stop, and where its
// sequence stood then.
type Stopped struct {
	Epoch string `json:"epoch"`
	Seq   int64  `json:"seq"`
}

// Epoch is the change feed's epoch for one run of the server.
type Epoch struct {
	// ID is the epoch: 16 hexadecimal digits, made by this start.
	ID string
	// Why is why it carries on from no epoch before it, or EpochCarriesOn.
	Why EpochReason
	// Seq is where the sequence stands, and StoppedAt where the database
	// says a clean stop left it, when the two differ.
	Seq, StoppedAt int64
	// Before holds the epochs this one carries on from, the oldest first
	// and the one before it last. It is empty unless Why is EpochCarriesOn.
	Before []Stopped
}

// CarriesOn returns, for each epoch this one carries on from, where its
// clean stop left the sequence: a copy of that epoch at or below that value
// carries on in this one.
func (e Epoch) CarriesOn() map[string]int64 {
	if len(e.Before) == 0 {
		return nil
	}
	m := make(map[string]int64, len(e.Before))
	for _, b := range e.Before {
		m[b.Epoch] = b.Seq
	}
	return m
}

// StartEpoch is the start-up check of the change feed's epoch. It makes
// this run's epoch, and finds which epochs before it this one carries on
// from: the one before and those that one carried on from, when the
// database says that the run before closed it and its sequence is where
// that left it; none otherwise, and it says why. It reads, decides and
// writes in one write transaction, so two starts on one database cannot
// both carry on from the same stop. Close records the clean stop.
//
// The server calls it once, right after Open and before anything can take
// a sequence value. Only a process that serves the database may call it.
func (d *DB) StartEpoch(ctx context.Context) (Epoch, error) {
	var e Epoch
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var before, stopped, chain sql.NullString
		var seq int64
		if err := tx.tx.QueryRowContext(ctx, `SELECT (SELECT value FROM meta WHERE key = 'epoch'),
			  (SELECT value FROM meta WHERE key = 'epoch_stopped'),
			  (SELECT value FROM meta WHERE key = 'epoch_before'),
			  (SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq')`).Scan(&before, &stopped, &chain, &seq); err != nil {
			return err
		}
		e = Epoch{ID: newEpoch(), Seq: seq}
		switch {
		case !before.Valid:
			e.Why = EpochFirst
		case !stopped.Valid:
			e.Why = EpochNotStopped
		default:
			// Equal, and not only at or above: a database ahead of its
			// stop was written to by something that kept no record, and
			// is not the one that was closed either.
			at, err := strconv.ParseInt(stopped.String, 10, 64)
			if err != nil || at != seq {
				e.Why, e.StoppedAt = EpochSequence, at
			}
		}
		if e.Why == EpochCarriesOn {
			// A row that does not read counts as none: the epoch then
			// carries on from the one before alone.
			if chain.Valid {
				_ = json.Unmarshal([]byte(chain.String), &e.Before)
			}
			e.Before = append(e.Before, Stopped{Epoch: before.String, Seq: seq})
			if n := len(e.Before) - EpochsKept; n > 0 {
				e.Before = e.Before[n:]
			}
		} else if err := tx.passIDs(ctx, e.Why, time.Now().UnixMilli()); err != nil {
			return err
		}
		// The record of the stop goes as the epoch is made: from here to
		// a clean stop the database says that a server is running.
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM meta WHERE key IN ('epoch_stopped', 'epoch_before')`); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('epoch', ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, e.ID); err != nil {
			return err
		}
		if len(e.Before) == 0 {
			return nil
		}
		b, err := json.Marshal(e.Before)
		if err != nil {
			return err
		}
		_, err = tx.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('epoch_before', ?)`, string(b))
		return err
	})
	if err == nil {
		err = d.exclusively(ctx, func() error {
			d.epoch = e.ID
			return nil
		})
	}
	if err != nil {
		return Epoch{}, fmt.Errorf("db: the change feed's epoch: %w", err)
	}
	return e, nil
}

// stopEpoch records the clean stop of the epoch that StartEpoch made: where
// the sequence stands. Close calls it while it holds the write lock, as its
// last write, so the sequence is where the record says for as long as the
// record is there. It writes nothing when the database holds another epoch
// than this server's: a second server was started on it, and this one's
// stop says nothing about where that one leaves the sequence.
func (d *DB) stopEpoch() error {
	_, err := d.w.ExecContext(context.Background(), `INSERT INTO meta (key, value)
		SELECT 'epoch_stopped', value FROM meta
		WHERE key = 'seq' AND (SELECT value FROM meta WHERE key = 'epoch') = ?
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, d.epoch)
	if err != nil {
		return fmt.Errorf("db: record the clean stop: %w", err)
	}
	return nil
}

// newEpoch returns a new epoch: eight random bytes in hexadecimal.
func newEpoch() string {
	var b [8]byte
	rand.Read(b[:]) // never fails (crypto/rand, Go 1.24)
	return hex.EncodeToString(b[:])
}
