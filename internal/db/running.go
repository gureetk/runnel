// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
)

// SeasonCounts are how many episodes each of a series' seasons holds at
// the provider, for seasons 1 and up in order: [season, episodes].
type SeasonCounts [][2]int

// held is how many episodes each season counted holds.
func (c SeasonCounts) held() map[int]int {
	m := map[int]int{}
	for _, s := range c {
		m[s[0]] = s[1]
	}
	return m
}

// MapRunning maps episode n of a running count to the provider's season
// and episode by counting (docs/06-library-and-metadata.md, section 6.5):
// the episode offset is added to n first, and the count begins at season
// 1 plus the season offset, specials left out. ok is false for a number
// that falls outside the seasons counted.
func MapRunning(counts SeasonCounts, n, seasonOffset, episodeOffset int) (season, episode int, ok bool) {
	n += episodeOffset
	if n < 1 {
		return 0, 0, false
	}
	for _, c := range counts {
		if c[0] < 1+max(seasonOffset, 0) || c[1] <= 0 {
			continue
		}
		if n <= c[1] {
			return c[0], n, true
		}
		n -= c[1]
	}
	return 0, 0, false
}

// parseCounts reads season_counts, or nil.
func parseCounts(s string) SeasonCounts {
	var c SeasonCounts
	if s == "" || json.Unmarshal([]byte(s), &c) != nil {
		return nil
	}
	return c
}

// SetSeasonCounts writes how many episodes each of a series' seasons holds
// at the provider, and reports whether that changed: a series numbered in
// one running count is then built again, to be mapped anew. Nothing is
// stamped, as nothing a client sees changed.
func (d *DB) SetSeasonCounts(ctx context.Context, seriesID int64, counts SeasonCounts, of ...Title) (bool, error) {
	slices.SortFunc(counts, func(a, b [2]int) int { return a[0] - b[0] })
	var want any
	if len(counts) > 0 {
		b, _ := json.Marshal(counts)
		want = string(b)
	}
	changed := false
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if err := tx.stillOf(ctx, of); err != nil {
			return err
		}
		var have sql.NullString
		if err := tx.tx.QueryRowContext(ctx, `SELECT season_counts FROM items WHERE id = ?`, seriesID).Scan(&have); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if (want == nil && !have.Valid) || (want != nil && have.Valid && have.String == want.(string)) {
			return nil
		}
		changed = true
		_, err := tx.tx.ExecContext(ctx, `UPDATE items SET season_counts = ? WHERE id = ?`, want, seriesID)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("db: write the season counts of item %d: %w", seriesID, err)
	}
	return changed, nil
}

// RunsPast reports whether a numbered episode of a series, outside the
// specials, runs past the number of episodes its season holds in counts:
// a series numbered by season is then built again with them, as a build
// may read it as one running count (NumberSeries).
func (d *DB) RunsPast(ctx context.Context, seriesID int64, counts SeasonCounts) (bool, error) {
	held := counts.held()
	rows, err := d.r.QueryContext(ctx, `SELECT season_number, MAX(COALESCE(episode_number_end, episode_number)) FROM items
		WHERE series_id = ? AND type = 'episode' AND season_number >= 1 AND episode_number IS NOT NULL AND gone_since IS NULL
		GROUP BY season_number`, seriesID)
	if err != nil {
		return false, fmt.Errorf("db: read a series' last episodes: %w", err)
	}
	defer rows.Close()
	past := false
	for rows.Next() {
		var season, last int
		if err := rows.Scan(&season, &last); err != nil {
			return false, err
		}
		if n, ok := held[season]; ok && n > 0 && last > n {
			past = true
		}
	}
	return past, rows.Err()
}

// unmappedNote is a matched series' match_note while some of its running
// count cannot be mapped: it puts the series on the review list.
type unmappedNote struct {
	Reason string `json:"reason"` // unmapped
	Files  int    `json:"files"`
}

// number gives a series' episodes the numbers they are shown by, with the
// manual match kept for its folder, or else, in a library with the anime
// profile, the entry Anime-Lists maps it by, and the counts its details
// gave (NumberSeries).
func (b *builder) number(s *DesiredSeries) (int, error) {
	if err := b.readOverrides(); err != nil {
		return 0, err
	}
	if b.profile == "" {
		if err := b.tx.tx.QueryRowContext(b.ctx, `SELECT profile FROM libraries WHERE id = ?`, b.lib).Scan(&b.profile); err != nil {
			return 0, err
		}
	}
	var counts SeasonCounts
	o, manual := b.overrides[keyOfOverride(s.RootID, s.Key)]
	// The series that has the folder, or else the one that had it and is
	// gone, which this build takes back: its episodes are numbered as they
	// were, and so are the items they were.
	k := keyOf("series", s.RootID, s.Key)
	e := b.byKey[k]
	// The series that comes to this folder with its files, from another
	// folder, another root or another library, there or gone (apply),
	// brings its counts, and the manual match kept for the folder it had
	// (moveOverride), unless this folder has one of its own.
	var files []int64
	comes := func(f *existing) {
		if e = f; !manual && b.has(f) {
			o, manual = b.overrides[keyOfOverride(f.rootID, f.key)]
		}
	}
	for _, ep := range s.Episodes {
		files = append(files, idsOf(ep.Files)...)
	}
	slices.Sort(files)
	if e == nil {
		var err error
		if e, err = b.own(files, func(o *existing) bool { return o.typ == "series" && keyOf(o.typ, o.rootID, o.key) == k }); err != nil {
			return 0, err
		}
	}
	if e == nil || b.givesWay(e) {
		if f := b.successor("series", files, func(o *existing) bool { return !b.wanted[keyOf(o.typ, o.rootID, o.key)] }); f != nil {
			comes(f)
		}
	}
	if e == nil {
		e = b.goneByKey[k]
	}
	if e == nil {
		if f := b.returning("series", files); f != nil {
			comes(f)
		}
	}
	if e != nil {
		counts = parseCounts(e.counts)
		if !manual && b.profile == "anime" {
			var err error
			if o, err = animeOffsets(b.ctx, b.tx.tx, e.id); err != nil {
				return 0, err
			}
		}
	}
	return NumberSeries(s, o, counts), nil
}

// NumberSeries gives a series' episodes the numbers they are shown by
// (docs/06-library-and-metadata.md, sections 5 and 6.5), before they are
// keyed: the numbering a manual match sets, or else the one the names
// give, and with Anime-Lists' entry (numbering counted) every number
// without a season token read as the entry's episode in one running
// count; a series without season folders whose numbers run past its
// seasons' counts read as one running count too; a running count mapped
// to the provider's seasons by counting, once the series' counts are
// known, its unmapped episodes left where they are shown until then; and
// a manual match's offsets on a series numbered by season. An episode
// without a number whose name gives a decimal (D51) goes with the episode
// that it comes after, and Placed says how its place is read. It returns
// how many episodes of a running count could not be mapped, or -1 when
// there is nothing to map them with.
func NumberSeries(s *DesiredSeries, o Override, counts SeasonCounts) int {
	switch o.Numbering {
	case "absolute":
		if !s.Absolute {
			s.Absolute = true
			taken := map[int]bool{}
			for i := range s.Episodes {
				if ep := &s.Episodes[i]; ep.Season >= 1 && !ep.Unnumbered && ep.Absolute == 0 && !taken[ep.Episode] {
					ep.Absolute, taken[ep.Episode] = ep.Episode, true
				}
			}
		}
	case "seasons":
		if s.Absolute {
			s.Absolute = false
			for i := range s.Episodes {
				s.Episodes[i].Absolute = 0
			}
		}
	case "counted":
		taken := map[int]bool{}
		for i := range s.Episodes {
			if ep := &s.Episodes[i]; ep.Counted && ep.Absolute == 0 && !taken[ep.Episode] {
				s.Absolute, ep.Absolute, taken[ep.Episode] = true, ep.Episode, true
			}
		}
	case "":
		// A series with no season folder, which no match numbers, is one
		// running count when a number without a season token runs past
		// what its season holds at the provider, with a match's offsets
		// added to both.
		if !s.Absolute && s.Loose && pastCounts(s, counts, o) {
			s.Absolute = true
			for i := range s.Episodes {
				if ep := &s.Episodes[i]; ep.Counted {
					ep.Absolute = ep.Episode
				}
			}
		}
	}
	if !s.Absolute {
		// Anime-Lists' offsets are its entry's, which an explicit SxxEyy
		// does not take.
		still := o.Numbering == "counted" || (o.SeasonOffset == 0 && o.EpisodeOffset == 0)
		for i := range s.Episodes {
			ep := &s.Episodes[i]
			if ep.Unnumbered {
				// A decimal goes with the episode that it comes after: 1.5
				// to 0.5, before the first, with an offset of -1. One that
				// would fall below that has no place.
				if ep.Order <= 0 || ep.Season < 1 {
					continue
				}
				if still {
					ep.Placed = "seasons"
				} else if order := ep.Order + float64(o.EpisodeOffset); order > 0 && ep.Season+o.SeasonOffset >= 1 {
					ep.Season, ep.Order, ep.Placed = ep.Season+o.SeasonOffset, thousandths(order), "seasons"
				}
				continue
			}
			if still {
				continue
			}
			if ep.Season < 1 || ep.Season+o.SeasonOffset < 1 || ep.Episode+o.EpisodeOffset < 1 {
				continue
			}
			ep.Season += o.SeasonOffset
			if ep.EpisodeEnd > 0 {
				ep.EpisodeEnd += o.EpisodeOffset
			}
			ep.Episode += o.EpisodeOffset
		}
		return -1
	}
	// A decimal is of the count where its neighbour is, or where nothing in
	// its season is numbered otherwise, unless its name writes its season
	// and the count is not a match's word, and goes with the episode that
	// it comes after. Any other is one of its season's.
	type at struct{ season, n int }
	runs, otherwise := map[at]bool{}, map[int]bool{}
	for _, ep := range s.Episodes {
		if ep.Absolute > 0 {
			for n := range max(ep.EpisodeEnd-ep.Episode, 0) + 1 {
				runs[at{ep.Season, ep.Absolute + n}] = true
			}
		} else if !ep.Unnumbered {
			otherwise[ep.Season] = true
		}
	}
	unmapped, held := 0, counts.held()
	for i := range s.Episodes {
		ep := &s.Episodes[i]
		if ep.Unnumbered {
			n := int(ep.Order)
			if ep.Order <= 0 || ep.Season < 1 {
				continue
			}
			beside := runs[at{ep.Season, n}] || runs[at{ep.Season, n + 1}]
			if !beside && (otherwise[ep.Season] || (ep.Token && o.Numbering != "absolute")) {
				ep.Placed = "seasons"
				continue
			}
			// Before the count's first, it goes with the one after it.
			after := n
			if n+o.EpisodeOffset == 0 {
				after = n + 1
			}
			if season, episode, ok := MapRunning(counts, after, o.SeasonOffset, o.EpisodeOffset); ok {
				ep.Season, ep.Order, ep.Placed = season, thousandths(float64(episode-after)+ep.Order), "absolute"
			}
			continue
		}
		if ep.Absolute == 0 {
			continue
		}
		season, episode, ok := MapRunning(counts, ep.Absolute, o.SeasonOffset, o.EpisodeOffset)
		if !ok {
			unmapped++
			continue
		}
		span := ep.EpisodeEnd - ep.Episode
		ep.Season, ep.Episode = season, episode
		if span > 0 {
			// A range is of one season: a file that runs past the end of
			// its own is shown to there.
			ep.EpisodeEnd = min(episode+span, held[season])
			if ep.EpisodeEnd == episode {
				ep.EpisodeEnd = 0
			}
		}
	}
	if len(counts) == 0 {
		return -1
	}
	return unmapped
}

// thousandths rounds what a sum of a decimal leaves past its own digits.
func thousandths(n float64) float64 { return math.Round(n*1000) / 1000 }

// pastCounts reports whether an episode of a series, numbered without a
// season token, runs past the number of episodes its season holds in
// counts, once o's offsets are added to its season and its number; a
// season the counts do not list tells nothing.
func pastCounts(s *DesiredSeries, counts SeasonCounts, o Override) bool {
	held := counts.held()
	for _, ep := range s.Episodes {
		if n, ok := held[ep.Season+o.SeasonOffset]; ok && ep.Counted && n > 0 && max(ep.Episode, ep.EpisodeEnd)+o.EpisodeOffset > n {
			return true
		}
	}
	return false
}

func keyOfOverride(root int64, key string) string { return fmt.Sprint(root) + "|" + key }

// noteUnmapped keeps a matched series' note of its running count: the
// files that cannot be mapped put it on the review list, and a series all
// of whose files map leaves it. A series without a match keeps the note
// matching gave it.
func (b *builder) noteUnmapped(id int64, unmapped int) error {
	var state string
	var note sql.NullString
	if err := b.tx.tx.QueryRowContext(b.ctx, `SELECT match_state, match_note FROM items WHERE id = ?`, id).Scan(&state, &note); err != nil {
		return err
	}
	if state != "matched" && state != "manual" {
		return nil
	}
	var have unmappedNote
	if note.Valid {
		json.Unmarshal([]byte(note.String), &have)
	}
	var want any
	switch {
	case unmapped > 0:
		if have.Reason == "unmapped" && have.Files == unmapped {
			return nil
		}
		j, _ := json.Marshal(unmappedNote{Reason: "unmapped", Files: unmapped})
		want = string(j)
	case have.Reason == "unmapped":
	default:
		return nil
	}
	_, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET match_note = ? WHERE id = ?`, want, id)
	return err
}

// runningOf reads what maps a series' running count: its season counts
// and its manual match's offsets, or else Anime-Lists'; counts is nil for
// a series numbered by season, or not fetched.
func runningOf(ctx context.Context, q rowQuerier, seriesID int64) (counts SeasonCounts, seasonOffset, episodeOffset int, err error) {
	var numbering, raw sql.NullString
	var so, eo sql.NullInt64
	err = q.QueryRowContext(ctx, `SELECT i.numbering, i.season_counts, o.season_offset, o.episode_offset FROM items i
		LEFT JOIN overrides o ON o.root_id = i.root_id AND o.path_key = i.path_key WHERE i.id = ?`, seriesID).
		Scan(&numbering, &raw, &so, &eo)
	if err != nil || numbering.String != "absolute" {
		return nil, 0, 0, err
	}
	if !so.Valid {
		o, err := animeOffsets(ctx, q, seriesID)
		if err != nil {
			return nil, 0, 0, err
		}
		so.Int64, eo.Int64 = int64(o.SeasonOffset), int64(o.EpisodeOffset)
	}
	return parseCounts(raw.String), int(so.Int64), int(eo.Int64), nil
}
