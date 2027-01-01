// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
)

// A file that was copied and then deleted (docs/06-library-and-metadata.md,
// section 2.1, "A copy, and then the original deleted"). A move between
// two file systems is a copy followed by a delete, and a folder moved
// that way is copied whole before any of it is deleted. A scan that runs
// in between finds the copies as new files, which make new items, and
// then the originals missing. The file is one and the same: its row takes
// the copy's place, and the copy's row goes, so that the item which
// played the original plays it where it is now, and follows it there
// when items are built.

// Orphan is a file that is missing, or whose folder is about to go
// (PlayedIn), that an item plays, and that has a fingerprint, by which a
// copy of it can be known.
type Orphan struct {
	ID           int64
	RootID       int64
	LibraryID    int64 // its root's library; 0 where it is not read
	RelPath      string
	Size         int64
	Fingerprint  string
	MissingSince int64 // 0 for one that is not missing
	Video        bool  // a home video plays it, and no film or episode
}

// Orphans lists the files that are missing, have a fingerprint and play
// an item, in id order. A library at rest has none.
func (d *DB) Orphans(ctx context.Context) ([]Orphan, error) {
	return d.orphans(ctx, `f.missing_since IS NOT NULL`)
}

// orphans lists the files that a condition selects, that have a
// fingerprint and that play an item: first those of items that hold what a
// person did, or whose title does, and then in id order. Of identical
// files of which one copy is left, one that someone watched takes it.
func (d *DB) orphans(ctx context.Context, where string, args ...any) ([]Orphan, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT f.id, f.root_id, r.library_id, f.rel_path, f.size, f.fingerprint, COALESCE(f.missing_since, 0),
		  COALESCE((SELECT i.type = 'video' FROM item_files l JOIN items i ON i.id = l.item_id WHERE l.file_id = f.id AND i.gone_since IS NULL LIMIT 1), 0)
		FROM files f JOIN roots r ON r.id = f.root_id
		WHERE `+where+` AND f.fingerprint IS NOT NULL AND f.kind = 'video'
		  AND EXISTS (SELECT 1 FROM item_files l WHERE l.file_id = f.id)
		ORDER BY EXISTS (SELECT 1 FROM item_files l JOIN items e ON e.id = l.item_id JOIN items i ON i.id = COALESCE(e.series_id, e.id)
		  WHERE l.file_id = f.id AND e.gone_since IS NULL AND (e.id IN `+watchedItems+` OR `+holdsItself+`)) DESC, f.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("db: read missing files: %w", err)
	}
	defer rows.Close()
	var out []Orphan
	for rows.Next() {
		var o Orphan
		if err := rows.Scan(&o.ID, &o.RootID, &o.LibraryID, &o.RelPath, &o.Size, &o.Fingerprint, &o.MissingSince, &o.Video); err != nil {
			return nil, fmt.Errorf("db: read missing files: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// FileCopy is a video file that is there and may be a copy of a missing
// one: it has its size, and its fingerprint or none yet. A file that the
// scan reads as an extra is not one: an item would lose its file to it.
type FileCopy struct {
	ID          int64
	RootID      int64
	LibraryID   int64 // its root's library
	RootPath    string
	RelPath     string
	Size        int64
	MtimeNS     int64  // as the last scan found it
	Fingerprint string // "" until the file is probed
	FirstSeen   int64  // when a scan first found it, in ms
	Video       bool   // its library is one of home videos
	Missing     bool   // the last scan did not find it any more
}

// How near a copy lies to where a missing file was.
const (
	SameRoot    = iota // in the same folder of the library
	SameLibrary        // in another folder of its library
	Elsewhere          // in another library
)

// Nearness is how near the copy lies to where a missing file was.
func (c *FileCopy) Nearness(missing Orphan) int {
	switch {
	case c.RootID == missing.RootID:
		return SameRoot
	case c.LibraryID == missing.LibraryID:
		return SameLibrary
	}
	return Elsewhere
}

// Nearer reports whether, of two copies of a missing file, c is the one
// to take before d: one in the folder of the library that the file was
// in, then one in another folder of its library, then one of another
// library; and of two that are as near, the one a scan found last. Of
// those that one scan found, the one at the missing file's own path comes
// first, then one of its name, and then the higher id. A file that moved is where it was put last,
// and mostly stays in its library. A copy that another library has held
// all along is a title of that library's own: taken first, as the lowest
// id once was, it drew a film that moved between two folders of its
// library into the other library, with what people had watched of it,
// and left the file that had moved as a new film without history.
func (c *FileCopy) Nearer(d *FileCopy, missing Orphan) bool {
	if a, b := c.Nearness(missing), d.Nearness(missing); a != b {
		return a < b
	}
	if c.FirstSeen != d.FirstSeen {
		return c.FirstSeen > d.FirstSeen
	}
	like := func(f *FileCopy) int {
		switch {
		case f.RelPath == missing.RelPath:
			return 2
		case path.Base(f.RelPath) == path.Base(missing.RelPath):
			return 1
		}
		return 0
	}
	if a, b := like(c), like(d); a != b {
		return a > b
	}
	return c.ID > d.ID
}

// CopiesOf lists the files that are there, on roots that are there, and
// that may be copies of the given missing files: each has the size of one
// of them, and its fingerprint, or no fingerprint yet. In id order; which
// of several a missing file takes is for Nearer to say.
//
// Given folders that are about to go, it lists the files outside them,
// those of roots that are away and those that are missing among the rest:
// a root that is away holds every file it held, a file that is missing may
// have been moved on, and what has no copy goes for good.
func (d *DB) CopiesOf(ctx context.Context, orphans []Orphan, leaving ...int64) ([]FileCopy, error) {
	if len(orphans) == 0 {
		return nil, nil
	}
	sizes, prints := map[int64]bool{}, map[string]bool{}
	for _, o := range orphans {
		sizes[o.Size], prints[o.Fingerprint] = true, true
	}
	sizeList, _ := json.Marshal(slices.Sorted(maps.Keys(sizes)))
	printList, _ := json.Marshal(slices.Sorted(maps.Keys(prints)))
	rows, err := d.r.QueryContext(ctx, `SELECT f.id, f.root_id, r.library_id, r.path, f.rel_path, f.size, f.mtime_ns, COALESCE(f.fingerprint, ''), f.first_seen_at,
		  b.kind = 'videos', f.missing_since IS NOT NULL
		FROM files f JOIN roots r ON r.id = f.root_id JOIN libraries b ON b.id = r.library_id
		WHERE f.kind = 'video' AND (?3 OR (f.missing_since IS NULL AND r.available = 1)) AND f.size IN (SELECT value FROM json_each(?1))
		  AND f.root_id NOT IN (SELECT value FROM json_each(?4))
		  AND (f.fingerprint IS NULL OR f.fingerprint IN (SELECT value FROM json_each(?2))) ORDER BY f.id`,
		string(sizeList), string(printList), len(leaving) > 0, listOf(slices.Values(leaving)))
	if err != nil {
		return nil, fmt.Errorf("db: read copies of missing files: %w", err)
	}
	defer rows.Close()
	var out []FileCopy
	for rows.Next() {
		var c FileCopy
		if err := rows.Scan(&c.ID, &c.RootID, &c.LibraryID, &c.RootPath, &c.RelPath, &c.Size, &c.MtimeNS, &c.Fingerprint, &c.FirstSeen, &c.Video, &c.Missing); err != nil {
			return nil, fmt.Errorf("db: read copies of missing files: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Bound reports which copies a missing file may not take the place of
// (Reunite): one that another title plays, with something of a person's on
// it, or on the item of it that plays the copy where that title is one
// that the missing file's was split from: a part that is copied back is
// its own again. A scan leaves those out before it chooses the nearest copy, so that
// such a copy does not stand in front of one that may be taken.
func (d *DB) Bound(ctx context.Context, missing []Orphan, copies []FileCopy) (func(missing, copy int64) bool, error) {
	title := map[int64]int64{} // of a file
	held := map[int64]bool{}   // a copy whose title, or item, holds something
	itself := map[int64]bool{} // a copy whose item does
	chains := map[int64][]int64{}
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		of := func(file int64) (int64, error) {
			var t int64
			err := tx.tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT COALESCE(i.series_id, i.id) FROM item_files l
				JOIN items i ON i.id = l.item_id WHERE l.file_id = ? LIMIT 1), 0)`, file).Scan(&t)
			title[file] = t
			return t, err
		}
		for _, o := range missing {
			t, err := of(o.ID)
			if err != nil {
				return err
			}
			if _, ok := chains[t]; !ok && t != 0 {
				if chains[t], err = tx.chainOf(ctx, t); err != nil {
					return err
				}
			}
		}
		for _, c := range copies {
			t, err := of(c.ID)
			if err != nil {
				return err
			}
			if t == 0 {
				continue
			}
			free, err := tx.untouched(ctx, c.ID, t)
			if err != nil {
				return err
			}
			held[c.ID] = !free
			if free, err = tx.untouched(ctx, c.ID, 0); err != nil {
				return err
			}
			itself[c.ID] = !free
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("db: read what the copies of missing files hold: %w", err)
	}
	return func(missing, copy int64) bool {
		switch {
		case title[copy] == title[missing]:
			return false
		case slices.Contains(chains[title[missing]], title[copy]):
			return itself[copy]
		}
		return held[copy]
	}, nil
}

// Reunion is a missing file and the copy of it that is there, as a scan
// found them: the same size and fingerprint, and the copy on disk.
type Reunion struct {
	Missing int64 // the file that is missing
	Copy    int64 // the file that is there
	// Size and MtimeNS are the copy's, as it is on disk now.
	Size, MtimeNS int64
}

// Reunited is a file that took its copy's place: where it was, and where
// it is, each with the root's library.
type Reunited struct {
	FileID      int64
	FromLibrary int64
	FromRoot    int64
	FromPath    string
	ToLibrary   int64
	ToRoot      int64
	ToPath      string
}

// Reunions is what Reunite did.
type Reunions struct {
	// Made are the files that took their copies' places.
	Made []Reunited
	// Waiting are the missing files without a copy that kept a title's
	// other files from taking theirs: they went missing after
	// settledBefore, and may be on their way still.
	Waiting []Orphan
}

// Reunite gives each missing file the place of its copy, where that
// loses nothing: the file's row takes the copy's root and path, and the
// copy's row is deleted. It does so for a film, a series or a home video
// as a whole, or not at all:
//
//   - Every missing file the title plays has a copy among the reunions,
//     or has been missing since before settledBefore. A folder that is
//     being moved is then never split between where it was and where it
//     is going: the files whose copies no scan has found yet are waited
//     for. One that stays missing was deleted, and the rest go on without
//     it once it has been missing that long.
//   - Nothing of a person's hangs on the copies: no watch state and no
//     place on My list on the items that play them, and on their film,
//     home video or series itself no place on My list, no track choices
//     and no match made or refused by hand (untouched). Such an item was
//     made by a scan that found the copy before the original went, and
//     gives way to the one that played the original when items are
//     built. A copy that someone has played, listed or matched is a
//     title in its own right, and is left alone: the original is then
//     missing, as before. What hangs on the other episodes of the
//     copies' series is not asked: a series that is moved one season at
//     a time holds the watched episodes of the seasons that came before.
//
// A missing file that no item plays is left alone too: nothing hangs on
// it. The items of both files are stamped.
func (d *DB) Reunite(ctx context.Context, pairs []Reunion, settledBefore int64) (Reunions, error) {
	var res Reunions
	if len(pairs) == 0 {
		return res, nil
	}
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		res = Reunions{}
		type file struct {
			id, root, library int64
			rel               string
			kind              string
			title             int64 // the film, series or home video that plays it, or 0
		}
		read := func(id int64, missing bool) (file, bool, error) {
			f := file{id: id}
			var since sql.NullInt64
			err := tx.tx.QueryRowContext(ctx, `SELECT f.root_id, r.library_id, f.rel_path, f.kind, f.missing_since,
				  COALESCE((SELECT COALESCE(i.series_id, i.id) FROM item_files l JOIN items i ON i.id = l.item_id WHERE l.file_id = f.id LIMIT 1), 0)
				FROM files f JOIN roots r ON r.id = f.root_id WHERE f.id = ?`, id).Scan(&f.root, &f.library, &f.rel, &f.kind, &since, &f.title)
			if errors.Is(err, sql.ErrNoRows) {
				return f, false, nil
			}
			return f, since.Valid == missing, err
		}
		type pair struct {
			x, y file
			r    Reunion
		}
		groups := map[int64][]pair{}
		taken := map[int64]bool{}
		for _, r := range pairs {
			if taken[r.Missing] || taken[r.Copy] {
				continue
			}
			x, ok, err := read(r.Missing, true)
			if err != nil {
				return err
			}
			if !ok || x.title == 0 {
				continue
			}
			y, ok, err := read(r.Copy, false)
			if err != nil {
				return err
			}
			if !ok || y.title == x.title {
				// The title plays the copy already: it has lost nothing.
				continue
			}
			taken[r.Missing], taken[r.Copy] = true, true
			groups[x.title] = append(groups[x.title], pair{x, y, r})
		}

		var stamp []int64
		for _, title := range slices.Sorted(maps.Keys(groups)) {
			group := groups[title]
			here := map[int64]bool{}
			for _, p := range group {
				here[p.x.id] = true
			}
			rows, err := tx.tx.QueryContext(ctx, `SELECT f.id, f.root_id, f.rel_path, f.size, COALESCE(f.fingerprint, ''), f.missing_since
				FROM files f JOIN item_files l ON l.file_id = f.id JOIN items i ON i.id = l.item_id
				WHERE COALESCE(i.series_id, i.id) = ? AND f.missing_since IS NOT NULL ORDER BY f.id`, title)
			if err != nil {
				return err
			}
			var waiting []Orphan
			for rows.Next() {
				var o Orphan
				if err := rows.Scan(&o.ID, &o.RootID, &o.RelPath, &o.Size, &o.Fingerprint, &o.MissingSince); err != nil {
					rows.Close()
					return err
				}
				if !here[o.ID] && o.MissingSince >= settledBefore {
					waiting = append(waiting, o)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(waiting) > 0 {
				res.Waiting = append(res.Waiting, waiting...)
				continue
			}
			own := true
			chain, err := tx.chainOf(ctx, title)
			if err != nil {
				return err
			}
			for _, p := range group {
				of := p.y.title
				if of == 0 {
					continue
				}
				if slices.Contains(chain, of) {
					of = 0
				}
				free, err := tx.untouched(ctx, p.y.id, of)
				if err != nil {
					return err
				}
				if !free {
					own = false
					break
				}
			}
			if !own {
				continue
			}
			var places []placed
			var made []int64
			for _, p := range group {
				places = append(places, placed{p.x.id, p.y.id, p.y.root, p.y.rel, p.y.kind, 0, p.r})
				if p.y.title != 0 && !slices.Contains(made, p.y.title) {
					made = append(made, p.y.title)
				}
			}
			for _, id := range made {
				if _, err := tx.splitByCopies(ctx, title, id); err != nil {
					return err
				}
			}
			items, err := tx.takePlaces(ctx, places)
			if err != nil {
				return err
			}
			stamp = append(stamp, items...)
			for _, p := range group {
				res.Made = append(res.Made, Reunited{FileID: p.x.id, FromLibrary: p.x.library, FromRoot: p.x.root, FromPath: p.x.rel,
					ToLibrary: p.y.library, ToRoot: p.y.root, ToPath: p.y.rel})
			}
		}
		slices.Sort(stamp)
		// A file that is there again, or that a copy no longer is, changes
		// whether the items that play it are available, and so does it for
		// the season, the series and the collection that count them.
		return tx.stampWithParents(ctx, slices.Compact(stamp))
	})
	if err != nil {
		return Reunions{}, fmt.Errorf("db: reunite files with their copies: %w", err)
	}
	return res, nil
}

// placed is a file and the copy whose place it takes.
type placed struct {
	file, copied int64
	root         int64 // the copy's
	rel, kind    string
	missing      int64   // since when the copy was missing too, or 0
	r            Reunion // the copy's size and time on disk
}

// takePlaces gives files the places of their copies: each file's row
// takes its copy's root, path and kind, with its size and time on disk,
// and the copy's row goes. It returns the items that played either, for
// their stamp: those of a copy play nothing now, and those of a file play
// it where the copy was.
func (t *Tx) takePlaces(ctx context.Context, all []placed) ([]int64, error) {
	files, copies := make([]int64, len(all)), make([]int64, len(all))
	for i, p := range all {
		files[i], copies[i] = p.file, p.copied
	}
	fileList, copyList := listOf(slices.Values(files)), listOf(slices.Values(copies))
	items, err := t.playersOf(ctx, `SELECT value FROM json_each(?) UNION SELECT value FROM json_each(?)`, fileList, copyList)
	if err != nil {
		return nil, err
	}
	// The tracks beside a copy are the file's now. No item that plays a
	// copy holds watch state (untouched), or the state names the file by
	// now (stateFiles); one that names the copy still is told that it went.
	if err := t.forgetFiles(ctx, `SELECT value FROM json_each(?)`, copyList); err != nil {
		return nil, err
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM external_tracks WHERE file_id IN (SELECT value FROM json_each(?))`, fileList); err != nil {
		return nil, err
	}
	rows, err := t.tx.QueryContext(ctx, `SELECT DISTINCT file_id FROM external_tracks WHERE file_id IN (SELECT value FROM json_each(?))`, copyList)
	if err != nil {
		return nil, err
	}
	tracks, err := idSet(rows)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if !tracks[p.copied] {
			continue
		}
		if _, err := t.tx.ExecContext(ctx, `UPDATE external_tracks SET file_id = ? WHERE file_id = ?`, p.file, p.copied); err != nil {
			return nil, err
		}
	}
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM files WHERE id IN (SELECT value FROM json_each(?))`, copyList); err != nil {
		return nil, err
	}
	move, err := t.tx.PrepareContext(ctx, `UPDATE files SET root_id = ?, rel_path = ?, kind = ?, size = ?, mtime_ns = ?, missing_since = ? WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	defer move.Close()
	for _, p := range all {
		if _, err := move.ExecContext(ctx, p.root, p.rel, p.kind, p.r.Size, p.r.MtimeNS, nullInt(p.missing), p.file); err != nil {
			return nil, fmt.Errorf("file %d to %q: %w", p.file, p.rel, err)
		}
	}
	return items, nil
}

// untouched reports whether nothing of a person's hangs on a copy: on the
// items that play the file, no watch state and no place on My list; and
// on its title, the film or the home video that plays it, or the series
// of the episodes that do, no watch state, no place on My list, no track
// choices, and no match made or refused by hand, on the item or kept for
// its folder.
//
// The series' other episodes are not asked. Between two file systems,
// `mv Show/* /other/Show/` copies and deletes one season after another,
// and the watched episodes of the first follow their files into the
// series that the copies made. Asked as a whole, that series then held
// watch state, and every later season stayed missing beside its
// unwatched copies.
func (t *Tx) untouched(ctx context.Context, file, title int64) (bool, error) {
	var holds bool
	err := t.tx.QueryRowContext(ctx, `SELECT
		   EXISTS (SELECT 1 FROM user_state s JOIN item_files l ON l.item_id = s.item_id WHERE l.file_id = ?1)
		OR EXISTS (SELECT 1 FROM user_list u JOIN item_files l ON l.item_id = u.item_id WHERE l.file_id = ?1)
		OR EXISTS (SELECT 1 FROM user_state WHERE item_id = ?2)
		OR EXISTS (SELECT 1 FROM user_list WHERE item_id = ?2)
		OR EXISTS (SELECT 1 FROM series_prefs WHERE series_id = ?2)
		OR EXISTS (SELECT 1 FROM items WHERE id = ?2 AND match_state IN ('manual', 'ignored'))
		OR EXISTS (SELECT 1 FROM overrides o JOIN items i ON i.root_id = o.root_id AND i.path_key = o.path_key WHERE i.id = ?2)`,
		file, title).Scan(&holds)
	return !holds, err
}
