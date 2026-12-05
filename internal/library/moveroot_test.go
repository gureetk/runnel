// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// TestAFolderAtAnotherPath: a library's folder that is at another path
// now, as after a disk was mounted elsewhere, is given the path
// (db.LibraryChange.MoveRoots). Nothing is deleted: the files' rows, the
// items and what hangs on them are as they were, and a second scan
// changes nothing. Before, the only way was to remove the folder and add
// it again, which deleted its items with everyone's watch state.
func TestAFolderAtAnotherPath(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	w := e.watch("Tidewater")
	root := e.lib.Roots[0].ID
	files, _ := e.db.LibraryFiles(ctx, e.lib.ID)
	before := e.seq()

	moved := filepath.Join(t.TempDir(), "elsewhere")
	rename(t, e.root, moved)
	lib, err := e.db.ChangeLibrary(ctx, e.lib.ID, db.LibraryChange{MoveRoots: []db.RootMove{{ID: root, Path: moved}}}, 2)
	if err != nil || len(lib.Roots) != 1 || lib.Roots[0].ID != root || lib.Roots[0].Path != moved {
		t.Fatalf("the library after the move: %+v (%v)", lib, err)
	}
	e.root, e.lib = moved, lib
	// The change itself wrote no item and no file.
	after, _ := e.db.LibraryFiles(ctx, e.lib.ID)
	if !reflect.DeepEqual(files, after) {
		t.Fatalf("the files changed with the path:\n%+v\n%+v", files, after)
	}
	e.scan()
	if after, _ = e.db.LibraryFiles(ctx, e.lib.ID); !reflect.DeepEqual(files, after) {
		t.Fatalf("the files changed with the scan of the new path:\n%+v\n%+v", files, after)
	}
	for _, it := range e.items() {
		if it.UpdatedSeq > before {
			t.Errorf("an item was written: %+v", it)
		}
	}
	e.same(w, root, "the folder at another path")

	// A path that another folder has, or lies in, is refused, and so is
	// a folder that is not the library's.
	other, _ := e.folder()
	for name, c := range map[string]db.LibraryChange{
		"onto another folder":   {MoveRoots: []db.RootMove{{ID: other, Path: moved}}},
		"into another folder":   {MoveRoots: []db.RootMove{{ID: other, Path: filepath.Join(moved, "Tidewater")}}},
		"moved twice":           {MoveRoots: []db.RootMove{{ID: other, Path: "/a"}, {ID: other, Path: "/b"}}},
		"moved and removed":     {MoveRoots: []db.RootMove{{ID: other, Path: "/a"}}, RemoveRoots: []int64{other}},
		"not the library's own": {MoveRoots: []db.RootMove{{ID: 99, Path: "/a"}}},
	} {
		if _, err := e.db.ChangeLibrary(ctx, e.lib.ID, c, 3); err != db.ErrRootOverlap && err != db.ErrNoSuchRoot {
			t.Errorf("%s: %v, want it refused", name, err)
		}
	}
	// Its own path, and one inside it, are no overlap with itself.
	if _, err := e.db.ChangeLibrary(ctx, e.lib.ID, db.LibraryChange{MoveRoots: []db.RootMove{{ID: root, Path: filepath.Join(moved, "Tidewater")}}}, 3); err != nil {
		t.Errorf("a folder moved into itself: %v", err)
	}
}
