// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/gureetk/runnel/internal/model"
)

// MaxRoots is how many folders a library may have (docs/04-api.md,
// section 8.2).
const MaxRoots = 32

// ErrNoSuchRoot is returned for a folder that is not one of the library's.
var ErrNoSuchRoot = errors.New("db: the folder is not one of the library's")

// ErrRootCount is returned for a change that would leave a library with
// no folder, or with more than MaxRoots.
var ErrRootCount = errors.New("db: a library has 1 to 32 folders")

// AdminRoot is a library folder with its last scan, nil before the first
// (docs/04-api.md, section 8.2).
type AdminRoot struct {
	model.Root
	LastScan *model.ScanResult
}

// AdminLibrary is a library as an admin sees it: Items counts its films
// and series, without those that are gone. Held is the build of it that
// is held for an admin, or nil (D59).
type AdminLibrary struct {
	ID                  int64
	Name, Kind, Profile string
	NewOnHome           bool
	Items               int
	Held                *Held
	Roots               []AdminRoot
}

// AdminLibraries lists the libraries with their folders and each
// folder's last scan, in id order.
func (d *DB) AdminLibraries(ctx context.Context) ([]AdminLibrary, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT l.id, l.name, l.kind, l.profile, l.new_on_home,
		  (SELECT count(*) FROM items i WHERE i.library_id = l.id AND i.type IN ('movie', 'series', 'video') AND i.gone_since IS NULL),
		  l.held,
		  r.id, r.path, r.available, r.last_scan_at, r.last_scan_ms, r.last_scan_added, r.last_scan_changed,
		  r.last_scan_removed, r.last_scan_error
		FROM libraries l LEFT JOIN roots r ON r.library_id = l.id ORDER BY l.id, r.id`)
	if err != nil {
		return nil, fmt.Errorf("db: read libraries: %w", err)
	}
	defer rows.Close()
	out := []AdminLibrary{}
	for rows.Next() {
		var l AdminLibrary
		var rootID, at, ms, added, changed, removed sql.NullInt64
		var path, msg, held sql.NullString
		var available sql.NullBool
		if err := rows.Scan(&l.ID, &l.Name, &l.Kind, &l.Profile, &l.NewOnHome, &l.Items, &held, &rootID, &path, &available, &at, &ms,
			&added, &changed, &removed, &msg); err != nil {
			return nil, fmt.Errorf("db: read libraries: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].ID != l.ID {
			if l.Held, err = parseHeld(held); err != nil {
				return nil, fmt.Errorf("db: library %d: %w", l.ID, err)
			}
			out = append(out, l)
		}
		if !rootID.Valid {
			continue
		}
		r := AdminRoot{Root: model.Root{ID: rootID.Int64, LibraryID: l.ID, Path: path.String, Available: available.Bool}}
		if at.Valid {
			r.LastScan = &model.ScanResult{At: at.Int64, MS: ms.Int64, Added: int(added.Int64), Changed: int(changed.Int64),
				Removed: int(removed.Int64), Error: msg.String}
		}
		last := &out[len(out)-1]
		last.Roots = append(last.Roots, r)
	}
	return out, rows.Err()
}

// ErrKindChange is returned for a change of kind other than a films or a
// shows library becoming mixed (D49).
var ErrKindChange = errors.New("db: only a films or a shows library can change its kind, and only to mixed")

// ErrVideosProfile is a profile other than default for a home-videos
// library, which matches nothing (D49).
var ErrVideosProfile = errors.New("db: a home-videos library has the default profile only")

// LibraryChange is what a change to a library asks for. Nil fields stay
// as they are.
type LibraryChange struct {
	Name, Profile *string
	// Kind is "mixed", for a films or a shows library, or the library's
	// own kind, which changes nothing.
	Kind        *string
	NewOnHome   *bool
	AddRoots    []string // absolute paths
	RemoveRoots []int64
	// MoveRoots gives folders of the library the paths they have now.
	MoveRoots []RootMove
}

// RootMove is a folder of a library, by its id, and the absolute path
// it is at now.
type RootMove struct {
	ID   int64
	Path string
}

// ChangeLibrary renames a library, sets its profile, makes a films or a
// shows library mixed, and adds, removes and moves folders, all in one
// transaction, and returns the library as it is then. A folder that is
// both removed and added is left as it is. A removed folder
// takes what was built from it: its items are deleted, each with a
// tombstone, children before their parents, as a build deletes them
// (docs/03-data-model.md, sections 4 and 5). A moved folder is the same
// folder at another path: only its path is written, and its files, its
// items and what hangs on them stay as they are, for the scan that
// follows to find at the new path. A new kind changes no item: the next
// build reads the library's folders by it.
//
// ErrNotFound: no such library. ErrNameTaken: another library has the
// name. ErrKindChange: a change of kind that is not to mixed, or not from
// films or shows. ErrVideosProfile: the anime profile for a home-videos
// library. ErrNoSuchRoot: a folder to remove or to move is not the
// library's, or one is moved twice, or moved and removed.
// ErrRootCount: the library would have no folder, or too many.
// ErrRootOverlap: a new folder, or a moved one's new path, is, contains
// or lies inside one that a library scans, other than those removed and
// the moved folder itself.
func (d *DB) ChangeLibrary(ctx context.Context, id int64, c LibraryChange, now int64) (model.Library, error) {
	lib, _, err := d.ChangeLibraryFollowing(ctx, id, c, Follow{}, now)
	return lib, err
}

// ChangeLibraryFollowing is ChangeLibrary with the files of the folders
// it removes that were found elsewhere (library.Change): the titles that
// play them follow them there, in the same transaction, before the
// folders go. ErrFollowHeld: a build is held where they would go to. A
// NotLocked names the libraries whose build locks the caller is to hold
// (LockBuild, Follow.Locked) before it asks again.
//
// With any error nothing is changed: the library is read inside the
// transaction, so that nothing that fails after the commit can hide a
// change that was made.
func (d *DB) ChangeLibraryFollowing(ctx context.Context, id int64, c LibraryChange, f Follow, now int64) (model.Library, Followed, error) {
	var followed Followed
	asked := slices.Clone(c.AddRoots)
	for _, m := range c.MoveRoots {
		asked = append(asked, m.Path)
	}
	var to links
	if len(asked) > 0 {
		var err error
		if to, err = d.folderLinks(ctx, asked); err != nil {
			return model.Library{}, followed, err
		}
	}
	var lib model.Library
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		followed = Followed{}
		var name, kind, profile string
		var onHome bool
		err := tx.tx.QueryRowContext(ctx, `SELECT name, kind, profile, new_on_home FROM libraries WHERE id = ?`, id).
			Scan(&name, &kind, &profile, &onHome)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if c.Name != nil && *c.Name != name {
			var taken bool
			if err := tx.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM libraries WHERE name = ? AND id <> ?)`,
				*c.Name, id).Scan(&taken); err != nil {
				return err
			}
			if taken {
				return ErrNameTaken
			}
			name = *c.Name
		}
		if c.Profile != nil {
			profile = *c.Profile
		}
		if c.NewOnHome != nil {
			onHome = *c.NewOnHome
		}
		if c.Kind != nil && *c.Kind != kind {
			if *c.Kind != "mixed" || (kind != "movies" && kind != "shows") {
				return ErrKindChange
			}
			kind = *c.Kind
		}
		if kind == "videos" && profile != "default" {
			return ErrVideosProfile
		}

		own := map[int64]string{}
		rows, err := tx.tx.QueryContext(ctx, `SELECT id, path FROM roots WHERE library_id = ?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var rid int64
			var p string
			if err := rows.Scan(&rid, &p); err != nil {
				rows.Close()
				return err
			}
			own[rid] = p
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		removed := map[int64]bool{}
		for _, rid := range c.RemoveRoots {
			if _, ok := own[rid]; !ok {
				return ErrNoSuchRoot
			}
			removed[rid] = true
		}
		// A folder that is removed and added again in one request is as
		// it was: removing it would delete what everyone has watched of
		// everything in it.
		add := slices.Clone(c.AddRoots)
		for _, rid := range slices.Sorted(maps.Keys(removed)) {
			if i := slices.IndexFunc(add, func(p string) bool { return filepath.Clean(p) == own[rid] }); i >= 0 {
				add = slices.Delete(add, i, i+1)
				delete(removed, rid)
			}
		}
		if left := len(own) - len(removed) + len(add); left < 1 || left > MaxRoots {
			return ErrRootCount
		}
		// The paths that every library scans once this is done, by
		// folder: those removed left out, those moved at their new paths.
		paths := map[int64]string{}
		all, err := tx.tx.QueryContext(ctx, `SELECT id, path FROM roots`)
		if err != nil {
			return err
		}
		for all.Next() {
			var rid int64
			var p string
			if err := all.Scan(&rid, &p); err != nil {
				all.Close()
				return err
			}
			if !removed[rid] {
				paths[rid] = p
			}
		}
		all.Close()
		if err := all.Err(); err != nil {
			return err
		}
		moved := map[int64]string{}
		for _, m := range c.MoveRoots {
			if _, ok := own[m.ID]; !ok || removed[m.ID] {
				return ErrNoSuchRoot
			}
			if _, twice := moved[m.ID]; twice {
				return ErrNoSuchRoot
			}
			p := filepath.Clean(m.Path)
			for rid, other := range paths {
				if rid != m.ID && to.overlap(p, other) {
					return ErrRootOverlap
				}
			}
			moved[m.ID], paths[m.ID] = p, p
		}
		var added []string
		for _, r := range add {
			p := filepath.Clean(r)
			for _, other := range paths {
				if to.overlap(p, other) {
					return ErrRootOverlap
				}
			}
			for _, other := range added {
				if to.overlap(p, other) {
					return ErrRootOverlap
				}
			}
			added = append(added, p)
		}

		if len(removed) > 0 {
			ids := make([]int64, 0, len(removed))
			for rid := range removed {
				ids = append(ids, rid)
			}
			if f.Plan != nil {
				if followed, err = tx.follow(ctx, id, ids, f, now); err != nil {
					return err
				}
			}
			if err := tx.removeRoots(ctx, id, ids, now); err != nil {
				return err
			}
		}
		// A moved folder keeps its row, and so its files and its items:
		// only where it is changes.
		for _, rid := range slices.Sorted(maps.Keys(moved)) {
			if moved[rid] == own[rid] {
				continue
			}
			if _, err := tx.tx.ExecContext(ctx, `UPDATE roots SET path = ? WHERE id = ?`, moved[rid], rid); err != nil {
				return err
			}
		}
		for _, p := range added {
			rid, err := tx.newID(ctx, "last_root_id", "roots")
			if err != nil {
				return err
			}
			if _, err := tx.tx.ExecContext(ctx, `INSERT INTO roots (id, library_id, path) VALUES (?, ?, ?)`, rid, id, p); err != nil {
				return err
			}
		}
		seq, err := tx.Seq(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE libraries SET name = ?, kind = ?, profile = ?, new_on_home = ?, updated_seq = ? WHERE id = ?`,
			name, kind, profile, onHome, seq, id); err != nil {
			return err
		}
		lib, err = library(ctx, tx.tx, id, AllAccess())
		return err
	})
	var locks NotLocked
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrNameTaken), errors.Is(err, ErrKindChange), errors.Is(err, ErrNoSuchRoot),
		errors.Is(err, ErrRootCount), errors.Is(err, ErrRootOverlap), errors.Is(err, ErrFollowHeld), errors.Is(err, ErrFollowAstray),
		errors.As(err, &locks):
		return model.Library{}, Followed{}, err
	case err != nil:
		return model.Library{}, Followed{}, fmt.Errorf("db: change library %d: %w", id, err)
	}
	return lib, followed, nil
}

// removeRoots deletes folders of a library with their files and what was
// built from them, writing a tombstone for each item, episodes first,
// then seasons, then films and series. An admin asked for it, so the
// items are deleted, not marked gone (D59). An item that was gone already
// has its tombstone, and gets no other.
func (t *Tx) removeRoots(ctx context.Context, libraryID int64, rootIDs []int64, now int64) error {
	list, err := json.Marshal(rootIDs)
	if err != nil {
		return err
	}
	rows, err := t.tx.QueryContext(ctx, `
		WITH top(id) AS (SELECT id FROM items WHERE library_id = ?1 AND root_id IN (SELECT value FROM json_each(?2)))
		SELECT i.id, i.gone_since IS NOT NULL, COALESCE(i.collection_id, 0) FROM items i
		WHERE i.id IN (SELECT id FROM top) OR i.series_id IN (SELECT id FROM top)
		ORDER BY CASE i.type WHEN 'episode' THEN 0 WHEN 'season' THEN 1 ELSE 2 END, i.id`, libraryID, string(list))
	if err != nil {
		return err
	}
	type item struct {
		id         int64
		gone       bool
		collection int64
	}
	var all []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.gone, &it.collection); err != nil {
			rows.Close()
			return err
		}
		all = append(all, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, it := range all {
		if !it.gone {
			seq, err := t.Seq(ctx)
			if err != nil {
				return err
			}
			if _, err := t.tx.ExecContext(ctx, `INSERT INTO tombstones (seq, item_id, at) VALUES (?, ?, ?)`, seq, it.id, now); err != nil {
				return err
			}
		}
		if _, err := t.tx.ExecContext(ctx, `DELETE FROM items_fts WHERE rowid = ?`, it.id); err != nil {
			return err
		}
	}
	going := make([]int64, len(all))
	for i, it := range all {
		going[i] = it.id
	}
	if err := t.joinSplits(ctx, `SELECT value FROM json_each(?)`, listOf(slices.Values(going))); err != nil {
		return err
	}
	// The folders' items, files, tracks and images go with them, and a
	// watch state of an item elsewhere that names one of the files is
	// told that it went.
	const files = `SELECT id FROM files WHERE root_id IN (SELECT value FROM json_each(?))`
	// An item that plays a file of another folder as well is left with
	// fewer versions, and the collections of the films that went count
	// fewer films: they and their parents are stamped (section 5 of
	// docs/03-data-model.md).
	removed := map[int64]bool{}
	var counted []int64
	for _, it := range all {
		removed[it.id] = true
		if it.collection != 0 {
			counted = append(counted, it.collection)
		}
	}
	players, err := t.playersOf(ctx, files, string(list))
	if err != nil {
		return err
	}
	if err := t.forgetFiles(ctx, files, string(list)); err != nil {
		return err
	}
	if _, err = t.tx.ExecContext(ctx, `DELETE FROM roots WHERE library_id = ? AND id IN (SELECT value FROM json_each(?))`,
		libraryID, string(list)); err != nil {
		return err
	}
	stamp := counted
	for _, id := range players {
		if !removed[id] {
			stamp = append(stamp, id)
		}
	}
	slices.Sort(stamp)
	if err := t.stampWithParents(ctx, slices.Compact(stamp)); err != nil {
		return err
	}
	// And so does what a build held of them.
	return t.unholdRoots(ctx, libraryID, rootIDs)
}

// DeleteLibrary removes a library with its folders, files, items, watch
// state and queued work, and returns the ids its folders had. It writes
// no tombstones: /changes stops listing the library, and a client drops
// it with its items (docs/03-data-model.md, section 5). It takes a
// sequence value, so that ETags move. ErrNotFound: no such library.
func (d *DB) DeleteLibrary(ctx context.Context, id int64) ([]int64, error) {
	var roots []int64
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		rows, err := tx.tx.QueryContext(ctx, `SELECT id FROM roots WHERE library_id = ? ORDER BY id`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r int64
			if err := rows.Scan(&r); err != nil {
				rows.Close()
				return err
			}
			roots = append(roots, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM items_fts WHERE rowid IN (SELECT id FROM items WHERE library_id = ?)`, id); err != nil {
			return err
		}
		if err := tx.joinSplits(ctx, `SELECT id FROM items WHERE library_id = ?`, id); err != nil {
			return err
		}
		// A watch state of an item of another library that names one of
		// its files is told that the file went, and such an item has one
		// version fewer.
		const files = `SELECT f.id FROM files f JOIN roots r ON r.id = f.root_id WHERE r.library_id = ?`
		players, err := tx.playersOf(ctx, files, id)
		if err != nil {
			return err
		}
		if err := tx.forgetFiles(ctx, files, id); err != nil {
			return err
		}
		res, err := tx.tx.ExecContext(ctx, `DELETE FROM libraries WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.Seq(ctx); err != nil {
			return err
		}
		return tx.stampWithParents(ctx, players)
	})
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("db: remove library %d: %w", id, err)
	}
	return roots, nil
}
