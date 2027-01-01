// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// AnimeSource is what the server holds of one of the anime profile's
// files (docs/06-library-and-metadata.md, section 6.4).
type AnimeSource struct {
	Name       string
	Version    string // a release's tag, or an ETag: what says it is unchanged
	Generation int
	Entries    int
	FetchedAt  int64 // 0: never read whole
	TriedAt    int64 // the last download that failed, or 0
	Error      string
}

// AnimeTitle is one title or synonym of an anime AniDB has, normalised.
type AnimeTitle struct {
	Title string
	AniDB int
	Type  string
	Year  int // 0 when not known
}

// AnimeMap is Anime-Lists' mapping of one AniDB entry to TMDB.
type AnimeMap struct {
	AniDB      int
	TMDBTV     int    // 0 when none
	TMDBSeason int    // -1 when not given
	TMDBOffset int    // 0 when none
	TMDBMovies string // comma-separated, or ""
}

// animeTables are the tables each file's rows go into.
var animeTables = map[string]string{"titles": "anime_titles", "map": "anime_map"}

// AnimeSources reads what the server holds of each file, by name.
func (d *DB) AnimeSources(ctx context.Context) (map[string]AnimeSource, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT name, COALESCE(version, ''), generation, entries, COALESCE(fetched_at, 0),
		COALESCE(tried_at, 0), COALESCE(error, '') FROM anime_sources`)
	if err != nil {
		return nil, fmt.Errorf("db: read the anime files: %w", err)
	}
	defer rows.Close()
	out := map[string]AnimeSource{}
	for rows.Next() {
		var s AnimeSource
		if err := rows.Scan(&s.Name, &s.Version, &s.Generation, &s.Entries, &s.FetchedAt, &s.TriedAt, &s.Error); err != nil {
			return nil, err
		}
		out[s.Name] = s
	}
	return out, rows.Err()
}

// BeginAnimeImport starts reading a file anew into its table ("titles"
// or "map"): it removes what an import cut short left, and returns the
// generation the new rows take.
func (d *DB) BeginAnimeImport(ctx context.Context, name, table string) (int, error) {
	var gen int
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		err := tx.tx.QueryRowContext(ctx, `SELECT generation FROM anime_sources WHERE name = ?`, name).Scan(&gen)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = tx.tx.ExecContext(ctx, `INSERT INTO anime_sources (name) VALUES (?)`, name)
		}
		if err != nil {
			return err
		}
		gen++
		_, err = tx.tx.ExecContext(ctx, `DELETE FROM `+animeTables[table]+` WHERE generation >= ?`, gen)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("db: begin reading %s: %w", name, err)
	}
	return gen, nil
}

// AddAnimeTitles writes a batch of titles under a generation.
func (d *DB) AddAnimeTitles(ctx context.Context, gen int, titles []AnimeTitle) error {
	if len(titles) == 0 {
		return nil
	}
	args := make([]any, 0, 5*len(titles))
	for _, t := range titles {
		args = append(args, gen, t.Title, t.AniDB, nullString(t.Type), nullInt(int64(t.Year)))
	}
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.tx.ExecContext(ctx, `INSERT OR IGNORE INTO anime_titles (generation, title, anidb_id, type, year) VALUES `+
			strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?, ?), ", len(titles)), ", "), args...)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: write anime titles: %w", err)
	}
	return nil
}

// AddAnimeMaps writes a batch of Anime-Lists' entries under a generation.
func (d *DB) AddAnimeMaps(ctx context.Context, gen int, maps []AnimeMap) error {
	if len(maps) == 0 {
		return nil
	}
	args := make([]any, 0, 6*len(maps))
	for _, m := range maps {
		var season any
		if m.TMDBSeason >= 0 {
			season = m.TMDBSeason
		}
		args = append(args, gen, m.AniDB, nullInt(int64(m.TMDBTV)), season, nullInt(int64(m.TMDBOffset)), nullString(m.TMDBMovies))
	}
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.tx.ExecContext(ctx, `INSERT OR IGNORE INTO anime_map (generation, anidb_id, tmdb_tv, tmdb_season, tmdb_offset, tmdb_movie) VALUES `+
			strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?, ?, ?), ", len(maps)), ", "), args...)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: write the anime mapping: %w", err)
	}
	return nil
}

// FinishAnimeImport makes a generation read whole the one used, and drops
// the rows of the one before.
func (d *DB) FinishAnimeImport(ctx context.Context, name, table string, gen int, version string, entries int, now int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.tx.ExecContext(ctx, `UPDATE anime_sources SET generation = ?, version = ?, entries = ?, fetched_at = ?,
			tried_at = NULL, error = NULL WHERE name = ?`, gen, nullString(version), entries, now, name); err != nil {
			return err
		}
		_, err := tx.tx.ExecContext(ctx, `DELETE FROM `+animeTables[table]+` WHERE generation <> ?`, gen)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: finish reading %s: %w", name, err)
	}
	return nil
}

// AnimeUnchanged records that a file was found unchanged now.
func (d *DB) AnimeUnchanged(ctx context.Context, name string, now int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.tx.ExecContext(ctx, `UPDATE anime_sources SET fetched_at = ?, tried_at = NULL, error = NULL WHERE name = ?`, now, name)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: record %s unchanged: %w", name, err)
	}
	return nil
}

// AnimeFailed records a download of a file that failed, and why.
func (d *DB) AnimeFailed(ctx context.Context, name, why string, now int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.tx.ExecContext(ctx, `INSERT INTO anime_sources (name, tried_at, error) VALUES (?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET tried_at = excluded.tried_at, error = excluded.error`, name, now, why)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: record %s failed: %w", name, err)
	}
	return nil
}

// DropAnime removes everything read from the anime profile's files, as
// when an admin no longer agrees to their download.
func (d *DB) DropAnime(ctx context.Context) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		for _, q := range []string{`DELETE FROM anime_titles`, `DELETE FROM anime_map`, `DELETE FROM anime_sources`} {
			if _, err := tx.tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("db: drop the anime files: %w", err)
	}
	return nil
}

// AnimeRows counts the rows read from each file that are in use.
func (d *DB) AnimeRows(ctx context.Context) (titles, maps int, err error) {
	err = d.r.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM anime_titles WHERE generation = (SELECT generation FROM anime_sources WHERE name = 'anime-offline-database.jsonl')),
		(SELECT count(*) FROM anime_map WHERE generation = (SELECT generation FROM anime_sources WHERE name = 'anime-list-master.xml'))`).
		Scan(&titles, &maps)
	if err != nil {
		return 0, 0, fmt.Errorf("db: count the anime files' rows: %w", err)
	}
	return titles, maps, nil
}

// The two files' names, as anime_sources keeps them.
const (
	animeTitlesFile = "anime-offline-database.jsonl"
	animeMapFile    = "anime-list-master.xml"
)

// animeGeneration is the SQL of the generation in use of a file's rows.
func animeGeneration(file string) string {
	return `(SELECT generation FROM anime_sources WHERE name = '` + file + `' AND fetched_at IS NOT NULL)`
}

// AnimeHeld reports whether both files are read whole, which matching by
// them needs.
func (d *DB) AnimeHeld(ctx context.Context) (bool, error) {
	var n int
	err := d.r.QueryRowContext(ctx, `SELECT count(*) FROM anime_sources WHERE name IN (?, ?) AND fetched_at IS NOT NULL`,
		animeTitlesFile, animeMapFile).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("db: read the anime files' state: %w", err)
	}
	return n == 2, nil
}

// AnimeEntry is an anime AniDB has, one of whose titles or synonyms is a
// title looked for, with what Anime-Lists maps it to.
type AnimeEntry struct {
	AniDB int
	Type  string // as anime-offline-database gives it: TV, MOVIE, OVA, ONA, SPECIAL or UNKNOWN
	Year  int    // 0 when not known
	// Map is Anime-Lists' entry for it, or nil without one.
	Map *AnimeMap
}

// AnimeByTitle reads the anime one of whose titles or synonyms is title,
// normalised as the titles were, each once, from the files' rows in use.
func (d *DB) AnimeByTitle(ctx context.Context, title string) ([]AnimeEntry, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT t.anidb_id, COALESCE(min(t.type), ''), COALESCE(min(t.year), 0),
		m.anidb_id IS NOT NULL, COALESCE(m.tmdb_tv, 0), COALESCE(m.tmdb_season, -1), COALESCE(m.tmdb_offset, 0), COALESCE(m.tmdb_movie, '')
		FROM anime_titles t
		LEFT JOIN anime_map m ON m.generation = `+animeGeneration(animeMapFile)+` AND m.anidb_id = t.anidb_id
		WHERE t.generation = `+animeGeneration(animeTitlesFile)+` AND t.title = ?
		GROUP BY t.anidb_id ORDER BY t.anidb_id`, title)
	if err != nil {
		return nil, fmt.Errorf("db: look a title up in the anime files: %w", err)
	}
	defer rows.Close()
	var out []AnimeEntry
	for rows.Next() {
		var e AnimeEntry
		var mapped bool
		var m AnimeMap
		if err := rows.Scan(&e.AniDB, &e.Type, &e.Year, &mapped, &m.TMDBTV, &m.TMDBSeason, &m.TMDBOffset, &m.TMDBMovies); err != nil {
			return nil, fmt.Errorf("db: look a title up in the anime files: %w", err)
		}
		if mapped {
			m.AniDB = e.AniDB
			e.Map = &m
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// QueueAnimeMatches queues a search for every film and series of a
// library with the anime profile, or of every such library with libraryID
// 0, that may be searched for, whatever was searched for it before, as
// when the anime files were read anew or a library took the profile. One
// that runs is left to finish. It returns how many it queued.
func (d *DB) QueueAnimeMatches(ctx context.Context, libraryID, now int64) (int, error) {
	var n int64
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		r, err := tx.tx.ExecContext(ctx,
			`INSERT INTO tasks (kind, key, library_id, created_at)
			 SELECT 'match', 'item:' || i.id, i.library_id, ?1 FROM items i JOIN libraries l ON l.id = i.library_id
			 WHERE l.profile = 'anime' AND (?2 = 0 OR l.id = ?2) AND `+searchable+`
			 ON CONFLICT (kind, key) DO UPDATE SET state = 'queued', attempts = 0, run_after = 0, error = NULL, payload = NULL
			 WHERE tasks.state <> 'running'`, now, libraryID)
		if err != nil {
			return err
		}
		n, err = r.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("db: queue the anime libraries' searches: %w", err)
	}
	return int(n), nil
}

// AnimeSeries lists the series of the libraries with the anime profile
// that have an AniDB id: those Anime-Lists numbers, which are built again
// when its file changes. Each is [library, series].
func (d *DB) AnimeSeries(ctx context.Context) ([][2]int64, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT i.library_id, i.id FROM items i JOIN libraries l ON l.id = i.library_id
		WHERE l.profile = 'anime' AND i.type = 'series' AND i.gone_since IS NULL
		AND EXISTS (SELECT 1 FROM external_ids a WHERE a.item_id = i.id AND a.provider = 'anidb')
		ORDER BY i.library_id, i.id`)
	if err != nil {
		return nil, fmt.Errorf("db: list the anime libraries' series: %w", err)
	}
	defer rows.Close()
	var out [][2]int64
	for rows.Next() {
		var lib, id int64
		if err := rows.Scan(&lib, &id); err != nil {
			return nil, fmt.Errorf("db: list the anime libraries' series: %w", err)
		}
		out = append(out, [2]int64{lib, id})
	}
	return out, rows.Err()
}

// animeOffsets reads how Anime-Lists numbers a series of a library with
// the anime profile (docs/06-library-and-metadata.md, section 6.5):
// through its AniDB id, the entry that maps it to the TMDB series it is
// matched to. Its numbers without a season token are then the entry's
// episodes, one running count (numbering counted); Anime-Lists' season
// becomes the season offset, the count beginning there, and its offset
// the episode offset. Without such an entry, or with one that maps to
// TMDB's specials, which a running count leaves out, it is the zero
// Override, which changes nothing.
func animeOffsets(ctx context.Context, q rowQuerier, seriesID int64) (o Override, err error) {
	var season, offset int
	err = q.QueryRowContext(ctx, `SELECT COALESCE(m.tmdb_season, -1), COALESCE(m.tmdb_offset, 0) FROM items i
		JOIN libraries l ON l.id = i.library_id AND l.profile = 'anime'
		JOIN external_ids a ON a.item_id = i.id AND a.provider = 'anidb'
		JOIN external_ids t ON t.item_id = i.id AND t.provider = 'tmdb'
		JOIN anime_map m ON m.generation = `+animeGeneration(animeMapFile)+`
		  AND m.anidb_id = CAST(a.value AS INTEGER) AND m.tmdb_tv = CAST(t.value AS INTEGER)
		WHERE i.id = ?`, seriesID).Scan(&season, &offset)
	if errors.Is(err, sql.ErrNoRows) {
		return Override{}, nil
	}
	if err != nil || season == 0 {
		return Override{}, err
	}
	o.Numbering, o.EpisodeOffset = "counted", offset
	if season > 0 {
		o.SeasonOffset = season - 1
	}
	return o, nil
}
