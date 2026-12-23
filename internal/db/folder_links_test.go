// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A folder reached through a symbolic link is the folder itself: scanning it
// under both names would have everything in it twice.
func TestAFolderUnderTwoNamesIsOne(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	films, other := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(films, "Kids"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(films, link); err != nil {
		t.Fatal(err)
	}

	if _, err := d.CreateLibrary(ctx, "Twice", "movies", "default", []string{films, link}, 1); !errors.Is(err, ErrRootOverlap) {
		t.Errorf("a folder and a link to it in one library: %v", err)
	}
	if _, err := d.CreateLibrary(ctx, "Films", "movies", "default", []string{films}, 1); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, filepath.Join(link, "Kids")} {
		if _, err := d.CreateLibrary(ctx, "Again", "movies", "default", []string{p}, 2); !errors.Is(err, ErrRootOverlap) {
			t.Errorf("%s: %v", p, err)
		}
	}
	lib, err := d.CreateLibrary(ctx, "Other", "movies", "default", []string{other}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ChangeLibrary(ctx, lib.ID, LibraryChange{AddRoots: []string{link}}, 3); !errors.Is(err, ErrRootOverlap) {
		t.Errorf("adding the link: %v", err)
	}
	move := []RootMove{{ID: lib.Roots[0].ID, Path: link}}
	if _, err := d.ChangeLibrary(ctx, lib.ID, LibraryChange{MoveRoots: move}, 3); !errors.Is(err, ErrRootOverlap) {
		t.Errorf("moving to the link: %v", err)
	}
}
