// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sync"
	"testing"
	"time"
)

// openIn opens the database of a data directory, as the server does.
func openIn(t *testing.T, dir string) *DB {
	t.Helper()
	d, err := Open(context.Background(), filepath.Join(dir, "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// startEpoch is the server's start-up check.
func startEpoch(t *testing.T, d *DB) Epoch {
	t.Helper()
	e, err := d.StartEpoch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// takeSeq takes n values of the change sequence, as n changes that clients
// see do, and returns where it stands.
func takeSeq(t *testing.T, d *DB, n int) int64 {
	t.Helper()
	ctx := context.Background()
	for range n {
		if err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
			_, err := tx.Seq(ctx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	seq, err := d.Seq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// die ends a database as a process that is killed does: its connections go,
// and nothing is recorded.
func die(d *DB) {
	d.lock <- struct{}{}
	defer func() { <-d.lock }()
	d.closed = true
	d.r.Close()
	d.w.Close()
}

// metaValue reads a row of meta, and whether it is there.
func metaValue(t *testing.T, d *DB, key string) (string, bool) {
	t.Helper()
	var v string
	err := d.r.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if err != nil && err.Error() != "sql: no rows in result set" {
		t.Fatal(err)
	}
	return v, err == nil
}

// stoppedIn reads what a data directory's database, with no server on it,
// says of its last stop: the epoch it holds, and where a clean stop left
// the sequence, if it records one.
func stoppedIn(t *testing.T, dir string) (epoch, stopped string, clean bool) {
	t.Helper()
	d := openIn(t, dir)
	defer d.Close()
	epoch, _ = metaValue(t, d, "epoch")
	stopped, clean = metaValue(t, d, "epoch_stopped")
	return epoch, stopped, clean
}

// vouches is the feed's rule (docs/04-api.md, section 5): a copy of epoch
// at since carries on in e when it is e's own, or one that e carries on
// from, at or below where that one stopped.
func vouches(e Epoch, epoch string, since int64) bool {
	if epoch == e.ID {
		return true
	}
	stopped, ok := e.CarriesOn()[epoch]
	return ok && since <= stopped
}

// putBack puts a copy of the database in place of the database of a data
// directory whose server is stopped, as docs/03-data-model.md, section 7,
// says: copied over runnel.db, and the -wal and -shm files removed.
func putBack(t *testing.T, copyPath, dir string) {
	t.Helper()
	src, err := os.Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(filepath.Join(dir, "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "runnel.db-wal"))
	os.Remove(filepath.Join(dir, "runnel.db-shm"))
}

// whole is the database as files: what a copy of a data directory holds of
// it.
var whole = []string{"runnel.db", "runnel.db-wal", "runnel.db-shm"}

// copyFiles copies the files named from one data directory to another,
// which it makes, and takes away the files named that the first lacks.
func copyFiles(t *testing.T, from, to string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(to, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(from, name))
		if os.IsNotExist(err) {
			os.Remove(filepath.Join(to, name))
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(to, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestEveryStartMakesAnEpoch: a start makes a new epoch, which the database
// holds. The database records a clean stop, and only then does the start
// after carry on from the epoch before, and from those that one carried on
// from, each with the sequence value its stop left (D73).
func TestEveryStartMakesAnEpoch(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	if e, ok := metaValue(t, d, "epoch"); ok {
		t.Fatalf("opening the database made an epoch, %q: only a server's start-up check does", e)
	}
	first := startEpoch(t, d)
	if first.Why != EpochFirst || len(first.Before) != 0 || !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(first.ID) {
		t.Fatalf("the first start: %+v", first)
	}
	if got, _ := metaValue(t, d, "epoch"); got != first.ID {
		t.Errorf("meta.epoch is %q, the start said %q", got, first.ID)
	}
	seq := takeSeq(t, d, 3)
	// While the server runs, the database records no stop.
	if at, ok := metaValue(t, d, "epoch_stopped"); ok {
		t.Errorf("a running server's database records a stop at %q", at)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if epoch, at, clean := stoppedIn(t, dir); epoch != first.ID || !clean || at != fmt.Sprint(seq) {
		t.Errorf("after a clean stop the database holds epoch %q, stopped at %q (%v); want %q at %d", epoch, at, clean, first.ID, seq)
	}
	// Closing again writes nothing, and fails nothing.
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	want := []Stopped{{first.ID, seq}}
	seen := map[string]bool{first.ID: true}
	var last Epoch
	for range 3 {
		d = openIn(t, dir)
		e := startEpoch(t, d)
		if e.Why != EpochCarriesOn || seen[e.ID] || e.Seq != seq || !reflect.DeepEqual(e.Before, want) {
			t.Fatalf("a start after a clean stop: %+v, want a new epoch at %d that carries on from %v", e, seq, want)
		}
		// Its own copies carry on, and those of every epoch before it up
		// to where that one stopped, and no further.
		for _, b := range want {
			if !vouches(e, b.Epoch, b.Seq) || vouches(e, b.Epoch, b.Seq+1) {
				t.Errorf("%+v: a copy of %s carries on at %d: %v, and at %d: %v", e, b.Epoch, b.Seq, vouches(e, b.Epoch, b.Seq), b.Seq+1, vouches(e, b.Epoch, b.Seq+1))
			}
		}
		if !vouches(e, e.ID, seq+100) || vouches(e, "0123456789abcdef", 1) {
			t.Errorf("%+v vouches for its own: %v, and for an epoch it has not heard of: %v", e, vouches(e, e.ID, seq+100), vouches(e, "0123456789abcdef", 1))
		}
		if _, ok := metaValue(t, d, "epoch_stopped"); ok {
			t.Error("the start left the record of the stop before in place")
		}
		seen[e.ID] = true
		seq = takeSeq(t, d, 2)
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		want = append(want, Stopped{e.ID, seq})
		last = e
	}

	// A database that is opened and closed without the check, as a tool's
	// is, records nothing of its own: left as it was, the next start
	// carries on from the last server's epoch.
	d = openIn(t, dir)
	d.Close()
	d = openIn(t, dir)
	e := startEpoch(t, d)
	if e.Why != EpochCarriesOn || !reflect.DeepEqual(e.Before, want) {
		t.Fatalf("after the database was opened and closed: %+v, want it to carry on from %s", e, last.ID)
	}
	seq = takeSeq(t, d, 1)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	// Written to without the check, it is not where the stop left it, and
	// the server vouches for nothing.
	d = openIn(t, dir)
	now := takeSeq(t, d, 1)
	d.Close()
	d = openIn(t, dir)
	if got := startEpoch(t, d); got.Why != EpochSequence || got.Seq != now || got.StoppedAt != seq || len(got.Before) != 0 || vouches(got, e.ID, 1) {
		t.Fatalf("after something else wrote to the database: %+v, want an epoch that carries on from none, at %d where the stop left %d", got, now, seq)
	}
}

// TestTheEpochsKeptAreBounded: a start keeps the newest EpochsKept of the
// epochs before it, so the row cannot grow without bound. A copy of an
// older one starts again.
func TestTheEpochsKeptAreBounded(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	startEpoch(t, d)
	// A database with a long life: a sequence of ten digits, and as many
	// clean stops behind it as a start keeps.
	exec(t, d, `UPDATE meta SET value = '4000000000' WHERE key = 'seq'`)
	var long []Stopped
	for i := range EpochsKept {
		long = append(long, Stopped{fmt.Sprintf("%016x", i+1), 3000000000 + int64(i)})
	}
	b, err := json.Marshal(long)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, d, `INSERT INTO meta (key, value) VALUES ('epoch_before', ?)`, string(b))
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	for i := range 3 {
		d = openIn(t, dir)
		e := startEpoch(t, d)
		if e.Why != EpochCarriesOn || len(e.Before) != EpochsKept {
			t.Fatalf("start %d: %+v carries on from %d epochs, want %d", i, e.Why, len(e.Before), EpochsKept)
		}
		// The oldest went, one for each start, and the newest stayed.
		if e.Before[0] != long[i+1] || vouches(e, long[i].Epoch, 1) || !vouches(e, long[i+1].Epoch, long[i+1].Seq) {
			t.Fatalf("start %d: the oldest epoch kept is %+v, want %+v", i, e.Before[0], long[i+1])
		}
		row, _ := metaValue(t, d, "epoch_before")
		if len(row) >= 12<<10 {
			t.Errorf("the row of the epochs kept is %d bytes", len(row))
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAnUncleanStop: a server that never closed its database leaves one
// that records no stop, and the next start carries on from nothing,
// whatever the database holds: the server cannot tell a kill, which loses
// nothing, from a power cut, which can take every commit since the last
// checkpoint with it [run in a development sandbox, 4 December 2026: with
// these pragmas, five commits made no fsync; killed, and opened again, the
// database had all five; with its -wal removed first, none of them].
//
// What a power cut leaves can also be the database as an earlier clean stop
// left it, with the whole run since lost, the start of it too. That
// database has not heard of the lost run's epoch. It carries on from the
// epoch whose stop it holds, rightly, and a copy of the lost run's epoch
// starts again.
func TestAnUncleanStop(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	instance, err := d.InstanceID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	checkpointed := takeSeq(t, d, 3)
	if err := d.Close(); err != nil { // a clean stop: all of it is in runnel.db
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "runnel.db-wal")); err == nil {
		t.Fatal("the write-ahead log is still there after a clean stop")
	}
	d = openIn(t, dir)
	second := startEpoch(t, d)
	if second.Why != EpochCarriesOn || second.ID == first.ID {
		t.Fatalf("after a clean stop: %+v", second)
	}
	seen := takeSeq(t, d, 4) // what a client synced to before the stop

	// The disk as a power cut can leave it: runnel.db as the last
	// checkpoint wrote it, without the write-ahead log.
	lost := t.TempDir()
	copyFiles(t, dir, lost, "runnel.db")
	// And as a kill leaves it: everything there.
	die(d)

	// Killed: the database says that the second epoch's server never
	// closed it.
	d = openIn(t, dir)
	e := startEpoch(t, d)
	if e.Why != EpochNotStopped || e.ID == first.ID || e.ID == second.ID || e.Seq != seen || len(e.Before) != 0 {
		t.Fatalf("killed: %+v, want an epoch that carries on from none, at sequence %d", e, seen)
	}
	if vouches(e, second.ID, seen) || vouches(e, first.ID, 1) {
		t.Errorf("killed: %+v vouches for a copy of an epoch before it", e)
	}
	// It is the same server: only the epoch says that its sequence does
	// not carry on.
	if id, err := d.InstanceID(ctx); err != nil || id != instance {
		t.Errorf("killed: instance id %q (%v), want %q", id, err, instance)
	}
	// The clean stops that follow are carried on from.
	d.Close()
	d = openIn(t, dir)
	if again := startEpoch(t, d); again.Why != EpochCarriesOn || !reflect.DeepEqual(again.Before, []Stopped{{e.ID, seen}}) {
		t.Errorf("killed: the start after: %+v, want it to carry on from %s alone", again, e.ID)
	}
	d.Close()

	// The power cut: the second epoch's whole run is gone, and the
	// database is as the first epoch's stop left it.
	d = openIn(t, lost)
	e = startEpoch(t, d)
	if e.Seq != checkpointed || e.ID == first.ID || e.ID == second.ID {
		t.Fatalf("power cut: %+v, want a new epoch at sequence %d", e, checkpointed)
	}
	if id, err := d.InstanceID(ctx); err != nil || id != instance {
		t.Errorf("power cut: instance id %q (%v), want %q", id, err, instance)
	}
	// The app that synced to seen in the second epoch starts again. A
	// copy of the first epoch, which never saw the lost run, carries on:
	// the database is what it saw.
	if vouches(e, second.ID, seen) || vouches(e, second.ID, 1) {
		t.Errorf("power cut: %+v vouches for a copy of the run that was lost", e)
	}
	if e.Why != EpochCarriesOn || !vouches(e, first.ID, checkpointed) || vouches(e, first.ID, seen) {
		t.Errorf("power cut: %+v, want it to carry on from %s up to %d and no further", e, first.ID, checkpointed)
	}
}

// TestIDsAreNotGivenAgain: a start whose epoch carries on from none counts
// ids on from the time, for every kind of row a client keeps the id of, so
// that the same copy put back twice gives no id that either lost run gave.
// A new database, and a clean stop and start, count on as they were.
func TestIDsAreNotGivenAgain(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d := openIn(t, dir)
	startEpoch(t, d)
	library := func(d *DB, name string) int64 {
		t.Helper()
		l, err := d.CreateLibrary(ctx, name, "movies", "default", []string{"/media/" + name}, 1)
		if err != nil {
			t.Fatal(err)
		}
		return l.ID
	}
	if id := library(d, "one"); id != 1 {
		t.Fatalf("a new database's first library has id %d", id)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	startEpoch(t, d)
	if id := library(d, "two"); id != 2 {
		t.Fatalf("after a clean stop the next library has id %d", id)
	}
	c, err := d.RequestedBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	given := map[int64]bool{1: true, 2: true, library(d, "lost"): true}
	for range 2 {
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		putBack(t, c.Path, dir)
		d = openIn(t, dir)
		startEpoch(t, d)
		id := library(d, "new")
		if given[id] {
			t.Fatalf("id %d was given again", id)
		}
		given[id] = true
		time.Sleep(2 * time.Millisecond)
	}
	// Every kind's counter was raised.
	for _, counter := range idCounters {
		var at int64
		if err := d.r.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = ?`, counter.key).Scan(&at); err != nil {
			t.Fatalf("%s: %v", counter.key, err)
		}
		if at < time.Now().Add(-time.Hour).UnixMilli() {
			t.Errorf("%s is %d, not raised to the time", counter.key, at)
		}
	}
}

// TestACopyPutBack: a copy made by the server, put back as
// docs/03-data-model.md, section 7, says, is the same instance with its
// sequence further back. It was made while the server ran, so it records
// no stop, and the start that finds it carries on from nothing.
func TestACopyPutBack(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	instance, _ := d.InstanceID(ctx)
	at := takeSeq(t, d, 2)
	c, err := d.RequestedBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// After the copy: a library, which a client holds by its id, and two
	// more changes.
	lost, err := d.CreateLibrary(ctx, "Films", "movies", "default", []string{"/media/films"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	stopped := takeSeq(t, d, 2)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	putBack(t, c.Path, dir)
	d = openIn(t, dir)
	e := startEpoch(t, d)
	if e.Why != EpochNotStopped || e.ID == first.ID || e.Seq != at || len(e.Before) != 0 || vouches(e, first.ID, at) {
		t.Fatalf("after the copy was put back: %+v, want an epoch at sequence %d that carries on from none", e, at)
	}
	if id, _ := d.InstanceID(ctx); id != instance {
		t.Errorf("instance id %q, want %q: a copy put back is the same server", id, instance)
	}
	// The counters that ids are given from went back with the copy, and
	// the start raised them past what the lost run gave: the next library
	// does not have the id of the one that was lost, though it has its
	// sequence value.
	other, err := d.CreateLibrary(ctx, "Home videos", "videos", "default", []string{"/media/videos"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if other.ID <= lost.ID || other.UpdatedSeq != lost.UpdatedSeq {
		t.Fatalf("the library made after the copy was put back has id %d at sequence %d; the lost one had %d at %d", other.ID, other.UpdatedSeq, lost.ID, lost.UpdatedSeq)
	}
	// The sequence passes where it stood before, and the epoch is the
	// only thing that still tells the two apart.
	if now := takeSeq(t, d, 5); now <= stopped {
		t.Fatalf("sequence %d", now)
	}
	second := e.ID
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.Why != EpochCarriesOn || !vouches(e, second, 1) || vouches(e, first.ID, 1) {
		t.Fatalf("the start after: %+v", e)
	}
	d.Close()

	// The same copy again, and in an empty data directory, as another
	// server: nothing in it says that a server closed it.
	putBack(t, c.Path, dir)
	moved := t.TempDir()
	putBack(t, c.Path, moved)
	for _, where := range []string{dir, moved} {
		d = openIn(t, where)
		if e := startEpoch(t, d); e.Why != EpochNotStopped || e.ID == first.ID || e.ID == second || len(e.Before) != 0 {
			t.Fatalf("the copy again, in %s: %+v", where, e)
		}
		d.Close()
	}
}

// TestADatabaseMoved: a database that its server closed, moved to another
// directory or another machine, is the database that was closed. Nothing
// beside it is needed: the start there carries on.
func TestADatabaseMoved(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	seq := takeSeq(t, d, 2)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	moved := t.TempDir()
	copyFiles(t, dir, moved, "runnel.db")
	d = openIn(t, moved)
	if e := startEpoch(t, d); e.Why != EpochCarriesOn || !reflect.DeepEqual(e.Before, []Stopped{{first.ID, seq}}) {
		t.Fatalf("%+v, want an epoch that carries on from %s at %d", e, first.ID, seq)
	}
}

// TestADataDirectoryPutBackWhole is the case a record beside the database
// could not see (D73): a copy of the whole data directory, made while the
// server was stopped, as a backup that stops the server first makes one,
// and as a snapshot of a machine that is shut down is. The server ran on
// after the copy, and an app synced. Put back whole, the directory is as
// it was at the stop: it has not heard of the epochs made since, so their
// copies start again, and it still vouches, rightly, for the epoch whose
// stop it holds. A directory copied while the server ran records no stop,
// and vouches for nothing.
func TestADataDirectoryPutBackWhole(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	takeSeq(t, d, 2)
	whileRunning := filepath.Join(t.TempDir(), "copy")
	copyFiles(t, dir, whileRunning, whole...)
	copied := takeSeq(t, d, 1)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	whileStopped := filepath.Join(t.TempDir(), "copy")
	copyFiles(t, dir, whileStopped, whole...)

	// The server runs on, twice, and an app syncs in each run.
	d = openIn(t, dir)
	second := startEpoch(t, d)
	seen := takeSeq(t, d, 3)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	third := startEpoch(t, d)
	if !vouches(third, second.ID, seen) || !vouches(third, first.ID, copied) {
		t.Fatalf("before anything is put back: %+v", third)
	}
	later := takeSeq(t, d, 1)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// The directory as it was while the server was stopped, put back
	// whole. The sequence went back, to below what the apps saw.
	copyFiles(t, whileStopped, dir, whole...)
	d = openIn(t, dir)
	e := startEpoch(t, d)
	if e.Seq != copied || e.Seq >= seen || e.ID == first.ID || e.ID == second.ID || e.ID == third.ID {
		t.Fatalf("the directory put back whole: %+v, want a new epoch at %d", e, copied)
	}
	for _, app := range []struct {
		epoch string
		since int64
	}{{second.ID, seen}, {second.ID, copied}, {third.ID, later}, {third.ID, 1}} {
		if vouches(e, app.epoch, app.since) {
			t.Errorf("the directory put back whole: %+v carries on a copy of %s at %d, an epoch made after the copy", e, app.epoch, app.since)
		}
	}
	// A copy that last synced before the directory was copied holds what
	// the database holds: it carries on.
	if e.Why != EpochCarriesOn || !reflect.DeepEqual(e.Before, []Stopped{{first.ID, copied}}) {
		t.Errorf("the directory put back whole: %+v, want it to carry on from %s at %d alone", e, first.ID, copied)
	}
	// Put back a second time, after the server ran on from it: the epoch
	// it made then is not heard of either.
	takeSeq(t, d, 2)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	copyFiles(t, whileStopped, dir, whole...)
	d = openIn(t, dir)
	if again := startEpoch(t, d); vouches(again, e.ID, 1) || !vouches(again, first.ID, copied) {
		t.Errorf("the directory put back a second time: %+v", again)
	}
	d.Close()

	// The directory as it was while the server ran: no stop is recorded
	// in it, and the start on it carries on from nothing.
	copyFiles(t, whileRunning, dir, whole...)
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.Why != EpochNotStopped || len(e.Before) != 0 || e.ID == first.ID {
		t.Fatalf("a directory copied while the server ran: %+v, want an epoch that carries on from none", e)
	}
}

// TestAMachineSetBackWithItsMemory pins the one way back that the epoch
// does not see (D73; docs/03-data-model.md, section 4): a snapshot that
// holds the machine's memory with its disks. Set back to one, the machine
// runs the server that ran when it was taken, in the epoch that server
// made, on the files as they were then. No start is made, so no epoch is.
// An app that synced after the snapshot names that server's own epoch, and
// is answered from the sequence. A clean stop does not mend it: the stop is
// recorded under the same epoch, and the start after it carries on every
// copy at or below where the sequence then stood. A server killed instead
// leaves no record of a stop, and the start after it carries on from none,
// which is what an admin is told to do.
//
// No machine is set back here. The server such a snapshot brings back is
// stood in for by a handle on the files as they were, which holds the
// epoch it made and makes no start.
func TestAMachineSetBackWithItsMemory(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	takeSeq(t, d, 2)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	e := startEpoch(t, d)
	taken := takeSeq(t, d, 2)
	snapshot := filepath.Join(t.TempDir(), "snapshot")
	copyFiles(t, dir, snapshot, whole...) // the disk, as the snapshot holds it
	seen := takeSeq(t, d, 3)              // an app syncs to here, in e
	die(d)

	// setBack puts the files back and returns the server that comes back
	// with them: the one of epoch e, as it was, with no start of its own.
	setBack := func() *DB {
		t.Helper()
		copyFiles(t, snapshot, dir, whole...)
		d := openIn(t, dir)
		d.epoch = e.ID
		if seq, err := d.Seq(context.Background()); err != nil || seq != taken || seq >= seen {
			t.Fatalf("set back: the sequence is at %d (%v), want %d, below the %d an app saw", seq, err, taken, seen)
		}
		if epoch, _ := metaValue(t, d, "epoch"); epoch != e.ID {
			t.Fatalf("set back: the database holds epoch %q, want %q, the one that ran when the snapshot was taken", epoch, e.ID)
		}
		return d
	}

	// The server runs on until the sequence has passed what the app saw,
	// and is stopped cleanly. This is the limit: the start after carries
	// the app on, with other rows at the values it thinks it has.
	d = setBack()
	passed := takeSeq(t, d, 5)
	if passed <= seen {
		t.Fatalf("the sequence is at %d, want it past %d", passed, seen)
	}
	if !vouches(e, e.ID, seen) {
		t.Fatalf("%+v does not answer a copy of its own epoch from the sequence", e)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	next := startEpoch(t, d)
	if next.Why != EpochCarriesOn || !reflect.DeepEqual(next.Before, []Stopped{{first.ID, 2}, {e.ID, passed}}) || !vouches(next, e.ID, seen) {
		t.Fatalf("stopped cleanly once the sequence had passed the app: %+v; if this start no longer carries a copy of %s at %d on, "+
			"the documents' limit on a snapshot that holds memory is out of date", next, e.ID, seen)
	}
	die(d)

	// Stopped cleanly before the sequence has passed the app: the app is
	// above where its epoch stopped, and starts again. So a stop mends it
	// only when it comes in time, and the server cannot say when that is.
	d = setBack()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	next = startEpoch(t, d)
	if next.Why != EpochCarriesOn || vouches(next, e.ID, seen) || !vouches(next, e.ID, taken) {
		t.Fatalf("stopped cleanly at once: %+v, want it to carry on from %s up to %d and no further", next, e.ID, taken)
	}
	die(d)

	// Killed, whether the sequence has passed the app or not: no stop is
	// recorded, and the start after carries on from none.
	for _, more := range []int{0, 5} {
		d = setBack()
		takeSeq(t, d, more)
		die(d)
		d = openIn(t, dir)
		next = startEpoch(t, d)
		if next.Why != EpochNotStopped || len(next.Before) != 0 || next.ID == e.ID {
			t.Fatalf("killed after %d changes: %+v, want a new epoch that carries on from none", more, next)
		}
		for _, since := range []int64{1, taken, seen} {
			if vouches(next, e.ID, since) || vouches(next, first.ID, since) {
				t.Errorf("killed after %d changes: %+v carries on a copy at %d of an epoch before it", more, next, since)
			}
		}
		die(d)
	}
}

// TestTwoStartsAtOnce: two servers that start on one database at the same
// moment, after a clean stop, cannot both carry on from it. The check
// reads, decides and writes in one write transaction, so one of them is
// first: it carries on. The other finds the first one's epoch, which no
// stop has ended, and carries on from nothing. runnel serve locks the data
// directory before it comes this far (cmd/runnel); this is what holds
// where that lock is not to be had.
func TestTwoStartsAtOnce(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rounds := 200
	if testing.Short() {
		rounds = 20
	}
	for round := range rounds {
		d := openIn(t, dir)
		before := startEpoch(t, d)
		seq := takeSeq(t, d, 1)
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}

		servers := []*DB{openIn(t, dir), openIn(t, dir)}
		epochs := make([]Epoch, 2)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		begin := make(chan struct{})
		for i := range servers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-begin
				epochs[i], errs[i] = servers[i].StartEpoch(ctx)
			}()
		}
		close(begin)
		wg.Wait()
		if errs[0] != nil || errs[1] != nil {
			t.Fatalf("round %d: %v, %v", round, errs[0], errs[1])
		}
		won, lost := epochs[0], epochs[1]
		if won.Why != EpochCarriesOn {
			won, lost = lost, won
		}
		if won.ID == lost.ID || won.ID == before.ID || lost.ID == before.ID {
			t.Fatalf("round %d: two starts made %s and %s after %s", round, epochs[0].ID, epochs[1].ID, before.ID)
		}
		if won.Why != EpochCarriesOn || !reflect.DeepEqual(won.Before, []Stopped{{before.ID, seq}}) {
			t.Fatalf("round %d: neither start carries on from the stop: %+v and %+v", round, epochs[0], epochs[1])
		}
		if lost.Why != EpochNotStopped || len(lost.Before) != 0 || vouches(lost, before.ID, 1) || vouches(lost, won.ID, 1) {
			t.Fatalf("round %d: both starts carry on: %+v and %+v", round, epochs[0], epochs[1])
		}
		// The database holds the epoch of the one that came second.
		if got, _ := metaValue(t, servers[0], "epoch"); got != lost.ID {
			t.Fatalf("round %d: meta.epoch is %s, and the second start made %s", round, got, lost.ID)
		}
		die(servers[0])
		die(servers[1])
	}
}

// TestASecondServerOnTheSameDatabase: a server started by mistake on a
// database whose server is running takes the first for one that stopped
// uncleanly, and its epoch carries on from nothing. The first serves on in
// the epoch it made, which the database no longer holds, so its stop
// records nothing, and no start after carries on from it, however the two
// end. The second's epoch is carried on from only when the database is
// where the second's own stop left it. No app of either is left to carry
// on from a sequence that went back. runnel serve refuses to be the second
// (cmd/runnel); this is the database's own answer.
func TestASecondServerOnTheSameDatabase(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(t *testing.T, first, second *DB)
		// why is what the start after finds: it carries on from the
		// second server's epoch, or from none and says why.
		why EpochReason
	}{
		{"the second stops, the first serves on and stops", func(t *testing.T, first, second *DB) {
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			takeSeq(t, first, 2)
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
		}, EpochSequence},
		{"the first stops, the second serves on and is killed", func(t *testing.T, first, second *DB) {
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			takeSeq(t, second, 1)
			die(second)
		}, EpochNotStopped},
		{"the second stops, the first serves on and is killed", func(t *testing.T, first, second *DB) {
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			takeSeq(t, first, 1)
			die(first)
		}, EpochSequence},
		{"the first stops, and the second is killed with nothing changed since", func(t *testing.T, first, second *DB) {
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			die(second)
		}, EpochNotStopped},
		{"the second stops, and the first is killed with nothing changed since", func(t *testing.T, first, second *DB) {
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			die(first)
		}, EpochCarriesOn},
		{"the second stops, and then the first, with nothing changed since", func(t *testing.T, first, second *DB) {
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
		}, EpochCarriesOn},
	} {
		dir := t.TempDir()
		first := openIn(t, dir)
		a := startEpoch(t, first)
		takeSeq(t, first, 2)
		second := openIn(t, dir)
		b := startEpoch(t, second)
		if b.Why != EpochNotStopped || b.ID == a.ID || len(b.Before) != 0 {
			t.Fatalf("%s: the second server's start: %+v, want an epoch that carries on from none", c.name, b)
		}
		// The first has not stopped, and the database's epoch is no
		// longer its own.
		if got, _ := metaValue(t, first, "epoch"); got != b.ID {
			t.Fatalf("%s: meta.epoch with two servers running: %s, want the second's, %s", c.name, got, b.ID)
		}
		c.end(t, first, second)
		d := openIn(t, dir)
		e := startEpoch(t, d)
		if e.Why != c.why {
			t.Errorf("%s: the start after: %+v, want %q", c.name, e, c.why)
		}
		if vouches(e, a.ID, 1) {
			t.Errorf("%s: the start after carries on from the first server's epoch: %+v", c.name, e)
		}
		if from := vouches(e, b.ID, 1); from != (c.why == EpochCarriesOn) {
			t.Errorf("%s: the start after carries on from the second server's epoch: %v; %+v", c.name, from, e)
		}
		d.Close()
	}
}

// TestADatabaseThatCannotVouch: without a record of a clean stop, or with
// one that is not of the database as it stands, the server vouches for
// nothing. Whatever it was, the clean stop that follows is carried on from.
func TestADatabaseThatCannotVouch(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	e := startEpoch(t, d)
	takeSeq(t, d, 2)
	d.Close()

	seen := map[string]bool{e.ID: true}
	for _, c := range []struct {
		name   string
		change string
		why    EpochReason
	}{
		{"the record of the stop deleted", `DELETE FROM meta WHERE key = 'epoch_stopped'`, EpochNotStopped},
		{"a record of a stop further on", `UPDATE meta SET value = CAST(value AS INTEGER) + 7 WHERE key = 'epoch_stopped'`, EpochSequence},
		{"a record of a stop further back", `UPDATE meta SET value = CAST(value AS INTEGER) - 1 WHERE key = 'epoch_stopped'`, EpochSequence},
		{"a record of a stop that is no number", `UPDATE meta SET value = 'here' WHERE key = 'epoch_stopped'`, EpochSequence},
		{"a database without an epoch, with a record of a stop", `DELETE FROM meta WHERE key = 'epoch'`, EpochFirst},
	} {
		d := openIn(t, dir)
		exec(t, d, c.change)
		d.Close()
		d = openIn(t, dir)
		got := startEpoch(t, d)
		if got.Why != c.why || seen[got.ID] || len(got.Before) != 0 {
			t.Errorf("%s: %+v, want a new epoch that carries on from none, for %q", c.name, got, c.why)
		}
		for epoch := range seen {
			if vouches(got, epoch, 1) {
				t.Errorf("%s: %+v vouches for %s", c.name, got, epoch)
			}
		}
		seen[got.ID] = true
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		d = openIn(t, dir)
		again := startEpoch(t, d)
		if again.Why != EpochCarriesOn || len(again.Before) != 1 || again.Before[0].Epoch != got.ID {
			t.Errorf("%s: the start after: %+v", c.name, again)
		}
		seen[again.ID] = true
		d.Close()
	}

	// A row of the epochs before that does not read counts as none: the
	// start carries on from the one before alone.
	d = openIn(t, dir)
	last, _ := metaValue(t, d, "epoch")
	exec(t, d, `INSERT INTO meta (key, value) VALUES ('epoch_before', '[{"epoch":') ON CONFLICT (key) DO UPDATE SET value = excluded.value`)
	d.Close()
	d = openIn(t, dir)
	if got := startEpoch(t, d); got.Why != EpochCarriesOn || len(got.Before) != 1 || got.Before[0].Epoch != last {
		t.Errorf("a row of the epochs before that does not read: %+v, want it to carry on from %s alone", got, last)
	}
}

// TestAStopWithAReadStillOpen: the record of a clean stop is a commit like
// any other, and it is in the database file only once a checkpoint has put
// it there. Closing the last connection does that, but a read that is
// still open at the stop keeps its connection, and then the record is in
// the write-ahead log alone. Read back with the log, it is a clean stop.
// Without the log, as after a power cut, the database is as an earlier
// stop left it, and has not heard of the run that was lost: either way no
// copy carries on that should not.
func TestAStopWithAReadStillOpen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	checkpointed := takeSeq(t, d, 2)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	second := startEpoch(t, d)
	seen := takeSeq(t, d, 3)
	// A page of the feed that a client is still reading as the server
	// stops: it holds a read transaction.
	page, err := d.Changes(ctx, 1, 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "runnel.db-wal")); err != nil || fi.Size() == 0 {
		t.Fatalf("the write-ahead log after a stop with a read open: %v; this test is of a stop that left one", err)
	}
	withLog, withoutLog := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	copyFiles(t, dir, withLog, whole...)
	copyFiles(t, dir, withoutLog, "runnel.db")
	page.Close()

	d = openIn(t, withLog)
	if e := startEpoch(t, d); e.Why != EpochCarriesOn || e.Seq != seen || !vouches(e, second.ID, seen) || !vouches(e, first.ID, checkpointed) {
		t.Errorf("with the log: %+v, want it to carry on from %s at %d", e, second.ID, seen)
	}
	d.Close()
	d = openIn(t, withoutLog)
	if e := startEpoch(t, d); e.Seq != checkpointed || vouches(e, second.ID, 1) || !vouches(e, first.ID, checkpointed) {
		t.Errorf("without the log: %+v, want it at %d, carrying on from %s and not from %s", e, checkpointed, first.ID, second.ID)
	}
	d.Close()
}

// TestTheCopyBeforeAMigrationPutBack: the copy that a start makes before
// its migrations is made before the start's epoch is, of a database as the
// stop before left it, with the record of that stop in it. Put back, as
// when a release is taken back, it is seen as a data directory copied while
// the server was stopped is: it carries on from the epoch whose stop it
// holds, and has not heard of the one made after the copy.
func TestTheCopyBeforeAMigrationPutBack(t *testing.T) {
	ctx := context.Background()
	path := oldDatabase(t, 9)
	dir := filepath.Dir(path)
	// The release before left it with an epoch, stopped cleanly at its
	// sequence value.
	const before = "0be40be40be40be4"
	raw := openRaw(t, path)
	if _, err := raw.Exec(`INSERT INTO meta (key, value) SELECT 'epoch_stopped', value FROM meta WHERE key = 'seq'`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO meta (key, value) VALUES ('epoch', ?)`, before); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if d.Backup == "" {
		t.Fatal("the start with migrations to apply made no copy")
	}
	upgraded := startEpoch(t, d)
	stopped := upgraded.Seq
	if upgraded.Why != EpochCarriesOn || !reflect.DeepEqual(upgraded.Before, []Stopped{{before, stopped}}) {
		t.Fatalf("the start that applied the migrations: %+v, want it to carry on from %s: no migration takes a sequence value", upgraded, before)
	}
	seen := takeSeq(t, d, 3) // an app syncs with the new release
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	putBack(t, d.Backup, dir)
	d = openIn(t, dir)
	e := startEpoch(t, d)
	if e.Seq != stopped || vouches(e, upgraded.ID, seen) || vouches(e, upgraded.ID, 1) {
		t.Fatalf("the copy put back: %+v, want it at %d and not to vouch for %s", e, stopped, upgraded.ID)
	}
	if e.Why != EpochCarriesOn || !vouches(e, before, stopped) || vouches(e, before, seen) {
		t.Errorf("the copy put back: %+v, want it to carry on from %s up to %d", e, before, stopped)
	}
}

// writesFail makes every write of a database fail from here on, as a disk
// that is full does: its writing connection may only read.
func writesFail(t *testing.T, d *DB) {
	t.Helper()
	if _, err := d.w.Exec(`PRAGMA query_only = 1`); err != nil {
		t.Fatal(err)
	}
}

// TestAStartOrAStopThatCannotBeWritten: a start whose epoch cannot be
// written fails, and leaves the database as the stop before left it, so
// the next start carries on from that stop. A clean stop that cannot be
// recorded says so, and leaves a database that says a server was running:
// the next start carries on from nothing.
func TestAStartOrAStopThatCannotBeWritten(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	seq := takeSeq(t, d, 2)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d = openIn(t, dir)
	writesFail(t, d)
	if e, err := d.StartEpoch(ctx); err == nil {
		t.Fatalf("a start that could not write its epoch went on: %+v", e)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("closing a database whose start failed: %v", err)
	}
	d = openIn(t, dir)
	second := startEpoch(t, d)
	if second.Why != EpochCarriesOn || !reflect.DeepEqual(second.Before, []Stopped{{first.ID, seq}}) {
		t.Fatalf("the start after one that could not write: %+v, want it to carry on from %s at %d", second, first.ID, seq)
	}

	takeSeq(t, d, 1)
	writesFail(t, d)
	if err := d.Close(); err == nil {
		t.Fatal("a stop that could not be recorded said nothing")
	}
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.Why != EpochNotStopped || len(e.Before) != 0 || vouches(e, second.ID, 1) {
		t.Fatalf("the start after a stop that could not be recorded: %+v, want an epoch that carries on from none", e)
	}
}
