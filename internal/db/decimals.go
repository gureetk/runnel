// SPDX-License-Identifier: GPL-3.0-or-later

package db

// Episodes without a number that a decimal places, such as 08.5, which
// take the details of the provider's special that was shown where they are
// (D122; docs/06-library-and-metadata.md, section 6.9).

import (
	"context"
	"database/sql"
	"fmt"
)

// Decimal is an episode without a number that its decimal places, outside
// the specials.
type Decimal struct {
	ID     int64
	Season int
	Order  float64 // 8.5 comes after episode 8 of its season
	// Running is one that a running count placed: its season and place are
	// those the count maps to. Any other is among its season's numbers.
	Running bool
	// Unplaced is one that no build has placed: the count does not map it,
	// an offset takes it below its season's first, or it was built before
	// that was kept. It is where its name puts it, which says nothing of
	// the provider's. Asked is whether a special was looked for since the
	// build that read it.
	Unplaced, Asked bool
	placed          string // as its item has it
}

// Decimals lists a series' episodes that a decimal places, outside the
// specials, in order.
func (d *DB) Decimals(ctx context.Context, seriesID int64) ([]Decimal, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT id, season_number, episode_order, COALESCE(numbering, ''), listed IS NOT NULL FROM items
		WHERE series_id = ? AND type = 'episode' AND season_number >= 1 AND episode_number IS NULL AND episode_order IS NOT NULL AND gone_since IS NULL
		ORDER BY season_number, episode_order, id`, seriesID)
	if err != nil {
		return nil, fmt.Errorf("db: list the decimal episodes of item %d: %w", seriesID, err)
	}
	defer rows.Close()
	var out []Decimal
	for rows.Next() {
		var e Decimal
		if err := rows.Scan(&e.ID, &e.Season, &e.Order, &e.placed, &e.Asked); err != nil {
			return nil, err
		}
		e.Running, e.Unplaced = e.placed == "absolute", e.placed == ""
		out = append(out, e)
	}
	return out, rows.Err()
}

// ApplyDecimal writes the title, the overview and the date of the
// provider's special onto an episode that a decimal places. Nil says that
// none is its: what an earlier one gave goes then, and the answer is true,
// for the next build to title it from its name again. An episode that is
// not where it was when the special was chosen, or whose place is read
// another way since, is left for the next fetch.
func (d *DB) ApplyDecimal(ctx context.Context, e Decimal, special *EpisodeMetadata, sortTitle func(string) string, now int64, of ...Title) (untitled bool, err error) {
	err = d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		untitled = false
		if err := tx.stillOf(ctx, of); err != nil {
			return err
		}
		var had bool
		err := tx.tx.QueryRowContext(ctx, `SELECT refreshed_at IS NOT NULL FROM items WHERE id = ? AND season_number = ? AND episode_order = ?
			AND COALESCE(numbering, '') = ? AND episode_number IS NULL AND gone_since IS NULL`, e.ID, e.Season, e.Order, e.placed).Scan(&had)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE items SET listed = ? WHERE id = ?`, btoi(special != nil), e.ID); err != nil {
			return err
		}
		changed := had
		if special != nil {
			if changed, err = writeShown(ctx, tx, e.ID, special.Title, sortTitle, special.Overview, special.Date, 0, 0, now); err != nil {
				return err
			}
			if special.Still == "" {
				// A picture that it has is of another special.
				gone, err := forgetStill(ctx, tx, e.ID)
				if err != nil {
					return err
				}
				changed = changed || gone
			}
		} else if had {
			untitled = true
			if err := forgetEpisode(ctx, tx, e.ID); err != nil {
				return err
			}
		}
		if !changed {
			return nil
		}
		return tx.stampItems(ctx, []int64{e.ID})
	})
	if err != nil {
		return false, fmt.Errorf("db: write the details of decimal episode %d: %w", e.ID, err)
	}
	return untitled, nil
}
