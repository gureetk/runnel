// SPDX-License-Identifier: GPL-3.0-or-later

package db

// Which title a film or a series is, when that changes: what a provider
// gave the old one goes, the item waits for a build to title it from its
// names, and what was being fetched for the old one is not written (D86).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// Title is the title that something was fetched for: the film, the series
// or the collection, or a season or an episode of the series, and the id
// that it had then, such as tmdb's.
type Title struct {
	Item         int64
	Provider, ID string
}

// ErrMatchChanged is a write of what was fetched for a title that the item
// is not any more, or that waits for a build: nothing is written.
var ErrMatchChanged = errors.New("db: the item's match changed while it was fetched for")

// stillOf returns ErrMatchChanged unless the film, series or collection of
// each title still has that id and waits for no build.
func (t *Tx) stillOf(ctx context.Context, of []Title) error {
	for _, o := range of {
		var still bool
		err := t.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM items i
			JOIN external_ids e ON e.item_id = i.id AND e.provider = ?2 AND e.value = ?3
			WHERE i.id = (SELECT COALESCE(series_id, id) FROM items WHERE id = ?1) AND i.awaits_build IS NULL)`,
			o.Item, o.Provider, o.ID).Scan(&still)
		if err != nil {
			return err
		}
		if !still {
			return ErrMatchChanged
		}
	}
	return nil
}

// forgetTitle drops what a provider gave a film or a series, and its
// seasons and episodes, with the images not yet downloaded: the title it
// was is not the one it is.
func forgetTitle(ctx context.Context, tx *Tx, id int64) error {
	if err := dropProvided(ctx, tx, id); err != nil {
		return err
	}
	// What the provider does not list of it, and what an admin left so,
	// was said of the old title.
	if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET listed = NULL WHERE series_id = ? AND listed IS NOT NULL`, id); err != nil {
		return err
	}
	return forgetImages(ctx, tx, id)
}

// forgetImages takes the queued downloads of a provider's images of an
// item, and of its seasons and episodes, off the queue. One that runs is
// left to finish, and writes nothing (Title).
func forgetImages(ctx context.Context, tx *Tx, id int64) error {
	_, err := tx.tx.ExecContext(ctx, `DELETE FROM tasks WHERE kind = 'image' AND state <> 'running' AND key IN (
		SELECT 'tmdb:' || i.id || ':' || k.value FROM items i, json_each('["poster","backdrop","logo","thumb"]') k
		WHERE i.id = ?1 OR i.series_id = ?1 OR i.parent_id = ?1)`, id)
	return err
}

// retitle forgets what was fetched for a film or a series that the build is
// about to make another title: the match kept for its folder, or the ids
// that its names carry, name another one than it was fetched for. It is
// done before the item is written, so that it takes its title from its
// names, and its seasons and episodes theirs, not the old title's.
func (b *builder) retitle(e *existing, root int64, key string, names map[string]string) error {
	if e == nil || (e.typ != "movie" && e.typ != "series") {
		return nil
	}
	other, err := b.otherTitle(e, root, key, names)
	if err != nil || !other {
		return err
	}
	if err := forgetTitle(b.ctx, b.tx, e.id); err != nil {
		return err
	}
	e.refreshed = false
	for _, o := range b.items {
		if o.seriesID == e.id {
			o.refreshed = false
		}
	}
	return nil
}

// otherTitle reports whether override or nameIDs, which write an item's ids
// after it, will make it another title than it is.
func (b *builder) otherTitle(e *existing, root int64, key string, names map[string]string) (bool, error) {
	if err := b.readOverrides(); err != nil {
		return false, err
	}
	o, kept := b.overrides[strconv.FormatInt(root, 10)+"|"+key]
	if !kept && e.key != "" {
		// A folder that was renamed: its match goes with the item.
		o, kept = b.overrides[strconv.FormatInt(e.rootID, 10)+"|"+e.key]
	}
	if !kept && len(names) == 0 {
		return false, nil
	}
	rows, err := b.tx.tx.QueryContext(b.ctx, `SELECT i.match_state, x.provider, x.value FROM items i
		LEFT JOIN external_ids x ON x.item_id = i.id AND x.provider IN `+providerIDs+`
		WHERE i.id = ?`, e.id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	state, have := "", map[string]string{}
	for rows.Next() {
		var provider, value sql.NullString
		if err := rows.Scan(&state, &provider, &value); err != nil {
			return false, err
		}
		if provider.Valid {
			have[provider.String] = value.String
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	switch {
	case kept && o.Provider == "none":
		return state != "ignored", nil
	case kept:
		return len(have) > 0 && have[o.Provider] != o.Value, nil
	case state == "manual" || state == "ignored":
		return false, nil
	}
	for p, v := range names {
		if h, ok := have[p]; ok && h != v {
			return true, nil
		}
	}
	return false, nil
}

// forgetEpisode drops what was fetched for an episode that now has another
// number, with its picture: the provider said it of another episode.
func forgetEpisode(ctx context.Context, tx *Tx, id int64) error {
	if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET overview = NULL, release_date = NULL, runtime_ms = NULL, rating = NULL, refreshed_at = NULL WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := forgetStill(ctx, tx, id)
	return err
}

// forgetStill drops the provider's picture of an episode, and the download
// of one that waits. It reports whether there was one.
func forgetStill(ctx context.Context, tx *Tx, id int64) (bool, error) {
	r, err := tx.tx.ExecContext(ctx, `DELETE FROM images WHERE item_id = ? AND source NOT IN ('local', 'frame')`, id)
	if err != nil {
		return false, err
	}
	if _, err := tx.tx.ExecContext(ctx, `DELETE FROM tasks WHERE kind = 'image' AND state <> 'running' AND key = 'tmdb:' || ? || ':thumb'`, id); err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// ItemFolder is the root and the folder, or lone file, that a film or a
// series is made from: 0 and "" for an item that has none.
func (d *DB) ItemFolder(ctx context.Context, id int64) (root int64, key string, err error) {
	var r sql.NullInt64
	var k sql.NullString
	err = d.r.QueryRowContext(ctx, `SELECT root_id, path_key FROM items WHERE id = ? AND gone_since IS NULL`, id).Scan(&r, &k)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("db: read an item's folder: %w", err)
	}
	return r.Int64, k.String, nil
}

// settle lets the films and series that a build has read be searched for
// and fetched again after a change of their match: the build titled them
// from their names, and a search or a fetch that runs now sees them as
// they are. Each gets its search or its fetch, which asks the provider
// again, also where one of the old title is queued or running. It returns
// how many items it let go.
func (t *Tx) settle(ctx context.Context, ids []int64, now int64) (int, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return 0, err
	}
	rows, err := t.tx.QueryContext(ctx, `UPDATE items SET awaits_build = NULL
		WHERE awaits_build IS NOT NULL AND id IN (SELECT value FROM json_each(?))
		RETURNING id, library_id, match_state`, string(list))
	if err != nil {
		return 0, err
	}
	type due struct {
		kind        string
		id, library int64
	}
	var work []due
	n := 0
	for rows.Next() {
		var d due
		var state string
		if err := rows.Scan(&d.id, &d.library, &state); err != nil {
			rows.Close()
			return 0, err
		}
		n++
		switch state {
		case "matched", "manual":
			d.kind = "fetch"
		case "unmatched", "review":
			d.kind = "match"
		default:
			continue
		}
		work = append(work, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, d := range work {
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO tasks (kind, key, library_id, payload, created_at)
			VALUES (?, ?, ?, '{"force":true}', ?)
			ON CONFLICT (kind, key) DO UPDATE SET state = 'queued', attempts = 0, run_after = 0, error = NULL,
			  payload = excluded.payload, library_id = excluded.library_id`,
			d.kind, ItemKey(d.id), d.library, now); err != nil {
			return 0, err
		}
	}
	return n, nil
}
