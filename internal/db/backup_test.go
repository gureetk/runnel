// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// backupDir is the folder a database's copies are in.
func backupDir(path string) string { return filepath.Join(filepath.Dir(path), "backup") }

// namesIn lists a folder's files. A test that opens a copy in place makes
// its -wal and -shm files beside it: they are left out.
func namesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "-wal") && !strings.HasSuffix(e.Name(), "-shm") {
			names = append(names, e.Name())
		}
	}
	return names
}

// TestAMigrationThatOnlyAddsAColumnIsCopied: the copy before a migration is
// made whatever the migration does, since this server refuses a database
// newer than itself, and an update that only added a column would otherwise
// leave no way back to the release before.
func TestAMigrationThatOnlyAddsAColumnIsCopied(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	if ms[8].rebuilds || !strings.Contains(ms[8].sql, "ADD COLUMN") {
		t.Fatalf("migration %s was to be one that only adds a column", ms[8].name)
	}
	path := oldDatabase(t, 8)
	before := dump(t, openRaw(t, path), "schema_version")

	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Backup == "" || !strings.HasPrefix(filepath.Base(d.Backup), "runnel-schema8-") || filepath.Dir(d.Backup) != backupDir(path) {
		t.Fatalf("the copy before migration %s: %q", ms[8].name, d.Backup)
	}
	if got := namesIn(t, backupDir(path)); len(got) != 1 || got[0] != filepath.Base(d.Backup) {
		t.Fatalf("backup/ holds %q", got)
	}

	// The copy is the database as it was: at its schema, without the column
	// the migration adds, with every row.
	old := openRaw(t, d.Backup)
	var v string
	old.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v)
	if v != "8" {
		t.Errorf("the copy is at schema version %q", v)
	}
	if n := rowCount(t, old, `SELECT count(*) FROM pragma_table_info('libraries') WHERE name = 'new_on_home'`); n != 0 {
		t.Error("the copy has the column the migration adds")
	}
	if n := rowCount(t, d.w, `SELECT count(*) FROM pragma_table_info('libraries') WHERE name = 'new_on_home'`); n != 1 {
		t.Error("the database lacks the column the migration adds")
	}
	copied := dump(t, old, "schema_version")
	for _, table := range keptTables {
		if !slices.Equal(copied[table], before[table]) {
			t.Errorf("the copy's %s differs from the database before", table)
		}
	}

	// A start with nothing to migrate makes none.
	d.Close()
	again, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if again.Backup != "" || len(namesIn(t, backupDir(path))) != 1 {
		t.Errorf("a start with nothing pending made a copy: %q, %q", again.Backup, namesIn(t, backupDir(path)))
	}
}

// tableRows reads every table of a database as text, rowid first where it
// has one.
func tableRows(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	rows, err := db.Query(`SELECT name, sql FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	type table struct{ name, sql string }
	var tables []table
	for rows.Next() {
		var x table
		var s sql.NullString
		if err := rows.Scan(&x.name, &s); err != nil {
			t.Fatal(err)
		}
		x.sql = s.String
		tables = append(tables, x)
	}
	rows.Close()
	out := map[string][]string{}
	for _, x := range tables {
		q := `SELECT rowid, * FROM "` + x.name + `"`
		if strings.Contains(x.sql, "WITHOUT ROWID") {
			q = `SELECT * FROM "` + x.name + `"`
		}
		r, err := db.Query(q)
		if err != nil {
			t.Fatalf("%s: %v", x.name, err)
		}
		cols, _ := r.Columns()
		for r.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := r.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			for i, v := range vals {
				if bs, ok := v.([]byte); ok {
					v = fmt.Sprintf("%x", bs)
				}
				fmt.Fprintf(&b, "%s=%v ", cols[i], v)
			}
			out[x.name] = append(out[x.name], b.String())
		}
		r.Close()
		sort.Strings(out[x.name])
	}
	return out
}

// TestACopyIsTheWholeDatabase checks what VACUUM INTO makes of a running
// database: every table, with its rowids and the search index, the schema,
// what a write still held only in the write-ahead log, and a file that opens
// as the server's own database.
func TestACopyIsTheWholeDatabase(t *testing.T) {
	ctx := context.Background()
	// At this server's own schema, so that opening it migrates nothing and
	// makes no copy of its own.
	path := oldDatabase(t, SchemaVersion())
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Gaps in the ids of tables that keep rowids, search rows with a gap,
	// and a write that is only in the log: nothing has checkpointed it.
	for _, q := range []string{
		`INSERT INTO items_fts(rowid, title, original_title, aliases) VALUES (7, 'Paper Comets', '', ''), (20, 'Harbor Lantern', '', ''), (22, 'Episode one', '', '')`,
		`DELETE FROM items_fts WHERE rowid = 22`,
		`INSERT INTO play_log (id, at, user_id, item_id, file_id, mode, detail) VALUES (2, 901, 1, 22, 2, 'direct', '{}'), (3, 902, 1, 22, 2, 'direct', '{}')`,
		`DELETE FROM play_log WHERE id = 2`,
		`UPDATE meta SET value = 'Downstairs' WHERE key = 'server_name'`,
	} {
		if _, err := d.w.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("the write-ahead log holds nothing (%v)", err)
	}

	c, err := d.RequestedBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Size != fi.Size() || c.Size == 0 || c.Schema != SchemaVersion() || filepath.Dir(c.Path) != backupDir(path) ||
		!strings.HasSuffix(c.Path, "-requested.db") || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the copy: %+v, %d bytes on disk, mode %v", c, fi.Size(), fi.Mode())
	}
	if got := namesIn(t, backupDir(path)); len(got) != 1 {
		t.Errorf("backup/ holds %q: no partial file is left, and no other", got)
	}

	cp := openRaw(t, c.Path)
	a, b := tableRows(t, d.w), tableRows(t, cp)
	if len(a) < 20 || len(a["items_fts_docsize"]) == 0 {
		t.Fatalf("read %d tables, %d rows of the search index's sizes", len(a), len(a["items_fts_docsize"]))
	}
	for name, rows := range a {
		if !slices.Equal(rows, b[name]) {
			t.Errorf("table %s: %d rows, and %d in the copy", name, len(rows), len(b[name]))
		}
	}
	schema := func(db *sql.DB) []string {
		rows, err := db.Query(`SELECT type, name, sql FROM sqlite_master ORDER BY type, name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var ty, name string
			var s sql.NullString
			rows.Scan(&ty, &name, &s)
			out = append(out, ty+" "+name+" "+s.String)
		}
		return out
	}
	if !slices.Equal(schema(d.w), schema(cp)) {
		t.Error("the copy's schema is not the database's")
	}
	var id int64
	if err := cp.QueryRow(`SELECT rowid FROM items_fts WHERE items_fts MATCH 'Lantern'`).Scan(&id); err != nil || id != 20 {
		t.Errorf("a search of the copy: %d, %v", id, err)
	}
	var ok string
	if cp.QueryRow(`PRAGMA integrity_check`).Scan(&ok); ok != "ok" {
		t.Errorf("integrity_check: %s", ok)
	}

	// The copy, put where the database was, is the server as it was.
	restored := filepath.Join(t.TempDir(), "runnel.db")
	b2, err := os.ReadFile(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(restored, b2, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	users, err := r.Users(ctx)
	if err != nil || len(users) != 2 {
		t.Errorf("the restored database's people: %d, %v", len(users), err)
	}
	var name string
	r.r.QueryRow(`SELECT value FROM meta WHERE key = 'server_name'`).Scan(&name)
	if name != "Downstairs" {
		t.Errorf("a write that was only in the log is %q in the restored database", name)
	}
}

// TestNightlyCopiesKeepSeven makes a copy each night, keeps the newest seven,
// and leaves the copies that migrations made, and the ones asked for, alone.
func TestNightlyCopiesKeepSeven(t *testing.T) {
	ctx := context.Background()
	d, path := openTemp(t)
	dir := backupDir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	others := []string{"runnel-schema3-20261101-000000.db", "runnel-schema4-20261102-000000.db", "runnel-schema5-20261103-000000-requested.db"}
	for _, n := range others {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}

	night := func(day int) time.Time { return time.Date(2026, 11, 10+day, 4, 0, 0, 0, time.UTC) }
	for day := 0; day < 10; day++ {
		c, made, err := d.NightlyBackup(ctx, night(day))
		if err != nil || !made || !strings.HasSuffix(c.Path, night(day).Format("20060102-150405")+"-nightly.db") {
			t.Fatalf("night %d: %+v, made %v, %v", day, c, made, err)
		}
	}
	var nightly []string
	for _, n := range namesIn(t, dir) {
		if strings.HasSuffix(n, "-nightly.db") {
			nightly = append(nightly, n)
		}
	}
	if len(nightly) != 7 || !strings.Contains(nightly[0], "20261113-") || !strings.Contains(nightly[6], "20261119-") {
		t.Errorf("the nightly copies kept: %q", nightly)
	}
	for _, n := range others {
		if !slices.Contains(namesIn(t, dir), n) {
			t.Errorf("a nightly copy deleted %s", n)
		}
	}

	// A start the same night, or a restart loop, adds none.
	for _, at := range []time.Duration{time.Minute, 19 * time.Hour} {
		if c, made, err := d.NightlyBackup(ctx, night(9).Add(at)); made || err != nil {
			t.Errorf("%v after the last night's copy: %+v, made %v, %v", at, c, made, err)
		}
	}
	// A server that was off at the hour of the tick gets its copy at its
	// next start, over twenty hours on.
	if _, made, err := d.NightlyBackup(ctx, night(9).Add(21*time.Hour)); !made || err != nil {
		t.Errorf("21 hours after the last: made %v, %v", made, err)
	}
}

// TestBackupsKeptByKind keeps the newest few of each kind of copy, and deletes a
// copy that was cut short.
func TestBackupsKeptByKind(t *testing.T) {
	dir := t.TempDir()
	var names, want []string
	add := func(kept bool, name string) {
		names = append(names, name)
		if kept {
			want = append(want, name)
		}
	}
	add(false, "runnel-schema2-20261101-000000.db") // before a migration: three kept
	add(true, "runnel-schema3-20261102-000000.db")
	add(true, "runnel-schema4-20261103-000000.db")
	add(true, "runnel-schema5-20261104-000000.db")
	add(false, "runnel-schema5-20261101-000000-requested.db") // asked for: three kept
	add(true, "runnel-schema5-20261102-000000-requested.db")
	add(true, "runnel-schema5-20261103-000000-requested.db")
	add(true, "runnel-schema5-20261104-000000-requested.db")
	for day := 1; day <= 9; day++ { // nightly: seven kept
		add(day > 2, fmt.Sprintf("runnel-schema5-202611%02d-040000-nightly.db", day))
	}
	for _, n := range append(slices.Clone(names), "runnel-schema5-20261105-000000.db.partial", "runnel-schema5-20261105-000000-nightly.db.partial") {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	// What is not a copy is left alone, and so is a kind not known.
	for _, n := range []string{"notes.txt", "runnel-schema5-20261105-000000-weekly.db"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
		want = append(want, n)
	}
	pruneBackups(dir, "")
	slices.Sort(want)
	if got := namesIn(t, dir); !slices.Equal(got, want) {
		t.Fatalf("left %q, want %q", got, want)
	}
}

// TestACopyNeedsRoom: without room for the copy and as much again, a copy
// asked for is refused with ErrNoRoom, and nothing is left behind.
func TestACopyNeedsRoom(t *testing.T) {
	d, path := openTemp(t)
	saved := freeSpace
	freeSpace = func(string) (uint64, error) { return 1 << 10, nil }
	defer func() { freeSpace = saved }()
	_, err := d.RequestedBackup(context.Background())
	if !errors.Is(err, ErrNoRoom) || !strings.Contains(err.Error(), "MB free") {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := d.NightlyBackup(context.Background(), time.Now()); !errors.Is(err, ErrNoRoom) {
		t.Fatalf("a nightly copy: err = %v", err)
	}
	if got := namesIn(t, backupDir(path)); len(got) != 0 {
		t.Fatalf("backup/ holds %q", got)
	}
}

func TestACopyOfAClosedDatabase(t *testing.T) {
	d, _ := openTemp(t)
	d.Close()
	if _, err := d.RequestedBackup(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
}

// TestWritesGoOnDuringACopy: a copy waits for no write and keeps none
// waiting. What was not committed when it began is not in it.
func TestWritesGoOnDuringACopy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, _ := openTemp(t)
	set := func(ctx context.Context, tx *Tx, key string) error {
		_, err := tx.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, 'x')`, key)
		return err
	}
	if err := d.Write(ctx, func(ctx context.Context, tx *Tx) error { return set(ctx, tx, "before") }); err != nil {
		t.Fatal(err)
	}

	// While the copy is read back, another write is made.
	sound := checkCopy
	defer func() { checkCopy = sound }()
	checkCopy = func(ctx context.Context, path string) error {
		short, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := d.Write(short, func(ctx context.Context, tx *Tx) error { return set(ctx, tx, "after") }); err != nil {
			t.Errorf("a write while the copy is checked: %v", err)
		}
		return sound(ctx, path)
	}
	// A write is half done as the copy begins, and until it has its file.
	var c Copy
	copied := make(chan error, 1)
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if err := set(ctx, tx, "during"); err != nil {
			return err
		}
		written := make(chan struct{})
		inner := checkCopy
		checkCopy = func(ctx context.Context, path string) error { close(written); return inner(ctx, path) }
		go func() {
			var err error
			c, err = d.RequestedBackup(ctx)
			copied <- err
		}()
		select {
		case <-written:
		case <-time.After(5 * time.Second):
			t.Error("the copy waits for the write")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-copied; err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{"before": 1, "during": 0, "after": 0} {
		if n := rowCount(t, openRaw(t, c.Path), `SELECT count(*) FROM meta WHERE key = '`+key+`'`); n != want {
			t.Errorf("the copy has %d of the row written %s it", n, key)
		}
		if n := rowCount(t, d.r, `SELECT count(*) FROM meta WHERE key = '`+key+`'`); n != 1 {
			t.Errorf("the database lacks the row written %s the copy", key)
		}
	}
}

// TestCopiesOneAtATime: a copy waits for the one before it, since each
// deletes what a copy cut short left, and Close waits for both.
func TestCopiesOneAtATime(t *testing.T) {
	d, path := openTemp(t)
	began, back := make(chan struct{}, 2), make(chan struct{})
	sound := checkCopy
	defer func() { checkCopy = sound }()
	checkCopy = func(ctx context.Context, path string) error {
		began <- struct{}{}
		<-back
		return sound(ctx, path)
	}
	errs := make(chan error, 2)
	go func() { _, err := d.RequestedBackup(context.Background()); errs <- err }()
	<-began
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := d.NightlyBackup(short, time.Now()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a copy while another is made: %v", err)
	}
	go func() { errs <- d.Close() }()
	select {
	case err := <-errs:
		t.Errorf("the database was closed while it was copied: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(back)
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if got := namesIn(t, backupDir(path)); len(got) != 1 || strings.HasSuffix(got[0], ".partial") {
		t.Errorf("backup/ holds %q", got)
	}
}
