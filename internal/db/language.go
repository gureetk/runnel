// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SetMetadataLanguage records the language that metadata is fetched in, and
// when it is another than the one before, which is first where none was
// recorded, makes everything that a provider gave due again: what was
// fetched is then as old as stale, or older, so the next round queues its
// fetch (QueueFetches), and a search that took no match is as if made long
// ago (QueueMatches). A series' seasons are made as old, so that one whose
// fetch then fails is asked for again though the series' went through.
// Until its turn comes an item keeps what it has. It
// returns the language before and how many films, series and collections it
// made due.
func (d *DB) SetMetadataLanguage(ctx context.Context, language, first string, stale int64) (was string, n int64, err error) {
	err = d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		was, n = first, 0
		if err := tx.tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'metadata_language'`).Scan(&was); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if was == language {
			return nil
		}
		r, err := tx.tx.ExecContext(ctx, `UPDATE items SET refreshed_at = min(refreshed_at, ?)
			WHERE type IN ('movie', 'series', 'collection') AND refreshed_at IS NOT NULL`, stale)
		if err != nil {
			return err
		}
		if n, err = r.RowsAffected(); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET refreshed_at = min(refreshed_at, ?)
			WHERE type = 'season' AND refreshed_at IS NOT NULL`, stale); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET match_note = json_set(match_note, '$.at', 0)
			WHERE type IN ('movie', 'series') AND json_extract(match_note, '$.reason') IN ('no_results', 'low_score', 'too_close')`); err != nil {
			return err
		}
		_, err = tx.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('metadata_language', ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, language)
		return err
	})
	if err != nil {
		return "", 0, fmt.Errorf("db: the metadata's language: %w", err)
	}
	return was, n, nil
}
