// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestALibraryOnADeadMount: a folder that never answers keeps no library from
// being changed. It is compared as its path is written, and those beside it
// by where their links lead.
func TestALibraryOnADeadMount(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	d, _ := openTemp(t)
	dead, films, good := t.TempDir(), t.TempDir(), t.TempDir()
	lib, err := d.CreateLibrary(ctx, "Films", "movies", "default", []string{dead}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateLibrary(ctx, "More films", "movies", "default", []string{films}, 1); err != nil {
		t.Fatal(err)
	}

	back := make(chan struct{})
	defer close(back)
	var waiting atomic.Int32
	d.followLinks = func(p string) (string, error) {
		if p == dead || p == filepath.Join(dead, "inside") {
			waiting.Add(1)
			<-back
		}
		return filepath.EvalSymlinks(p)
	}

	// A new name follows no link, so it does not wait.
	name := "Old films"
	if _, err := d.ChangeLibrary(ctx, lib.ID, LibraryChange{Name: &name}, 2); err != nil {
		t.Errorf("a new name: %v", err)
	}
	if n := waiting.Load(); n != 0 {
		t.Errorf("a new name followed %d links", n)
	}

	d.linksLimit = 50 * time.Millisecond
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(films, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dead, "inside"), link} {
		if _, err := d.CreateLibrary(ctx, "Again", "movies", "default", []string{p}, 3); !errors.Is(err, ErrRootOverlap) {
			t.Errorf("a folder of another library: %v", err)
		}
	}
	if _, err := d.CreateLibrary(ctx, "Shows", "shows", "default", []string{t.TempDir()}, 4); err != nil {
		t.Errorf("another library: %v", err)
	}
	moved, err := d.ChangeLibrary(ctx, lib.ID, LibraryChange{MoveRoots: []RootMove{{ID: lib.Roots[0].ID, Path: good}}}, 5)
	if err != nil || len(moved.Roots) != 1 || moved.Roots[0].Path != good {
		t.Errorf("moving the folder away: %+v, %v", moved, err)
	}
	if n := waiting.Load(); n != 2 {
		t.Errorf("%d are waiting for two folders", n)
	}
}
