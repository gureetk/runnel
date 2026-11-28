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
