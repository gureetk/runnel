// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
)

// nextUpFixture is watchFixture with the first season of "Harbor Lantern"
// grown to seven episodes, ids 101 to 107, and a second series, "Copper
// Tower", whose first season has the episodes 2101 to 2103. Every
// numbered episode has a file, so that progress can be reported on it.
func nextUpFixture(t *testing.T) *DB {
	t.Helper()
	d := watchFixture(t)
	exec(t, d, `INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number, root_id, path_key,
		  title, sort_title, added_at, updated_seq) VALUES
		(104, 1, 'episode', 11, 10, 1, 4, NULL, NULL, 'Episode 4', 'episode 4', 1, 0),
		(105, 1, 'episode', 11, 10, 1, 5, NULL, NULL, 'Episode 5', 'episode 5', 1, 0),
		(106, 1, 'episode', 11, 10, 1, 6, NULL, NULL, 'Episode 6', 'episode 6', 1, 0),
		(107, 1, 'episode', 11, 10, 1, 7, NULL, NULL, 'Episode 7', 'episode 7', 1, 0),
		(20, 1, 'series', NULL, NULL, NULL, NULL, 1, 'Copper Tower', 'Copper Tower', 'copper tower', 1, 0),
		(21, 1, 'season', 20, 20, 1, NULL, NULL, NULL, 'Season 1', 'season 1', 1, 0),
		(2101, 1, 'episode', 21, 20, 1, 1, NULL, NULL, 'Episode 1', 'episode 1', 1, 0),
		(2102, 1, 'episode', 21, 20, 1, 2, NULL, NULL, 'Episode 2', 'episode 2', 1, 0),
		(2103, 1, 'episode', 21, 20, 1, 3, NULL, NULL, 'Episode 3', 'episode 3', 1, 0)`)
	for _, id := range []int64{104, 105, 106, 107, 2101, 2102, 2103} {
		exec(t, d, `INSERT INTO files (id, root_id, rel_path, size, mtime_ns, first_seen_at, duration_ms) VALUES (?1, 1, ?2, 1, 1, 1, 1440000)`,
			1000+id, fmt.Sprintf("e%d.mkv", id))
		exec(t, d, `INSERT INTO item_files (item_id, file_id, label, part) VALUES (?1, ?2, NULL, 0)`, id, 1000+id)
	}
	return d
}

// played marks episodes played for the user, at a time.
func playedAt(t *testing.T, d *DB, user, at int64, ids ...int64) {
	t.Helper()
	if _, err := d.MarkPlayed(context.Background(), user, ids, true, at, AllAccess()); err != nil {
		t.Fatal(err)
	}
}

// halfWatched reports a minute into an episode, as a player pausing does:
// the position is kept, and the episode shows under Continue watching.
func halfWatched(t *testing.T, d *DB, user, item, at int64) {
	t.Helper()
	if _, err := d.SaveProgress(context.Background(), user, Progress{ItemID: item, FileID: 1000 + item, PositionMS: 60_000, At: at}, AllAccess()); err != nil {
		t.Fatal(err)
	}
}

// TestNextUpLeavesOutAnEpisodeInProgress checks that a series whose next
// episode is started has no Next up entry, and is under Continue watching
// alone (docs/03-data-model.md, section 6).
func TestNextUpLeavesOutAnEpisodeInProgress(t *testing.T) {
	d := nextUpFixture(t)
	ctx := context.Background()
	home := func(user int64) Home {
		t.Helper()
		h, err := d.HomeOf(ctx, user, 0, 0, 20, AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	// Episodes 1 to 5 played, 6 half watched. Another series is at its
	// first episode, and stays in Next up.
	playedAt(t, d, 1, 10, 101)
	playedAt(t, d, 1, 20, 102)
	playedAt(t, d, 1, 30, 103)
	playedAt(t, d, 1, 40, 104)
	playedAt(t, d, 1, 50, 105)
	playedAt(t, d, 1, 5, 2101)
	halfWatched(t, d, 1, 106, 60)
	h := home(1)
	if got := cardIDs(h.Continue); !slices.Equal(got, []int64{106}) {
		t.Fatalf("Continue watching: %v, want episode 6 alone", got)
	}
	if got := cardIDs(h.NextUp); !slices.Equal(got, []int64{2102}) {
		t.Fatalf("Next up with episode 6 half watched: %v, want the other series' 2102 and not episode 7 (107)", got)
	}
	if r, ok, err := d.ResumeOf(ctx, 1, 10, AllAccess()); err != nil || !ok || r.ID != 106 || r.PositionMS != 60_000 {
		t.Fatalf("Play on the series: %+v %v %v, want episode 6 at its position", r, ok, err)
	}
	// Another person has watched nothing.
	if h := home(2); len(h.Continue)+len(h.NextUp) != 0 {
		t.Fatalf("another person's Home: %v %v", cardIDs(h.Continue), cardIDs(h.NextUp))
	}

	// Finished, episode 6 is played: the next one is offered, and the
	// series is no longer under Continue watching.
	playedAt(t, d, 1, 70, 106)
	h = home(1)
	if got := cardIDs(h.Continue); len(got) != 0 {
		t.Fatalf("Continue watching after episode 6: %v", got)
	}
	if got := cardIDs(h.NextUp); !slices.Equal(got, []int64{107, 2102}) {
		t.Fatalf("Next up after episode 6: %v, want 107 then 2102, the series played last first", got)
	}

	// An episode started behind the one played last is not the next one:
	// the series is in both rows, with two different episodes.
	exec(t, d, `DELETE FROM user_state WHERE user_id = 1 AND item_id IN (106, 105)`)
	playedAt(t, d, 1, 80, 107)
	halfWatched(t, d, 1, 106, 90)
	h = home(1)
	if got := cardIDs(h.Continue); !slices.Equal(got, []int64{106}) {
		t.Fatalf("Continue watching with episode 6 behind: %v", got)
	}
	if got := cardIDs(h.NextUp); !slices.Equal(got, []int64{201, 2102}) {
		t.Fatalf("Next up after episode 7, with 6 behind: %v, want 201 then 2102", got)
	}

	// One library, as Home asks for it, and a row of one card.
	h, err := d.HomeOf(ctx, 1, 1, 0, 1, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if got := cardIDs(h.NextUp); !slices.Equal(got, []int64{201}) {
		t.Fatalf("Next up, one card: %v", got)
	}
}

// TestASpecialIsNotLastPlayed checks that a special watched last does not
// move Next up, or a series' Play, back to an episode that was skipped.
func TestASpecialIsNotLastPlayed(t *testing.T) {
	d := nextUpFixture(t)
	ctx := context.Background()
	nextUp := func(user int64) []int64 {
		t.Helper()
		h, err := d.HomeOf(ctx, user, 0, 0, 20, AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		return cardIDs(h.NextUp)
	}
	resume := func(user int64) int64 {
		t.Helper()
		r, ok, err := d.ResumeOf(ctx, user, 10, AllAccess())
		if err != nil || !ok {
			t.Fatalf("resume: %v %v", ok, err)
		}
		return r.ID
	}

	// Episodes 1, 3, 4 and 5 played, 2 skipped, then the special last.
	playedAt(t, d, 1, 10, 101)
	playedAt(t, d, 1, 20, 103)
	playedAt(t, d, 1, 30, 104)
	playedAt(t, d, 1, 40, 105)
	playedAt(t, d, 1, 50, 301)
	if got := nextUp(1); !slices.Equal(got, []int64{106}) {
		t.Fatalf("Next up with a special watched last: %v, want episode 6 (106) and not the skipped 102", got)
	}
	if got := resume(1); got != 106 {
		t.Fatalf("Play on the series with a special watched last: %d, want 106", got)
	}

	// A special played alone is nothing to count from.
	playedAt(t, d, 2, 5, 301)
	if got := nextUp(2); len(got) != 0 {
		t.Fatalf("Next up with a special played alone: %v, want none", got)
	}
	if got := resume(2); got != 101 {
		t.Fatalf("Play on a series with a special played alone: %d, want the first episode", got)
	}
}

// TestUnnumberedEpisodesAreNotUnplayed checks that an episode without a
// number (D51) is not counted in a series' unplayed count, in a library's,
// or in what the played filter says of a series, as Next up steps over it.
func TestUnnumberedEpisodesAreNotUnplayed(t *testing.T) {
	d := nextUpFixture(t)
	ctx := context.Background()
	exec(t, d, `INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number, episode_order,
		  title, sort_title, added_at, updated_seq) VALUES
		(108, 1, 'episode', 11, 10, 1, NULL, 6.5, 'Episode 6.5', 'episode 6.5', 1, 0)`)

	counts := func(user int64) (series, seasons, library map[int64]int) {
		t.Helper()
		var err error
		both, err := d.Unplayed(ctx, user, []int64{10, 20}, []int64{11, 21}, AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		series = map[int64]int{10: both[10], 20: both[20]}
		seasons = map[int64]int{11: both[11], 21: both[21]}
		if library, err = d.UnplayedByLibrary(ctx, user, AllAccess()); err != nil {
			t.Fatal(err)
		}
		return
	}
	listed := func(played int) []int64 {
		t.Helper()
		cards, _, err := d.ListItems(ctx, ListQuery{UserID: 1, LibraryID: 1, Types: []string{"series"}, Played: played, Sort: "title"}, nil, 0, 20, AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		return cardIDs(cards)
	}

	// Nothing played: seven episodes and the second season's one are
	// counted for the series, and the unnumbered one is not. A season
	// counts all of its own.
	series, seasons, library := counts(1)
	if !maps.Equal(series, map[int64]int{10: 8, 20: 3}) || !maps.Equal(seasons, map[int64]int{11: 8, 21: 3}) || !maps.Equal(library, map[int64]int{1: 2, 2: 2}) {
		t.Fatalf("nothing played: series %v, seasons %v, libraries %v", series, seasons, library)
	}

	// Every numbered episode outside the specials played: the series is
	// played, whatever the unnumbered episode and the special are.
	playedAt(t, d, 1, 10, 101, 102, 103, 104, 105, 106, 107, 201)
	series, seasons, library = counts(1)
	if series[10] != 0 || series[20] != 3 || seasons[11] != 1 || !maps.Equal(library, map[int64]int{1: 1, 2: 2}) {
		t.Fatalf("every numbered episode played: series %v, seasons %v, libraries %v; want the series 10 at 0, its season 1 still with its unnumbered episode, and the library at 1 series", series, seasons, library)
	}
	if got := listed(1); !slices.Equal(got, []int64{10}) {
		t.Fatalf("played series: %v, want 10", got)
	}
	if got := listed(0); !slices.Equal(got, []int64{20}) {
		t.Fatalf("series not played: %v, want 20", got)
	}
	// Another person's counts are their own.
	if series, _, library = counts(2); series[10] != 8 || library[1] != 2 {
		t.Fatalf("another person: series %v, libraries %v", series, library)
	}

	// A numbered episode played again, and then unplayed, counts again.
	if _, err := d.MarkPlayed(ctx, 1, []int64{107}, false, 20, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if series, _, library = counts(1); series[10] != 1 || library[1] != 2 {
		t.Fatalf("episode 7 unplayed: series %v, libraries %v", series, library)
	}
	if got := listed(1); len(got) != 0 {
		t.Fatalf("played series with episode 7 unplayed: %v", got)
	}

	// A series whose episodes outside the specials all lack a number has
	// none to count: nothing for Next up to offer, and nothing unplayed.
	exec(t, d, `INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number,
		  title, sort_title, added_at, updated_seq) VALUES
		(30, 1, 'series', NULL, NULL, NULL, NULL, 'Quiet Lamps', 'quiet lamps', 1, 0),
		(31, 1, 'season', 30, 30, 1, NULL, 'Season 1', 'season 1', 1, 0),
		(3101, 1, 'episode', 31, 30, 1, NULL, 'The Cellar', 'cellar', 1, 0)`)
	if both, err := d.Unplayed(ctx, 1, []int64{30}, []int64{31}, AllAccess()); err != nil || len(both) != 1 || both[31] != 1 {
		t.Fatalf("a series of unnumbered episodes: %v %v, want its season to count its own and the series none", both, err)
	}
}

// The episodes of a series, paged from its first, come in the order of
// each of its seasons, and the order Neighbours gives: where two episodes
// of a season have one place and one title, the lower running number goes
// first, whichever way they are read.
func TestTheEpisodesOfASeriesAreInTheOrderOfItsSeasons(t *testing.T) {
	d := nextUpFixture(t)
	ctx := context.Background()
	// Three episodes with no number of their own in a season of Copper
	// Tower, with one title and running numbers that disagree with their
	// ids, so that only the running number puts them in order.
	exec(t, d, `INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number, absolute_number, root_id, path_key,
		  title, sort_title, added_at, updated_seq) VALUES
		(2201, 1, 'episode', 21, 20, 1, NULL, 9, NULL, NULL, 'Special', 'special', 1, 0),
		(2202, 1, 'episode', 21, 20, 1, NULL, 7, NULL, NULL, 'Special', 'special', 1, 0),
		(2203, 1, 'episode', 21, 20, 1, NULL, 8, NULL, NULL, 'Special', 'special', 1, 0)`)

	var bySeason []int64
	cards, err := d.EpisodesOfSeason(ctx, 21, NumberKey{Place: -1}, 100, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		bySeason = append(bySeason, c.ID)
	}

	// One at a time, as a client with a small page reads them.
	var bySeries []int64
	key := EpisodeKey{Season: -1 << 31, Place: -1e18}
	for range 20 {
		page, err := d.EpisodesOfSeries(ctx, 20, key, 1, AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		c := page[0]
		bySeries = append(bySeries, c.ID)
		key = EpisodeKey{Specials: c.Season == 0, Season: c.Season, Place: c.Place, Absolute: c.Absolute, Sort: c.SortTitle, ID: c.ID}
	}
	if !slices.Equal(bySeries, bySeason) {
		t.Fatalf("the series gives %v and its season %v", bySeries, bySeason)
	}
	if want := []int64{2101, 2102, 2103, 2202, 2203, 2201}; !slices.Equal(bySeries, want) {
		t.Fatalf("got %v, want %v", bySeries, want)
	}
}
