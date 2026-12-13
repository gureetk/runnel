// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func modeOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// TestDatabaseFilesArePrivate: the database, its write-ahead log and its
// shared-memory file are readable by the server's own user only, also in a
// data directory that was made with a wider mode, as a directory made by
// hand or a bind mount may be.
func TestDatabaseFilesArePrivate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "runnel.db")
	d, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Write(context.Background(), func(ctx context.Context, tx *Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(d.Loose) != 0 {
		t.Fatalf("files left loose: %v", d.Loose)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if m := modeOf(t, p); m != 0o600 {
			t.Errorf("%s has mode %o, want 600", filepath.Base(p), m)
		}
	}
}

// TestAnExistingDatabaseIsTightened: a database that an earlier server made
// readable by others, and the log files it left, are made private at the
// next start.
func TestAnExistingDatabaseIsTightened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runnel.db")
	d, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); err != nil {
			if err := os.WriteFile(p, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err = Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if len(d.Loose) != 0 {
		t.Fatalf("files left loose: %v", d.Loose)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if m := modeOf(t, p); m != 0o600 {
			t.Errorf("%s has mode %o, want 600", filepath.Base(p), m)
		}
	}
}

// TestACopyIsPrivate: the copy made before a migration is readable by the
// server's own user only, and no unfinished copy is left behind.
func TestACopyIsPrivate(t *testing.T) {
	path := oldDatabase(t, 8)
	d, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Backup == "" {
		t.Fatal("no copy was made")
	}
	if m := modeOf(t, d.Backup); m != 0o600 {
		t.Errorf("the copy has mode %o, want 600", m)
	}
	if got := namesIn(t, backupDir(path)); len(got) != 1 {
		t.Errorf("backup/ holds %q", got)
	}
}
