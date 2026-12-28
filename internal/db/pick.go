// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// HomePick is one per-person daily pick for the top of Home
// (docs/04-api.md, section 4.2; D103).
type HomePick struct {
	Count          int
	Card           Card
	Found          bool
	PlayItem       int64
	PlayPositionMS int64
}

// homePickCandidatesQuery selects (id, has_backdrop) for every film or series
// that is not gone, lies in an allowed library, and has at least one reachable
// file present now. Driving from libraries lets SQLite seek items_list by
// (library_id, type) instead of scanning episodes, seasons and home videos.
func homePickCandidatesQuery(acc Access) string {
	return `SELECT i.id,
		  EXISTS (SELECT 1 FROM images im WHERE im.item_id = i.id AND im.kind = 'backdrop' AND im.rank = 0)
		FROM libraries lib
		CROSS JOIN items i ON i.library_id = lib.id AND i.type = 'movie'
		WHERE i.gone_since IS NULL` + acc.and("lib.id") + `
		  AND EXISTS (
		    SELECT 1 FROM item_files l
		    JOIN files f ON f.id = l.file_id
		    JOIN roots r ON r.id = f.root_id
		    WHERE l.item_id = i.id AND f.missing_since IS NULL AND r.available = 1` + acc.and("r.library_id") + `
		  )
		UNION ALL
		SELECT i.id,
		  EXISTS (SELECT 1 FROM images im WHERE im.item_id = i.id AND im.kind = 'backdrop' AND im.rank = 0)
		FROM libraries lib
		CROSS JOIN items i ON i.library_id = lib.id AND i.type = 'series'
		WHERE i.gone_since IS NULL` + acc.and("lib.id") + `
		  AND EXISTS (
		    SELECT 1 FROM items e
		    JOIN item_files l ON l.item_id = e.id
		    JOIN files f ON f.id = l.file_id
		    JOIN roots r ON r.id = f.root_id
		    WHERE e.series_id = i.id AND e.type = 'episode' AND e.gone_since IS NULL` + acc.and("e.library_id") + `
		      AND f.missing_since IS NULL AND r.available = 1` + acc.and("r.library_id") + `
		  )`
}

// pickKey hashes (userID, day, itemID) into an ordering key so that each
// person and day yields an independent deterministic order of eligible items.
func pickKey(userID int64, day string, itemID int64) uint64 {
	var scratch [64]byte
	b := scratch[:0]
	b = binary.LittleEndian.AppendUint64(b, uint64(userID))
	b = append(b, '|')
	b = append(b, day...)
	b = append(b, '|')
	b = binary.LittleEndian.AppendUint64(b, uint64(itemID))
	sum := sha256.Sum256(b)
	return binary.LittleEndian.Uint64(sum[:8])
}

// HomePick chooses one eligible film or series for userID on day at position
// skip modulo count, reading only candidate ids first and loading the single
// chosen card with its play target and in-progress position.
func (d *DB) HomePick(ctx context.Context, userID int64, day string, skip int64, acc Access) (HomePick, error) {
	if acc.None() {
		return HomePick{}, nil
	}
	tx, err := d.r.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return HomePick{}, fmt.Errorf("db: begin home pick read: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, homePickCandidatesQuery(acc))
	if err != nil {
		return HomePick{}, fmt.Errorf("db: read home pick candidates: %w", err)
	}
	var withBackdrop, withoutBackdrop []int64
	for rows.Next() {
		var id int64
		var hasBackdrop bool
		if err := rows.Scan(&id, &hasBackdrop); err != nil {
			rows.Close()
			return HomePick{}, fmt.Errorf("db: scan home pick candidate: %w", err)
		}
		if hasBackdrop {
			withBackdrop = append(withBackdrop, id)
			withoutBackdrop = nil
		} else if len(withBackdrop) == 0 {
			withoutBackdrop = append(withoutBackdrop, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return HomePick{}, fmt.Errorf("db: read home pick candidates: %w", err)
	}

	eligible := withBackdrop
	if len(eligible) == 0 {
		eligible = withoutBackdrop
	}
	if len(eligible) == 0 {
		return HomePick{}, nil
	}

	type ranked struct {
		key uint64
		id  int64
	}
	order := make([]ranked, len(eligible))
	for i, id := range eligible {
		order[i] = ranked{key: pickKey(userID, day, id), id: id}
	}
	slices.SortFunc(order, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.key, b.key), cmp.Compare(a.id, b.id))
	})
	chosenID := order[int(skip%int64(len(order)))].id

	cardRows, err := tx.QueryContext(ctx, `SELECT `+cardColumns(acc)+` FROM items i WHERE i.id = ? AND i.gone_since IS NULL`+acc.and("i.library_id"), chosenID)
	if err != nil {
		return HomePick{}, fmt.Errorf("db: read home pick card: %w", err)
	}
	cards, err := scanCards(cardRows)
	if err != nil {
		return HomePick{}, fmt.Errorf("db: read home pick card: %w", err)
	}
	if len(cards) == 0 {
		return HomePick{}, nil
	}
	card := cards[0]

	var playItem, playPos int64
	switch card.Type {
	case "movie":
		playItem = card.ID
		playPos, err = inProgressPosition(ctx, tx, userID, card.ID)
		if err != nil {
			return HomePick{}, fmt.Errorf("db: read home pick position: %w", err)
		}
	case "series":
		playItem, playPos, err = seriesPlayTarget(ctx, tx, userID, card.ID, acc)
		if err != nil {
			return HomePick{}, err
		}
	}
	return HomePick{
		Count:          len(order),
		Card:           card,
		Found:          true,
		PlayItem:       playItem,
		PlayPositionMS: playPos,
	}, nil
}

func inProgressPosition(ctx context.Context, q rowQuerier, userID, itemID int64) (int64, error) {
	var pos int64
	err := q.QueryRowContext(ctx, `SELECT position_ms FROM user_state WHERE user_id = ? AND item_id = ? AND played = 0 AND position_ms > 0`, userID, itemID).Scan(&pos)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return pos, err
}

func playableNow(ctx context.Context, q rowQuerier, itemID int64, acc Access) (bool, error) {
	var ok int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM item_files l
		JOIN files f ON f.id = l.file_id
		JOIN roots r ON r.id = f.root_id
		WHERE l.item_id = ? AND f.missing_since IS NULL AND r.available = 1`+acc.and("r.library_id")+`
		LIMIT 1`, itemID).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func seriesPlayTarget(ctx context.Context, q rowQuerier, userID, seriesID int64, acc Access) (int64, int64, error) {
	at, ok, err := resumeOf(ctx, q, userID, seriesID, acc)
	if err != nil {
		return 0, 0, err
	}
	if ok {
		canPlay, err := playableNow(ctx, q, at.ID, acc)
		if err != nil {
			return 0, 0, fmt.Errorf("db: check episode availability: %w", err)
		}
		if canPlay {
			return at.ID, at.PositionMS, nil
		}
	}
	var id, pos int64
	err = q.QueryRowContext(ctx, `SELECT e.id, COALESCE(CASE WHEN s.played = 0 AND s.position_ms > 0 THEN s.position_ms ELSE 0 END, 0)
		FROM items e
		LEFT JOIN user_state s ON s.user_id = ?1 AND s.item_id = e.id
		WHERE e.series_id = ?2 AND e.type = 'episode' AND e.gone_since IS NULL`+acc.and("e.library_id")+`
		  AND EXISTS (
		    SELECT 1 FROM item_files l
		    JOIN files f ON f.id = l.file_id
		    JOIN roots r ON r.id = f.root_id
		    WHERE l.item_id = e.id AND f.missing_since IS NULL AND r.available = 1`+acc.and("r.library_id")+`
		  )
		ORDER BY e.season_number = 0, e.season_number, `+episodePlace("e")+`, COALESCE(e.absolute_number, 0), e.sort_title, e.id
		LIMIT 1`, userID, seriesID).Scan(&id, &pos)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("db: find first playable episode: %w", err)
	}
	return id, pos, nil
}
