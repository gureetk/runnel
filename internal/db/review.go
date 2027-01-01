// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
)

// ReviewItem is one item on the review list (docs/04-api.md, section 8.4):
// a film or a series without a match, and an episode without a number
// (D51).
type ReviewItem struct {
	ID, LibraryID int64
	Library       string
	Type          string
	Title         string
	SortTitle     string
	Year          int
	Path          string // the folder, or the file, below the library's folder joined to it
	State         string // unmatched or review
	Confidence    float64
	Note          string // match_note, JSON, or ""
	SeriesID      int64  // an episode's
	SeriesTitle   string
	Season        int
	// Stray is a film or a series whose folder, in a grouping folder,
	// fits none of its rules, and is read as a title of its own (D59).
	Stray bool
	// Unlisted are the episodes of a matched series that the provider does
	// not list and that no admin has left so, of which Running are in a
	// running count; Left are those an admin has left.
	Unlisted, Running, Left int
	// Matched is true for one that is matched, and is on the list for
	// something else.
	Matched bool
	// SameID is another series of the library that shares a provider's id
	// with this one, 0 for none (sameSeries), with its title and its
	// folder (D121).
	SameID              int64
	SameTitle, SamePath string
}

// unlisted is true for an episode x of the series i that the provider does
// not list: a numbered one outside the specials. And listed says whether
// an admin has left it so.
const unlisted = `x.series_id = i.id AND x.type = 'episode' AND x.season_number >= 1 AND x.episode_number IS NOT NULL AND x.gone_since IS NULL AND x.listed`

// sameSeries is the id of another series of the library of the series i
// that shares a provider's id with it, the first made of several, or NULL.
// In a library with the anime profile one that has an AniDB id is an entry
// of the anime files, and the same only as another of that entry: TMDB has
// one series for several (docs/06-library-and-metadata.md, section 6.5),
// and a match by hand takes the AniDB id off one of them, which says
// nothing of the others. One that an admin has matched by hand is as they
// said, whatever another shares with it.
const sameSeries = `(SELECT min(o.id) FROM external_ids mine
	JOIN external_ids its ON its.provider = mine.provider AND its.value = mine.value AND its.item_id <> mine.item_id
	JOIN items o ON o.id = its.item_id AND o.type = 'series' AND o.library_id = i.library_id AND o.gone_since IS NULL
	WHERE mine.item_id = i.id AND i.type = 'series' AND i.match_state IN ('matched', 'review')
	  AND mine.provider IN ('tmdb', 'imdb', 'tvdb', 'anidb', 'anilist', 'mal')
	  AND (mine.provider = 'anidb' OR NOT EXISTS (SELECT 1 FROM libraries al JOIN external_ids e ON e.item_id = i.id AND e.provider = 'anidb'
	        WHERE al.id = i.library_id AND al.profile = 'anime')))`

// onReview is true for what is on the review list as unmatched (?1 set)
// or as review (?2 set): a film or a series by its match_state, a matched
// one whose folder fits no rule of its grouping folder (D59) until an
// admin has matched it or left it unmatched, a matched series that is the
// same as another of its library (sameSeries) until then too, a matched
// series with an episode that the provider does not list, until an admin
// leaves it so (06 §6.8), and an episode with neither a number nor a
// decimal (D122) that is not left as it is, as review. An item that is gone is not on the list (D59).
const onReview = `(i.gone_since IS NULL AND ((i.type IN ('movie', 'series') AND ((?1 AND i.match_state = 'unmatched') OR (?2 AND i.match_state = 'review')))
	OR (?2 AND i.type IN ('movie', 'series') AND i.match_state = 'matched' AND i.stray = 1)
	OR (?2 AND i.type = 'series' AND i.match_state IN ('matched', 'manual') AND (EXISTS (SELECT 1 FROM items x WHERE ` + unlisted + ` = 0)
	  OR (json_extract(i.match_note, '$.reason') = 'unmapped' AND NOT EXISTS (SELECT 1 FROM items x WHERE ` + unlisted + ` = -1))))
	OR (?2 AND i.type = 'series' AND i.match_state = 'matched' AND ` + sameSeries + ` IS NOT NULL)
	OR (?2 AND i.type = 'episode' AND i.episode_number IS NULL AND i.episode_order IS NULL AND i.match_state <> 'ignored')))`

// ReviewAfter is where a page of the review list starts: after the item
// of this library, sort title and id.
type ReviewAfter struct {
	Library int64
	Sort    string
	ID      int64
}

// Review lists the review list by library, then sort title, then id: the
// unmatched with unmatched, those on review with review, up to limit after
// after (nil for the first page). It returns one more than limit when there
// are more.
func (d *DB) Review(ctx context.Context, unmatched, review bool, after *ReviewAfter, limit int) ([]ReviewItem, error) {
	args := []any{unmatched, review}
	cond := ""
	if after != nil {
		cond = ` AND (i.library_id, i.sort_title, i.id) > (?3, ?4, ?5)`
		args = append(args, after.Library, after.Sort, after.ID)
	}
	args = append(args, limit+1)
	rows, err := d.r.QueryContext(ctx, `SELECT i.id, i.library_id, l.name, i.type, i.title, i.sort_title, COALESCE(i.year, 0),
		COALESCE(r.path, ''), COALESCE(i.path_key, (SELECT f.rel_path FROM item_files x JOIN files f ON f.id = x.file_id
		  WHERE x.item_id = i.id ORDER BY x.part, f.id LIMIT 1), ''),
		i.match_state, COALESCE(i.match_confidence, 0), COALESCE(i.match_note, ''),
		COALESCE(i.series_id, 0), COALESCE(s.title, ''), COALESCE(i.season_number, 0), COALESCE(i.stray, 0),
		(SELECT count(*) FROM items x WHERE `+unlisted+` = 0), (SELECT count(x.absolute_number) FROM items x WHERE `+unlisted+` = 0),
		(SELECT count(*) FROM items x WHERE `+unlisted+` = -1),
		COALESCE(o.id, 0), COALESCE(o.title, ''), COALESCE((SELECT path FROM roots WHERE id = o.root_id), ''), COALESCE(o.path_key, '')
		FROM items i JOIN libraries l ON l.id = i.library_id
		LEFT JOIN roots r ON r.id = COALESCE(i.root_id, (SELECT f.root_id FROM item_files x JOIN files f ON f.id = x.file_id
		  WHERE x.item_id = i.id LIMIT 1))
		LEFT JOIN items s ON s.id = i.series_id
		LEFT JOIN items o ON o.id = `+sameSeries+`
		WHERE `+onReview+cond+` ORDER BY i.library_id, i.sort_title, i.id LIMIT ?`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("db: read the review list: %w", err)
	}
	defer rows.Close()
	var out []ReviewItem
	for rows.Next() {
		var it ReviewItem
		var root, rel, sameRoot, sameRel string
		if err := rows.Scan(&it.ID, &it.LibraryID, &it.Library, &it.Type, &it.Title, &it.SortTitle, &it.Year, &root, &rel,
			&it.State, &it.Confidence, &it.Note, &it.SeriesID, &it.SeriesTitle, &it.Season, &it.Stray,
			&it.Unlisted, &it.Running, &it.Left, &it.SameID, &it.SameTitle, &sameRoot, &sameRel); err != nil {
			return nil, err
		}
		if root != "" && rel != "" {
			it.Path = path.Join(root, rel)
		}
		if sameRoot != "" && sameRel != "" {
			it.SamePath = path.Join(sameRoot, sameRel)
		}
		if it.Type == "episode" || it.State == "matched" || it.State == "manual" {
			it.Matched = it.Type != "episode"
			it.State = "review"
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ReviewCounts counts the review list's unmatched and its items on review.
func (d *DB) ReviewCounts(ctx context.Context) (unmatched, review int, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM items i WHERE `+onReview+`),
		(SELECT count(*) FROM items i WHERE `+strings.NewReplacer("?1", "0", "?2", "1").Replace(onReview)+`)`, true, false).
		Scan(&unmatched, &review)
	if err != nil {
		return 0, 0, fmt.Errorf("db: count the review list: %w", err)
	}
	return unmatched, review, nil
}

// UnlistedEpisode is an episode of a matched series that the provider
// does not list.
type UnlistedEpisode struct {
	ID                             int64
	Season, Episode, End, Absolute int
	Title                          string
	Path                           string // its first file, on the server
	Left                           bool   // an admin has left it so
}

// Unlisted lists the episodes of a series that the provider does not
// list, outside the specials, in order, with those an admin has left so
// (docs/06-library-and-metadata.md, section 6.8).
func (d *DB) Unlisted(ctx context.Context, seriesID int64) ([]UnlistedEpisode, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT x.id, x.season_number, x.episode_number, COALESCE(x.episode_number_end, 0),
		COALESCE(x.absolute_number, 0), x.title, x.listed = -1,
		COALESCE((SELECT r.path || '/' || f.rel_path FROM item_files l JOIN files f ON f.id = l.file_id JOIN roots r ON r.id = f.root_id
		  WHERE l.item_id = x.id ORDER BY l.part, f.id LIMIT 1), '')
		FROM items i JOIN items x ON `+unlisted+` IN (0, -1)
		WHERE i.id = ? AND i.type = 'series' AND i.gone_since IS NULL AND i.match_state IN ('matched', 'manual')
		ORDER BY x.season_number, x.episode_number, x.id`, seriesID)
	if err != nil {
		return nil, fmt.Errorf("db: list what the provider does not list of item %d: %w", seriesID, err)
	}
	defer rows.Close()
	var out []UnlistedEpisode
	for rows.Next() {
		var e UnlistedEpisode
		if err := rows.Scan(&e.ID, &e.Season, &e.Episode, &e.End, &e.Absolute, &e.Title, &e.Left, &e.Path); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LeaveUnlisted leaves episodes that the provider does not list as they
// are, or with left false puts them back: those of ids that are the
// series' and that it does not list, or with nil all of them. It returns
// the ids of those it changed. Only the review list shows it, so nothing
// is stamped.
func (d *DB) LeaveUnlisted(ctx context.Context, seriesID int64, ids []int64, left bool) ([]int64, error) {
	from, to := 0, -1
	if !left {
		from, to = -1, 0
	}
	only, args := "", []any{seriesID, from}
	if ids != nil {
		b, err := json.Marshal(ids)
		if err != nil {
			return nil, err
		}
		only, args = ` AND x.id IN (SELECT value FROM json_each(?3))`, append(args, string(b))
	}
	out := []int64{}
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		out = out[:0]
		rows, err := tx.tx.QueryContext(ctx, `SELECT x.id FROM items i JOIN items x ON `+unlisted+` = ?2
			WHERE i.id = ?1 AND i.type = 'series' AND i.gone_since IS NULL`+only+` ORDER BY x.id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out = append(out, id)
		}
		if err := rows.Err(); err != nil || len(out) == 0 {
			return err
		}
		b, err := json.Marshal(out)
		if err != nil {
			return err
		}
		_, err = tx.tx.ExecContext(ctx, `UPDATE items SET listed = ? WHERE id IN (SELECT value FROM json_each(?))`, to, string(b))
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("db: leave what the provider does not list of item %d: %w", seriesID, err)
	}
	return out, nil
}

// Override is a manual match kept by folder (docs/03-data-model.md,
// section 3): a provider's id, or provider "none" for an item left
// unmatched on purpose.
type Override struct {
	Provider, Value             string
	SeasonOffset, EpisodeOffset int
	// Numbering is a manual match's: "", seasons or absolute. Anime-Lists'
	// offsets come with counted, which is never stored: the episodes whose
	// numbers carry no season token are one running count.
	Numbering string
}

// MatchNow is a film's or a series' match as a change of it starts from
// (docs/04-api.md, section 8.4).
type MatchNow struct {
	State string
	// Override is the match: TMDB's id, "" where the item has none, or
	// provider "none" for an item left unmatched, with the offsets and the
	// numbering that a match by hand gave.
	Override
	// Anime is how Anime-Lists numbers a series that is not matched by
	// hand, its numbering counted; the zero Override when it does not.
	Anime Override
	// Stray is a title that is on the review list for its folder while it
	// is matched (D59), until an admin has matched it.
	Stray bool
	// Twice is a matched series that is there for another of its library
	// with the same id (D121), until then too.
	Twice bool
}

// Same reports whether an item matched so has what o says already, so
// that saving o changes nothing: the same title, numbered as it is now. A
// title that waits for an admin to say its match is right has that only
// once it is matched by hand.
func (m MatchNow) Same(o Override) bool {
	switch m.State {
	case "manual", "ignored":
	case "matched":
		if m.Stray || m.Twice {
			return false
		}
	default:
		return false
	}
	return m.Provider == o.Provider && m.Value == o.Value && m.SeasonOffset == o.SeasonOffset &&
		m.EpisodeOffset == o.EpisodeOffset && m.Numbering == o.Numbering
}

// MatchNow reads an item's match as a change of it starts from.
// ErrNotFound: no such item, or one that is gone.
func (d *DB) MatchNow(ctx context.Context, id int64) (MatchNow, error) {
	m, err := matchNow(ctx, d.r, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return MatchNow{}, fmt.Errorf("db: read the match of item %d: %w", id, err)
	}
	return m, err
}

func matchNow(ctx context.Context, q rowQuerier, id int64) (MatchNow, error) {
	var m MatchNow
	var tmdb string
	err := q.QueryRowContext(ctx, `SELECT i.match_state, COALESCE(i.stray, 0), `+sameSeries+` IS NOT NULL, COALESCE(x.value, ''), COALESCE(o.season_offset, 0),
		COALESCE(o.episode_offset, 0), COALESCE(o.numbering, '') FROM items i
		LEFT JOIN external_ids x ON x.item_id = i.id AND x.provider = 'tmdb'
		LEFT JOIN overrides o ON o.root_id = i.root_id AND o.path_key = i.path_key
		WHERE i.id = ? AND i.gone_since IS NULL`, id).
		Scan(&m.State, &m.Stray, &m.Twice, &tmdb, &m.SeasonOffset, &m.EpisodeOffset, &m.Numbering)
	if errors.Is(err, sql.ErrNoRows) {
		return MatchNow{}, ErrNotFound
	}
	if err != nil {
		return MatchNow{}, err
	}
	switch {
	case m.State == "ignored":
		m.Provider = "none"
	case tmdb != "":
		m.Provider, m.Value = "tmdb", tmdb
	}
	if m.State != "manual" {
		m.SeasonOffset, m.EpisodeOffset, m.Numbering = 0, 0, ""
		if m.Anime, err = animeOffsets(ctx, q, id); err != nil {
			return MatchNow{}, err
		}
	}
	return m, nil
}

// ErrNotMatchable is an item that takes no match: an episode with a
// number, a season, a collection or a video.
var ErrNotMatchable = errors.New("db: this item takes no match")

// providerIDs are the providers whose ids name a title, which a manual
// match replaces and forgetting a match removes; a film's collection
// goes with them.
const providerIDs = `('tmdb', 'imdb', 'tvdb', 'anidb', 'anilist', 'mal', 'tmdb_collection')`

// SetOverride matches a film or a series by hand, or leaves it unmatched
// with provider "none", and keeps that for its folder in overrides, so
// that a build that makes the item again finds it (06 §6.1, §6.7). A
// match replaces the item's ids with the one given and makes it manual;
// one to another title than before drops what was fetched for that one, as
// leaving it unmatched does, which also removes its ids and makes it
// ignored. Either way the item is not fetched for until a build has read
// it (settle), so the caller asks for one. What the item has already
// (MatchNow.Same) is not written again, and changed is false. An episode
// without a number takes only "none", which leaves it as it is, off the
// review list, on the item itself. Ids of items never change. ErrNotFound:
// no such item; ErrNotMatchable: another type.
func (d *DB) SetOverride(ctx context.Context, id int64, o Override, now int64) (changed bool, err error) {
	err = d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		changed = false
		t, err := matchable(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.typ == "episode" && o.Provider != "none" {
			return ErrNotMatchable
		}
		have, err := matchNow(ctx, tx.tx, id)
		if err != nil {
			return err
		}
		if have.Same(o) {
			return nil
		}
		changed = true
		if t.typ == "episode" {
			if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET match_state = 'ignored' WHERE id = ?`, id); err != nil {
				return err
			}
			return tx.stampItems(ctx, []int64{id})
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO overrides (root_id, path_key, provider, value, season_offset, episode_offset,
			numbering, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (root_id, path_key) DO UPDATE SET provider = excluded.provider, value = excluded.value,
			  season_offset = excluded.season_offset, episode_offset = excluded.episode_offset, numbering = excluded.numbering,
			  created_at = excluded.created_at`,
			t.root, t.key, o.Provider, o.Value, o.SeasonOffset, o.EpisodeOffset, nullString(o.Numbering), now); err != nil {
			return err
		}
		var was sql.NullString
		if err := tx.tx.QueryRowContext(ctx, `SELECT value FROM external_ids WHERE item_id = ? AND provider = 'tmdb'`, id).Scan(&was); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM external_ids WHERE item_id = ? AND provider IN `+providerIDs, id); err != nil {
			return err
		}
		if o.Provider == "none" || was.String != o.Value {
			if err := forgetTitle(ctx, tx, id); err != nil {
				return err
			}
		} else if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET listed = NULL WHERE series_id = ? AND listed = 0`, id); err != nil {
			// Its files are to be numbered anew: what the provider does
			// not list is asked for again then, and waits for no one
			// meanwhile.
			return err
		}
		if o.Provider == "none" {
			if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET match_state = 'ignored', match_confidence = NULL, match_note = NULL,
				awaits_build = 1 WHERE id = ?`, id); err != nil {
				return err
			}
			return tx.stampItems(ctx, []int64{id})
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO external_ids (item_id, provider, value) VALUES (?, ?, ?)`, id, o.Provider, o.Value); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET match_state = 'manual', match_confidence = NULL, match_note = NULL,
			refreshed_at = NULL, awaits_build = 1 WHERE id = ?`, id); err != nil {
			return err
		}
		return tx.stampItems(ctx, []int64{id})
	})
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNotMatchable) {
		return false, fmt.Errorf("db: match item %d by hand: %w", id, err)
	}
	return changed, err
}

// ForgetMatch forgets a film's or a series' match: its folder's row in
// overrides, its ids, and what was fetched for it and its seasons and
// episodes, so that it is unmatched, titled from its names at the next
// build, and then searched for again (settle): a search before that build
// would be by the title of the match that was forgotten. An episode without a number goes back on
// the review list. Ids of items never change. ErrNotFound: no such item;
// ErrNotMatchable: another type.
func (d *DB) ForgetMatch(ctx context.Context, id int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		t, err := matchable(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.typ == "episode" {
			if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET match_state = 'unmatched' WHERE id = ?`, id); err != nil {
				return err
			}
			return tx.stampItems(ctx, []int64{id})
		}
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM overrides WHERE root_id = ? AND path_key = ?`, t.root, t.key); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM external_ids WHERE item_id = ? AND provider IN `+providerIDs, id); err != nil {
			return err
		}
		if err := forgetTitle(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET match_state = 'unmatched', match_confidence = NULL, match_note = NULL,
			awaits_build = 1 WHERE id = ?`, id); err != nil {
			return err
		}
		return tx.stampItems(ctx, []int64{id})
	})
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNotMatchable) {
		return fmt.Errorf("db: forget the match of item %d: %w", id, err)
	}
	return err
}

// matchTarget is an item as a manual match reads it.
type matchTarget struct {
	typ  string
	root int64
	key  string
}

// matchable reads an item that takes a manual match: a film or a series
// with a folder, or an episode without a number. An item that is gone is
// not found.
func matchable(ctx context.Context, tx *Tx, id int64) (matchTarget, error) {
	var t matchTarget
	var root sql.NullInt64
	var key sql.NullString
	var number sql.NullInt64
	err := tx.tx.QueryRowContext(ctx, `SELECT type, root_id, path_key, episode_number FROM items WHERE id = ? AND gone_since IS NULL`, id).
		Scan(&t.typ, &root, &key, &number)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	t.root, t.key = root.Int64, key.String
	switch {
	case (t.typ == "movie" || t.typ == "series") && t.key != "":
	case t.typ == "episode" && !number.Valid:
	default:
		return t, ErrNotMatchable
	}
	return t, nil
}

// dropProvided removes what was fetched from a provider for a film or a
// series, and for a series' seasons and episodes, as D53's drop does: the
// next build titles them from their names again. A season or an episode
// that is gone is dropped with the others, so that it does not come back
// with what the match that was forgotten gave it.
func dropProvided(ctx context.Context, tx *Tx, id int64) error {
	rows, err := tx.tx.QueryContext(ctx, `SELECT id, type, title FROM items WHERE (id = ?1 OR series_id = ?1 OR parent_id = ?1)
		AND refreshed_at IS NOT NULL ORDER BY id`, id)
	if err != nil {
		return err
	}
	var all []staleItem
	for rows.Next() {
		var s staleItem
		if err := rows.Scan(&s.id, &s.typ, &s.title); err != nil {
			rows.Close()
			return err
		}
		all = append(all, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return dropStaleItems(ctx, tx, all)
}
