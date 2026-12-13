// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAFolderTakesTheKeyOfOneThatMovesOnInAMixedLibrary: between two scans a
// series' folder is renamed and a film is moved into the folder name it
// had. The film takes the key that the series' item still holds until the
// series' item is written, with the same key in the same root for a
// moment. The build must write both, in whatever order, and a second
// scan must have nothing to do.
func TestAFolderTakesTheKeyOfOneThatMovesOnInAMixedLibrary(t *testing.T) {
	e := newEnv(t, "mixed")
	e.put("Alpha (2020)/Alpha (2020).mkv")
	e.put("Beta (2021)/Season 01/Beta - S01E01.mkv")
	e.put("Beta (2021)/Season 01/Beta - S01E02.mkv")
	e.scan()
	e.fingerprint()
	items := e.items()
	alpha, beta := byTitle(items, "movie", "Alpha"), byTitle(items, "series", "Beta")
	if alpha == nil || beta == nil {
		t.Fatalf("before: %+v", items)
	}

	if err := os.Rename(filepath.Join(e.root, "Beta (2021)"), filepath.Join(e.root, "Gamma (2022)")); err != nil {
		t.Fatal(err)
	}
	e.move("Alpha (2020)/Alpha (2020).mkv", "Beta (2021)/Beta (2021).mkv")
	os.Remove(filepath.Join(e.root, "Alpha (2020)"))
	e.scan() // fails the test itself when the scan or its build fails

	items = e.items()
	gamma := byTitle(items, "series", "Gamma")
	film := byTitle(items, "movie", "Beta")
	if gamma == nil || film == nil || byTitle(items, "series", "Beta") != nil || byTitle(items, "movie", "Alpha") != nil {
		t.Fatalf("after: %+v", items)
	}
	// Each follows its own files: the series keeps its id, and so does the film.
	if gamma.ID != beta.ID || film.ID != alpha.ID {
		t.Errorf("series %d -> %d, film %d -> %d: an item did not follow its files", beta.ID, gamma.ID, alpha.ID, film.ID)
	}
	// Nothing is left to do, and the library can be scanned again.
	before := e.seq()
	e.scan()
	if e.seq() != before {
		t.Errorf("a second scan changed the library: sequence %d to %d", before, e.seq())
	}
	if _, err := Build(context.Background(), e.db, e.lib.ID, 1); err != nil {
		t.Errorf("a build after: %v", err)
	}
}

// TestABuildWaitsForAnotherOfItsLibrary: a build reads the library's files
// and writes its items in a transaction that does not include the reading,
// so two builds of one library must not overlap: the one that wrote last
// wrote from what the other had made stale. A held lock keeps a build
// from starting.
func TestABuildWaitsForAnotherOfItsLibrary(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	e.put("Show (2020)/Season 01/Show - S01E01.mkv")
	e.scan()

	unlock, err := e.db.LockBuild(ctx, e.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := Build(ctx, e.db, e.lib.ID, 2)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("a build ran while the library's lock was held: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the build did not run once the lock was given back")
	}

	// A build that is stopped while it waits says so, and writes nothing.
	unlock, err = e.db.LockBuild(ctx, e.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	before := e.seq()
	if _, err := Build(short, e.db, e.lib.ID, 3); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a build stopped while it waited: %v", err)
	}
	if e.seq() != before {
		t.Error("a build that waited and was stopped wrote")
	}
}
