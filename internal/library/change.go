// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/parse"
)

// FindCopies finds the same files elsewhere for files of folders that are
// about to be taken out of their library (scan.FindCopies). moved are the
// paths that the change gives other folders, by root.
type FindCopies func(ctx context.Context, d *db.DB, files []db.Orphan, leaving []int64, moved map[int64]string) ([]db.Reunion, error)

// Change changes a library as db.ChangeLibrary does. What is built from a
// folder that it takes out goes with the folder, with everyone's watch
// state, unless its files were moved: the files of the folder that an
// item plays are looked for elsewhere first, and the items follow those
// that are found, to another folder of the library or to another library
// (docs/06-library-and-metadata.md, section 2.1, "A folder taken out").
// All of it is done, or none. db.Followed says what followed, and which
// libraries are to be scanned for it.
func Change(ctx context.Context, d *db.DB, id int64, c db.LibraryChange, find FindCopies, now int64) (model.Library, db.Followed, error) {
	var found []db.Reunion
	var leaving []int64
	if len(c.RemoveRoots) > 0 {
		lib, err := d.Library(ctx, id, db.AllAccess())
		if err != nil {
			return model.Library{}, db.Followed{}, err
		}
		// A folder that is removed and added in one call stays. One that is
		// not the library's is refused by the change itself.
		for _, r := range lib.Roots {
			back := slices.ContainsFunc(c.AddRoots, func(p string) bool { return filepath.Clean(p) == r.Path })
			if slices.Contains(c.RemoveRoots, r.ID) && !back {
				leaving = append(leaving, r.ID)
			}
		}
		files, err := d.PlayedIn(ctx, leaving)
		if err != nil {
			return model.Library{}, db.Followed{}, err
		}
		if len(files) > 0 {
			moved := map[int64]string{}
			for _, m := range c.MoveRoots {
				moved[m.ID] = m.Path
			}
			if found, err = find(ctx, d, files, leaving, moved); err != nil {
				return model.Library{}, db.Followed{}, err
			}
		}
	}
	// No build of a library that this writes to may have read its files
	// before it and write after it: what it made of a folder that went would
	// fail, with all that it found elsewhere. Those are the library itself,
	// and each that titles follow their files into. Which those are is known
	// inside the transaction, which changes nothing and names them while one
	// of them is not locked. They are locked in id order, so that two changes
	// never wait for each other, and what the files are is read again then.
	// No other library's build is waited for.
	f := db.Follow{Found: found, Plan: planItems, SortTitle: parse.SortTitle}
	if len(leaving) > 0 {
		f.Locked = []int64{id}
	}
	for {
		lib, followed, err := changeLocked(ctx, d, id, c, f, now)
		var need db.NotLocked
		if !errors.As(err, &need) {
			return lib, followed, err
		}
		// What was locked already stays on the list, so that this ends.
		f.Locked = slices.Compact(slices.Sorted(slices.Values(append(f.Locked, need.Libraries...))))
	}
}

// changeLocked makes the change with the build locks of f.Locked held.
func changeLocked(ctx context.Context, d *db.DB, id int64, c db.LibraryChange, f db.Follow, now int64) (model.Library, db.Followed, error) {
	for _, l := range f.Locked {
		unlock, err := d.LockBuild(ctx, l)
		if err != nil {
			return model.Library{}, db.Followed{}, err
		}
		defer unlock()
	}
	return d.ChangeLibraryFollowing(ctx, id, c, f, now)
}
