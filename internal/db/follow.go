// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/gureetk/runnel/internal/model"
)

// A folder that is taken out of its library (docs/06-library-and-metadata.md,
// section 2.1, "A folder taken out"). Its files go with it, and so do the
// items they make, with everyone's watch state. But a folder is mostly
// taken out because its disk is retired, once its files were moved into
// another folder. A scan takes nothing from a folder that lists empty,
// since a disk that is not mounted lists empty too. The admin who takes
// the folder out says that it is gone. So each file that an item plays is
// given the place of the same file elsewhere first, the items are built
// so that they follow, and only then does the folder go.

// ErrFollowHeld is returned for a folder that is taken out while the
// build in which its titles would follow their files is held where the
// files are now (D59). Nothing is changed.
var ErrFollowHeld = errors.New("db: the titles of the folder cannot follow their files to where a build is held")

// ErrFollowAstray is returned for a folder that is taken out while its
// files lie where they are not read as the titles they were: several films
// as one, or the episodes of several series as one series' versions, as
// when a stray video lies beside their folders, so that one would take
// what was watched of every other; or as no title at all, as episodes
// that lie loose. Nothing is changed.
var ErrFollowAstray = errors.New("db: files of the folder are not read as the titles they were where they are now")

// Planner says what a library's files make: its films and its series. The
// library package plans, and this package writes. films gives the films
// that play any of some files, each with every file it plays.
type Planner func(lib model.Library, files []LibraryFile, films func(files []int64) (map[int64][]int64, error), now int64) ([]DesiredFilm, []DesiredSeries, error)

// Follow is how the titles of folders that are taken out of a library
// follow their files.
type Follow struct {
	// Found are files of those folders, each with the file elsewhere that
	// has its size and its fingerprint: those to take first come first.
	// Of identical files of which fewer are elsewhere, a later one may
	// name a file that an earlier one names.
	Found []Reunion
	// Plan and SortTitle are what BuildItems is given by a build.
	Plan      Planner
	SortTitle func(string) string
	// Locked are the libraries whose build locks the caller holds.
	Locked []int64
}

// NotLocked is the error for folders that are taken out while the caller
// does not hold the build locks of every library that this writes to: the
// one that loses the folders, and those that the files of titles that
// follow them are in now. It lists them all. A build of one of them that read its files
// before the change would write after it what they made then. Nothing is
// changed.
type NotLocked struct{ Libraries []int64 }

func (n NotLocked) Error() string {
	return fmt.Sprintf("db: titles follow their files while the build locks of libraries %v are not all held", n.Libraries)
}

// Followed is what came of it.
type Followed struct {
	Files int // the files that were found elsewhere
	// Libraries are those whose folders the files are in, in id order:
	// each was built, and is to be scanned.
	Libraries []int64
}

// PlayedIn lists the files of some folders that an item plays and that
// have a fingerprint, missing or not: those that hold what a person did
// first, and then in id order.
func (d *DB) PlayedIn(ctx context.Context, roots []int64) ([]Orphan, error) {
	return d.orphans(ctx, `f.root_id IN (SELECT value FROM json_each(?))`, listOf(slices.Values(roots)))
}

// awaiting is the SQL for the files that are outside some folders, given
// as JSON, and that titles of those folders play: a scan found them where
// they were moved to, and no build has let their titles follow yet, since
// it is held, or is still to come. One that a later scan did not find there
// is among them: its title is kept with it, as a build would keep it.
const awaiting = `SELECT l.file_id FROM items i JOIN item_files l ON l.item_id = i.id JOIN files f ON f.id = l.file_id
	WHERE i.gone_since IS NULL
	  AND (i.root_id IN (SELECT value FROM json_each(?1))
	    OR i.series_id IN (SELECT id FROM items WHERE type = 'series' AND root_id IN (SELECT value FROM json_each(?1))))
	  AND f.root_id NOT IN (SELECT value FROM json_each(?1))`

// watchedItems are the items that a person has watched, in part or whole.
// A row may say that nothing was: a title marked played and unplayed again.
const watchedItems = `(SELECT item_id FROM user_state WHERE played = 1 OR position_ms > 0 OR play_count > 0)`

// holdsItself is the SQL for whether something of a person's hangs on the
// film, series or home video i itself: watch state, a place on My list,
// track choices, or a match made or refused by hand.
const holdsItself = `(i.id IN ` + watchedItems + ` OR i.id IN (SELECT item_id FROM user_list WHERE listed_at IS NOT NULL)
	OR i.id IN (SELECT series_id FROM series_prefs WHERE sub_mode IS NOT NULL)
	OR i.id IN (SELECT n.series_id FROM season_prefs p JOIN items n ON n.id = p.season_id WHERE p.sub_mode IS NOT NULL)
	OR ` + byHand + `)`

// byHand is the SQL for whether the title i was matched, or left
// unmatched, by hand.
const byHand = `(i.match_state IN ('manual', 'ignored') OR (i.root_id, i.path_key) IN (SELECT root_id, path_key FROM overrides))`

// follow gives the files of folders that are about to go the places of
// the same files elsewhere, and builds the libraries those lie in, so
// that the items follow. It is part of the transaction that removes the
// folders: either all of it is done or nothing.
//
// A scan gives the files of a title the places of their copies as a whole
// or not at all (Reunite), and never that of a copy that a person touched,
// since both can wait and both stay. Here nothing can: what does not
// follow is deleted in the next step. So each file goes by itself: one
// that is found nowhere else stays, goes with its folder, and holds back
// no other. And where a person touched a title and its copy, one of the
// two is kept with what was done with either:
//
//   - The title of the folder takes the place of the one its copies made,
//     with its id and its match, also where that one plays other files
//     by now (a new episode, a better version).
//   - That one stays as it is where its match was made or refused by
//     hand, which is the later word; where it is of another type; where
//     the title was left unmatched and another library matched its own;
//     and where no person did anything with the title, if anyone did with
//     the copies' or it has files of its own.
//
// What people did with an item that goes is then given to the one that
// plays its file (inherit).
func (t *Tx) follow(ctx context.Context, id int64, roots []int64, f Follow, now int64) (Followed, error) {
	var res Followed
	leaving := map[int64]bool{}
	for _, r := range roots {
		leaving[r] = true
	}
	rows, err := t.tx.QueryContext(ctx, awaiting, listOf(slices.Values(roots)))
	if err != nil {
		return res, err
	}
	moved, err := idSet(rows)
	if err != nil {
		return res, err
	}
	ids := maps.Clone(moved)
	for _, r := range f.Found {
		ids[r.Missing], ids[r.Copy] = true, true
	}
	files, err := t.followFiles(ctx, ids)
	if err != nil {
		return res, err
	}

	type pair struct {
		r    Reunion
		x, y followFile
	}
	var pairs []pair
	named, titles := map[int64]bool{}, map[int64]bool{}
	for _, r := range f.Found {
		x, okX := files[r.Missing]
		y, okY := files[r.Copy]
		// What was found was found before this transaction began.
		if !okX || !okY || named[x.id] || !leaving[x.root] || leaving[y.root] ||
			x.kind != "video" || y.kind != "video" || x.title == 0 || y.title == x.title ||
			x.fingerprint == "" || x.size != y.size || (y.fingerprint != "" && y.fingerprint != x.fingerprint) {
			continue
		}
		named[x.id] = true
		titles[x.title], titles[y.title] = true, true
		pairs = append(pairs, pair{r, x, y})
	}
	if len(pairs) == 0 && len(moved) == 0 {
		return res, nil
	}
	for file := range moved {
		titles[files[file].title] = true
	}
	delete(titles, 0)
	about, err := t.followTitles(ctx, titles)
	if err != nil {
		return res, err
	}
	plays, err := t.filesOfTitles(ctx, slices.Sorted(maps.Keys(titles)))
	if err != nil {
		return res, err
	}
	copies := map[[2]int64]bool{} // asked once for two titles, not for each file
	allCopies := func(x, y int64) bool {
		k := [2]int64{x, y}
		is, ok := copies[k]
		if !ok {
			is = copyOf(plays[y], plays[x])
			copies[k] = is
		}
		return is
	}
	stays := func(x, y int64) bool {
		a, b := about[x], about[y]
		switch {
		case y == 0:
			return false
		case a.typ != b.typ, b.hand, a.state == "ignored" && b.state == "matched" && a.library != b.library:
			return true
		case !a.holds:
			return b.holds || !allCopies(x, y)
		}
		return false
	}

	// at is where each file's place is once the files have taken those of
	// their copies: the file that is there then.
	at := map[int64]int64{}
	for file := range moved {
		at[file] = file
	}
	var places []placed
	yields, first, older := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
	asked := map[[2]int64]bool{} // the titles that older was asked of
	for _, p := range pairs {
		if _, taken := at[p.y.id]; taken || stays(p.x.title, p.y.title) {
			continue
		}
		at[p.x.id], at[p.y.id] = p.x.id, p.x.id
		places = append(places, placed{p.x.id, p.y.id, p.y.root, p.y.rel, p.y.kind, p.y.missing, p.r})
		if p.y.title != 0 {
			yields[p.y.title] = true
			if k := [2]int64{p.x.title, p.y.title}; !asked[k] {
				asked[k] = true
				older[p.y.title] = older[p.y.title] || hadBefore(plays[p.y.title], plays[p.x.title])
			}
		}
		if about[p.x.title].hand {
			first[p.x.title] = true
		}
	}
	// A title that gives its folder up may play other files too, and what
	// was watched of those goes with them.
	for title := range yields {
		for _, f := range plays[title] {
			if _, ok := at[f.id]; !ok {
				at[f.id] = f.id
			}
		}
	}
	for _, p := range pairs {
		if _, ok := at[p.y.id]; !ok {
			at[p.y.id] = p.y.id
		}
		if _, ok := at[p.x.id]; !ok {
			at[p.x.id] = at[p.y.id]
		}
	}
	res.Files = len(pairs) + len(moved)

	// Where each lies, for the libraries to build and what may be held.
	libraries := map[int64]bool{}
	where := Scope{}
	for _, p := range pairs {
		where.Add(p.y.root, Top(p.y.rel))
		libraries[p.y.library] = true
	}
	for file := range moved {
		where.Add(files[file].root, Top(files[file].rel))
		libraries[files[file].library] = true
	}

	need := maps.Clone(libraries)
	need[id] = true
	for l := range need {
		if !slices.Contains(f.Locked, l) {
			return res, NotLocked{slices.Sorted(maps.Keys(need))}
		}
	}

	before, err := t.playersAt(ctx, maps.Keys(at))
	if err != nil {
		return res, err
	}
	if err := t.stateFiles(ctx, at); err != nil {
		return res, err
	}
	if len(places) > 0 {
		items, err := t.takePlaces(ctx, places)
		if err != nil {
			return res, err
		}
		if err := t.stampWithParents(ctx, items); err != nil {
			return res, err
		}
	}

	// The builds stamp what hangs on a title that they take into another
	// library, and the stamps say what a person did last.
	acts, err := t.actsOnTitles(ctx)
	if err != nil {
		return res, err
	}

	// An item follows its files while it still plays them, so the other
	// libraries that hold files now are built first (scan.Scanner).
	res.Libraries = slices.Sorted(maps.Keys(libraries))
	order := slices.DeleteFunc(slices.Clone(res.Libraries), func(l int64) bool { return l == id })
	if libraries[id] {
		order = append(order, id)
	}
	for _, l := range order {
		b := builder{leaving: leaving, yields: yields, given: yields, older: older, first: first}
		left, err := t.buildFollowing(ctx, l, &b, f, now)
		if err != nil {
			return res, err
		}
		for root, tops := range where {
			for _, top := range tops {
				if left.Has(root, top) {
					return res, ErrFollowHeld
				}
			}
		}
	}
	return res, t.inherit(ctx, before, at, leaving, about, acts)
}

// player is the item that plays a file, and its title: itself, or an
// episode's series.
type player struct {
	item, title int64
	typ         string // the title's
	root        int64  // the title's
	named       string // the title's name and year
	name        string // those, and an episode's number
}

// playersAt gives the items that play some files.
func (t *Tx) playersAt(ctx context.Context, files iter.Seq[int64]) (map[int64]player, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT l.file_id, i.id, s.id, s.type, s.root_id, s.title, COALESCE(s.year, 0),
		  CASE WHEN i.type <> 'episode' THEN '' WHEN i.episode_number IS NULL THEN i.title
		    ELSE COALESCE(i.season_number, 0) || '/' || i.episode_number || '/' || COALESCE(i.absolute_number, 0) END
		FROM item_files l JOIN items i ON i.id = l.item_id JOIN items s ON s.id = COALESCE(i.series_id, i.id)
		WHERE i.gone_since IS NULL AND l.file_id IN (SELECT value FROM json_each(?))`, listOf(files))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]player{}
	for rows.Next() {
		var file int64
		var p player
		var title, number string
		var year int
		if err := rows.Scan(&file, &p.item, &p.title, &p.typ, &p.root, &title, &year, &number); err != nil {
			return nil, err
		}
		p.named = fmt.Sprintf("%s (%d)", strings.ToLower(title), year)
		p.name = p.named + " " + number
		out[file] = p
	}
	return out, rows.Err()
}

// inherit gives what people did with the items that went to those that
// play their files now: watch state and, for films, series and home
// videos, places on My list and track choices. before are the items that
// played the files before the build, and at says which file is in the
// place of each now. Items left in the folders that are about to go go
// too.
func (t *Tx) inherit(ctx context.Context, before map[int64]player, at map[int64]int64, leaving map[int64]bool, about map[int64]followTitle, acts titleActs) error {
	after, err := t.playersAt(ctx, maps.Values(at))
	if err != nil {
		return err
	}
	old := map[int64]bool{}
	for _, p := range before {
		old[p.item], old[p.title] = true, true
	}
	rows, err := t.tx.QueryContext(ctx, `SELECT i.id FROM items i JOIN items s ON s.id = COALESCE(i.series_id, i.id)
		WHERE i.gone_since IS NULL AND i.id IN (SELECT value FROM json_each(?)) AND s.root_id NOT IN (SELECT value FROM json_each(?))`,
		listOf(maps.Keys(old)), listOf(maps.Keys(leaving)))
	if err != nil {
		return err
	}
	stay, err := idSet(rows)
	if err != nil {
		return err
	}

	// An item whose files play several items now is the one that plays the
	// most of them.
	items, titles := map[int64]map[int64]int{}, map[int64]map[int64]int{}
	count := func(m map[int64]map[int64]int, from, to int64) {
		if from == to || stay[from] {
			return
		}
		if m[from] == nil {
			m[from] = map[int64]int{}
		}
		m[from][to]++
	}
	// An item -> the films and episodes of the folders that it is made of
	// now, and whether any of their titles holds something.
	made, holds, other := map[int64]map[string]bool{}, map[int64]bool{}, map[int64]bool{}
	// The items of the folders that hold something: whether a title plays
	// one of their files now.
	read := map[int64]bool{}
	for file, p := range before {
		n, ok := after[at[file]]
		ok = ok && !leaving[n.root]
		if leaving[p.root] && about[p.title].holds {
			read[p.item] = read[p.item] || ok
		}
		if !ok {
			continue
		}
		count(items, p.item, n.item)
		count(titles, p.title, n.title)
		if leaving[p.root] {
			if made[n.item] == nil {
				made[n.item] = map[string]bool{}
			}
			made[n.item][p.name] = true
			holds[n.item] = holds[n.item] || about[p.title].holds
			other[n.item] = other[n.item] || p.typ != n.typ
		}
	}
	for item, names := range made {
		// One follows, and the others would go: as many as hold a build, or
		// the episodes that a film is made of now.
		if holds[item] && (len(names)-1 >= HoldTitles || (len(names) > 1 && other[item])) {
			return ErrFollowAstray
		}
	}
	for _, ok := range read {
		if !ok {
			return ErrFollowAstray
		}
	}
	most := func(m map[int64]map[int64]int) map[int64]int64 {
		out := map[int64]int64{}
		for from, to := range m {
			for _, id := range slices.Sorted(maps.Keys(to)) {
				if out[from] == 0 || to[id] > to[out[from]] {
					out[from] = id
				}
			}
		}
		return out
	}
	if err := t.inheritStates(ctx, most(items), after); err != nil {
		return err
	}
	was, is := map[int64]string{}, map[int64]string{}
	for _, p := range before {
		was[p.title] = p.named
	}
	for _, p := range after {
		is[p.title] = p.named
	}
	return t.inheritTitles(ctx, most(titles), acts, was, is)
}

// inheritStates adds the watch state of each item to that of another: the
// one that plays the file it was saved from, where that is known. Of one
// person's two the later holds, as it does when they watch a title again,
// with the plays of both. One that says nothing, as of a title marked
// played and then not, is not asked. after are the items that play the
// files now.
func (t *Tx) inheritStates(ctx context.Context, to map[int64]int64, after map[int64]player) error {
	ids := map[int64]bool{}
	for a, b := range to {
		ids[a], ids[b] = true, true
	}
	for _, p := range after {
		ids[p.item] = true
	}
	rows, err := t.tx.QueryContext(ctx, `SELECT user_id, item_id, position_ms, played, play_count, COALESCE(last_played_at, 0), COALESCE(file_id, 0)
		FROM user_state WHERE item_id IN (SELECT value FROM json_each(?)) ORDER BY user_id, item_id`, listOf(maps.Keys(ids)))
	if err != nil {
		return err
	}
	defer rows.Close()
	have, more := map[int64]map[int64]State{}, map[int64][]State{}
	for rows.Next() {
		var user int64
		var s State
		if err := rows.Scan(&user, &s.ItemID, &s.PositionMS, &s.Played, &s.PlayCount, &s.LastPlayedAt, &s.FileID); err != nil {
			return err
		}
		if target, goes := to[s.ItemID]; goes {
			if p, ok := after[s.FileID]; ok && to[p.item] == 0 {
				target = p.item
			}
			if s.Played || s.PositionMS > 0 || s.PlayCount > 0 {
				s.ItemID = target
				more[user] = append(more[user], s)
			}
			continue
		}
		if have[user] == nil {
			have[user] = map[int64]State{}
		}
		have[user][s.ItemID] = s
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, user := range slices.Sorted(maps.Keys(more)) {
		sum := map[int64]State{}
		for _, s := range more[user] {
			was, ok := sum[s.ItemID]
			if !ok {
				was, ok = have[user][s.ItemID]
			}
			if ok {
				last, other := s, was
				says := func(s State) bool { return s.Played || s.PositionMS > 0 }
				if says(was) && (!says(s) || was.LastPlayedAt > s.LastPlayedAt) {
					last, other = was, s
				}
				last.PlayCount += other.PlayCount
				s = last
			}
			sum[s.ItemID] = s
		}
		var states []State
		for _, id := range slices.Sorted(maps.Keys(sum)) {
			states = append(states, sum[id])
		}
		if err := t.putStates(ctx, user, states); err != nil {
			return err
		}
	}
	_, err = t.tx.ExecContext(ctx, `DELETE FROM user_state WHERE item_id IN (SELECT value FROM json_each(?))`, listOf(maps.Keys(to)))
	return err
}

// titleActs are the stamps of the rows of My list and of track choices, by
// person and title, or season: the order in which they were written.
type titleActs struct{ list, prefs, seasons map[[2]int64]int64 }

func (t *Tx) actsOnTitles(ctx context.Context) (titleActs, error) {
	read := func(query string) (map[[2]int64]int64, error) {
		rows, err := t.tx.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[[2]int64]int64{}
		for rows.Next() {
			var k [2]int64
			var seq int64
			if err := rows.Scan(&k[0], &k[1], &seq); err != nil {
				return nil, err
			}
			out[k] = seq
		}
		return out, rows.Err()
	}
	list, err := read(`SELECT user_id, item_id, updated_seq FROM user_list`)
	if err != nil {
		return titleActs{}, err
	}
	prefs, err := read(`SELECT user_id, series_id, updated_seq FROM series_prefs`)
	if err != nil {
		return titleActs{}, err
	}
	seasons, err := read(`SELECT user_id, season_id, updated_seq FROM season_prefs`)
	return titleActs{list, prefs, seasons}, err
}

// inheritTitles gives the places on My list and the track choices of each
// title to another. Of what one person did with several, the last holds,
// also where that was to take the title off My list, or to reset their
// choice. Of several places on the list the title keeps the newest. acts
// say what was last, from before the builds. Where another title goes into
// one, as a second film that was put into its folder, what was taken off
// or reset was that other title, and says nothing of this one: was has the
// titles' names before the builds, and is those they have now.
func (t *Tx) inheritTitles(ctx context.Context, to map[int64]int64, acts titleActs, was, is map[int64]string) error {
	ids := map[int64]bool{}
	for from, title := range to {
		ids[from], ids[title] = true, true
	}
	type row struct {
		user, item, seq int64
		at              sql.NullInt64 // on My list since, or a choice, or neither
	}
	// last gives the row that holds for each person and title that is kept,
	// and whether it is another title's.
	type key struct{ title, user int64 }
	last := func(acts map[[2]int64]int64, query string) (map[key]row, error) {
		rows, err := t.tx.QueryContext(ctx, query, listOf(maps.Keys(ids)))
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[key]row{}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.user, &r.item, &r.seq, &r.at); err != nil {
				return nil, err
			}
			if seq, ok := acts[[2]int64{r.user, r.item}]; ok {
				r.seq = seq
			}
			k := key{r.item, r.user}
			if title, ok := to[r.item]; ok {
				k.title = title
			}
			if name, ok := was[r.item]; ok && !r.at.Valid && name != is[k.title] {
				continue
			}
			was, ok := out[k]
			if ok && was.seq > r.seq {
				was, r = r, was
			}
			if ok && r.at.Valid && was.at.Valid {
				r.at.Int64 = max(r.at.Int64, was.at.Int64)
			}
			out[k] = r
		}
		return out, rows.Err()
	}
	inOrder := func(m map[key]row) []key {
		return slices.SortedFunc(maps.Keys(m), func(a, b key) int {
			return cmp.Or(cmp.Compare(a.title, b.title), cmp.Compare(a.user, b.user))
		})
	}

	// Before the series' own, which tell when one was chosen for.
	if err := t.inheritSeasons(ctx, to, acts, was, is); err != nil {
		return err
	}

	listed, err := last(acts.list, `SELECT user_id, item_id, updated_seq, listed_at FROM user_list
		WHERE item_id IN (SELECT value FROM json_each(?)) ORDER BY user_id, item_id`)
	if err != nil {
		return err
	}
	for _, k := range inOrder(listed) {
		r := listed[k]
		seq, err := t.Seq(ctx)
		if err != nil {
			return err
		}
		// What the title has already is not written again, nor is that
		// someone took another off who never listed this one.
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO user_list (user_id, item_id, listed_at, updated_seq)
			SELECT ?1, ?2, ?3, ?4 WHERE ?3 IS NOT NULL OR EXISTS (SELECT 1 FROM user_list WHERE user_id = ?1 AND item_id = ?2)
			ON CONFLICT (user_id, item_id) DO UPDATE SET listed_at = excluded.listed_at, updated_seq = excluded.updated_seq
			  WHERE user_list.listed_at IS NOT excluded.listed_at`, k.user, k.title, r.at, seq); err != nil {
			return err
		}
	}

	chosen, err := last(acts.prefs, `SELECT user_id, series_id, updated_seq, CASE WHEN sub_mode IS NOT NULL THEN 1 END FROM series_prefs
		WHERE series_id IN (SELECT value FROM json_each(?)) ORDER BY user_id, series_id`)
	if err != nil {
		return err
	}
	for _, k := range inOrder(chosen) {
		r := chosen[k]
		if r.item == k.title {
			continue
		}
		var series bool
		if err := t.tx.QueryRowContext(ctx, `SELECT type = 'series' FROM items WHERE id = ? AND gone_since IS NULL`, k.title).Scan(&series); err != nil {
			return err
		}
		if !series {
			continue
		}
		seq, err := t.Seq(ctx)
		if err != nil {
			return err
		}
		if _, err := t.tx.ExecContext(ctx, `DELETE FROM series_prefs WHERE user_id = ? AND series_id = ?`, k.user, k.title); err != nil {
			return err
		}
		if _, err := t.tx.ExecContext(ctx, `UPDATE series_prefs SET series_id = ?, updated_seq = ? WHERE user_id = ? AND series_id = ?`,
			k.title, seq, k.user, r.item); err != nil {
			return err
		}
	}
	return nil
}

// inheritSeasons gives the track choices for the seasons of each series to
// the same seasons of another, as inheritTitles does with those for the
// series itself. Of one season's the last holds. A choice for a whole
// series, or its reset, ends those for its seasons (D110), and so it does
// here for those that were made before it for the seasons of the other.
func (t *Tx) inheritSeasons(ctx context.Context, to map[int64]int64, acts titleActs, was, is map[int64]string) error {
	ids := map[int64]bool{}
	for from, title := range to {
		ids[from], ids[title] = true, true
	}
	title := func(series int64) int64 {
		if id, ok := to[series]; ok {
			return id
		}
		return series
	}
	type choice struct {
		user, series, season, seq int64
		number                    int
		Prefs
	}
	read := func(acts map[[2]int64]int64, query string) ([]choice, error) {
		rows, err := t.tx.QueryContext(ctx, query, listOf(maps.Keys(ids)))
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []choice
		for rows.Next() {
			var c choice
			var cur storedPrefs
			if err := rows.Scan(append([]any{&c.user, &c.series, &c.season, &c.number, &c.seq}, cur.dest()...)...); err != nil {
				return nil, err
			}
			c.Prefs = cur.prefs()
			of := c.season
			if of == 0 {
				of = c.series
			}
			if seq, ok := acts[[2]int64{c.user, of}]; ok {
				c.seq = seq
			}
			if name, ok := was[c.series]; ok && c.SubMode == "" && name != is[title(c.series)] {
				continue
			}
			out = append(out, c)
		}
		return out, rows.Err()
	}
	seasons, err := read(acts.seasons, `SELECT p.user_id, n.series_id, n.id, n.season_number, p.updated_seq, `+prefsColumns("p")+`
		FROM season_prefs p JOIN items n ON n.id = p.season_id
		WHERE n.series_id IN (SELECT value FROM json_each(?)) AND n.season_number IS NOT NULL ORDER BY p.user_id, n.id`)
	if err != nil || len(seasons) == 0 {
		return err
	}
	whole, err := read(acts.prefs, `SELECT p.user_id, p.series_id, 0, 0, p.updated_seq, `+prefsColumns("p")+`
		FROM series_prefs p WHERE p.series_id IN (SELECT value FROM json_each(?)) ORDER BY p.user_id, p.series_id`)
	if err != nil {
		return err
	}
	// The choice for a season is stored for its series too, with one stamp.
	whole = slices.DeleteFunc(whole, func(w choice) bool {
		return slices.ContainsFunc(seasons, func(c choice) bool {
			return c.user == w.user && c.series == w.series && c.seq == w.seq && c.SubMode != "" && c.Prefs == w.Prefs
		})
	})
	type key struct {
		title, user int64
		number      int
	}
	last := map[key]choice{}
	for _, c := range seasons {
		k := key{title(c.series), c.user, c.number}
		if had, ok := last[k]; !ok || c.seq > had.seq {
			last[k] = c
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(last), func(a, b key) int {
		return cmp.Or(cmp.Compare(a.title, b.title), cmp.Compare(a.user, b.user), cmp.Compare(a.number, b.number))
	}) {
		c := last[k]
		if slices.ContainsFunc(whole, func(w choice) bool {
			return w.user == c.user && w.series != c.series && title(w.series) == k.title && w.seq > c.seq
		}) {
			c.Prefs = Prefs{}
		}
		var season int64
		err := t.tx.QueryRowContext(ctx, `SELECT id FROM items WHERE series_id = ? AND type = 'season' AND season_number = ? AND gone_since IS NULL`,
			k.title, k.number).Scan(&season)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := t.setPrefs(ctx, seasonPrefs, k.user, season, c.Prefs); err != nil {
			return err
		}
	}
	return nil
}

// stateFiles makes the watch states that were saved from files whose
// place another file has by now name that one: a position belongs to a
// version, and the version is there still.
func (t *Tx) stateFiles(ctx context.Context, at map[int64]int64) error {
	rows, err := t.tx.QueryContext(ctx, `SELECT DISTINCT file_id FROM user_state WHERE file_id IN (SELECT value FROM json_each(?))`, listOf(maps.Keys(at)))
	if err != nil {
		return err
	}
	saved, err := idSet(rows)
	if err != nil {
		return err
	}
	for _, file := range slices.Sorted(maps.Keys(saved)) {
		if at[file] == file {
			continue
		}
		rows, err := t.tx.QueryContext(ctx, `SELECT user_id, item_id FROM user_state WHERE file_id = ? ORDER BY user_id, item_id`, file)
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
			if _, err := t.tx.ExecContext(ctx, `UPDATE user_state SET file_id = ?, updated_seq = ? WHERE user_id = ? AND item_id = ?`,
				at[file], seq, s[0], s[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// buildFollowing builds a whole library from the files that are not in a
// folder that is about to go, in the transaction that removes it. It
// returns the top folders that the build held, and wrote nothing below.
func (t *Tx) buildFollowing(ctx context.Context, id int64, b *builder, f Follow, now int64) (Scope, error) {
	lib := model.Library{ID: id}
	if err := t.tx.QueryRowContext(ctx, `SELECT name, kind, profile FROM libraries WHERE id = ?`, id).
		Scan(&lib.Name, &lib.Kind, &lib.Profile); err != nil {
		return nil, err
	}
	roots := listOf(maps.Keys(b.leaving))
	rows, err := t.tx.QueryContext(ctx, `SELECT `+libraryFileColumns+` FROM files f JOIN roots r ON r.id = f.root_id
		WHERE r.library_id = ? AND f.kind = 'video' AND f.root_id NOT IN (SELECT value FROM json_each(?)) ORDER BY f.id`, id, roots)
	if err != nil {
		return nil, err
	}
	files, err := scanLibraryFiles(rows)
	if err != nil {
		return nil, err
	}
	playing := func(files []int64) (map[int64][]int64, error) {
		list, _ := json.Marshal(files)
		rows, err := t.tx.QueryContext(ctx, filmsPlaying+` AND l.file_id NOT IN (SELECT id FROM files WHERE root_id IN (SELECT value FROM json_each(?)))
			ORDER BY l.item_id, l.file_id`, string(list), roots)
		if err != nil {
			return nil, err
		}
		return scanFilmsPlaying(rows)
	}
	films, series, err := f.Plan(lib, files, playing, now)
	if err != nil {
		return nil, err
	}
	var res BuildResult
	var held Scope
	b.heldBelow = &held
	b.ctx, b.tx, b.lib, b.sortTitle, b.now, b.res = ctx, t, id, f.SortTitle, now, &res
	if err := b.load(); err != nil {
		return nil, err
	}
	if err := b.build(films, series); err != nil {
		return nil, err
	}
	return held, nil
}

// followFile is a file as follow reads it.
type followFile struct {
	id, root, library int64
	rel, kind         string
	size              int64
	fingerprint       string
	missing           int64 // when a scan first did not find it, or 0
	title             int64 // the film, series or home video that plays it, or 0
}

func (t *Tx) followFiles(ctx context.Context, ids map[int64]bool) (map[int64]followFile, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT f.id, f.root_id, r.library_id, f.rel_path, f.kind, f.size, COALESCE(f.fingerprint, ''),
		  COALESCE(f.missing_since, 0),
		  COALESCE((SELECT COALESCE(i.series_id, i.id) FROM item_files l JOIN items i ON i.id = l.item_id
		    WHERE l.file_id = f.id AND i.gone_since IS NULL LIMIT 1), 0)
		FROM files f JOIN roots r ON r.id = f.root_id WHERE f.id IN (SELECT value FROM json_each(?))`, listOf(maps.Keys(ids)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]followFile{}
	for rows.Next() {
		var f followFile
		if err := rows.Scan(&f.id, &f.root, &f.library, &f.rel, &f.kind, &f.size, &f.fingerprint, &f.missing, &f.title); err != nil {
			return nil, err
		}
		out[f.id] = f
	}
	return out, rows.Err()
}

// followTitle is a film, a series or a home video as follow reads it.
type followTitle struct {
	typ, state string
	library    int64
	hand       bool // matched, or left unmatched, by hand
	holds      bool // something of a person's hangs on it, or on an episode of it
}

func (t *Tx) followTitles(ctx context.Context, ids map[int64]bool) (map[int64]followTitle, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT i.id, i.type, i.match_state, i.library_id, `+byHand+`,
		  `+holdsItself+` OR i.id IN (SELECT series_id FROM items WHERE series_id IS NOT NULL AND id IN `+watchedItems+`)
		FROM items i WHERE i.gone_since IS NULL AND i.id IN (SELECT value FROM json_each(?))`, listOf(maps.Keys(ids)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]followTitle{}
	for rows.Next() {
		var id int64
		var f followTitle
		if err := rows.Scan(&id, &f.typ, &f.state, &f.library, &f.hand, &f.holds); err != nil {
			return nil, err
		}
		out[id] = f
	}
	return out, rows.Err()
}

// print is a file, and what tells it from another: its size, and its
// fingerprint once it is probed.
type print struct {
	id, size    int64
	fingerprint string
	// seen is when it was added, and changed when it was last changed, in
	// ms: one and the same where its folder's first scan found it (D114).
	seen, changed int64
}

// hadBefore reports whether some files, of which at least one is a copy of
// one of others, held one before the first of those copies was found.
// Files that one scan found came together, whatever their ids are: they
// were added at one time, or on their folder's first scan, which found
// nothing before.
func hadBefore(files, of []print) bool {
	var first print
	is := copiesOf(of)
	for _, f := range files {
		if is(f) && (first.id == 0 || f.id < first.id) {
			first = f
		}
	}
	return first.id != 0 && first.seen != first.changed && slices.ContainsFunc(files, func(f print) bool { return f.id < first.id && f.seen != first.seen })
}

// filesOfTitles gives the files that films, series and home videos play.
func (t *Tx) filesOfTitles(ctx context.Context, titles []int64) (map[int64][]print, error) {
	list, _ := json.Marshal(titles)
	rows, err := t.tx.QueryContext(ctx, `SELECT COALESCE(i.series_id, i.id), f.id, f.size, COALESCE(f.fingerprint, ''), f.first_seen_at, f.mtime_ns / 1000000
		FROM items i JOIN item_files l ON l.item_id = i.id JOIN files f ON f.id = l.file_id
		WHERE i.gone_since IS NULL AND (i.id IN (SELECT value FROM json_each(?1)) OR i.series_id IN (SELECT value FROM json_each(?1)))`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]print{}
	for rows.Next() {
		var title int64
		var p print
		if err := rows.Scan(&title, &p.id, &p.size, &p.fingerprint, &p.seen, &p.changed); err != nil {
			return nil, err
		}
		out[title] = append(out[title], p)
	}
	return out, rows.Err()
}

// copyOf reports whether every file of one title is a copy of a file of
// another: it has its size, and its fingerprint or none yet.
func copyOf(files, of []print) bool {
	is := copiesOf(of)
	return len(files) > 0 && !slices.ContainsFunc(files, func(p print) bool { return !is(p) })
}

// copiesOf gives what tells whether a file is a copy of one of some others.
func copiesOf(of []print) func(print) bool {
	have, sizes := map[print]bool{}, map[int64]bool{}
	for _, p := range of {
		have[print{size: p.size, fingerprint: p.fingerprint}], sizes[p.size] = true, true
	}
	return func(p print) bool {
		return have[print{size: p.size, fingerprint: p.fingerprint}] || (p.fingerprint == "" && sizes[p.size])
	}
}

// idSet reads the ids that a query answers.
func idSet(rows *sql.Rows) (map[int64]bool, error) {
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// listOf is ids as the JSON list that json_each reads, in order.
func listOf(ids iter.Seq[int64]) string {
	list := slices.Sorted(ids)
	if list == nil {
		list = []int64{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}
