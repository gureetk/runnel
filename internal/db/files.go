// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/gureetk/runnel/internal/model"
)

// KnownFile is a file the database holds for a root, as a scan compares it
// with the disk (docs/03-data-model.md, section 6, the scanner's
// comparison set).
type KnownFile struct {
	ID           int64
	RelPath      string
	Kind         string
	Size         int64
	MtimeNS      int64
	MissingSince int64 // 0 while the file is there
	Fingerprint  string
}

// KnownFiles is the comparison set of one root, by relative path.
func (d *DB) KnownFiles(ctx context.Context, rootID int64) (map[string]KnownFile, error) {
	rows, err := d.r.QueryContext(ctx,
		`SELECT id, rel_path, kind, size, mtime_ns, missing_since, fingerprint FROM files WHERE root_id = ?`, rootID)
	if err != nil {
		return nil, fmt.Errorf("db: read files: %w", err)
	}
	defer rows.Close()
	known := map[string]KnownFile{}
	for rows.Next() {
		var f KnownFile
		var missing sql.NullInt64
		var fp sql.NullString
		if err := rows.Scan(&f.ID, &f.RelPath, &f.Kind, &f.Size, &f.MtimeNS, &missing, &fp); err != nil {
			return nil, fmt.Errorf("db: read files: %w", err)
		}
		f.MissingSince, f.Fingerprint = missing.Int64, fp.String
		known[f.RelPath] = f
	}
	return known, rows.Err()
}

// FileElsewhere is a file of another root than the one a scan walks,
// which a new path of the scan may be (docs/06-library-and-metadata.md,
// section 2.1, step 4).
type FileElsewhere struct {
	ID           int64
	RootID       int64
	RootPath     string
	LibraryID    int64
	Available    bool // its root, as its last scan found it
	SameLibrary  bool // its root is one of the scanned root's library
	RelPath      string
	Size         int64
	Fingerprint  string
	MissingSince int64 // 0 while the file is there, as its root's last scan found it
}

// FilesElsewhere lists the files of every other root than rootID that
// have a fingerprint and one of the given sizes: those of the root's own
// library first, then by id. A scan asks it only for the sizes of the
// paths it found new, so it reads few rows, and none on a scan that
// found nothing new.
func (d *DB) FilesElsewhere(ctx context.Context, rootID int64, sizes []int64) ([]FileElsewhere, error) {
	if len(sizes) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(sizes)
	if err != nil {
		return nil, err
	}
	rows, err := d.r.QueryContext(ctx,
		`SELECT f.id, f.root_id, r.path, r.library_id, r.available, r.library_id = (SELECT library_id FROM roots WHERE id = ?1),
		        f.rel_path, f.size, f.fingerprint, COALESCE(f.missing_since, 0)
		 FROM files f JOIN roots r ON r.id = f.root_id
		 WHERE f.root_id <> ?1 AND f.fingerprint IS NOT NULL AND f.size IN (SELECT value FROM json_each(?2))
		 ORDER BY 6 DESC, f.id`, rootID, string(list))
	if err != nil {
		return nil, fmt.Errorf("db: read files of other folders: %w", err)
	}
	defer rows.Close()
	var out []FileElsewhere
	for rows.Next() {
		var f FileElsewhere
		if err := rows.Scan(&f.ID, &f.RootID, &f.RootPath, &f.LibraryID, &f.Available, &f.SameLibrary, &f.RelPath, &f.Size, &f.Fingerprint,
			&f.MissingSince); err != nil {
			return nil, fmt.Errorf("db: read files of other folders: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SeenFile is a file as one walk found it.
type SeenFile struct {
	ID      int64 // for a known file; 0 for a new one
	RelPath string
	Kind    string // "video" or "extra"
	Size    int64
	MtimeNS int64
}

// ScanChanges is what one walk of a root found that differs from the
// database.
type ScanChanges struct {
	New     []SeenFile // paths the database did not know
	Changed []SeenFile // size or time changed: probed again
	// Moved are files found at a new path, by their fingerprint: missing
	// or unseen files of the root, and files of other roots, of the
	// library first and then of any other, that are missing or not on
	// disk any more. Each keeps its row, which takes the root and the path.
	Moved   []SeenFile
	Back    []SeenFile // files marked missing that are there again, unchanged
	Missing []int64    // files that were there and are not any more
	Result  model.ScanResult
}

// ApplyScan writes one walk of a root in a single transaction, records its
// result on the root, marks the root available, and removes files that
// have been missing since before purgeBefore (docs/03-data-model.md,
// section 4). A new file was first seen now, except on the first scan that
// finds files in a folder of a library: what lay there already was added when
// it was last changed (D114; firstScan, firstSeen).
func (d *DB) ApplyScan(ctx context.Context, rootID int64, c ScanChanges, now, purgeBefore int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		first, err := tx.firstScan(ctx, rootID)
		if err != nil {
			return err
		}
		ins, err := tx.tx.PrepareContext(ctx,
			`INSERT INTO files (id, root_id, rel_path, kind, size, mtime_ns, first_seen_at) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer ins.Close()
		for _, f := range c.New {
			// Never a removed file's id: a card or a player's address
			// may still hold it.
			id, err := tx.newID(ctx, "last_file_id", "files")
			if err != nil {
				return err
			}
			if _, err := ins.ExecContext(ctx, id, rootID, f.RelPath, f.Kind, f.Size, f.MtimeNS, firstSeen(first, f.MtimeNS, now)); err != nil {
				return fmt.Errorf("new file %q: %w", f.RelPath, err)
			}
		}

		var touched []int64
		for _, f := range c.Changed {
			if _, err := tx.tx.ExecContext(ctx,
				`UPDATE files SET kind = ?, size = ?, mtime_ns = ?, fingerprint = NULL, probe_version = 0, missing_since = NULL WHERE id = ?`,
				f.Kind, f.Size, f.MtimeNS, f.ID); err != nil {
				return err
			}
			// A probe that failed was of the file as it was: the changed
			// file is probed afresh.
			if _, err := tx.tx.ExecContext(ctx, `DELETE FROM tasks WHERE kind = 'probe' AND key = ? AND state = 'failed'`, FileKey(f.ID)); err != nil {
				return err
			}
			touched = append(touched, f.ID)
		}
		for _, f := range c.Moved {
			// A file that moved from another root is this root's now.
			if _, err := tx.tx.ExecContext(ctx,
				`UPDATE files SET root_id = ?, rel_path = ?, kind = ?, size = ?, mtime_ns = ?, missing_since = NULL WHERE id = ?`,
				rootID, f.RelPath, f.Kind, f.Size, f.MtimeNS, f.ID); err != nil {
				return fmt.Errorf("moved file %q: %w", f.RelPath, err)
			}
			touched = append(touched, f.ID)
		}
		for _, f := range c.Back {
			if _, err := tx.tx.ExecContext(ctx, `UPDATE files SET missing_since = NULL WHERE id = ?`, f.ID); err != nil {
				return err
			}
			touched = append(touched, f.ID)
		}
		for _, id := range c.Missing {
			if _, err := tx.tx.ExecContext(ctx,
				`UPDATE files SET missing_since = ? WHERE id = ? AND missing_since IS NULL`, now, id); err != nil {
				return err
			}
			touched = append(touched, id)
		}
		// A file that goes missing or comes back changes whether its items
		// are there, and so does it for the season, the series and the
		// collection that count them.
		if err := bumpItemsAndParentsOfFiles(ctx, tx, touched); err != nil {
			return err
		}

		// After the grace period a missing file goes. Items left with no
		// file are removed when items are built. The watch state saved
		// from it no longer names it, and an item that keeps another
		// version is stamped, since its versions are fewer.
		const purged = `SELECT id FROM files WHERE root_id = ? AND missing_since IS NOT NULL AND missing_since < ?`
		if err := tx.stampPlayersOf(ctx, purged, false, rootID, purgeBefore); err != nil {
			return err
		}
		if err := tx.forgetFiles(ctx, purged, rootID, purgeBefore); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx,
			`DELETE FROM files WHERE root_id = ? AND missing_since IS NOT NULL AND missing_since < ?`, rootID, purgeBefore); err != nil {
			return err
		}
		return recordScan(ctx, tx, rootID, true, c.Result)
	})
	if err != nil {
		return fmt.Errorf("db: apply scan of root %d: %w", rootID, err)
	}
	return nil
}

// firstScan reports whether a root has never held a file, which is what makes
// a scan of it its first (D114). That a scan completed says too little: a disk
// that is not mounted yet leaves an empty folder in its place, which is
// scanned like any other. A folder that is really empty looks the same, and so
// does one whose every file moved away or was given up as gone.
func (t *Tx) firstScan(ctx context.Context, rootID int64) (bool, error) {
	var first bool
	err := t.tx.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM files WHERE root_id = ?)`, rootID).Scan(&first)
	return first, err
}

// firstSeen is the first_seen_at of a new file. On a folder's first scan
// it is when the file was last changed. A time that is not after the
// start of 1970 is no time, and one in the future is wrong: both are now.
func firstSeen(firstScan bool, mtimeNS, now int64) int64 {
	if at := mtimeNS / 1_000_000; firstScan && at > 0 && at < now {
		return at
	}
	return now
}

// RootUnavailable records a scan that found the root away: it cannot be
// listed, or lists empty while it held files. Nothing under it is marked
// missing.
func (d *DB) RootUnavailable(ctx context.Context, rootID int64, result model.ScanResult) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		return recordScan(ctx, tx, rootID, false, result)
	})
	if err != nil {
		return fmt.Errorf("db: record unavailable root %d: %w", rootID, err)
	}
	return nil
}

// recordScan writes a scan's result on its root. A root that goes away or
// comes back bumps its library's sequence, and nothing else
// (docs/03-data-model.md, section 4).
func recordScan(ctx context.Context, tx *Tx, rootID int64, available bool, r model.ScanResult) error {
	var was bool
	var libraryID int64
	if err := tx.tx.QueryRowContext(ctx, `SELECT available, library_id FROM roots WHERE id = ?`, rootID).Scan(&was, &libraryID); err != nil {
		return err
	}
	if was != available {
		seq, err := tx.Seq(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE libraries SET updated_seq = ? WHERE id = ?`, seq, libraryID); err != nil {
			return err
		}
	}
	_, err := tx.tx.ExecContext(ctx,
		`UPDATE roots SET available = ?, last_scan_at = ?, last_scan_ms = ?, last_scan_added = ?,
		   last_scan_changed = ?, last_scan_removed = ?, last_scan_error = ? WHERE id = ?`,
		available, r.At, r.MS, r.Added, r.Changed, r.Removed, nullString(r.Error), rootID)
	return err
}

// bumpItemsOfFiles stamps every item that plays one of the files with this
// transaction's sequence values: a file change is a change to its items.
func bumpItemsOfFiles(ctx context.Context, tx *Tx, fileIDs []int64) error {
	return bumpFiles(ctx, tx, fileIDs, false)
}

// bumpItemsAndParentsOfFiles is bumpItemsOfFiles for files that went
// missing, came back or moved, which also stamps the season, the series
// and the collection of the items that play them: whether they are
// available follows the files of their items (docs/04-api.md, section
// 2.1).
func bumpItemsAndParentsOfFiles(ctx context.Context, tx *Tx, fileIDs []int64) error {
	return bumpFiles(ctx, tx, fileIDs, true)
}

func bumpFiles(ctx context.Context, tx *Tx, fileIDs []int64, parents bool) error {
	if len(fileIDs) == 0 {
		return nil
	}
	ids, err := json.Marshal(fileIDs)
	if err != nil {
		return err
	}
	rows, err := tx.tx.QueryContext(ctx,
		`SELECT DISTINCT item_id FROM item_files WHERE file_id IN (SELECT value FROM json_each(?)) ORDER BY item_id`, string(ids))
	if err != nil {
		return err
	}
	var items []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		items = append(items, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if parents {
		return tx.stampWithParents(ctx, items)
	}
	return tx.stampItems(ctx, items)
}

// stampPlayersOf stamps the items that play the files that a query selects,
// the ids of the files being its one column, and with parents also the
// season, the series and the collection that count them. It is called
// before the files go, since the items stop playing them with them.
func (t *Tx) stampPlayersOf(ctx context.Context, files string, parents bool, args ...any) error {
	items, err := t.playersOf(ctx, files, args...)
	if err != nil {
		return err
	}
	if parents {
		return t.stampWithParents(ctx, items)
	}
	return t.stampItems(ctx, items)
}

// playersOf lists the ids of the items that play the files that a query
// selects, in order.
func (t *Tx) playersOf(ctx context.Context, files string, args ...any) ([]int64, error) {
	rows, err := t.tx.QueryContext(ctx,
		`SELECT DISTINCT l.item_id FROM item_files l WHERE l.file_id IN (`+files+`) ORDER BY l.item_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		items = append(items, id)
	}
	return items, rows.Err()
}

// stampWithParents stamps items and the items that count them: the season
// and the series of an episode or a season, and the collection of a film.
// A parent comes before its children. An item that is gone is on no page,
// and is not stamped as a parent.
func (t *Tx) stampWithParents(ctx context.Context, items []int64) error {
	if len(items) == 0 {
		return nil
	}
	list, err := json.Marshal(items)
	if err != nil {
		return err
	}
	rows, err := t.tx.QueryContext(ctx, `
		SELECT i.id FROM items i
		WHERE i.id IN (SELECT value FROM json_each(?1))
		   OR (i.gone_since IS NULL AND i.id IN (SELECT a.id FROM items c JOIN items a ON a.id IN (c.parent_id, c.series_id, c.collection_id)
		                                         WHERE c.id IN (SELECT value FROM json_each(?1))))
		ORDER BY CASE i.type WHEN 'collection' THEN 0 WHEN 'series' THEN 1 WHEN 'season' THEN 2 ELSE 3 END, i.id`, string(list))
	if err != nil {
		return err
	}
	var all []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		all = append(all, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return t.stampItems(ctx, all)
}

// ProbeTargetOf is the file a probe task names, as the database has it
// now, or ErrNotFound when there is nothing to probe: the file is gone,
// missing, on a root that is away, an extra, or probed with this version
// already. Its path is checked as RawFileOf's is, and ErrOutsideRoot says
// that it failed the check.
func (d *DB) ProbeTargetOf(ctx context.Context, fileID int64, version int) (ProbeTarget, error) {
	var t ProbeTarget
	var root, rel string
	err := d.r.QueryRowContext(ctx,
		`SELECT f.id, r.path, f.rel_path, f.size, f.mtime_ns
		 FROM files f JOIN roots r ON r.id = f.root_id
		 WHERE f.id = ? AND f.probe_version < ? AND f.missing_since IS NULL AND f.kind = 'video' AND r.available = 1`,
		fileID, version).Scan(&t.FileID, &root, &rel, &t.Size, &t.MtimeNS)
	if errors.Is(err, sql.ErrNoRows) {
		return ProbeTarget{}, ErrNotFound
	}
	if err != nil {
		return ProbeTarget{}, fmt.Errorf("db: file to probe: %w", err)
	}
	if t.Path, err = d.under(root, rel); err != nil {
		return ProbeTarget{}, err
	}
	return t, nil
}

// Unprobed lists the ids of the video files that are there and whose
// probe is missing or older than version.
func (d *DB) Unprobed(ctx context.Context, version int) ([]int64, error) {
	rows, err := d.r.QueryContext(ctx,
		`SELECT f.id FROM files f JOIN roots r ON r.id = f.root_id
		 WHERE f.probe_version < ? AND f.missing_since IS NULL AND f.kind = 'video' AND r.available = 1 ORDER BY f.id`, version)
	if err != nil {
		return nil, fmt.Errorf("db: files to probe: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// UnreadableFile is a file ffprobe could not read.
type UnreadableFile struct {
	ID      int64
	RelPath string
	Error   string
}

// UnreadableFiles lists the files of a library whose probe failed.
func (d *DB) UnreadableFiles(ctx context.Context, libraryID int64) ([]UnreadableFile, error) {
	rows, err := d.r.QueryContext(ctx,
		`SELECT f.id, f.rel_path, f.probe_error FROM files f JOIN roots r ON r.id = f.root_id
		 WHERE r.library_id = ? AND f.probe_error IS NOT NULL ORDER BY f.id`, libraryID)
	if err != nil {
		return nil, fmt.Errorf("db: read unreadable files: %w", err)
	}
	defer rows.Close()
	var out []UnreadableFile
	for rows.Next() {
		var u UnreadableFile
		if err := rows.Scan(&u.ID, &u.RelPath, &u.Error); err != nil {
			return nil, fmt.Errorf("db: read unreadable files: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
