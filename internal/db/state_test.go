// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"testing"
)

// watchFixture makes, with invented titles:
//
//   - a shows library with the series 10, "Harbor Lantern": season 11
//     (episodes 101, 102, 103 of season 1), season 12 (episode 201), and
//     the specials 13 (episode 301), each in a file of 24 minutes but 103,
//     whose file has no duration;
//   - a films library with film 50 in one file of 100 minutes, and film 60
//     in two parts of 50 minutes with a 1080p version of 95 minutes;
//   - the users 1 and 2, and a token 7 of user 1 on "Living room TV".
func watchFixture(t *testing.T) *DB {
	t.Helper()
	d, _ := openTemp(t)
	exec(t, d, `INSERT INTO libraries (id, name, kind, created_at) VALUES (1, 'Shows', 'shows', 1), (2, 'Films', 'movies', 1)`)
	exec(t, d, `INSERT INTO roots (id, library_id, path) VALUES (1, 1, '/shows'), (2, 2, '/films')`)
	exec(t, d, `INSERT INTO users (id, name, created_at) VALUES (1, 'ada', 1), (2, 'bo', 1)`)
	exec(t, d, `INSERT INTO tokens (id, hash, user_id, device_id, device_name, client, created_at)
		VALUES (7, x'01', 1, 'd1', 'Living room TV', 'runnel-test/1.0', 1)`)
	exec(t, d, `INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number, root_id, path_key,
		  title, sort_title, added_at, updated_seq) VALUES
		(10, 1, 'series', NULL, NULL, NULL, NULL, 1, 'Harbor Lantern', 'Harbor Lantern', 'harbor lantern', 1, 0),
		(11, 1, 'season', 10, 10, 1, NULL, NULL, NULL, 'Season 1', 'season 1', 1, 0),
		(12, 1, 'season', 10, 10, 2, NULL, NULL, NULL, 'Season 2', 'season 2', 1, 0),
		(13, 1, 'season', 10, 10, 0, NULL, NULL, NULL, 'Specials', 'specials', 1, 0),
		(101, 1, 'episode', 11, 10, 1, 1, NULL, NULL, 'Episode 1', 'episode 1', 1, 0),
		(102, 1, 'episode', 11, 10, 1, 2, NULL, NULL, 'Episode 2', 'episode 2', 1, 0),
		(103, 1, 'episode', 11, 10, 1, 3, NULL, NULL, 'Episode 3', 'episode 3', 1, 0),
		(201, 1, 'episode', 12, 10, 2, 1, NULL, NULL, 'Episode 1', 'episode 1', 1, 0),
		(301, 1, 'episode', 13, 10, 0, 1, NULL, NULL, 'Episode 1', 'episode 1', 1, 0),
		(50, 2, 'movie', NULL, NULL, NULL, NULL, 2, 'Paper Comets (2019)', 'Paper Comets', 'paper comets', 1, 0),
		(60, 2, 'movie', NULL, NULL, NULL, NULL, 2, 'The Salt Road (2005)', 'The Salt Road', 'salt road', 1, 0)`)
	exec(t, d, `INSERT INTO files (id, root_id, rel_path, size, mtime_ns, first_seen_at, duration_ms) VALUES
		(1101, 1, 'e101.mkv', 1, 1, 1, 1440000), (1102, 1, 'e102.mkv', 1, 1, 1, 1440000), (1103, 1, 'e103.mkv', 1, 1, 1, NULL),
		(1201, 1, 'e201.mkv', 1, 1, 1, 1440000), (1301, 1, 'e301.mkv', 1, 1, 1, 1440000),
		(500, 2, 'f50.mkv', 1, 1, 1, 6000000),
		(601, 2, 'f60-1.mkv', 1, 1, 1, 3000000), (602, 2, 'f60-2.mkv', 1, 1, 1, 3000000), (603, 2, 'f60-1080p.mkv', 1, 1, 1, 5700000)`)
	exec(t, d, `INSERT INTO item_files (item_id, file_id, label, part) VALUES
		(101, 1101, NULL, 0), (102, 1102, NULL, 0), (103, 1103, NULL, 0), (201, 1201, NULL, 0), (301, 1301, NULL, 0),
		(50, 500, NULL, 0), (60, 601, NULL, 1), (60, 602, NULL, 2), (60, 603, '1080p', 0)`)
	return d
}

func stateOf(t *testing.T, d *DB, user, item int64) State {
	t.Helper()
	states, err := d.StatesOf(context.Background(), user, []int64{item}, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	return stateOr(states, item)
}

func seqNow(t *testing.T, d *DB) int64 {
	t.Helper()
	s, err := d.Seq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestProgressRules(t *testing.T) {
	const runtime, at = 1_000_000, 5000
	fresh := State{ItemID: 1}
	inProgress := State{ItemID: 1, PositionMS: 300_000, LastPlayedAt: 100, FileID: 3}
	played := State{ItemID: 1, Played: true, PlayCount: 2, LastPlayedAt: 100, FileID: 3}
	for _, c := range []struct {
		name     string
		cur      State
		pos      int64
		stopped  bool
		runtime  int64
		want     State
		withFile bool
	}{
		{"a start below 30 s keeps nothing", fresh, 29_999, false, runtime, fresh, false},
		{"from 30 s the position is kept", fresh, 30_000, false, runtime, State{ItemID: 1, PositionMS: 30_000, LastPlayedAt: at}, true},
		{"starting over clears a kept position", inProgress, 10_000, false, runtime, State{ItemID: 1, LastPlayedAt: 100, FileID: 3}, false},
		{"a stop below 30 s clears it too", inProgress, 5_000, true, runtime, State{ItemID: 1, LastPlayedAt: 100, FileID: 3}, false},
		{"a stop short of 90% keeps the position", fresh, 899_999, true, runtime, State{ItemID: 1, PositionMS: 899_999, LastPlayedAt: at}, true},
		{"a stop at 90% marks it played", inProgress, 900_000, true, runtime, State{ItemID: 1, Played: true, PlayCount: 1, LastPlayedAt: at}, true},
		{"playing past 90% is not a stop", fresh, 990_000, false, runtime, State{ItemID: 1, PositionMS: 990_000, LastPlayedAt: at}, true},
		{"an unknown runtime keeps the position", fresh, 990_000, true, 0, State{ItemID: 1, PositionMS: 990_000, LastPlayedAt: at}, true},
		{"a second viewing makes a played item unplayed", played, 60_000, false, runtime, State{ItemID: 1, PositionMS: 60_000, PlayCount: 2, LastPlayedAt: at}, true},
		{"a short look leaves a played item as it was", played, 10_000, true, runtime, played, false},
		{"finishing it again counts again", played, 950_000, true, runtime, State{ItemID: 1, Played: true, PlayCount: 3, LastPlayedAt: at}, true},
		// The 90% rule comes before the 30-second rule (D64).
		{"a clip watched to its end is played, however short", fresh, 20_000, true, 20_000, State{ItemID: 1, Played: true, PlayCount: 1, LastPlayedAt: at}, true},
		{"a clip stopped at 90% is played", fresh, 18_000, true, 20_000, State{ItemID: 1, Played: true, PlayCount: 1, LastPlayedAt: at}, true},
		{"a clip stopped short of 90% keeps nothing", fresh, 17_999, true, 20_000, fresh, false},
		{"a clip played to its end without a stop keeps nothing", fresh, 20_000, false, 20_000, fresh, false},
	} {
		// A report that keeps a position, or marks the item played, makes
		// its file the state's; one that keeps nothing leaves the file.
		want := c.want
		if c.withFile {
			want.FileID = 7
		}
		if got := progressed(c.cur, Progress{ItemID: 1, FileID: 7, PositionMS: c.pos, Stopped: c.stopped, At: at}, c.runtime); got != want {
			t.Errorf("%s: %+v, want %+v", c.name, got, want)
		}
	}

	// A playback that counted its play, at its close, and plays on to its
	// end counts no second one (D64).
	for _, c := range []struct {
		name string
		cur  State
		want int
	}{
		{"opened again after the close", State{ItemID: 1, PositionMS: 950_000, PlayCount: 1, LastPlayedAt: 100}, 1},
		{"stopped again after the close", State{ItemID: 1, Played: true, PlayCount: 1, LastPlayedAt: 100}, 1},
		{"undone meanwhile", State{ItemID: 1, PositionMS: 950_000, LastPlayedAt: 100}, 1},
	} {
		got := progressed(c.cur, Progress{ItemID: 1, PositionMS: 960_000, Stopped: true, Counted: true, At: at}, runtime)
		if want := (State{ItemID: 1, Played: true, PlayCount: c.want, LastPlayedAt: at}); got != want {
			t.Errorf("%s: %+v, want %+v", c.name, got, want)
		}
	}
}

func TestSaveProgress(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	for _, c := range []struct {
		p    Progress
		want error
	}{
		{Progress{ItemID: 999, FileID: 500}, ErrNotFound},
		{Progress{ItemID: 10, FileID: 1101}, ErrNoState},
		{Progress{ItemID: 11, FileID: 1101}, ErrNoState},
		{Progress{ItemID: 50, FileID: 601}, ErrWrongFile},
	} {
		if _, err := d.SaveProgress(ctx, 1, c.p, AllAccess()); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v, want %v", c.p, err, c.want)
		}
	}

	// A report that changes nothing takes no sequence value.
	before := seqNow(t, d)
	if saved, err := d.SaveProgress(ctx, 1, Progress{ItemID: 50, FileID: 500, PositionMS: 10_000, At: 10}, AllAccess()); err != nil || saved.Changed {
		t.Fatalf("a start: %+v %v", saved, err)
	}
	if seqNow(t, d) != before {
		t.Fatal("a report that changed nothing took a sequence value")
	}

	// The 1080p version of film 60 runs 95 minutes: 87% of it is not played.
	if saved, err := d.SaveProgress(ctx, 1, Progress{ItemID: 60, FileID: 603, PositionMS: 5_000_000, Stopped: true, At: 20}, AllAccess()); err != nil || saved != (Saved{Changed: true, Seq: seqNow(t, d)}) {
		t.Fatalf("a stop: %+v %v", saved, err)
	}
	if s := stateOf(t, d, 1, 60); s != (State{ItemID: 60, PositionMS: 5_000_000, LastPlayedAt: 20, FileID: 603}) {
		t.Fatalf("after a stop at 87%%: %+v", s)
	}
	var file, seq int64
	if err := d.r.QueryRow(`SELECT file_id, updated_seq FROM user_state WHERE user_id = 1 AND item_id = 60`).Scan(&file, &seq); err != nil {
		t.Fatal(err)
	}
	if file != 603 || seq != seqNow(t, d) || seq == before {
		t.Fatalf("the row's file %d and seq %d (now %d, before %d)", file, seq, seqNow(t, d), before)
	}

	// The main version is in two parts of 50 minutes: 91 minutes in is the
	// second part, past 90% of the whole.
	if saved, err := d.SaveProgress(ctx, 2, Progress{ItemID: 60, FileID: 602, PositionMS: 5_460_000, Stopped: true, At: 30}, AllAccess()); err != nil ||
		saved != (Saved{Changed: true, Counted: true, Seq: seqNow(t, d)}) {
		t.Fatalf("a stop past 90%%: %+v %v", saved, err)
	}
	if s := stateOf(t, d, 2, 60); s != (State{ItemID: 60, Played: true, PlayCount: 1, LastPlayedAt: 30, FileID: 602}) {
		t.Fatalf("after a stop in the second part: %+v", s)
	}
	if s := stateOf(t, d, 1, 60); s.Played {
		t.Fatal("one user's state changed another's")
	}

	// An episode whose file has no duration keeps the position at a stop.
	if _, err := d.SaveProgress(ctx, 1, Progress{ItemID: 103, FileID: 1103, PositionMS: 1_400_000, Stopped: true, At: 40}, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if s := stateOf(t, d, 1, 103); s.Played || s.PositionMS != 1_400_000 {
		t.Fatalf("an unknown runtime: %+v", s)
	}
}

// A report with IfSeq writes only while the item's state has that change
// sequence value, 0 for an item with no state.
func TestSaveProgressIfSeq(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	save := func(position, ifSeq, at int64) Saved {
		t.Helper()
		saved, err := d.SaveProgress(ctx, 1, Progress{ItemID: 60, FileID: 603, PositionMS: position, IfSeq: &ifSeq, At: at}, AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	first := save(600_000, 0, 1) // no state yet
	if !first.Changed || first.Seq != seqNow(t, d) {
		t.Fatalf("the first: %+v", first)
	}
	second := save(700_000, first.Seq, 2)
	if !second.Changed || second.Seq <= first.Seq {
		t.Fatalf("the second: %+v", second)
	}
	before := seqNow(t, d)
	for _, stale := range []int64{0, first.Seq} {
		if got := save(800_000, stale, 3); got != (Saved{Seq: second.Seq}) {
			t.Errorf("with the old value %d: %+v", stale, got)
		}
	}
	if s := stateOf(t, d, 1, 60); s.PositionMS != 700_000 || seqNow(t, d) != before {
		t.Errorf("after stale reports: %+v", s)
	}
}

func TestMarkPlayedAndRestore(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	if _, err := d.SaveProgress(ctx, 1, Progress{ItemID: 102, FileID: 1102, PositionMS: 600_000, At: 5}, AllAccess()); err != nil {
		t.Fatal(err)
	}
	exec(t, d, `UPDATE user_state SET play_count = 3 WHERE item_id = 102`)

	// A series reaches every episode, the specials too, in order.
	marked, err := d.MarkPlayed(ctx, 1, []int64{10}, true, 100, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	prev := marked.Previous
	var ids []int64
	for _, p := range prev {
		ids = append(ids, p.ItemID)
	}
	if !slices.Equal(ids, []int64{101, 102, 103, 201, 301}) {
		t.Fatalf("marked %v", ids)
	}
	if prev[1] != (State{ItemID: 102, PositionMS: 600_000, PlayCount: 3, LastPlayedAt: 5, FileID: 1102}) || prev[0] != (State{ItemID: 101}) {
		t.Fatalf("previous %+v", prev)
	}
	if s := stateOf(t, d, 1, 102); s != (State{ItemID: 102, Played: true, PlayCount: 3, LastPlayedAt: 100, FileID: 1102}) {
		t.Fatalf("a played episode keeps its count, and the file it was played from: %+v", s)
	}
	if s := stateOf(t, d, 1, 301); s != (State{ItemID: 301, Played: true, PlayCount: 1, LastPlayedAt: 100}) {
		t.Fatalf("marked played counts one play: %+v", s)
	}

	// Marking again changes nothing and takes no sequence value.
	before := seqNow(t, d)
	if again, err := d.MarkPlayed(ctx, 1, []int64{11, 101, 999}, true, 200, AllAccess()); err != nil || len(again.Previous) != 0 || seqNow(t, d) != before {
		t.Fatalf("again: %v %v, seq %d after %d", again, err, seqNow(t, d), before)
	}

	// Undo puts back what was there, a never-started item as one.
	if _, err := d.RestoreStates(ctx, 1, prev, nil, AllAccess()); err != nil {
		t.Fatal(err)
	}
	for _, p := range prev {
		if s := stateOf(t, d, 1, p.ItemID); s != p {
			t.Fatalf("restored %+v, want %+v", s, p)
		}
	}
	// Nothing differs now, so writing it again writes nothing.
	before = seqNow(t, d)
	if _, err := d.RestoreStates(ctx, 1, prev, nil, AllAccess()); err != nil || seqNow(t, d) != before {
		t.Fatalf("restoring the same: %v, seq %d after %d", err, seqNow(t, d), before)
	}
	if _, err := d.RestoreStates(ctx, 1, []State{{ItemID: 11}}, nil, AllAccess()); !errors.Is(err, ErrNoState) {
		t.Fatalf("restoring a season: %v", err)
	}
	if _, err := d.RestoreStates(ctx, 1, []State{{ItemID: 999, Played: true}, {ItemID: 50, PlayCount: 1}, {ItemID: 50, PlayCount: 2}}, nil, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if s := stateOf(t, d, 1, 50); s.PlayCount != 2 {
		t.Fatalf("the later state of an item wins: %+v", s)
	}

	// Unplayed clears played and the position, and keeps the count and the
	// time; an item neither played nor started is left alone.
	if _, err := d.MarkPlayed(ctx, 1, []int64{12}, true, 300, AllAccess()); err != nil {
		t.Fatal(err)
	}
	marked, err = d.MarkPlayed(ctx, 1, []int64{12, 11}, false, 400, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	prev = marked.Previous
	ids = nil
	for _, p := range prev {
		ids = append(ids, p.ItemID)
	}
	if !slices.Equal(ids, []int64{201, 102}) {
		t.Fatalf("unmarked %v", ids)
	}
	if s := stateOf(t, d, 1, 201); s != (State{ItemID: 201, PlayCount: 1, LastPlayedAt: 300}) {
		t.Fatalf("unplayed: %+v", s)
	}
	if s := stateOf(t, d, 2, 201); s != (State{ItemID: 201}) {
		t.Fatalf("another user's: %+v", s)
	}
}

// TestMarkingManyStampsInBatches checks that marking a long series played
// stamps no sequence value on more than StampBatch rows
// (docs/03-data-model.md, section 5).
func TestMarkingManyStampsInBatches(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	exec(t, d, `WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 1203)
		INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number, title, sort_title, added_at, updated_seq)
		SELECT 10000 + i, 1, 'episode', 12, 10, 2, i + 1, 'Episode', 'episode', 1, 0 FROM k`)
	marked, err := d.MarkPlayed(ctx, 1, []int64{12}, true, 100, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if len(marked.Previous) != 1204 {
		t.Fatalf("marked %d", len(marked.Previous))
	}
	perSeq := map[int64]int{}
	rows, err := d.r.QueryContext(ctx, `SELECT updated_seq, count(*) FROM user_state GROUP BY updated_seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var counts []int
	for rows.Next() {
		var seq int64
		var n int
		rows.Scan(&seq, &n)
		perSeq[seq] = n
	}
	for _, n := range perSeq {
		counts = append(counts, n)
	}
	slices.Sort(counts)
	if !slices.Equal(counts, []int{204, StampBatch, StampBatch}) {
		t.Fatalf("rows per sequence value: %v", perSeq)
	}
	// The value a mark gives back is the highest it stamped, whatever the
	// number of values it took.
	var highest int64
	for seq := range perSeq {
		highest = max(highest, seq)
	}
	if marked.Seq != highest || marked.Seq != seqNow(t, d) {
		t.Fatalf("a mark of %d states answered seq %d, the highest stamped is %d, the sequence is at %d", len(marked.Previous), marked.Seq, highest, seqNow(t, d))
	}
}

// TestRestoreStatesLeavesWhatChangedSince: with ifSeq, Undo skips an item
// whose state was written after the mark, whoever wrote it, and returns its
// id; without it every state is written (docs/04-api.md, section 7.7).
func TestRestoreStatesLeavesWhatChangedSince(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	marked, err := d.MarkPlayed(ctx, 1, []int64{11}, true, 100, AllAccess())
	if err != nil || len(marked.Previous) != 3 || marked.Seq == 0 {
		t.Fatalf("mark: %+v %v", marked, err)
	}
	// Another device reports on the second episode, and a second person
	// marks the third: that one is another person's state, not in the way.
	if _, err := d.SaveProgress(ctx, 1, Progress{ItemID: 102, FileID: 1102, PositionMS: 600_000, At: 150}, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.MarkPlayed(ctx, 2, []int64{103}, true, 160, AllAccess()); err != nil {
		t.Fatal(err)
	}
	theirs := stateOf(t, d, 1, 102)

	ifSeq := marked.Seq
	skipped, err := d.RestoreStates(ctx, 1, marked.Previous, &ifSeq, AllAccess())
	if err != nil || !slices.Equal(skipped, []int64{102}) {
		t.Fatalf("skipped %v, %v", skipped, err)
	}
	if s := stateOf(t, d, 1, 102); s != theirs {
		t.Errorf("the report's state: %+v, want %+v", s, theirs)
	}
	for _, id := range []int64{101, 103} {
		if s := stateOf(t, d, 1, id); s != (State{ItemID: id}) {
			t.Errorf("episode %d put back: %+v", id, s)
		}
	}

	// A value below the mark skips all it wrote, and one at the sequence
	// skips nothing.
	if _, err := d.MarkPlayed(ctx, 1, []int64{101}, true, 200, AllAccess()); err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	if skipped, err = d.RestoreStates(ctx, 1, []State{{ItemID: 101}}, &zero, AllAccess()); err != nil || !slices.Equal(skipped, []int64{101}) || !stateOf(t, d, 1, 101).Played {
		t.Errorf("if_seq 0: skipped %v %v", skipped, err)
	}
	now := seqNow(t, d)
	if skipped, err = d.RestoreStates(ctx, 1, []State{{ItemID: 101}}, &now, AllAccess()); err != nil || skipped != nil || stateOf(t, d, 1, 101).Played {
		t.Errorf("if_seq at the sequence: skipped %v %v", skipped, err)
	}

	// Without ifSeq the report is overwritten, and a mark that changed
	// nothing says where the sequence stands.
	if skipped, err = d.RestoreStates(ctx, 1, marked.Previous, nil, AllAccess()); err != nil || skipped != nil || stateOf(t, d, 1, 102).PositionMS != 0 {
		t.Errorf("a blind restore: skipped %v %v, %+v", skipped, err, stateOf(t, d, 1, 102))
	}
	before := seqNow(t, d)
	none, err := d.MarkPlayed(ctx, 1, []int64{101}, false, 300, AllAccess())
	if err != nil || len(none.Previous) != 0 || none.Seq != before || seqNow(t, d) != before {
		t.Errorf("a mark that changed nothing: %+v %v, the sequence was at %d", none, err, before)
	}
}

func TestUnplayed(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	if _, err := d.MarkPlayed(ctx, 1, []int64{101, 301}, true, 100, AllAccess()); err != nil {
		t.Fatal(err)
	}
	got, err := d.Unplayed(ctx, 1, []int64{10}, []int64{11, 12, 13}, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]int{10: 3, 11: 2, 12: 1}; !maps.Equal(got, want) {
		t.Fatalf("unplayed %v, want %v (the specials' season has none left)", got, want)
	}
	if other, _ := d.Unplayed(ctx, 2, []int64{10}, nil, AllAccess()); other[10] != 4 {
		t.Fatalf("another user's: %v", other)
	}

	byLib, err := d.UnplayedByLibrary(ctx, 1, AllAccess())
	if err != nil || !maps.Equal(byLib, map[int64]int{1: 1, 2: 2}) {
		t.Fatalf("by library %v %v", byLib, err)
	}
	// With every episode outside the specials played, the series is not
	// unplayed, whatever the specials are.
	if _, err := d.MarkPlayed(ctx, 1, []int64{102, 103, 201, 50}, true, 100, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.MarkPlayed(ctx, 1, []int64{301}, false, 100, AllAccess()); err != nil {
		t.Fatal(err)
	}
	byLib, _ = d.UnplayedByLibrary(ctx, 1, AllAccess())
	if !maps.Equal(byLib, map[int64]int{2: 1}) {
		t.Fatalf("by library %v", byLib)
	}
}

func TestResume(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	where := func(user int64) string {
		t.Helper()
		r, ok, err := d.ResumeOf(ctx, user, 10, AllAccess())
		if err != nil || !ok {
			t.Fatalf("resume: %v %v", ok, err)
		}
		return fmt.Sprintf("%d@%d", r.ID, r.PositionMS)
	}
	mark := func(played bool, at int64, ids ...int64) {
		t.Helper()
		if _, err := d.MarkPlayed(ctx, 1, ids, played, at, AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	progress := func(item, file, pos, at int64) {
		t.Helper()
		if _, err := d.SaveProgress(ctx, 1, Progress{ItemID: item, FileID: file, PositionMS: pos, At: at}, AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	steps := []struct {
		do   func()
		want string
	}{
		{func() {}, "101@0"},                                      // nothing played: the first
		{func() { mark(true, 10, 301) }, "101@0"},                 // a special played last
		{func() { mark(true, 20, 101) }, "102@0"},                 // the next one
		{func() { mark(true, 30, 103) }, "201@0"},                 // after the one played last, not the gap
		{func() { progress(102, 1102, 60_000, 40) }, "102@60000"}, // in progress
		{func() { progress(201, 1201, 90_000, 50) }, "201@90000"}, // the one played last of two
		{func() { mark(true, 60, 101, 102, 103, 201) }, "101@0"},  // all played: the first
		{func() { mark(false, 70, 102, 103, 201) }, "102@0"},      // the first after 101
		{func() { mark(true, 80, 102, 103) }, "201@0"},            // marked together: the latest of them
	}
	for i, s := range steps {
		s.do()
		if got := where(1); got != s.want {
			t.Fatalf("step %d: %s, want %s", i, got, s.want)
		}
	}
	if got := where(2); got != "101@0" {
		t.Fatalf("another user: %s", got)
	}
	exec(t, d, `INSERT INTO items (id, library_id, type, root_id, path_key, title, sort_title, added_at, updated_seq)
		VALUES (20, 1, 'series', 1, 'Empty', 'Empty', 'empty', 1, 0)`)
	if _, ok, err := d.ResumeOf(ctx, 1, 20, AllAccess()); ok || err != nil {
		t.Fatalf("a series without episodes: %v %v", ok, err)
	}
}

// choiceFor is the most specific choice a user has for a series, or for a
// film with 0: what a detail's prefs are.
func choiceFor(t *testing.T, d *DB, user, series int64) Prefs {
	t.Helper()
	levels, err := d.PrefLevels(context.Background(), user, PrefsAt{Series: series}, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	return levels[0].Prefs
}

func TestPrefs(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	prefs := func(user, series int64) Prefs {
		t.Helper()
		return choiceFor(t, d, user, series)
	}
	if p := prefs(1, 10); p != (Prefs{SubMode: "auto"}) {
		t.Fatalf("a new user's defaults: %+v", p)
	}
	// New defaults take a sequence value, on no row, so that ETags move.
	// The same defaults again take none.
	defaults := Prefs{AudioLang: "jpn", SubLang: "eng", SubMode: "on"}
	before := seqNow(t, d)
	if err := d.SetDefaultPrefs(ctx, 1, defaults); err != nil {
		t.Fatal(err)
	}
	if prefs(1, 0) != defaults || prefs(1, 10) != defaults || seqNow(t, d) != before+1 {
		t.Fatalf("defaults %+v %+v, seq %d after %d", prefs(1, 0), prefs(1, 10), seqNow(t, d), before)
	}
	before = seqNow(t, d)
	if err := d.SetDefaultPrefs(ctx, 1, defaults); err != nil || seqNow(t, d) != before {
		t.Fatalf("the same defaults: %v, seq %d after %d", err, seqNow(t, d), before)
	}

	own := Prefs{AudioLang: "eng", SubMode: "off"}
	if err := d.SetItemPrefs(ctx, 1, 10, own, AllAccess()); err != nil {
		t.Fatal(err)
	}
	stamped := seqNow(t, d)
	if prefs(1, 10) != own || prefs(1, 0) != defaults || prefs(2, 10) != (Prefs{SubMode: "auto"}) || stamped == before {
		t.Fatalf("a series' choice: %+v %+v %+v", prefs(1, 10), prefs(1, 0), prefs(2, 10))
	}
	if err := d.SetItemPrefs(ctx, 1, 10, own, AllAccess()); err != nil || seqNow(t, d) != stamped {
		t.Fatalf("the same choice again: %v, seq %d after %d", err, seqNow(t, d), stamped)
	}
	for _, id := range []int64{50, 101, 999} {
		if err := d.SetItemPrefs(ctx, 1, id, own, AllAccess()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("a choice for %d: %v", id, err)
		}
	}
	all, err := d.AllPrefs(ctx, 1, AllAccess())
	if err != nil || all.Defaults != defaults || len(all.Series) != 1 || all.Series[0] != (SeriesPrefs{SeriesID: 10, Title: "Harbor Lantern", Prefs: own}) {
		t.Fatalf("all: %+v %v", all, err)
	}

	// A reset keeps the row, with its three choices null, so that /changes
	// can carry it.
	if err := d.SetItemPrefs(ctx, 1, 10, Prefs{}, AllAccess()); err != nil {
		t.Fatal(err)
	}
	var mode any
	var seq int64
	if err := d.r.QueryRow(`SELECT sub_mode, updated_seq FROM series_prefs WHERE user_id = 1 AND series_id = 10`).Scan(&mode, &seq); err != nil {
		t.Fatal(err)
	}
	if mode != nil || seq <= stamped || prefs(1, 10) != defaults {
		t.Fatalf("reset: %v %d, %+v", mode, seq, prefs(1, 10))
	}
	if all, _ := d.AllPrefs(ctx, 1, AllAccess()); len(all.Series) != 0 {
		t.Fatalf("after a reset: %+v", all)
	}
	// Nothing to reset: no row is written.
	reset := seqNow(t, d)
	if err := d.SetItemPrefs(ctx, 1, 10, Prefs{}, AllAccess()); err != nil || seqNow(t, d) != reset {
		t.Fatalf("a second reset: %v", err)
	}
	if err := d.SetItemPrefs(ctx, 2, 10, Prefs{}, AllAccess()); err != nil || seqNow(t, d) != reset {
		t.Fatalf("a reset without a choice: %v", err)
	}
}

// TestPrefsKeepTheTracksChosen: a choice holds the audio track's title and
// channels and the subtitle track's title and forced flag, by which two
// subtitle tracks of one language are told apart. A write replaces the
// whole choice, a write that changes none of it takes no sequence value,
// and a reset clears every one of them.
func TestPrefsKeepTheTracksChosen(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	prefs := func(user, series int64) Prefs {
		t.Helper()
		return choiceFor(t, d, user, series)
	}
	flag := func(b bool) sql.NullBool { return sql.NullBool{Bool: b, Valid: true} }

	// A person's defaults keep them too, and apply to a film and to a series with no choice.
	defaults := Prefs{AudioLang: "jpn", AudioTitle: "FLAC 2.0", AudioChannels: 2, SubLang: "eng", SubTitle: "Full", SubForced: flag(false), SubMode: "auto"}
	if err := d.SetDefaultPrefs(ctx, 1, defaults); err != nil {
		t.Fatal(err)
	}
	if prefs(1, 0) != defaults || prefs(1, 10) != defaults || prefs(2, 10) != (Prefs{SubMode: "auto"}) {
		t.Fatalf("defaults: %+v %+v, another person's %+v", prefs(1, 0), prefs(1, 10), prefs(2, 10))
	}
	before := seqNow(t, d)
	if err := d.SetDefaultPrefs(ctx, 1, defaults); err != nil || seqNow(t, d) != before {
		t.Fatalf("the same defaults again: %v, seq %d after %d", err, seqNow(t, d), before)
	}
	// One more thing changed is a change; a flag that was not recorded and is false now is one too.
	moved := defaults
	moved.SubForced = sql.NullBool{}
	if err := d.SetDefaultPrefs(ctx, 1, moved); err != nil || seqNow(t, d) != before+1 || prefs(1, 0) != moved {
		t.Fatalf("a flag no longer recorded: %v, seq %d after %d, %+v", err, seqNow(t, d), before, prefs(1, 0))
	}
	moved.SubForced = flag(false)
	if err := d.SetDefaultPrefs(ctx, 1, moved); err != nil || seqNow(t, d) != before+2 || prefs(1, 0) != defaults {
		t.Fatalf("a flag recorded as false: %v, seq %d after %d", err, seqNow(t, d), before)
	}
	// A write of the languages alone replaces the choice: the titles go.
	if err := d.SetDefaultPrefs(ctx, 1, Prefs{AudioLang: "jpn", SubLang: "eng", SubMode: "auto"}); err != nil ||
		prefs(1, 0) != (Prefs{AudioLang: "jpn", SubLang: "eng", SubMode: "auto"}) {
		t.Fatalf("languages alone: %v %+v", err, prefs(1, 0))
	}

	// A series' own choice: the second of two English subtitle tracks.
	second := Prefs{AudioLang: "jpn", AudioTitle: "FLAC 2.0", AudioChannels: 2, SubLang: "eng", SubTitle: "Signs & Songs", SubForced: flag(false), SubMode: "on"}
	if err := d.SetItemPrefs(ctx, 1, 10, second, AllAccess()); err != nil {
		t.Fatal(err)
	}
	stamped := seqNow(t, d)
	if prefs(1, 10) != second || prefs(1, 0) == second || prefs(2, 10) != (Prefs{SubMode: "auto"}) {
		t.Fatalf("a series' choice: %+v, defaults %+v, another person's %+v", prefs(1, 10), prefs(1, 0), prefs(2, 10))
	}
	if err := d.SetItemPrefs(ctx, 1, 10, second, AllAccess()); err != nil || seqNow(t, d) != stamped {
		t.Fatalf("the same choice again: %v, seq %d after %d", err, seqNow(t, d), stamped)
	}
	// Another title of the same language is a change: it is what tells two tracks apart.
	first := second
	first.SubTitle = "Full"
	if err := d.SetItemPrefs(ctx, 1, 10, first, AllAccess()); err != nil || prefs(1, 10) != first || seqNow(t, d) <= stamped {
		t.Fatalf("another title: %v %+v, seq %d after %d", err, prefs(1, 10), seqNow(t, d), stamped)
	}
	forced := first
	forced.SubForced = flag(true)
	forcedSeq := seqNow(t, d)
	if err := d.SetItemPrefs(ctx, 1, 10, forced, AllAccess()); err != nil || prefs(1, 10) != forced || seqNow(t, d) <= forcedSeq {
		t.Fatalf("another flag: %v %+v", err, prefs(1, 10))
	}
	all, err := d.AllPrefs(ctx, 1, AllAccess())
	if err != nil || all.Defaults != prefs(1, 0) || len(all.Series) != 1 || all.Series[0] != (SeriesPrefs{SeriesID: 10, Title: "Harbor Lantern", Prefs: forced}) {
		t.Fatalf("all: %+v %v", all, err)
	}

	// The feed carries the same, with the sequence value of the write.
	c, err := d.Changes(ctx, 1, 0, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	var fed []ChangedPrefs
	if err := c.Prefs(ctx, func(p ChangedPrefs) error { fed = append(fed, p); return nil }); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if len(fed) != 1 || fed[0].ID != 10 || fed[0].Prefs != forced || fed[0].Seq != seqNow(t, d) {
		t.Fatalf("the feed: %+v, want %+v at %d", fed, forced, seqNow(t, d))
	}

	// A reset clears every choice, the new four with the rest, and the series follows the defaults.
	if err := d.SetItemPrefs(ctx, 1, 10, Prefs{}, AllAccess()); err != nil {
		t.Fatal(err)
	}
	var cleared int
	if err := d.r.QueryRow(`SELECT count(*) FROM series_prefs WHERE user_id = 1 AND series_id = 10 AND audio_lang IS NULL AND audio_title IS NULL
		AND audio_channels IS NULL AND sub_lang IS NULL AND sub_title IS NULL AND sub_forced IS NULL AND sub_mode IS NULL`).Scan(&cleared); err != nil || cleared != 1 {
		t.Fatalf("a reset row: %d (%v)", cleared, err)
	}
	if prefs(1, 10) != prefs(1, 0) {
		t.Fatalf("after a reset: %+v, defaults %+v", prefs(1, 10), prefs(1, 0))
	}
}

// TestChoicesMadeBeforeTheTracksWereKept: migration 0013 leaves a choice
// that was there as a choice of languages, with the four new columns null.
func TestChoicesMadeBeforeTheTracksWereKept(t *testing.T) {
	ctx := context.Background()
	path := oldDatabase(t, SchemaVersion()-1)
	// The database it makes holds a person who prefers Japanese audio, and a choice of
	// that person's for series 20: Japanese audio, English subtitles, always.
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if v, _ := d.schemaVersion(ctx); v != SchemaVersion() {
		t.Fatalf("schema version %d", v)
	}
	if own := choiceFor(t, d, 1, 20); own != (Prefs{AudioLang: "jpn", SubLang: "eng", SubMode: "on"}) {
		t.Fatalf("a series' choice from before: %+v", own)
	}
	if defaults := choiceFor(t, d, 1, 0); defaults != (Prefs{AudioLang: "jpn", SubMode: "auto"}) {
		t.Fatalf("defaults from before: %+v", defaults)
	}
	// A choice made now keeps the tracks.
	chosen := Prefs{AudioLang: "jpn", AudioChannels: 6, SubLang: "eng", SubTitle: "Signs & Songs", SubMode: "on"}
	if err := d.SetItemPrefs(ctx, 1, 20, chosen, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if p := choiceFor(t, d, 1, 20); p != chosen {
		t.Fatalf("a choice made after: %+v", p)
	}
}

func TestPlayLog(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	loaded, playing, dropped, hw := int64(310), int64(640), int64(0), true
	start := PlayStart{At: 1000, UserID: 1, TokenID: 7, ItemID: 102, FileID: 1102, Mode: "direct", Warmed: true,
		LoadedMS: &loaded, PlayingMS: &playing, Decoder: "mediacodec", Hardware: &hw, DroppedFrames: &dropped}
	id, err := d.LogPlay(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := d.PlayLog(ctx, 0, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	r := rows[0]
	if r.User != "ada" || r.Device != "Living room TV" || r.Client != "runnel-test/1.0" || r.Title != "Harbor Lantern · S1 E2" ||
		r.Mode != "direct" || !r.Warmed || *r.LoadedMS != 310 || *r.PlayingMS != 640 || r.ServerFirstByteMS != nil ||
		r.Decoder != "mediacodec" || !*r.Hardware || *r.DroppedFrames != 0 || r.ItemID != 102 || r.At != 1000 {
		t.Fatalf("row %+v", r)
	}

	if r.ID != id {
		t.Fatalf("LogPlay gave the id %d, the row has %d", id, r.ID)
	}

	// The stop's stats replace what the start said, field by field (D64).
	no, many := false, int64(412)
	if err := d.SetPlayStats(ctx, id, PlayStats{Hardware: &no, DroppedFrames: &many}); err != nil {
		t.Fatal(err)
	}
	if rows, _ := d.PlayLog(ctx, 0, 10); rows[0].Decoder != "mediacodec" || *rows[0].Hardware || *rows[0].DroppedFrames != 412 ||
		*rows[0].PlayingMS != 640 || !rows[0].Warmed || rows[0].User != "ada" {
		t.Fatalf("after the stop's stats: %+v", rows[0])
	}
	if err := d.SetPlayStats(ctx, id+100, PlayStats{DroppedFrames: &many}); err != nil {
		t.Fatalf("stats for a row the log no longer keeps: %v", err)
	}

	// The snapshot stays when the device signs out and the item goes.
	exec(t, d, `DELETE FROM tokens WHERE id = 7`)
	exec(t, d, `DELETE FROM items WHERE id = 102`)
	if rows, _ := d.PlayLog(ctx, 0, 10); rows[0].Device != "Living room TV" || rows[0].Title != "Harbor Lantern · S1 E2" {
		t.Fatalf("after the device and the item went: %+v", rows[0])
	}

	// A film is named by its title. The log keeps its newest rows.
	exec(t, d, `WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < ?)
		INSERT INTO play_log (at, mode) SELECT i, 'direct' FROM k`, PlayLogKeep+2)
	if _, err := d.LogPlay(ctx, PlayStart{At: 2000, UserID: 1, ItemID: 50, FileID: 500, Mode: "direct"}); err != nil {
		t.Fatal(err)
	}
	var n, oldest int64
	d.r.QueryRow(`SELECT count(*), min(id) FROM play_log`).Scan(&n, &oldest)
	rows, _ = d.PlayLog(ctx, 0, 2)
	// 1 + 1002 + 1 rows were written, so the four oldest went.
	if n != PlayLogKeep || oldest != 5 || rows[0].Title != "Paper Comets" || rows[0].Device != "" {
		t.Fatalf("%d rows from %d, newest %+v", n, oldest, rows[0])
	}
	if older, _ := d.PlayLog(ctx, rows[1].ID, 1); len(older) != 1 || older[0].ID != rows[1].ID-1 {
		t.Fatalf("a page before %d: %+v", rows[1].ID, older)
	}
}

// TestAnEpisodeWithoutANumberIsNamedByItsTitle: an episode that has no
// number (D51) is no "E0". The start-time log and the list of live sessions
// name it by its title, and a double episode by its two numbers.
func TestAnEpisodeWithoutANumberIsNamedByItsTitle(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	exec(t, d, `INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number, episode_number_end,
		  root_id, path_key, title, sort_title, added_at, updated_seq) VALUES
		(104, 1, 'episode', 11, 10, 1, NULL, NULL, NULL, NULL, 'Behind the Lantern', 'behind the lantern', 1, 0),
		(105, 1, 'episode', 11, 10, 1, 4, 5, NULL, NULL, 'Episodes 4 and 5', 'episodes 4 and 5', 1, 0)`)
	for item, want := range map[int64]string{
		104: "Harbor Lantern · S1 · Behind the Lantern",
		105: "Harbor Lantern · S1 E4–5",
		102: "Harbor Lantern · S1 E2",
	} {
		if _, err := d.LogPlay(ctx, PlayStart{At: 1000, UserID: 1, TokenID: 7, ItemID: item, FileID: 1103, Mode: "direct"}); err != nil {
			t.Fatal(err)
		}
		if rows, err := d.PlayLog(ctx, 0, 1); err != nil || rows[0].Title != want {
			t.Errorf("item %d in the log: %+v (%v), want %q", item, rows, err, want)
		}
		if p, err := d.PlayingOf(ctx, 7, item, 1103); err != nil || p.Title != want {
			t.Errorf("item %d playing: %q (%v), want %q", item, p.Title, err, want)
		}
	}
}

// TestAKeyThatAPersonsPhotoHasIsInUse: when an item's image goes, its files
// go with it only if no person's photo has the same key.
func TestAKeyThatAPersonsPhotoHasIsInUse(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	const shared, other = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	set := func(key string) []string {
		t.Helper()
		gone, err := d.SetProviderImage(ctx, 50, "poster", "tmdb", ImageSet{Key: key, Widths: []int{342}}, "/"+key+".jpg")
		if err != nil {
			t.Fatal(err)
		}
		return gone
	}
	set(shared)
	exec(t, d, `INSERT INTO people (id, provider, provider_id, name, image_key, image_ref) VALUES (1, 'tmdb', '1', 'Pat Hale', '`+shared+`', '/p.jpg')`)
	if gone := set(other); len(gone) != 0 {
		t.Fatalf("the files of a key that a photo still has can go: %v", gone)
	}
	exec(t, d, `UPDATE people SET image_key = NULL, image_ref = NULL WHERE id = 1`)
	set(shared)
	if gone := set(other); len(gone) != 1 || gone[0] != shared {
		t.Fatalf("a key that nothing has: %v, want it to go", gone)
	}
}

// TestAChoiceForTheSpecialsKeepsACopysSeries: a choice made in the specials
// is not the series', and still says that a person used the series, so a
// file is not taken from it as from a copy that nobody touched
// (docs/06-library-and-metadata.md, section 2.1).
func TestAChoiceForTheSpecialsKeepsACopysSeries(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	untouched := func() (free bool) {
		t.Helper()
		if err := d.Write(ctx, func(ctx context.Context, tx *Tx) (err error) {
			free, err = tx.untouched(ctx, 1101, 10)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return free
	}
	if !untouched() {
		t.Fatal("a series that nobody used is not free")
	}
	if err := d.SetItemPrefs(ctx, 1, 13, Prefs{AudioLang: "jpn", SubMode: "off"}, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM series_prefs`); n != 0 {
		t.Fatalf("%d choices of series after one for the specials", n)
	}
	if untouched() {
		t.Error("a series whose specials have a choice is taken for one that nobody used")
	}
}

// TestFailuresHaveAShareOfThePlayLog: failures push out only failures, and
// starts only starts; and a start that takes the place of the row that told
// of its fall leaves one row (D116).
func TestFailuresHaveAShareOfThePlayLog(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	exec(t, d, `WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < ?)
		INSERT INTO play_log (at, mode, detail) SELECT i, 'direct', '{"title":"a start"}' FROM k`, PlayLogKeep)
	exec(t, d, `WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < ?)
		INSERT INTO play_log (at, mode, detail) SELECT i, 'transcode', '{"outcome":"busy"}' FROM k`, PlayFailuresKeep)
	tried := []TriedRung{{Decode: "hardware", Encoder: "hevc_vaapi", Error: "an invented complaint"}}
	fell, err := d.LogPlay(ctx, PlayStart{At: 5000, UserID: 1, TokenID: 7, FileID: 1102, Mode: "transcode", Outcome: PlayFell, Reason: "", Tried: tried})
	if err != nil {
		t.Fatal(err)
	}
	kinds := func() (starts, failures int64) {
		t.Helper()
		if err := d.r.QueryRow(`SELECT count(*) FILTER (WHERE json_extract(detail, '$.outcome') IS NULL),
			count(*) FILTER (WHERE json_extract(detail, '$.outcome') IS NOT NULL) FROM play_log`).Scan(&starts, &failures); err != nil {
			t.Fatal(err)
		}
		return starts, failures
	}
	if s, f := kinds(); s != PlayLogKeep || f != PlayFailuresKeep {
		t.Fatalf("after one more failure: %d starts, %d failures", s, f)
	}
	rows, err := d.PlayLog(ctx, 0, 1)
	if err != nil || rows[0].ID != fell || rows[0].Title != "Harbor Lantern · S1 E2" || rows[0].ItemID != 102 || rows[0].Device != "Living room TV" ||
		rows[0].Outcome != PlayFell || len(rows[0].Tried) != 1 || rows[0].Tried[0] != tried[0] {
		t.Fatalf("the failure's row: %+v (%v)", rows, err)
	}
	if _, err := d.LogPlay(ctx, PlayStart{At: 6000, UserID: 1, TokenID: 7, ItemID: 102, FileID: 1102, Mode: "transcode", Tried: tried, InPlaceOf: fell}); err != nil {
		t.Fatal(err)
	}
	if s, f := kinds(); s != PlayLogKeep || f != PlayFailuresKeep-1 {
		t.Fatalf("after the start: %d starts, %d failures", s, f)
	}
	if n := count(t, d, `SELECT count(*) FROM play_log WHERE id = `+strconv.FormatInt(fell, 10)); n != 0 {
		t.Fatal("the row that told of the fall is still there")
	}
}
