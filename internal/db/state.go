// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// State is one user's watch state of a film or an episode
// (docs/03-data-model.md, section 4).
type State struct {
	ItemID       int64
	PositionMS   int64 // from the start of the item, across its parts
	Played       bool
	PlayCount    int
	LastPlayedAt int64 // 0 when never
	// FileID is the file the state was last saved from by a playback: its
	// version, and for an item in parts the part that was playing. 0 when
	// none is known.
	FileID int64
}

// KeptFromMS is the first position that a progress report keeps. Below it
// an item counts as not started (docs/04-api.md, section 7.6; P3).
const KeptFromMS = 30_000

// playedTenths is how far into its runtime a stop marks an item played:
// nine tenths, 90% (P3).
const playedTenths = 9

var (
	// ErrNoState is returned for an item that is not a film or an episode:
	// only those have a watch state.
	ErrNoState = errors.New("db: only films and episodes have a watch state")
	// ErrWrongFile is returned when a report's file is not one of its
	// item's files.
	ErrWrongFile = errors.New("db: the file is not one of the item's")
)

// querier is a connection or a transaction to read with.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// StatesOf reads a user's states of some items visible under acc. An item
// without a row, or hidden under acc, is absent from the map.
func (d *DB) StatesOf(ctx context.Context, userID int64, ids []int64, acc Access) (map[int64]State, error) {
	out, err := statesOf(ctx, d.r, userID, ids, acc)
	if err != nil {
		return nil, fmt.Errorf("db: read watch state: %w", err)
	}
	return out, nil
}

func statesOf(ctx context.Context, q querier, userID int64, ids []int64, acc Access) (map[int64]State, error) {
	out := map[int64]State{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	query := `SELECT item_id, position_ms, played, play_count, last_played_at, file_id FROM user_state
		WHERE user_id = ? AND item_id IN (SELECT value FROM json_each(?))`
	if !acc.All() {
		query = `SELECT s.item_id, s.position_ms, s.played, s.play_count, s.last_played_at, s.file_id
			FROM user_state s JOIN items i ON i.id = s.item_id AND i.gone_since IS NULL` + acc.and("i.library_id") + `
			WHERE s.user_id = ? AND s.item_id IN (SELECT value FROM json_each(?))`
	}
	rows, err := q.QueryContext(ctx, query, userID, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s State
		var last, file sql.NullInt64
		if err := rows.Scan(&s.ItemID, &s.PositionMS, &s.Played, &s.PlayCount, &last, &file); err != nil {
			return nil, err
		}
		s.LastPlayedAt, s.FileID = last.Int64, file.Int64
		out[s.ItemID] = s
	}
	return out, rows.Err()
}

// stateOr is the stored state of an item, or the state of one never
// started.
func stateOr(states map[int64]State, id int64) State {
	if s, ok := states[id]; ok {
		return s
	}
	return State{ItemID: id}
}

// putStates writes states, each row stamped with this transaction's
// sequence values (docs/03-data-model.md, section 5). A state's FileID of
// 0 keeps the file a row has: nothing writes a file away, and only a
// file's deletion clears it (ON DELETE SET NULL).
func (t *Tx) putStates(ctx context.Context, userID int64, states []State) error {
	if len(states) == 0 {
		return nil
	}
	stmt, err := t.tx.PrepareContext(ctx, `INSERT INTO user_state
		  (user_id, item_id, position_ms, played, play_count, last_played_at, file_id, updated_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, item_id) DO UPDATE SET position_ms = excluded.position_ms, played = excluded.played,
		  play_count = excluded.play_count, last_played_at = excluded.last_played_at,
		  file_id = COALESCE(excluded.file_id, user_state.file_id), updated_seq = excluded.updated_seq`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, s := range states {
		seq, err := t.SeqOf(ctx, userID)
		if err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, userID, s.ItemID, s.PositionMS, s.Played, s.PlayCount,
			nullInt(s.LastPlayedAt), nullInt(s.FileID), seq); err != nil {
			return err
		}
	}
	return nil
}

// forgetFiles clears the file of each watch state saved from one of the
// files that query selects, and stamps each row it clears: the file is
// part of the state a client is sent (docs/03-data-model.md, sections 4
// and 5). It runs before those files' rows are deleted, which would
// otherwise clear it with no sequence value (ON DELETE SET NULL), and
// leave a client's copy naming a file that is not there. It reads the
// watch state only when the query selects a file. The stamps count as the
// catalogue's (Seq, not SeqOf): the change is a file's, whoever played it.
func (t *Tx) forgetFiles(ctx context.Context, query string, args ...any) error {
	rows, err := t.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	var files []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		files = append(files, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(files) == 0 {
		return err
	}
	list, err := json.Marshal(files)
	if err != nil {
		return err
	}
	rows, err = t.tx.QueryContext(ctx, `SELECT user_id, item_id FROM user_state WHERE file_id IN (SELECT value FROM json_each(?))
		ORDER BY user_id, item_id`, string(list))
	if err != nil {
		return err
	}
	var states [][2]int64
	for rows.Next() {
		var s [2]int64
		if err := rows.Scan(&s[0], &s[1]); err != nil {
			rows.Close()
			return err
		}
		states = append(states, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, s := range states {
		seq, err := t.Seq(ctx)
		if err != nil {
			return err
		}
		if _, err := t.tx.ExecContext(ctx, `UPDATE user_state SET file_id = NULL, updated_seq = ? WHERE user_id = ? AND item_id = ?`,
			seq, s[0], s[1]); err != nil {
			return err
		}
	}
	return nil
}

// Progress is one progress report of a playback (docs/04-api.md,
// section 7.6).
type Progress struct {
	ItemID, FileID int64
	PositionMS     int64 // from the start of the item, across its parts
	// Stopped is a report that ends the playback: a stop, or the server's
	// close of a session that went silent (D64).
	Stopped bool
	// Counted is a playback that has counted its play already: a stop at
	// its end marks the item played and counts no other.
	Counted bool
	At      int64
	// IfSeq, when set, writes the report only while the item's state has
	// this change sequence value, 0 for an item with no state: whatever
	// wrote the state since then stays. It is the Seq of an earlier call.
	IfSeq *int64
}

// Saved is what a progress report did to its item's state.
type Saved struct {
	Changed bool // the state changed, and its row was written
	Counted bool // it marked the item played and counted a play
	// Seq is the change sequence value of the item's state after the call,
	// 0 when it has none.
	Seq int64
}

// SaveProgress applies a report to the user's state of its item. It
// returns ErrNotFound when there is no such item or its library is hidden
// under acc, ErrNoState when the item is not a film, an episode or a home
// video, and ErrWrongFile when the file is not one of the item's visible files.
//
// An item that is gone is not found (D59), but for the file it played
// when it went: a playback that began before a build made its item go
// still reports, and its last position is kept on the item's row, which a
// build can take back. Nothing of it is sent to clients while the item is
// gone (Changes).
func (d *DB) SaveProgress(ctx context.Context, userID int64, p Progress, acc Access) (Saved, error) {
	var saved Saved
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		saved = Saved{}
		var typ string
		var gone bool
		err := tx.tx.QueryRowContext(ctx, `SELECT type, gone_since IS NOT NULL FROM items WHERE id = ?`+acc.and("library_id"), p.ItemID).Scan(&typ, &gone)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var runtime int64
		if gone {
			if runtime, err = goneRuntime(ctx, tx, p.ItemID, p.FileID, acc); err != nil {
				return err
			}
		} else {
			if typ != "movie" && typ != "episode" && typ != "video" {
				return ErrNoState
			}
			var label sql.NullString
			fJoin, fCond := fileAccessJoin("f", "r", acc)
			if acc.All() {
				err = tx.tx.QueryRowContext(ctx, `SELECT label FROM item_files WHERE item_id = ? AND file_id = ?`, p.ItemID, p.FileID).Scan(&label)
			} else {
				err = tx.tx.QueryRowContext(ctx, `SELECT l.label FROM item_files l JOIN files f ON f.id = l.file_id`+fJoin+` WHERE l.item_id = ? AND l.file_id = ?`+fCond, p.ItemID, p.FileID).Scan(&label)
			}
			if errors.Is(err, sql.ErrNoRows) {
				return ErrWrongFile
			}
			if err != nil {
				return err
			}
			// The runtime is the played version's: the file, or the parts that
			// share its label. It is not known while one of them has no
			// duration.
			var files, known int
			if err := tx.tx.QueryRowContext(ctx, `SELECT count(*), count(f.duration_ms), COALESCE(sum(f.duration_ms), 0)
				FROM item_files l JOIN files f ON f.id = l.file_id`+fJoin+` WHERE l.item_id = ? AND l.label IS ?`+fCond,
				p.ItemID, label).Scan(&files, &known, &runtime); err != nil {
				return err
			}
			if known < files {
				runtime = 0
			}
		}
		if saved.Seq, err = stateSeq(ctx, tx.tx, userID, p.ItemID); err != nil {
			return err
		}
		if p.IfSeq != nil && *p.IfSeq != saved.Seq {
			return nil
		}
		cur, err := statesOf(ctx, tx.tx, userID, []int64{p.ItemID}, AllAccess())
		if err != nil {
			return err
		}
		before := stateOr(cur, p.ItemID)
		after := progressed(before, p, runtime)
		saved.Counted = after.PlayCount > before.PlayCount
		if after == before {
			return nil
		}
		saved.Changed = true
		if err := tx.putStates(ctx, userID, []State{after}); err != nil {
			return err
		}
		saved.Seq, err = stateSeq(ctx, tx.tx, userID, p.ItemID)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrNoState) || errors.Is(err, ErrWrongFile) {
			return Saved{}, err
		}
		return Saved{}, fmt.Errorf("db: save progress: %w", err)
	}
	return saved, nil
}

// stateSeq is the change sequence value of a user's state of an item, 0
// when there is none.
func stateSeq(ctx context.Context, q querier, userID, itemID int64) (int64, error) {
	var seq int64
	rows, err := q.QueryContext(ctx, `SELECT updated_seq FROM user_state WHERE user_id = ? AND item_id = ?`, userID, itemID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.Scan(&seq); err != nil {
			return 0, err
		}
	}
	return seq, rows.Err()
}

// goneRuntime is the runtime of an item that is gone, for a report of a
// file it played when it went. ErrNotFound: the file was not one of
// them, or its folder's library is hidden under acc, as for any other call
// that names a gone item. Which of its files were versions and which were
// parts is not kept, so the runtime is known only for an item that played
// one file: for any other it is 0, and a stop keeps the position.
func goneRuntime(ctx context.Context, tx *Tx, itemID, fileID int64, acc Access) (int64, error) {
	var files int
	var played bool
	var runtime sql.NullInt64
	fJoin, fCond := fileAccessJoin("f", "r", acc)
	if err := tx.tx.QueryRowContext(ctx, `SELECT count(*), COALESCE(max(g.file_id = ?2), 0), sum(f.duration_ms)
		FROM gone_files g JOIN files f ON f.id = g.file_id`+fJoin+` WHERE g.item_id = ?1`+fCond, itemID, fileID).Scan(&files, &played, &runtime); err != nil {
		return 0, err
	}
	if !played {
		return 0, ErrNotFound
	}
	if files != 1 {
		return 0, nil
	}
	return runtime.Int64, nil
}

// progressed is a state after a report, by the rules of docs/04-api.md,
// section 7.6. A runtime of 0 is not known. A report that keeps a position,
// or marks the item played, makes its file the state's; one below 30
// seconds leaves the file as it was.
//
// The 90% rule comes before the 30-second rule (D64), so that a clip
// shorter than 30 seconds is played when it is watched to its end.
func progressed(cur State, p Progress, runtime int64) State {
	next := cur
	switch {
	case p.Stopped && runtime > 0 && p.PositionMS*10 >= runtime*playedTenths:
		next.Played, next.PositionMS, next.PlayCount, next.LastPlayedAt = true, 0, cur.PlayCount+1, p.At
		if p.Counted {
			next.PlayCount = max(cur.PlayCount, 1)
		}
	case p.PositionMS < KeptFromMS:
		next.PositionMS = 0
		return next
	default:
		next.Played, next.PositionMS, next.LastPlayedAt = false, p.PositionMS, p.At
	}
	next.FileID = p.FileID
	return next
}

// Marked is what MarkPlayed did: the states it replaced, in the order it
// reached them, and the change sequence value that every row it wrote is at
// or below. Undo gives that value back, so that the states of items that
// changed after it are left alone (RestoreStates).
type Marked struct {
	Previous []State
	Seq      int64
}

// MarkPlayed marks played, or unplayed, every visible film and episode that ids
// reach (docs/04-api.md, section 7.7): a film or an episode itself, a
// season's episodes, a series' episodes with its specials, a collection's
// films. An id that no item has, or whose item is gone or hidden under acc,
// is skipped: its state stays as it is (D59, D99). It returns the states it
// replaced, for Undo, and the sequence value of its writes.
func (d *DB) MarkPlayed(ctx context.Context, userID int64, ids []int64, played bool, at int64, acc Access) (Marked, error) {
	var prev []State
	var seq int64
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		prev = nil
		reached, err := tx.reach(ctx, ids, acc)
		if err != nil {
			return err
		}
		cur, err := statesOf(ctx, tx.tx, userID, reached, AllAccess())
		if err != nil {
			return err
		}
		var next []State
		for _, id := range reached {
			c := stateOr(cur, id)
			n := c
			if played {
				if c.Played {
					continue
				}
				n.Played, n.PositionMS, n.PlayCount, n.LastPlayedAt = true, 0, max(c.PlayCount, 1), at
			} else {
				if !c.Played && c.PositionMS == 0 {
					continue
				}
				n.Played, n.PositionMS = false, 0
			}
			prev = append(prev, c)
			next = append(next, n)
		}
		if err := tx.putStates(ctx, userID, next); err != nil {
			return err
		}
		seq, err = tx.Stamped(ctx)
		return err
	})
	if err != nil {
		return Marked{}, fmt.Errorf("db: mark played: %w", err)
	}
	return Marked{Previous: prev, Seq: seq}, nil
}

// reach lists, once each, the visible films and episodes that ids stand for: in
// the order of ids, and the episodes of a season or a series in their
// order, specials last, the films of a collection by release date.
func (t *Tx) reach(ctx context.Context, ids []int64, acc Access) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	cCond := acc.and("c.library_id")
	iCond := acc.and("i.library_id")
	rows, err := t.tx.QueryContext(ctx, `
		WITH asked(ord, id) AS (SELECT key, value FROM json_each(?)),
		reached(ord, id) AS (
		  SELECT a.ord, i.id FROM asked a JOIN items i ON i.id = a.id WHERE i.type IN ('movie', 'episode', 'video')`+iCond+`
		  UNION ALL
		  SELECT a.ord, i.id FROM asked a JOIN items c ON c.id = a.id AND c.type = 'season' AND c.gone_since IS NULL`+cCond+`
		    JOIN items i ON i.parent_id = c.id AND i.type = 'episode'`+iCond+`
		  UNION ALL
		  SELECT a.ord, i.id FROM asked a JOIN items c ON c.id = a.id AND c.type = 'series' AND c.gone_since IS NULL`+cCond+`
		    JOIN items i ON i.series_id = c.id AND i.type = 'episode'`+iCond+`
		  UNION ALL
		  SELECT a.ord, i.id FROM asked a JOIN items c ON c.id = a.id AND c.type = 'collection' AND c.gone_since IS NULL`+cCond+`
		    JOIN items i ON i.collection_id = c.id AND i.type = 'movie'`+iCond+`)
		SELECT r.id FROM reached r JOIN items i ON i.id = r.id AND i.gone_since IS NULL`+iCond+`
		ORDER BY r.ord, i.season_number = 0, i.season_number, `+episodePlace("i")+`, COALESCE(i.absolute_number, 0),
		  i.release_date, i.sort_title, i.id`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	seen := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// RestoreStates writes states as they are given, for Undo
// (docs/04-api.md, section 7.7). The state of an item that no longer
// exists, is gone, or is hidden under acc is skipped, and one that equals
// what is stored is not written. A later state of the same item wins.
// ErrNoState: a state is for a visible item that is not a film or an episode.
// A state's file is written when it is one of the item's visible files;
// a FileID of 0, or of a file that is not the item's now, keeps the file
// the stored state has.
//
// With ifSeq, an item whose stored state was written after that sequence
// value, by a playback or a mark since, is left as it is, and its id is
// returned, in the order the items first come in states. Without it every
// state is written, whatever happened since.
func (d *DB) RestoreStates(ctx context.Context, userID int64, states []State, ifSeq *int64, acc Access) ([]int64, error) {
	var skipped []int64
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		skipped = nil
		last := map[int64]int{}
		var ids []int64
		for i, s := range states {
			if _, ok := last[s.ItemID]; !ok {
				ids = append(ids, s.ItemID)
			}
			last[s.ItemID] = i
		}
		types, err := tx.typesOf(ctx, ids, acc)
		if err != nil {
			return err
		}
		cur, err := statesOf(ctx, tx.tx, userID, ids, AllAccess())
		if err != nil {
			return err
		}
		files, err := tx.filesOf(ctx, ids, acc)
		if err != nil {
			return err
		}
		var changed map[int64]bool
		if ifSeq != nil {
			if changed, err = tx.changedSince(ctx, userID, ids, *ifSeq); err != nil {
				return err
			}
		}
		var next []State
		for _, id := range ids {
			typ, ok := types[id]
			if !ok {
				continue
			}
			if typ != "movie" && typ != "episode" && typ != "video" {
				return ErrNoState
			}
			if changed[id] {
				skipped = append(skipped, id)
				continue
			}
			s, was := states[last[id]], stateOr(cur, id)
			if !files[[2]int64{id, s.FileID}] {
				s.FileID = was.FileID
			}
			if s != was {
				next = append(next, s)
			}
		}
		return tx.putStates(ctx, userID, next)
	})
	if err != nil {
		if errors.Is(err, ErrNoState) {
			return nil, err
		}
		return nil, fmt.Errorf("db: restore watch state: %w", err)
	}
	return skipped, nil
}

// changedSince says which of a user's states of ids were written after the
// sequence value seq.
func (t *Tx) changedSince(ctx context.Context, userID int64, ids []int64, seq int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := t.tx.QueryContext(ctx, `SELECT item_id FROM user_state
		WHERE user_id = ? AND updated_seq > ? AND item_id IN (SELECT value FROM json_each(?))`, userID, seq, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// filesOf reads which visible files play each item of ids, as pairs of an item
// and a file.
func (t *Tx) filesOf(ctx context.Context, ids []int64, acc Access) (map[[2]int64]bool, error) {
	out := map[[2]int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	query := `SELECT item_id, file_id FROM item_files WHERE item_id IN (SELECT value FROM json_each(?))`
	if !acc.All() {
		query = `SELECT l.item_id, l.file_id FROM item_files l JOIN files f ON f.id = l.file_id JOIN roots r ON r.id = f.root_id
			WHERE l.item_id IN (SELECT value FROM json_each(?))` + acc.and("r.library_id")
	}
	rows, err := t.tx.QueryContext(ctx, query, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pair [2]int64
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			return nil, err
		}
		out[pair] = true
	}
	return out, rows.Err()
}

// typesOf reads the type of each item of ids that exists, is not gone,
// and is visible under acc.
func (t *Tx) typesOf(ctx context.Context, ids []int64, acc Access) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := t.tx.QueryContext(ctx, `SELECT id, type FROM items WHERE id IN (SELECT value FROM json_each(?)) AND gone_since IS NULL`+acc.and("library_id"), string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var typ string
		if err := rows.Scan(&id, &typ); err != nil {
			return nil, err
		}
		out[id] = typ
	}
	return out, rows.Err()
}

// Unplayed counts the episodes that a user has not played: for each
// series of series, those outside the specials and with a number, which
// are the ones Next up goes through (D51), and for each season of seasons,
// all of its own (docs/04-api.md, section 2.1). An id that is missing from
// the map has none.
func (d *DB) Unplayed(ctx context.Context, userID int64, series, seasons []int64, acc Access) (map[int64]int, error) {
	out := map[int64]int{}
	for _, q := range []struct {
		ids   []int64
		query string
	}{
		{series, `SELECT e.series_id, count(*) FROM items e
			WHERE e.series_id IN (SELECT value FROM json_each(?)) AND e.type = 'episode' AND e.season_number > 0
			  AND e.episode_number IS NOT NULL AND e.gone_since IS NULL` + acc.and("e.library_id") + ` AND NOT EXISTS (SELECT 1 FROM user_state s WHERE s.user_id = ? AND s.item_id = e.id AND s.played = 1)
			GROUP BY e.series_id`},
		{seasons, `SELECT e.parent_id, count(*) FROM items e
			WHERE e.parent_id IN (SELECT value FROM json_each(?)) AND e.type = 'episode'
			  AND e.gone_since IS NULL` + acc.and("e.library_id") + ` AND NOT EXISTS (SELECT 1 FROM user_state s WHERE s.user_id = ? AND s.item_id = e.id AND s.played = 1)
			GROUP BY e.parent_id`},
	} {
		if len(q.ids) == 0 {
			continue
		}
		list, err := json.Marshal(q.ids)
		if err != nil {
			return nil, err
		}
		if err := d.countInto(ctx, out, q.query, string(list), userID); err != nil {
			return nil, fmt.Errorf("db: count unplayed: %w", err)
		}
	}
	return out, nil
}

// UnplayedByLibrary counts, for each visible library, the films and home videos
// a user has not played and the series with an episode the user has not
// played, outside the specials and with a number (docs/04-api.md, section
// 4.1).
func (d *DB) UnplayedByLibrary(ctx context.Context, userID int64, acc Access) (map[int64]int, error) {
	out := map[int64]int{}
	err := d.countInto(ctx, out, `SELECT i.library_id, count(*) FROM items i
		WHERE i.gone_since IS NULL`+acc.and("i.library_id")+` AND ((i.type IN ('movie', 'video')
		       AND NOT EXISTS (SELECT 1 FROM user_state s WHERE s.user_id = ?1 AND s.item_id = i.id AND s.played = 1))
		   OR (i.type = 'series'
		       AND EXISTS (SELECT 1 FROM items e WHERE e.series_id = i.id AND e.type = 'episode' AND e.season_number > 0
		                   AND e.episode_number IS NOT NULL AND e.gone_since IS NULL
		                   AND NOT EXISTS (SELECT 1 FROM user_state s WHERE s.user_id = ?1 AND s.item_id = e.id AND s.played = 1))))
		GROUP BY i.library_id`, userID)
	if err != nil {
		return nil, fmt.Errorf("db: count unplayed: %w", err)
	}
	return out, nil
}

// countInto runs a query of (id, count) rows into out.
func (d *DB) countInto(ctx context.Context, out map[int64]int, query string, args ...any) error {
	rows, err := d.r.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		out[id] = n
	}
	return rows.Err()
}

// Resume is where a series' Play button starts (docs/04-api.md,
// section 2.2).
type Resume struct {
	ID              int64
	Season, Episode int
	Unnumbered      bool  // an episode without a number (D51): Episode is 0
	PositionMS      int64 // 0 unless the episode is in progress
}

// ResumeOf finds where a user's Play on a visible series starts: the episode in
// progress, the one played last if several are; else the first episode
// after the one played most recently that is neither played nor started,
// as Next up finds it, with specials and episodes without a number being
// neither where it counts from nor what it offers (docs/03-data-model.md,
// section 6); else the first episode. False when the series has no visible episode.
func (d *DB) ResumeOf(ctx context.Context, userID, seriesID int64, acc Access) (Resume, bool, error) {
	return resumeOf(ctx, d.r, userID, seriesID, acc)
}

func resumeOf(ctx context.Context, q rowQuerier, userID, seriesID int64, acc Access) (Resume, bool, error) {
	var r Resume
	for _, step := range []struct {
		query    string
		position bool
	}{
		{`SELECT e.id, e.season_number, COALESCE(e.episode_number, 0), e.episode_number IS NULL, s.position_ms FROM user_state s JOIN items e ON e.id = s.item_id
			WHERE s.user_id = ?1 AND e.series_id = ?2 AND e.type = 'episode' AND e.gone_since IS NULL` + acc.and("e.library_id") + ` AND s.played = 0 AND s.position_ms > 0
			ORDER BY s.last_played_at DESC, e.season_number DESC, ` + episodePlace("e") + ` DESC LIMIT 1`, true},
		{`WITH last(s, n) AS (
			  SELECT e.season_number, e.episode_number FROM user_state us JOIN items e ON e.id = us.item_id
			  WHERE us.user_id = ?1 AND e.series_id = ?2 AND e.type = 'episode' AND us.played = 1
			    AND e.season_number > 0 AND e.episode_number IS NOT NULL AND e.gone_since IS NULL` + acc.and("e.library_id") + `
			  ORDER BY us.last_played_at DESC, e.season_number DESC, e.episode_number DESC LIMIT 1)
			SELECT c.id, c.season_number, c.episode_number, 0 FROM items c
			WHERE c.series_id = ?2 AND c.type = 'episode' AND c.season_number > 0 AND c.episode_number IS NOT NULL
			  AND c.gone_since IS NULL` + acc.and("c.library_id") + `
			  AND (c.season_number, c.episode_number) > (SELECT COALESCE((SELECT s FROM last), 0), COALESCE((SELECT n FROM last), 0))
			  AND NOT EXISTS (SELECT 1 FROM user_state u WHERE u.user_id = ?1 AND u.item_id = c.id AND (u.played = 1 OR u.position_ms > 0))
			ORDER BY c.season_number, c.episode_number, COALESCE(c.absolute_number, 0), c.id LIMIT 1`, false},
		{`SELECT e.id, e.season_number, COALESCE(e.episode_number, 0), e.episode_number IS NULL FROM items e
			WHERE e.series_id = ?2 AND e.type = 'episode' AND e.gone_since IS NULL` + acc.and("e.library_id") + `
			ORDER BY e.season_number = 0, e.season_number, ` + episodePlace("e") + `, COALESCE(e.absolute_number, 0), e.sort_title, e.id LIMIT 1`, false},
	} {
		row := q.QueryRowContext(ctx, step.query, userID, seriesID)
		var err error
		if step.position {
			err = row.Scan(&r.ID, &r.Season, &r.Episode, &r.Unnumbered, &r.PositionMS)
		} else {
			err = row.Scan(&r.ID, &r.Season, &r.Episode, &r.Unnumbered)
		}
		if err == nil {
			return r, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Resume{}, false, fmt.Errorf("db: find where a series resumes: %w", err)
		}
	}
	return Resume{}, false, nil
}
