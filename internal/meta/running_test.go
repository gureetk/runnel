// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/meta/tmdb"
)

// withRemap builds a series' folder again when its counts change, as
// serve.go wires it.
func (e *fetchEnv) withRemap() {
	e.f.Remap = func(ctx context.Context, libraryID, seriesID int64) error {
		scope, err := e.db.ScopeOfItem(ctx, seriesID)
		if err != nil {
			return err
		}
		_, err = library.BuildIn(ctx, e.db, libraryID, scope, 1)
		return err
	}
}

// running sets the pages of a series of invented seasons, each episode
// titled by its season and number.
func (e *fetchEnv) running(id int, counts ...int) {
	seasons := []any{map[string]any{"season_number": 0, "episode_count": 2}}
	for i, n := range counts {
		seasons = append(seasons, map[string]any{"season_number": i + 1, "episode_count": n})
	}
	b, _ := json.Marshal(map[string]any{"id": id, "name": "Salt Road", "first_air_date": "2010-01-01", "status": "Ended",
		"seasons": seasons, "aggregate_credits": map[string]any{"cast": []any{}, "crew": []any{}}, "images": map[string]any{}})
	e.page(tmdb.SeriesPath(fmt.Sprint(id)), tmdb.SeriesQuery(), string(b))
	for s, n := range counts {
		var eps []any
		for k := 1; k <= n; k++ {
			eps = append(eps, map[string]any{"episode_number": k, "name": fmt.Sprintf("Invented S%dE%d", s+1, k)})
		}
		b, _ := json.Marshal(map[string]any{"season_number": s + 1, "name": fmt.Sprintf("Season %d", s+1), "episodes": eps})
		e.page(tmdb.SeasonPath(fmt.Sprint(id), s+1), tmdb.SeasonQuery(), string(b))
	}
}

// episodes are a library's episodes by their running number, or by file
// name for one without.
func (e *fetchEnv) episodes() map[int]db.ItemSummary {
	e.t.Helper()
	items, err := e.db.LibraryItems(context.Background(), e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[int]db.ItemSummary{}
	for _, it := range items {
		if it.Type == "episode" && it.Absolute > 0 {
			out[it.Absolute] = it
		}
	}
	return out
}

// TestRunningCount: a series numbered in one running count is mapped to
// the provider's seasons by counting, specials left out: every episode is
// shown in the season and with the number the provider gives, and titled
// with its episode there; one past the provider's last is unmapped, keeps
// its title from its number, and puts the series on the review list. The
// episodes keep their ids. A manual match's episode offset maps the files
// anew (01 §6, criterion 4; 06 §6.5).
func TestRunningCount(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withMatcher()
	e.withRemap()
	for _, n := range []int{1, 2, 26, 27, 52, 53, 112, 113} {
		e.put(fmt.Sprintf("Salt Road (2010) [tmdbid-700]/[Grp] Salt Road - %03d [1080p].mkv", n))
	}
	e.put("Salt Road (2010) [tmdbid-700]/Specials/Salt Road - S00E01.mkv")
	e.running(700, 26, 26, 30, 30) // 112 episodes in four seasons
	e.scan()

	series := e.itemIn("Salt Road (2010) [tmdbid-700]")
	if m := e.match(series.ID); m.Numbering != "absolute" || m.State != "matched" {
		t.Fatalf("the series: %+v", m)
	}
	eps := e.episodes()
	ids := map[int]int64{}
	for n, want := range map[int][2]int{1: {1, 1}, 2: {1, 2}, 26: {1, 26}, 27: {2, 1}, 52: {2, 26}, 53: {3, 1}, 112: {4, 30}} {
		ep := eps[n]
		if ep.Season != want[0] || ep.Episode != want[1] || ep.Title != fmt.Sprintf("Invented S%dE%d", want[0], want[1]) {
			t.Errorf("episode %d: S%dE%d %q, want S%dE%d", n, ep.Season, ep.Episode, ep.Title, want[0], want[1])
		}
		ids[n] = ep.ID
	}
	if ep := eps[113]; ep.Title != "Episode 113" {
		t.Errorf("the unmapped episode: %+v", ep)
	}
	ids[113] = eps[113].ID
	if n, _ := e.db.MatchNote(ctx, series.ID); n != `{"reason":"unmapped","files":1}` {
		t.Errorf("the series' note: %s", n)
	}
	page, err := e.db.Review(ctx, false, true, nil, 10)
	if err != nil || len(page) != 1 || page[0].ID != series.ID || page[0].State != "review" {
		t.Errorf("the review list: %+v %v", page, err)
	}
	// The special keeps its number; nothing more is asked for a second
	// round.
	before := e.requests()
	e.scan()
	if _, err := e.f.Queue(ctx, 0, true); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if got := e.requests(); got != before {
		t.Errorf("a second round made %d requests", got-before)
	}
	for n, id := range ids {
		if got := e.episodes()[n].ID; got != id {
			t.Errorf("episode %d: id %d, was %d", n, got, id)
		}
	}

	// A manual match with an episode offset of 1: file 1 is the
	// provider's episode 2, and 112 and 113 fall past the last.
	if err := e.db.SetOverride(ctx, series.ID, db.Override{Provider: "tmdb", Value: "700", EpisodeOffset: 1}, 1); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if err := e.f.Refresh(ctx, series.ID, e.lib.ID); err != nil {
		t.Fatal(err)
	}
	e.drain()
	eps = e.episodes()
	if ep := eps[1]; ep.Season != 1 || ep.Episode != 2 || ep.Title != "Invented S1E2" || ep.ID != ids[1] {
		t.Errorf("file 1 with an offset: %+v", ep)
	}
	if ep := eps[26]; ep.Season != 2 || ep.Episode != 1 || ep.Title != "Invented S2E1" {
		t.Errorf("file 26 with an offset: %+v", ep)
	}
	if n, _ := e.db.MatchNote(ctx, series.ID); n != `{"reason":"unmapped","files":2}` {
		t.Errorf("the series' note with an offset: %s", n)
	}
}

func TestMapRunning(t *testing.T) {
	counts := db.SeasonCounts{{1, 26}, {2, 26}, {3, 0}, {4, 30}}
	for _, c := range []struct {
		n, so, eo int
		s, e      int
		ok        bool
	}{
		{1, 0, 0, 1, 1, true}, {26, 0, 0, 1, 26, true}, {27, 0, 0, 2, 1, true}, {53, 0, 0, 4, 1, true},
		{82, 0, 0, 4, 30, true}, {83, 0, 0, 0, 0, false}, {0, 0, 0, 0, 0, false},
		{1, 1, 0, 2, 1, true}, {1, 0, 25, 1, 26, true}, {5, 0, -5, 0, 0, false},
	} {
		s, e, ok := db.MapRunning(counts, c.n, c.so, c.eo)
		if s != c.s || e != c.e || ok != c.ok {
			t.Errorf("%d (offsets %d, %d): S%dE%d %v, want S%dE%d %v", c.n, c.so, c.eo, s, e, ok, c.s, c.e, c.ok)
		}
	}
}
