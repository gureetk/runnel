// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"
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

// recordIn reads the record beside a data directory's database.
func recordIn(t *testing.T, dir string) record {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	var rec record
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatalf("%s: %q: %v", StateFile, b, err)
	}
	return rec
}

// metaEpoch reads meta.epoch.
func metaEpoch(t *testing.T, d *DB) string {
	t.Helper()
	var e string
	if err := d.r.QueryRow(`SELECT value FROM meta WHERE key = 'epoch'`).Scan(&e); err != nil {
		t.Fatal(err)
	}
	return e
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

// TestTheEpochCarriesOnAfterACleanStop: the first start makes an epoch, the
// record beside the database says that a server is running until the
// database is closed, and a start after that carries the epoch on.
func TestTheEpochCarriesOnAfterACleanStop(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	if _, err := os.Stat(filepath.Join(dir, StateFile)); err == nil {
		t.Fatal("opening the database made a record: only a server's start-up check does")
	}
	first := startEpoch(t, d)
	if first.Why != EpochFirst || !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(first.ID) {
		t.Fatalf("the first start: %+v", first)
	}
	if got := metaEpoch(t, d); got != first.ID {
		t.Errorf("meta.epoch is %q, the start said %q", got, first.ID)
	}
	if rec := recordIn(t, dir); rec != (record{Epoch: first.ID, State: stateRunning}) {
		t.Errorf("the record while the server runs: %+v", rec)
	}
	if fi, err := os.Stat(filepath.Join(dir, StateFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the record's file: %v, %v", fi.Mode(), err)
	}
	seq := takeSeq(t, d, 3)
	// Nothing is written to the file while the server runs.
	if rec := recordIn(t, dir); rec.State != stateRunning || rec.Seq != 0 {
		t.Errorf("the record after three changes: %+v", rec)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if rec := recordIn(t, dir); rec != (record{Epoch: first.ID, State: stateStopped, Seq: seq}) {
		t.Errorf("the record after a clean stop: %+v, want the epoch and sequence %d", rec, seq)
	}
	if _, err := os.Stat(filepath.Join(dir, StateFile+".partial")); err == nil {
		t.Error("a partial record was left behind")
	}
	// Closing again writes nothing, and fails nothing.
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		d = openIn(t, dir)
		if e := startEpoch(t, d); e.ID != first.ID || e.Why != EpochKept || e.Seq != seq {
			t.Fatalf("a start after a clean stop: %+v, want %s carried on at %d", e, first.ID, seq)
		}
		seq = takeSeq(t, d, 2)
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// A database that is opened and closed without the check, as a test's
	// or a tool's is, leaves the record alone.
	d = openIn(t, dir)
	takeSeq(t, d, 1)
	d.Close()
	if rec := recordIn(t, dir); rec != (record{Epoch: first.ID, State: stateStopped, Seq: seq}) {
		t.Errorf("the record after a database was opened without the check: %+v", rec)
	}
}

// TestAnUncleanStopMakesANewEpoch: a server that never closed its database
// leaves a record that says it was running, and the next start makes a new
// epoch, whatever the database holds: the server cannot tell a kill, which
// loses nothing, from a power cut, which can take every commit since the
// last checkpoint with it [run in a development sandbox, 4 December 2026:
// with these pragmas, five commits made no fsync; killed, and opened again,
// the database had all five; with its -wal removed first, none of them].
func TestAnUncleanStopMakesANewEpoch(t *testing.T) {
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
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.ID != first.ID {
		t.Fatalf("after a clean stop: %+v", e)
	}
	seen := takeSeq(t, d, 4) // what a client synced to before the stop

	// The disk as a power cut can leave it: runnel.db as the last
	// checkpoint wrote it, without the write-ahead log, and the record,
	// which says that a server is running.
	lost := t.TempDir()
	for _, name := range []string{"runnel.db", StateFile} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lost, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// And as a kill leaves it: everything there.
	die(d)

	for _, c := range []struct {
		name, dir string
		seq       int64
	}{{"killed", dir, seen}, {"power cut", lost, checkpointed}} {
		d := openIn(t, c.dir)
		e := startEpoch(t, d)
		if e.Why != EpochUnclean || e.ID == first.ID || e.Seq != c.seq {
			t.Fatalf("%s: %+v, want a new epoch for an unclean stop, at sequence %d", c.name, e, c.seq)
		}
		// It is the same server: only the epoch says that its sequence
		// does not carry on.
		if id, err := d.InstanceID(ctx); err != nil || id != instance {
			t.Errorf("%s: instance id %q (%v), want %q", c.name, id, err, instance)
		}
		if got := metaEpoch(t, d); got != e.ID {
			t.Errorf("%s: meta.epoch is %q, the start said %q", c.name, got, e.ID)
		}
		// The new epoch is kept by the clean stops that follow.
		d.Close()
		d = openIn(t, c.dir)
		if again := startEpoch(t, d); again.ID != e.ID || again.Why != EpochKept {
			t.Errorf("%s: the start after: %+v, want %s carried on", c.name, again, e.ID)
		}
		d.Close()
	}
}

// TestACopyPutBackMakesANewEpoch: a copy made by the server, put back as
// docs/03-data-model.md, section 7, says, is the same instance with its
// sequence further back, and the start that finds it makes a new epoch.
func TestACopyPutBackMakesANewEpoch(t *testing.T) {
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
	if e.Why != EpochSequence || e.ID == first.ID || e.Seq != at || e.StoppedAt != stopped {
		t.Fatalf("after the copy was put back: %+v, want a new epoch for sequence %d where the stop left %d", e, at, stopped)
	}
	if id, _ := d.InstanceID(ctx); id != instance {
		t.Errorf("instance id %q, want %q: a copy put back is the same server", id, instance)
	}
	// The counters that ids are given from went back with the copy: the
	// next library has the id of the one that was lost, and at the same
	// sequence value. A client that carried on would take one for the
	// other.
	other, err := d.CreateLibrary(ctx, "Home videos", "videos", "default", []string{"/media/videos"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if other.ID != lost.ID || other.UpdatedSeq != lost.UpdatedSeq {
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
	if e := startEpoch(t, d); e.ID != second || e.Why != EpochKept {
		t.Fatalf("the start after: %+v", e)
	}
	d.Close()

	// The same copy again, now of an epoch before the server's: a new
	// epoch, even with the sequence made to stand where the stop left it.
	putBack(t, c.Path, dir)
	rec := recordIn(t, dir)
	rec.Seq = at
	if err := writeRecord(filepath.Join(dir, StateFile), rec); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.Why != EpochOtherDatabase || e.ID == first.ID || e.ID == second {
		t.Fatalf("a copy of an earlier epoch at the same sequence: %+v", e)
	}
	d.Close()

	// The copy as another server: in an empty data directory it has no
	// record beside it, and its first start there makes a new epoch.
	moved := t.TempDir()
	putBack(t, c.Path, moved)
	d = openIn(t, moved)
	if e := startEpoch(t, d); e.Why != EpochNoRecord || e.ID == first.ID {
		t.Fatalf("the copy in an empty data directory: %+v", e)
	}
	d.Close()
}

// TestACopyPutBackWhereTheStopLeftItCarriesOn: a copy that holds the epoch
// and the sequence value of the clean stop holds every row a client can
// see as the stop left it, since every change to one takes a value. The
// server vouches for it: nothing went back.
func TestACopyPutBackWhereTheStopLeftItCarriesOn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d := openIn(t, dir)
	first := startEpoch(t, d)
	seq := takeSeq(t, d, 2)
	c, err := d.RequestedBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	putBack(t, c.Path, dir)
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.ID != first.ID || e.Why != EpochKept || e.Seq != seq {
		t.Fatalf("%+v, want %s carried on at %d", e, first.ID, seq)
	}
}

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

// TestADataDirectoryPutBackWhole pins what the server cannot see, and what
// it can (docs/03-data-model.md, section 4). The record is beside the
// database so that a copy of the database put back does not bring it. A
// copy of the whole data directory does. Made while the server was
// stopped, it holds a record that vouches for the database beside it, and
// put back whole it carries the epoch on, though the server ran on after
// the copy was made: this is the case an admin deletes sync.state for.
// Made while the server ran, it holds a record that says running, and the
// start on it makes a new epoch without help.
func TestADataDirectoryPutBackWhole(t *testing.T) {
	dir := t.TempDir()
	whole := []string{"runnel.db", "runnel.db-wal", "runnel.db-shm", StateFile}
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

	// The server runs on, and an app syncs to where it stops.
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.ID != first.ID {
		t.Fatalf("after a clean stop: %+v", e)
	}
	seen := takeSeq(t, d, 3)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// The directory as it was while the server was stopped, put back
	// whole: the sequence went back, and nothing here says so.
	copyFiles(t, whileStopped, dir, whole...)
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.Why != EpochKept || e.ID != first.ID || e.Seq != copied || e.Seq >= seen {
		t.Fatalf("the directory put back whole: %+v; this test pins that the epoch carries on, at %d where an app saw %d", e, copied, seen)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// The same, with sync.state deleted before the start, as the
	// documents tell an admin to: a new epoch.
	copyFiles(t, whileStopped, dir, whole...)
	if err := os.Remove(filepath.Join(dir, StateFile)); err != nil {
		t.Fatal(err)
	}
	d = openIn(t, dir)
	second := startEpoch(t, d)
	if second.Why != EpochNoRecord || second.ID == first.ID {
		t.Fatalf("the directory put back without its record: %+v, want a new epoch", second)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// The directory as it was while the server ran: its record says
	// running, so the start on it makes a new epoch by itself.
	copyFiles(t, whileRunning, dir, whole...)
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.Why != EpochUnclean || e.ID == first.ID || e.ID == second.ID {
		t.Fatalf("a directory copied while the server ran: %+v, want a new epoch", e)
	}
}

// TestASecondServerOnTheSameDirectory: a server started by mistake on a
// data directory whose server is running takes the first for one that
// stopped uncleanly, and makes a new epoch. The first serves on in the
// epoch it started with, which the database no longer holds, so no start
// after carries that epoch on, however the two end. The second's epoch is
// carried on only when the database is where the second's own stop left
// it. No app of either is left to carry on from a sequence that went back.
func TestASecondServerOnTheSameDirectory(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(t *testing.T, first, second *DB)
		// carriesOn: the start after carries the second server's epoch on.
		carriesOn bool
	}{
		{"the second stops, the first serves on and stops", func(t *testing.T, first, second *DB) {
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			takeSeq(t, first, 2)
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"the first stops, the second serves on and is killed", func(t *testing.T, first, second *DB) {
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			takeSeq(t, second, 1)
			die(second)
		}, false},
		{"the second stops, the first serves on and is killed", func(t *testing.T, first, second *DB) {
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			takeSeq(t, first, 1)
			die(first)
		}, false},
		{"the second stops, and the first is killed with nothing changed since", func(t *testing.T, first, second *DB) {
			if err := second.Close(); err != nil {
				t.Fatal(err)
			}
			die(first)
		}, true},
	} {
		dir := t.TempDir()
		first := openIn(t, dir)
		a := startEpoch(t, first)
		takeSeq(t, first, 2)
		second := openIn(t, dir)
		b := startEpoch(t, second)
		if b.Why != EpochUnclean || b.ID == a.ID {
			t.Fatalf("%s: the second server's start: %+v, want a new epoch", c.name, b)
		}
		// The first has not stopped, and the record is no longer its own.
		if rec := recordIn(t, dir); rec != (record{Epoch: b.ID, State: stateRunning}) {
			t.Fatalf("%s: the record with two servers running: %+v", c.name, rec)
		}
		c.end(t, first, second)
		d := openIn(t, dir)
		e := startEpoch(t, d)
		if e.ID == a.ID {
			t.Errorf("%s: the start after carries on the first server's epoch: %+v", c.name, e)
		}
		if carriesOn := e.Why == EpochKept && e.ID == b.ID; carriesOn != c.carriesOn || (!carriesOn && e.ID == b.ID) {
			t.Errorf("%s: the start after: %+v; the second server's epoch was %s, carried on: want %v", c.name, e, b.ID, c.carriesOn)
		}
		d.Close()
	}
}

// TestARecordThatCannotVouchMakesANewEpoch: without a record, with one that
// does not read, or with one that is not of this database as it stands,
// the server vouches for nothing.
func TestARecordThatCannotVouchMakesANewEpoch(t *testing.T) {
	dir := t.TempDir()
	d := openIn(t, dir)
	e := startEpoch(t, d)
	seq := takeSeq(t, d, 2)
	d.Close()
	state := filepath.Join(dir, StateFile)
	good, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{e.ID: true}
	for _, c := range []struct {
		name   string
		change func()
		why    EpochReason
	}{
		{"the record deleted", func() { os.Remove(state) }, EpochNoRecord},
		{"an empty record", func() { os.WriteFile(state, nil, 0o600) }, EpochBadRecord},
		{"a record cut short", func() { os.WriteFile(state, good[:len(good)/2], 0o600) }, EpochBadRecord},
		{"a record in a state this server does not know", func() {
			os.WriteFile(state, []byte(`{"epoch":"0123456789abcdef","state":"paused","seq":2}`), 0o600)
		}, EpochBadRecord},
		{"a record without an epoch", func() { os.WriteFile(state, []byte(`{"state":"stopped","seq":2}`), 0o600) }, EpochBadRecord},
		{"a record of another epoch", func() {
			writeRecord(state, record{Epoch: "0123456789abcdef", State: stateStopped, Seq: seq})
		}, EpochOtherDatabase},
		{"a record of a stop further on", func() {
			rec := recordIn(t, dir)
			rec.Seq += 7
			writeRecord(state, rec)
		}, EpochSequence},
		{"a record of a stop further back", func() {
			rec := recordIn(t, dir)
			rec.Seq--
			writeRecord(state, rec)
		}, EpochSequence},
	} {
		c.change()
		d := openIn(t, dir)
		got := startEpoch(t, d)
		if got.Why != c.why || seen[got.ID] {
			t.Errorf("%s: %+v, want a new epoch for %q", c.name, got, c.why)
		}
		seen[got.ID] = true
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		// Whatever it was, the stop that follows leaves a record that the
		// next start carries on from.
		d = openIn(t, dir)
		if again := startEpoch(t, d); again.ID != got.ID || again.Why != EpochKept {
			t.Errorf("%s: the start after: %+v", c.name, again)
		}
		d.Close()
	}

	// A database without an epoch, beside a record: the database was made
	// again, or is a copy from before the epoch.
	d = openIn(t, dir)
	exec(t, d, `DELETE FROM meta WHERE key = 'epoch'`)
	d.Close()
	d = openIn(t, dir)
	if got := startEpoch(t, d); got.Why != EpochOtherDatabase || seen[got.ID] {
		t.Errorf("a database without an epoch beside a record: %+v", got)
	}
}

// TestARecordThatCannotBeWritten: a start that cannot put the record on
// disk fails, since a record left saying "stopped" would vouch for a
// sequence that a power cut took back. A clean stop that cannot write its
// record says so, and leaves the record saying that the server is running:
// the next start makes a new epoch.
func TestARecordThatCannotBeWritten(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// A directory where the record is first written: it cannot be.
	blocked := filepath.Join(dir, StateFile+".partial")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	d := openIn(t, dir)
	if e, err := d.StartEpoch(ctx); err == nil {
		t.Fatalf("a start that could not write its record went on: %+v", e)
	}
	if _, err := os.Stat(filepath.Join(dir, StateFile)); err == nil {
		t.Fatal("a record was written")
	}
	d.Close()

	os.Remove(blocked)
	d = openIn(t, dir)
	first := startEpoch(t, d)
	takeSeq(t, d, 2)
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err == nil {
		t.Fatal("a stop that could not write its record said nothing")
	}
	if rec := recordIn(t, dir); rec != (record{Epoch: first.ID, State: stateRunning}) {
		t.Fatalf("the record after a stop that could not write it: %+v", rec)
	}
	os.Remove(blocked)
	d = openIn(t, dir)
	if e := startEpoch(t, d); e.Why != EpochUnclean || e.ID == first.ID {
		t.Fatalf("the start after: %+v, want a new epoch", e)
	}
}
