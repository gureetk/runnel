// SPDX-License-Identifier: GPL-3.0-or-later

package db

// The titles as they are sorted and searched: folded (package fold; D119).
// items.title and original_title hold them as they are shown.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gureetk/runnel/internal/fold"
)

// reindex writes an item's row of the search table again, and its other
// names, folded as a search folds what is typed (docs/03-data-model.md,
// section 4, Search index).
func reindex(ctx context.Context, tx *Tx, id int64, title, original string, aliases []string) error {
	if _, err := tx.tx.ExecContext(ctx, `DELETE FROM items_fts WHERE rowid = ?`, id); err != nil {
		return err
	}
	if _, err := tx.tx.ExecContext(ctx, `INSERT INTO items_fts (rowid, title, original_title, aliases) VALUES (?, ?, ?, ?)`,
		id, fold.Text(title), nullString(fold.Text(original)), nullString(fold.Text(strings.Join(aliases, "\n")))); err != nil {
		return err
	}
	// Each name also as it sorts, without a leading article, as an item's
	// own title is found both ways.
	if _, err := tx.tx.ExecContext(ctx, `DELETE FROM item_names WHERE item_id = ?`, id); err != nil {
		return err
	}
	for _, name := range append([]string{original}, aliases...) {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT OR IGNORE INTO item_names (item_id, name) VALUES (?1, ?2), (?1, ?3)`,
			id, fold.Text(name), fold.SortTitle(name)); err != nil {
			return err
		}
	}
	return nil
}

// foldBatch is how many items FoldTitles reads at a time.
const foldBatch = 500

// Folded is what FoldTitles did.
type Folded struct {
	Items    int // read
	Resorted int // given another sort_title, and stamped
}

// FoldTitles folds what the database keeps folded, once for each version of
// the folding (fold.Version): every item's sort_title, its row of the
// search table and its other names, and the anime files' titles. An item
// whose sort_title changes is stamped, since its card did, so that a
// client's copy takes it with its next /changes; the others are not. It is
// one transaction: a start that stops in between does all of it again.
//
// aliases gives a series' alternative titles by its TMDB id, from the
// provider's answer in the cache: nothing else here holds them. Where
// there is no answer any more the series is fetched again when a fetch may
// ask (due), which stale, as for due, decides.
func (d *DB) FoldTitles(ctx context.Context, aliases func(ctx context.Context, tmdbID string) ([]string, bool, error), stale int64) (Folded, error) {
	var f Folded
	version := strconv.Itoa(fold.Version)
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		f = Folded{}
		var have string
		err := tx.tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'titles_folded'`).Scan(&have)
		if err != nil && !errors.Is(err, sql.ErrNoRows) || have == version {
			return err
		}
		var after int64
		for {
			items, err := foldRows(ctx, tx, after)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				break
			}
			after = items[len(items)-1].id
			f.Items += len(items)
			var stamp, again []int64
			for _, it := range items {
				if sort := fold.SortTitle(it.title); sort != it.sort {
					if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET sort_title = ? WHERE id = ?`, sort, it.id); err != nil {
						return err
					}
					stamp = append(stamp, it.id)
				}
				if it.typ == "season" {
					continue
				}
				var other []string
				if it.typ == "series" && it.refreshed && it.tmdb != "" {
					names, found, err := aliases(ctx, it.tmdb)
					if err != nil {
						return err
					}
					if other = names; !found {
						again = append(again, it.id)
					}
				}
				// A row that was never folded, holds no other name and has
				// no letter that is folded is right as it is. One that an
				// earlier folding wrote is not known to be.
				if have == "" && it.original == "" && len(other) == 0 && fold.Text(it.title) == strings.ToLower(it.title) {
					continue
				}
				if err := reindex(ctx, tx, it.id, it.title, it.original, other); err != nil {
					return err
				}
			}
			f.Resorted += len(stamp)
			if err := tx.stampItems(ctx, stamp); err != nil {
				return err
			}
			if err := tx.due(ctx, again, stale); err != nil {
				return err
			}
		}
		if err := foldAnimeTitles(ctx, tx); err != nil {
			return err
		}
		_, err = tx.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('titles_folded', ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, version)
		return err
	})
	if err != nil {
		return Folded{}, fmt.Errorf("db: fold the titles: %w", err)
	}
	return f, nil
}

type foldRow struct {
	id                               int64
	typ, title, sort, original, tmdb string
	refreshed                        bool
}

func foldRows(ctx context.Context, tx *Tx, after int64) ([]foldRow, error) {
	rows, err := tx.tx.QueryContext(ctx, `SELECT i.id, i.type, i.title, i.sort_title, COALESCE(i.original_title, ''), i.refreshed_at IS NOT NULL,
		COALESCE((SELECT x.value FROM external_ids x WHERE x.item_id = i.id AND x.provider = 'tmdb'), '')
		FROM items i WHERE i.id > ? ORDER BY i.id LIMIT ?`, after, foldBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []foldRow
	for rows.Next() {
		var r foldRow
		if err := rows.Scan(&r.id, &r.typ, &r.title, &r.sort, &r.original, &r.refreshed, &r.tmdb); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// foldAnimeTitles folds the titles of the anime files that an earlier
// folding left a letter of. They are normalised already, so only those
// with a letter outside ASCII can change, and a title that becomes
// another of the same anime is left: that one is found.
func foldAnimeTitles(ctx context.Context, tx *Tx) error {
	type row struct {
		gen, anidb int
		title      string
	}
	var changed []row
	rows, err := tx.tx.QueryContext(ctx, `SELECT generation, title, anidb_id FROM anime_titles WHERE title GLOB '*[^ -~]*'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.gen, &r.title, &r.anidb); err != nil {
			return err
		}
		if fold.Text(r.title) != r.title {
			changed = append(changed, r)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range changed {
		if _, err := tx.tx.ExecContext(ctx, `UPDATE OR IGNORE anime_titles SET title = ? WHERE generation = ? AND title = ? AND anidb_id = ?`,
			fold.Text(r.title), r.gen, r.title, r.anidb); err != nil {
			return err
		}
	}
	return nil
}

// due makes films, series and collections due for a fetch, as one is whose
// age has passed: refreshed no later than stale. It takes nothing away from
// them meanwhile, and D53's drop comes no later than it would have.
func (t *Tx) due(ctx context.Context, ids []int64, stale int64) error {
	for _, id := range ids {
		if _, err := t.tx.ExecContext(ctx, `UPDATE items SET refreshed_at = min(refreshed_at, ?) WHERE id = ?`, stale, id); err != nil {
			return err
		}
	}
	return nil
}
