// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"
)

// A title that is moved in parts (docs/06-library-and-metadata.md, section
// 5, "A title moved in parts"; docs/08-decisions.md, D124). The first
// files that arrive at the new folder make a new title there, since the
// old one still has files at the folder it had. items.split_from says
// which title the new one was made of files of. Once the last of the old
// title's files is in the folder too, the old title takes it, with its id
// and all that hangs on it, unless something of a person's hangs on the
// new one.

// origin is what the files of a title that a build makes say of where
// they came from.
type origin struct {
	// from is the title whose files they were, or that the titles whose
	// files they were were all split from, where a title is made of them
	// that was not there; or 0.
	from int64
	// mixed is set where they were of titles that have nothing to do with
	// each other.
	mixed bool
	// players are the other titles whose files they were.
	players []int64
}

// parts finds, before the titles of a build are numbered and matched,
// where each was split from, and which of them give their folder to the
// title they were split from (yields), as givesWay then says to both
// number and apply, so that the two name one title.
func (b *builder) parts(films []DesiredFilm, series []DesiredSeries) error {
	wanted := map[string]bool{}
	for _, f := range films {
		wanted[keyOf(f.typ(), f.RootID, f.Key)] = true
	}
	for _, s := range series {
		wanted[keyOf("series", s.RootID, s.Key)] = true
	}
	b.origins, b.wrong = map[string]origin{}, map[int64]bool{}
	b.yields, b.first = maps.Clone(b.yields), maps.Clone(b.first)
	if b.yields == nil {
		b.yields = map[int64]bool{}
	}
	if b.first == nil {
		b.first = map[int64]bool{}
	}
	for _, f := range films {
		if f.Video {
			// A home video is one file.
			continue
		}
		if err := b.partOf("movie", f.RootID, f.Key, idsOf(f.Files), wanted); err != nil {
			return err
		}
	}
	for _, s := range series {
		var files []int64
		for _, ep := range s.Episodes {
			files = append(files, idsOf(ep.Files)...)
		}
		if err := b.partOf("series", s.RootID, s.Key, files, wanted); err != nil {
			return err
		}
	}
	return nil
}

// partOf is parts for one title.
func (b *builder) partOf(typ string, root int64, key string, files []int64, wanted map[string]bool) error {
	k := keyOf(typ, root, key)
	e := b.byKey[k]
	have, players := map[int64]bool{}, map[int64]*existing{}
	for _, f := range files {
		have[f] = true
		if p := b.items[b.itemOf[f]]; p != nil {
			if p = b.titleOf(p); p != nil && p != e {
				players[p.id] = p
			}
		}
	}
	if len(players) == 0 {
		return nil
	}
	ids := slices.Sorted(maps.Keys(players))
	b.origins[k] = origin{players: ids}

	// Of titles that were split from each other, and whose files are all
	// here now, the first of them takes the folder before the others.
	before := map[int64][]int64{}
	for _, id := range ids {
		if players[id].split == 0 {
			continue
		}
		list, err := b.before(players[id])
		if err != nil {
			return err
		}
		before[id] = list
	}
	comes := func(p *existing) bool {
		return p.typ == typ && !p.gone && p.lowest != 0 && have[p.lowest] && !wanted[keyOf(p.typ, p.rootID, p.key)] && !(p.foreign && p.outside)
	}
	for _, id := range ids {
		// The farthest back of those that come here with it.
		for _, o := range slices.Backward(before[id]) {
			if p := players[o]; p != nil && comes(p) {
				b.first[o] = true
				break
			}
		}
	}

	if e == nil {
		// A new title, or one that is taken back: it was split from the
		// nearest title that all of them are or were split from.
		for _, id := range append([]int64{ids[0]}, before[ids[0]]...) {
			if slices.ContainsFunc(ids, func(o int64) bool { return o != id && !slices.Contains(before[o], id) }) {
				continue
			}
			// A title that is read apart from the one that the folder above
			// it was, as once a stray video is gone, was not moved.
			if p := b.items[id]; p != nil && (p.typ == "video" || (p.rootID == root && strings.HasPrefix(key, p.key+"/"))) {
				return nil
			}
			b.origins[k] = origin{from: id, players: ids}
			return nil
		}
		b.origins[k] = origin{mixed: true, players: ids}
		return nil
	}
	if e.split == 0 {
		// Copies may have made it, whose originals no scan has found gone
		// yet, while another file of theirs came itself.
		if len(ids) != 1 || players[ids[0]].typ != typ {
			return nil
		}
		ok, err := b.tx.splitByCopies(b.ctx, ids[0], e.id)
		if err != nil || !ok {
			return err
		}
		e.split = ids[0]
	}
	chain, err := b.before(e)
	if err != nil {
		return err
	}
	if ok, err := b.partsOfOne(e, ids); err != nil || !ok {
		return err
	}
	for _, id := range slices.Backward(chain) {
		p := players[id]
		if p == nil || !comes(p) {
			continue
		}
		var holds, other bool
		if err := b.tx.tx.QueryRowContext(b.ctx, `SELECT `+holdsItself+`, i.match_state = 'matched' AND EXISTS (SELECT 1 FROM external_ids x
			  JOIN external_ids y ON y.provider = x.provider AND y.value <> x.value WHERE x.item_id = i.id AND y.item_id = ?2)
			FROM items i WHERE i.id = ?1 AND i.gone_since IS NULL`, e.id, id).Scan(&holds, &other); err != nil {
			return err
		}
		// One that was matched as another title, in a folder of another
		// name, was taken out of a folder that held both.
		if holds || (other && path.Base(e.key) != path.Base(p.key)) {
			return nil
		}
		b.yields[e.id], b.first[id] = true, true
		if other {
			b.wrong[e.id] = true
		}
		return nil
	}
	return nil
}

// partsOfOne reports whether some titles and one that is there are all
// parts of one: each was split from it, it from each, or both from one
// other. Such a title brings its files along to the one that is there.
func (b *builder) partsOfOne(e *existing, ids []int64) (bool, error) {
	chain, err := b.before(e)
	if err != nil {
		return false, err
	}
	chain = append(chain, e.id)
	for _, id := range ids {
		of := []int64{id}
		if p := b.items[id]; p != nil {
			more, err := b.before(p)
			if err != nil {
				return false, err
			}
			of = append(of, more...)
		}
		if !slices.ContainsFunc(of, func(o int64) bool { return slices.Contains(chain, o) }) {
			return false, nil
		}
	}
	return true, nil
}

// partOfPlayer reports whether a gone title was split from the one that
// plays a file now: it gave its folder up to that one, and does not come
// back in its stead.
func (b *builder) partOfPlayer(e *existing, file int64) (bool, error) {
	p := b.items[b.itemOf[file]]
	if p == nil || e.split == 0 {
		return false, nil
	}
	if p = b.titleOf(p); p == nil {
		return false, nil
	}
	chain, err := b.before(e)
	return slices.Contains(chain, p.id), err
}

// before gives the titles that a title was split from: the one, the one
// that was split from, and so on.
func (b *builder) before(e *existing) ([]int64, error) {
	var out []int64
	for id := e.split; id != 0 && id != e.id && !slices.Contains(out, id); {
		out = append(out, id)
		if p := b.items[id]; p != nil {
			id = p.split
			continue
		}
		next, err := b.tx.splitFrom(b.ctx, id)
		if err != nil {
			return nil, err
		}
		id = next
	}
	return out, nil
}

// splitFrom gives the title that a title was split from, or 0.
func (t *Tx) splitFrom(ctx context.Context, id int64) (int64, error) {
	var from int64
	err := t.tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT split_from FROM items WHERE id = ?), 0)`, id).Scan(&from)
	return from, err
}

// split writes where a title was split from, once the build has written
// the title itself. fresh says that it was not there before. It is no
// client's to know, so it is written without a stamp, and is no change.
func (b *builder) split(e *existing, fresh bool, id int64, typ string, root int64, key string) error {
	k := keyOf(typ, root, key)
	if had := b.byKey[k]; had != nil && had != e && b.yields[had.id] {
		// It took the folder of one that was split from it: what was split
		// from that one was split from it, but for what it was itself split
		// from, where the folder is taken for another reason (follow).
		chain, err := b.tx.chainOf(b.ctx, id)
		if err != nil {
			return err
		}
		if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET split_from = ?2 WHERE split_from = ?1 AND id <> ?2
			AND id NOT IN (SELECT value FROM json_each(?3))`, had.id, id, listOf(slices.Values(chain))); err != nil {
			return err
		}
	}
	o := b.origins[k]
	var was int64
	if e != nil {
		was = e.split
	}
	now := was
	switch {
	case fresh && o.from != 0 && o.from != id:
		// One that is taken back with a file of a title that was split from
		// it is not split from that one.
		chain, err := b.tx.chainOf(b.ctx, o.from)
		if err != nil {
			return err
		}
		if !slices.Contains(chain, id) {
			now = o.from
		}
	case fresh && o.mixed:
		now = 0
	case !fresh && was != 0:
		// Files of a title that has nothing to do with the one it was split
		// from came in, here or as its folder was renamed: it is no part of
		// that one any more. Nor is it where it took the folder of a title
		// that had files of its own before it came (follow).
		ok, err := b.partsOfOne(e, o.players)
		if err != nil {
			return err
		}
		if had := b.byKey[k]; !ok || (had != nil && had != e && b.older[had.id]) {
			now = 0
		}
	}
	if now == was {
		return nil
	}
	_, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET split_from = ? WHERE id = ?`, nullInt(now), id)
	return err
}

// splitByCopies says of a title that copies of another's files made that
// it was split from that one, and reports whether it did: the files of
// that title take the places of the copies (Reunite), and it may have
// others still that are on their way. Files that came with the copies or
// after them, such as a new episode, change nothing. One that was there
// before them makes it a title of its own.
func (t *Tx) splitByCopies(ctx context.Context, from, id int64) (bool, error) {
	plays, err := t.filesOfTitles(ctx, []int64{from, id})
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(plays[id], func(f print) bool { return copyOf([]print{f}, plays[from]) }) || hadBefore(plays[id], plays[from]) {
		return false, nil
	}
	// Nor is a title split from one that was split from it.
	if chain, err := t.chainOf(ctx, from); err != nil || slices.Contains(chain, id) {
		return false, err
	}
	r, err := t.tx.ExecContext(ctx, `UPDATE items SET split_from = ?2 WHERE id = ?1 AND split_from IS NULL AND gone_since IS NULL AND type IN ('movie', 'series')
		AND EXISTS (SELECT 1 FROM items o WHERE o.id = ?2 AND o.type = items.type)`, id, from)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// chainOf gives the titles that a title was split from, as before does,
// outside a build. A title that the records say was split from itself is
// in its own chain.
func (t *Tx) chainOf(ctx context.Context, id int64) ([]int64, error) {
	var out []int64
	for next := id; ; {
		from, err := t.splitFrom(ctx, next)
		if err != nil || from == 0 || slices.Contains(out, from) {
			return out, err
		}
		out, next = append(out, from), from
	}
}

// joinSplits says of what was split from items that are about to be
// deleted, those that a query gives the ids of, that it was split from
// what those were split from. What was split from nothing that stays keeps
// the id of the first of them, which no other title ever has: two that were
// split from it are parts of it still.
func (t *Tx) joinSplits(ctx context.Context, items string, args ...any) error {
	rows, err := t.tx.QueryContext(ctx, `SELECT id FROM items WHERE split_from IS NOT NULL AND id IN (`+items+`)`, args...)
	if err != nil {
		return err
	}
	going, err := idSet(rows)
	if err != nil || len(going) == 0 {
		return err
	}
	rows, err = t.tx.QueryContext(ctx, `SELECT id FROM items WHERE split_from IN (SELECT value FROM json_each(?))`, listOf(maps.Keys(going)))
	if err != nil {
		return err
	}
	parts, err := idSet(rows)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(parts)) {
		if going[id] {
			continue
		}
		chain, err := t.chainOf(ctx, id)
		if err != nil {
			return err
		}
		// The first that stays. Every chain ends at one, but for that of a
		// title that the records say was split from itself: it has none.
		var from any
		for _, of := range chain {
			if !going[of] && of != id {
				from = of
				break
			}
		}
		if _, err := t.tx.ExecContext(ctx, `UPDATE items SET split_from = ? WHERE id = ?`, from, id); err != nil {
			return err
		}
	}
	return nil
}
