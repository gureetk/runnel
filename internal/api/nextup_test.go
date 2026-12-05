// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"slices"
	"testing"
	"time"
)

// nextUpShow is a series of seven numbered episodes, one episode without a
// number (D51) and a special, in files generated for the test.
func nextUpShow(t *testing.T) *browse {
	t.Helper()
	files := []string{
		"Copper Tower (2007)/Season 01/Copper Tower - S01E01.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - S01E02.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - S01E03.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - S01E04.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - S01E05.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - S01E06.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - S01E07.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - Behind the Lighthouse.mkv",
		"Copper Tower (2007)/Specials/Copper Tower - S00E01.mkv",
	}
	b := newBrowseWith(t, files...)
	// The fixture's files were found now, by the real clock: the test
	// clock starts there too.
	b.clockMu.Lock()
	b.clock = time.Now()
	b.clockMu.Unlock()
	return b
}

// nextUpEpisodes finds the series' episodes by their place: season*100 +
// episode, and 999 for the one without a number.
func (b *browse) nextUpEpisodes(t *testing.T) map[int]cardBody {
	t.Helper()
	var page itemsPage
	b.call(t, "GET", "/api/v1/items?series="+idStr(b.series(t).ID)+"&type=episode&limit=50", b.token, "", nil, &page)
	out := map[int]cardBody{}
	for _, e := range page.Items {
		if e.Episode == nil || e.Episode.None {
			out[999] = e
			continue
		}
		out[*e.Season*100+e.Episode.N] = e
	}
	if len(out) != 9 {
		t.Fatalf("episodes %+v", page.Items)
	}
	return out
}

type homeRows struct {
	Continue []cardBody `json:"continue"`
	NextUp   []cardBody `json:"next_up"`
}

func (b *browse) homeRows(t *testing.T) homeRows {
	t.Helper()
	var h homeRows
	if rec := b.call(t, "GET", "/api/v1/home", b.token, "", nil, &h); rec.Code != 200 {
		t.Fatalf("home: %d", rec.Code)
	}
	return h
}

func idsOf(cards []cardBody) []int64 {
	out := []int64{}
	for _, c := range cards {
		out = append(out, c.ID)
	}
	return out
}

// play marks episodes played, a minute after the one before.
func (b *browse) play(t *testing.T, eps ...cardBody) {
	t.Helper()
	for _, e := range eps {
		b.advance(time.Minute)
		b.call(t, "PUT", "/api/v1/items/"+idStr(e.ID)+"/played", b.token, "", nil, nil)
	}
}

// TestNextUpWithAnEpisodeInProgress follows a series through Home on the
// wire: with episode 6 half watched, the series is under Continue
// watching and not under Next up, and Play on it resumes episode 6.
func TestNextUpWithAnEpisodeInProgress(t *testing.T) {
	b := nextUpShow(t)
	e := b.nextUpEpisodes(t)
	series := b.series(t)
	b.play(t, e[101], e[102], e[103], e[104], e[105])
	if h := b.homeRows(t); len(h.NextUp) != 1 || h.NextUp[0].ID != e[106].ID || len(h.Continue) != 0 {
		t.Fatalf("Home after episode 5: continue %v, next up %v, want 6 under Next up", idsOf(h.Continue), idsOf(h.NextUp))
	}

	// A minute into episode 6.
	var detail detailBody
	b.call(t, "GET", "/api/v1/items/"+idStr(e[106].ID), b.token, "", nil, &detail)
	b.advance(time.Minute)
	if rec := b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": "n1", "item_id": e[106].ID,
		"file_id": (*detail.Files)[0].ID, "position_ms": 60_000, "state": "paused", "mode": "direct"}, nil); rec.Code != 204 {
		t.Fatalf("progress: %d", rec.Code)
	}
	h := b.homeRows(t)
	if !slices.Equal(idsOf(h.Continue), []int64{e[106].ID}) || len(h.NextUp) != 0 {
		t.Fatalf("Home with episode 6 half watched: continue %v, next up %v (episode 7 is %d), want episode 6 under Continue watching alone",
			idsOf(h.Continue), idsOf(h.NextUp), e[107].ID)
	}
	if r := b.resumeOf(t, series.ID); r.ID != e[106].ID || r.PositionMS != 60_000 {
		t.Fatalf("Play on the series: %+v, want episode 6 at its position", r)
	}

	// Played to its end, episode 6 gives the series back to Next up.
	b.play(t, e[106])
	if h := b.homeRows(t); len(h.Continue) != 0 || !slices.Equal(idsOf(h.NextUp), []int64{e[107].ID}) {
		t.Fatalf("Home after episode 6: continue %v, next up %v, want episode 7 under Next up", idsOf(h.Continue), idsOf(h.NextUp))
	}
}

// TestNextUpAfterASpecial checks on the wire that a special watched last
// does not move Next up back to an episode that was skipped, and that
// Play on the series agrees.
func TestNextUpAfterASpecial(t *testing.T) {
	b := nextUpShow(t)
	e := b.nextUpEpisodes(t)
	series := b.series(t)
	b.play(t, e[101], e[103], e[104], e[105], e[1])
	if h := b.homeRows(t); !slices.Equal(idsOf(h.NextUp), []int64{e[106].ID}) {
		t.Fatalf("Next up with a special watched last: %v, want episode 6 (%d) and not the skipped 2 (%d)", idsOf(h.NextUp), e[106].ID, e[102].ID)
	}
	if r := b.resumeOf(t, series.ID); r.ID != e[106].ID {
		t.Fatalf("Play on the series: %+v, want episode 6", r)
	}
}

// TestUnplayedLeavesOutEpisodesWithoutANumber checks on the wire that an
// episode without a number is not counted in a series' unplayed count, in
// its library's, or in the played filter, and is in its season's.
func TestUnplayedLeavesOutEpisodesWithoutANumber(t *testing.T) {
	b := nextUpShow(t)
	e := b.nextUpEpisodes(t)
	series := b.series(t)
	counts := func() (seriesUnplayed, seasonEpisodes, seasonUnplayed, library int) {
		t.Helper()
		d := b.detail(t, b.token, series.ID)
		if d.Counts == nil || d.Counts.Unplayed == nil || d.Seasons == nil || len(*d.Seasons) != 2 {
			t.Fatalf("series detail %+v", d)
		}
		first := (*d.Seasons)[0]
		var libs struct{ Libraries []libraryBody }
		b.call(t, "GET", "/api/v1/libraries", b.token, "", nil, &libs)
		return *d.Counts.Unplayed, *first.Counts.Episodes, *first.Counts.Unplayed, libs.Libraries[1].Unplayed
	}
	playedSeries := func(played string) []int64 {
		t.Helper()
		var page itemsPage
		if rec := b.call(t, "GET", "/api/v1/items?library=2&played="+played, b.token, "", nil, &page); rec.Code != 200 {
			t.Fatalf("played=%s: %d %s", played, rec.Code, rec.Body.String())
		}
		return idsOf(page.Items)
	}

	if su, se, ssu, lib := counts(); su != 7 || se != 8 || ssu != 8 || lib != 1 {
		t.Fatalf("nothing played: series %d unplayed, season 1 %d episodes and %d unplayed, library %d", su, se, ssu, lib)
	}
	if got := playedSeries("false"); !slices.Equal(got, []int64{series.ID}) || len(playedSeries("true")) != 0 {
		t.Fatalf("nothing played: played=false %v", got)
	}
	b.play(t, e[101], e[102], e[103], e[104], e[105], e[106], e[107])
	if su, se, ssu, lib := counts(); su != 0 || se != 8 || ssu != 1 || lib != 0 {
		t.Fatalf("every numbered episode played: series %d unplayed, season 1 %d episodes and %d unplayed, library %d; want the series and the library at 0, the season with its one",
			su, se, ssu, lib)
	}
	if got := playedSeries("true"); !slices.Equal(got, []int64{series.ID}) || len(playedSeries("false")) != 0 {
		t.Fatalf("every numbered episode played: played=true %v", got)
	}
	if h := b.homeRows(t); len(h.NextUp) != 0 || len(h.Continue) != 0 {
		t.Fatalf("Home with nothing left to play: %v %v", idsOf(h.Continue), idsOf(h.NextUp))
	}
}
