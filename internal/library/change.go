// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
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
	if len(c.RemoveRoots) > 0 {
		lib, err := d.Library(ctx, id, db.AllAccess())
		if err != nil {
			return model.Library{}, db.Followed{}, err
		}
		// A folder that is removed and added in one call stays. One that is
		// not the library's is refused by the change itself.
		var leaving []int64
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
		// No build of a library may have read its files before this and
		// write after it. Which libraries the files lie in is read again in
		// the transaction; every library is locked, in id order, so that
		// two changes never wait for each other.
		libs, err := d.Libraries(ctx, db.AllAccess())
		if err != nil {
			return model.Library{}, db.Followed{}, err
		}
		ids := make([]int64, len(libs))
		for i, l := range libs {
			ids[i] = l.ID
		}
		slices.Sort(ids)
		for _, l := range ids {
			unlock, err := d.LockBuild(ctx, l)
			if err != nil {
				return model.Library{}, db.Followed{}, err
			}
			defer unlock()
		}
	}
	return d.ChangeLibraryFollowing(ctx, id, c, db.Follow{Found: found, Plan: planItems, SortTitle: parse.SortTitle}, now)
}
