// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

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
	if _, err := e.db.SetOverride(ctx, series.ID, db.Override{Provider: "tmdb", Value: "700", EpisodeOffset: 1}, 1); err != nil {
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

// TestRunningByCounts: a series none of whose files sits in a season
// folder, numbered without season tokens past what its season holds at
// the provider, is one running count, mapped by counting, its episodes
// keeping their ids; a series in season folders keeps its numbers
// (06 §5; 01 §6, criterion 4).
func TestRunningByCounts(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for n := 1; n <= 24; n++ {
		e.put(fmt.Sprintf("Glass Harbor (2020) [tmdbid-701]/Glass Harbor - %02d.mkv", n))
		e.put(fmt.Sprintf("Paper Comets (2005) [tmdbid-702]/Season 01/Paper Comets - %02d.mkv", n))
	}
	e.put("Glass Harbor (2020) [tmdbid-701]/Specials/Glass Harbor - S00E01.mkv")
	e.running(701, 12, 12)
	e.running(702, 12, 12)

	// Built before any key: both are numbered by season.
	e.key = ""
	e.scan()
	harbor, comets := e.itemIn("Glass Harbor (2020) [tmdbid-701]"), e.itemIn("Paper Comets (2005) [tmdbid-702]")
	of := func(series int64, absolute bool) map[int]db.ItemSummary {
		items, err := e.db.LibraryItems(ctx, e.lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int]db.ItemSummary{}
		for _, it := range items {
			if it.Type != "episode" || it.SeriesID != series || it.Season == 0 {
				continue
			}
			n := it.Episode
			if absolute {
				n = it.Absolute
			}
			out[n] = it
		}
		return out
	}
	before := of(harbor.ID, false)
	if len(before) != 24 || e.match(harbor.ID).Numbering != "seasons" {
		t.Fatalf("before the counts: %d episodes, %+v", len(before), e.match(harbor.ID))
	}

	e.key = inventedKey
	if _, err := e.f.Queue(ctx, 0, true); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if m := e.match(harbor.ID); m.Numbering != "absolute" {
		t.Fatalf("the series without season folders: %+v", m)
	}
	after := of(harbor.ID, true)
	for n := 1; n <= 24; n++ {
		ep, want := after[n], [2]int{1, n}
		if n > 12 {
			want = [2]int{2, n - 12}
		}
		if ep.Season != want[0] || ep.Episode != want[1] || ep.Title != fmt.Sprintf("Invented S%dE%d", want[0], want[1]) {
			t.Errorf("file %d: S%dE%d %q, want S%dE%d", n, ep.Season, ep.Episode, ep.Title, want[0], want[1])
		}
		if ep.ID != before[n].ID {
			t.Errorf("file %d: id %d, was %d", n, ep.ID, before[n].ID)
		}
	}
	if n, _ := e.db.MatchNote(ctx, harbor.ID); n != "" {
		t.Errorf("the series' note: %s", n)
	}
	// The special keeps its number.
	items, _ := e.db.LibraryItems(ctx, e.lib.ID)
	specials := 0
	for _, it := range items {
		if it.Type == "episode" && it.SeriesID == harbor.ID && it.Season == 0 && it.Episode == 1 {
			specials++
		}
	}
	if specials != 1 {
		t.Errorf("%d specials", specials)
	}
	// In a season folder, the numbers stand.
	if m := e.match(comets.ID); m.Numbering != "seasons" {
		t.Errorf("the series in season folders: %+v", m)
	}
	if ep := of(comets.ID, false)[13]; ep.Season != 1 || ep.Title != "Episode 13" {
		t.Errorf("the 13th file in a season folder: %+v", ep)
	}

	// Nothing more is asked for a second round, and nothing moves.
	asked := e.requests()
	e.scan()
	if _, err := e.f.Queue(ctx, 0, true); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if got := e.requests(); got != asked {
		t.Errorf("a second round made %d requests", got-asked)
	}
	if got := of(harbor.ID, true); got[13].ID != before[13].ID || got[13].Season != 2 {
		t.Errorf("after a second round: %+v", got[13])
	}

	// A file past the provider's last is unmapped, and puts the series on
	// the review list.
	e.put("Glass Harbor (2020) [tmdbid-701]/Glass Harbor - 25.mkv")
	e.scan()
	if ep := of(harbor.ID, true)[25]; ep.Title != "Episode 25" {
		t.Errorf("the unmapped file: %+v", ep)
	}
	if n, _ := e.db.MatchNote(ctx, harbor.ID); n != `{"reason":"unmapped","files":1}` {
		t.Errorf("the series' note: %s", n)
	}

	// Numbered by season by hand, it is read as its names say again, and
	// its episodes follow their files.
	if _, err := e.db.SetOverride(ctx, harbor.ID, db.Override{Provider: "tmdb", Value: "701", Numbering: "seasons"}, 1); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if m := e.match(harbor.ID); m.Numbering != "seasons" {
		t.Errorf("numbered by season by hand: %+v", m)
	}
	if ep := of(harbor.ID, false)[13]; ep.Season != 1 || ep.ID != before[13].ID {
		t.Errorf("file 13 numbered by season by hand: %+v", ep)
	}
}

// TestNumberByCounts: which series the provider's counts make one running
// count.
func TestNumberByCounts(t *testing.T) {
	counts := db.SeasonCounts{{1, 12}, {2, 12}}
	series := func(loose bool, eps ...db.DesiredEpisode) db.DesiredSeries {
		return db.DesiredSeries{Loose: loose, Episodes: eps}
	}
	counted := func(n int) db.DesiredEpisode { return db.DesiredEpisode{Season: 1, Episode: n, Counted: true} }
	explicit := db.DesiredEpisode{Season: 1, Episode: 13}
	for _, c := range []struct {
		name   string
		s      db.DesiredSeries
		o      db.Override
		counts db.SeasonCounts
		want   bool
	}{
		{"past its season", series(true, counted(1), counted(13)), db.Override{}, counts, true},
		{"within its season", series(true, counted(1), counted(12)), db.Override{}, counts, false},
		{"in season folders", series(false, counted(1), counted(13)), db.Override{}, counts, false},
		{"by token", series(true, counted(1), explicit), db.Override{}, counts, false},
		{"not fetched", series(true, counted(1), counted(13)), db.Override{}, nil, false},
		{"by season by hand", series(true, counted(13)), db.Override{Numbering: "seasons"}, counts, false},
		{"past its season with an offset", series(true, counted(12)), db.Override{EpisodeOffset: 1}, counts, true},
		{"within it with an offset", series(true, counted(13), counted(24)), db.Override{SeasonOffset: 1, EpisodeOffset: -12}, counts, false},
		{"past a later season", series(true, counted(13)), db.Override{SeasonOffset: 1}, counts, true},
		{"a season not counted", series(true, db.DesiredEpisode{Season: 3, Episode: 40, Counted: true}), db.Override{}, counts, false},
	} {
		s := c.s
		db.NumberSeries(&s, c.o, c.counts)
		if s.Absolute != c.want {
			t.Errorf("%s: absolute %v, want %v", c.name, s.Absolute, c.want)
		}
	}
	s := series(true, counted(1), counted(13), explicit)
	if unmapped := db.NumberSeries(&s, db.Override{}, counts); unmapped != 0 {
		t.Errorf("%d unmapped", unmapped)
	}
	if e := s.Episodes; e[0].Absolute != 1 || e[1].Season != 2 || e[1].Episode != 1 || e[2].Absolute != 0 || e[2].Episode != 13 {
		t.Errorf("mapped: %+v", e)
	}
	// A file that runs from one season into the next is shown to the end
	// of its own.
	two := func(from, to int) db.DesiredEpisode {
		return db.DesiredEpisode{Season: 1, Episode: from, EpisodeEnd: to, Counted: true}
	}
	s = series(true, two(12, 13), two(11, 13), two(14, 15))
	db.NumberSeries(&s, db.Override{}, counts)
	for i, want := range [][3]int{{1, 12, 0}, {1, 11, 12}, {2, 2, 3}} {
		if e := s.Episodes[i]; e.Season != want[0] || e.Episode != want[1] || e.EpisodeEnd != want[2] {
			t.Errorf("a file of several: S%dE%d to %d, want %v", e.Season, e.Episode, e.EpisodeEnd, want)
		}
	}
}

type recordedStills struct {
	refs map[int64]string
}

func (r *recordedStills) Want(_ context.Context, _, itemID int64, kind, ref string, _ ...db.Title) error {
	if kind == "thumb" && ref != "" {
		r.refs[itemID] = ref
	}
	return nil
}

// runningContinued sets the pages of a series whose episode numbers run on
// across seasons instead of restarting at 1 in each season.
func (e *fetchEnv) runningContinued(id int, counts ...int) {
	seasons := []any{map[string]any{"season_number": 0, "episode_count": 1}}
	for i, n := range counts {
		seasons = append(seasons, map[string]any{"season_number": i + 1, "episode_count": n})
	}
	b, _ := json.Marshal(map[string]any{"id": id, "name": "Salt Road", "first_air_date": "2010-01-01", "status": "Ended",
		"seasons": seasons, "aggregate_credits": map[string]any{"cast": []any{}, "crew": []any{}}, "images": map[string]any{}})
	e.page(tmdb.SeriesPath(fmt.Sprint(id)), tmdb.SeriesQuery(), string(b))
	num := 1
	for s, n := range counts {
		var eps []any
		for k := 1; k <= n; k++ {
			eps = append(eps, map[string]any{
				"episode_number": num,
				"name":           fmt.Sprintf("Invented S%dE%d", s+1, num),
				"overview":       fmt.Sprintf("Overview %d", num),
				"air_date":       fmt.Sprintf("201%d-01-%02d", s, min(k, 28)),
				"runtime":        24,
				"still_path":     fmt.Sprintf("/still-%d.jpg", num),
			})
			num++
		}
		// Reverse order and append a duplicate in season 2 so sorting and
		// keeping the first entry for a number are both exercised.
		if s == 1 && len(eps) > 1 {
			first := eps[0].(map[string]any)
			for i, j := 0, len(eps)-1; i < j; i, j = i+1, j-1 {
				eps[i], eps[j] = eps[j], eps[i]
			}
			eps = append(eps, map[string]any{
				"episode_number": first["episode_number"],
				"name":           "Duplicate Should Be Ignored",
				"overview":       "Duplicate overview",
				"air_date":       "2099-01-01",
				"runtime":        99,
				"still_path":     "/dup.jpg",
			})
		}
		b, _ := json.Marshal(map[string]any{"season_number": s + 1, "name": fmt.Sprintf("Season %d", s+1), "episodes": eps})
		e.page(tmdb.SeasonPath(fmt.Sprint(id), s+1), tmdb.SeasonQuery(), string(b))
	}
}

// TestRunningCountContinuedNumbers: when a provider splits a series into
// seasons whose episode numbers continue rather than restarting at 1, a
// running-count episode is looked up by position in the sorted,
// deduplicated season (including multi-episode files and stills), while an
// episode with an explicit SxxEyy token is still looked up by number.
func TestRunningCountContinuedNumbers(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withMatcher()
	e.withRemap()
	stills := &recordedStills{refs: map[int64]string{}}
	e.f.Images = stills

	// Series A: running count files in season 1 (1, 61) and season 2 (62, 71, 72-73).
	// File 72-73 is a single file holding two running-count episodes.
	e.put("Salt Road (2010) [tmdbid-710]/[Grp] Salt Road - 0001.mkv")
	e.put("Salt Road (2010) [tmdbid-710]/[Grp] Salt Road - 0061.mkv")
	e.put("Salt Road (2010) [tmdbid-710]/[Grp] Salt Road - 0062.mkv")
	e.put("Salt Road (2010) [tmdbid-710]/[Grp] Salt Road - 0071.mkv")
	e.put("Salt Road (2010) [tmdbid-710]/[Grp] Salt Road - 0072-0073.mkv")
	// An explicit token in the same series must still match by episode number.
	e.put("Salt Road (2010) [tmdbid-710]/Salt Road - S02E62.mkv")
	// Season 1 has 61 episodes (1..61); season 2 has 26 episodes (62..87).
	e.runningContinued(710, 61, 26)
	e.scan()

	// In season 2, 0062 is S2 pos 1 (ep 62) and 0071 is S2 pos 10 (ep 71).
	// 0072-0073 is S2 pos 11-12 (ep 72-73).
	// S02E62 has absolute=0, season=2, episode=62, so it does not collide with
	// running-count key (absolute=62) in the database.
	series := e.itemIn("Salt Road (2010) [tmdbid-710]")
	if _, err := e.db.SetOverride(ctx, series.ID, db.Override{Provider: "tmdb", Value: "710", Numbering: "absolute"}, 1); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if err := e.f.Refresh(ctx, series.ID, e.lib.ID); err != nil {
		t.Fatal(err)
	}
	e.drain()

	items, err := e.db.LibraryItems(ctx, e.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	byAbs := map[int]db.ItemSummary{}
	var explicitS2E62 db.ItemSummary
	for _, it := range items {
		if it.Type != "episode" || it.SeriesID != series.ID {
			continue
		}
		if it.Absolute > 0 {
			byAbs[it.Absolute] = it
		} else if it.Season == 2 && it.Episode == 62 {
			explicitS2E62 = it
		}
	}

	// Case 1: running count gets right title, overview, date and still in seasons 1 and 2.
	for _, c := range []struct {
		abs      int
		season   int
		pos      int
		provider int
		date     string
	}{
		{1, 1, 1, 1, "2010-01-01"},
		{61, 1, 61, 61, "2010-01-28"},
		{62, 2, 1, 62, "2011-01-01"},
		{71, 2, 10, 71, "2011-01-10"},
	} {
		ep, ok := byAbs[c.abs]
		if !ok {
			t.Fatalf("missing running episode %d", c.abs)
		}
		card, err := e.db.Item(ctx, ep.ID, db.AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		wantTitle := fmt.Sprintf("Invented S%dE%d", c.season, c.provider)
		wantOverview := fmt.Sprintf("Overview %d", c.provider)
		wantStill := fmt.Sprintf("/still-%d.jpg", c.provider)
		if card.Season != c.season || card.Episode != c.pos {
			t.Errorf("abs %d: shown as S%dE%d, want S%dE%d", c.abs, card.Season, card.Episode, c.season, c.pos)
		}
		if card.Title != wantTitle || card.Overview != wantOverview || card.Date != c.date {
			t.Errorf("abs %d: got title=%q overview=%q date=%q, want %q %q %q",
				c.abs, card.Title, card.Overview, card.Date, wantTitle, wantOverview, c.date)
		}
		if gotStill := stills.refs[ep.ID]; gotStill != wantStill {
			t.Errorf("abs %d: still %q, want %q", c.abs, gotStill, wantStill)
		}
	}

	// Case 2: explicit S02E62 token is still found by its episode number.
	if explicitS2E62.ID == 0 {
		t.Fatal("missing explicit S02E62 episode")
	}
	card, err := e.db.Item(ctx, explicitS2E62.ID, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Invented S2E62" || card.Overview != "Overview 62" || card.Date != "2011-01-01" {
		t.Errorf("explicit S02E62: got title=%q overview=%q date=%q", card.Title, card.Overview, card.Date)
	}
	if gotStill := stills.refs[explicitS2E62.ID]; gotStill != "/still-62.jpg" {
		t.Errorf("explicit S02E62: still %q, want /still-62.jpg", gotStill)
	}

	// Case 3: a file holding two episodes of a running count gets both titles.
	multi, ok := byAbs[72]
	if !ok {
		t.Fatal("missing running multi-episode 72-73")
	}
	multiCard, err := e.db.Item(ctx, multi.ID, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	wantMultiTitle := "Invented S2E72 / Invented S2E73"
	if multiCard.Title != wantMultiTitle || multiCard.Overview != "Overview 72" || multiCard.Date != "2011-01-11" {
		t.Errorf("multi 72-73: got title=%q overview=%q date=%q, want %q %q %q",
			multiCard.Title, multiCard.Overview, multiCard.Date, wantMultiTitle, "Overview 72", "2011-01-11")
	}
	if gotStill := stills.refs[multi.ID]; gotStill != "/still-72.jpg" {
		t.Errorf("multi 72-73: still %q, want /still-72.jpg", gotStill)
	}

	// Case 4: a season whose numbers start at 1 behaves as before (TestRunningCount
	// covers it too; verify one more direct series here with season 2 starting at 1).
	e.put("Glass Harbor (2020) [tmdbid-711]/[Grp] Glass Harbor - 001.mkv")
	e.put("Glass Harbor (2020) [tmdbid-711]/[Grp] Glass Harbor - 027.mkv")
	e.running(711, 26, 26)
	e.scan()
	harbor := e.itemIn("Glass Harbor (2020) [tmdbid-711]")
	if err := e.f.Refresh(ctx, harbor.ID, e.lib.ID); err != nil {
		t.Fatal(err)
	}
	e.drain()
	harborItems, err := e.db.LibraryItems(ctx, e.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range harborItems {
		if it.Type != "episode" || it.SeriesID != harbor.ID {
			continue
		}
		if it.Absolute == 27 && (it.Season != 2 || it.Episode != 1 || it.Title != "Invented S2E1") {
			t.Errorf("season starting at 1: abs 27 got S%dE%d %q, want S2E1 Invented S2E1", it.Season, it.Episode, it.Title)
		}
	}
}

// TestRunningCountRefreshAfterFix verifies how existing affected episodes
// get their details after updating: because the old ApplySeason already
// stamped refreshed_at on the series, season, and unmatched episodes,
// "Refresh all details" (Queue with again=true) does not re-queue the
// series while its refreshed_at is younger than 30 days (7 days while
// airing). An item refresh (POST /admin/items/{id}/refresh) mends it
// immediately, and the nightly/library Queue mends it once it ages out.
func TestRunningCountRefreshAfterFix(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withMatcher()
	e.withRemap()
	now := time.Now()
	e.f.now = func() time.Time { return now }
	e.put("Salt Road (2010) [tmdbid-712]/[Grp] Salt Road - 0001.mkv")
	e.put("Salt Road (2010) [tmdbid-712]/[Grp] Salt Road - 0071.mkv")
	e.runningContinued(712, 61, 26)
	// First return an empty episode list for season 2 so episode 71 keeps
	// its fallback title "Episode 71" while series, season, and episode all
	// have refreshed_at stamped — the state the bug left behind.
	emptyS2, _ := json.Marshal(map[string]any{"season_number": 2, "name": "Season 2", "episodes": []any{}})
	e.page(tmdb.SeasonPath("712", 2), tmdb.SeasonQuery(), string(emptyS2))
	e.scan()

	series := e.itemIn("Salt Road (2010) [tmdbid-712]")
	if ep := e.episodes()[71]; ep.Title != "Episode 71" {
		t.Fatalf("setup: abs 71 got %q, want Episode 71", ep.Title)
	}

	// Replace season 2 with the full continued-number episodes.
	e.runningContinued(712, 61, 26)

	// "Refresh all details" calls f.Queue(ctx, libID, true). Because
	// refreshed_at is recent, it queues nothing and does not fix episode 71.
	queued, err := e.f.Queue(ctx, e.lib.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if queued != 0 {
		t.Fatalf("library refresh queued %d fetches for a freshly fetched series, want 0", queued)
	}
	if got := e.episodes()[71]; got.Title != "Episode 71" {
		t.Fatalf("after library refresh: abs 71 got %q, want Episode 71", got.Title)
	}

	// Item refresh (POST /admin/items/{id}/refresh) forces a re-fetch and mends it now.
	if err := e.f.Refresh(ctx, series.ID, e.lib.ID); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if got := e.episodes()[71]; got.Title != "Invented S2E71" {
		t.Fatalf("after item refresh: abs 71 got %q, want Invented S2E71", got.Title)
	}

	// Also prove an affected series mends by itself once refreshed_at passes
	// 30 days (Every), when the nightly walk (or library refresh) calls Queue.
	e.put("Glass Harbor (2020) [tmdbid-713]/[Grp] Glass Harbor - 0001.mkv")
	e.put("Glass Harbor (2020) [tmdbid-713]/[Grp] Glass Harbor - 0071.mkv")
	e.runningContinued(713, 61, 26)
	s2Key := tmdb.CacheKey(tmdb.SeasonPath("713", 2), tmdb.SeasonQuery())
	fullS2 := e.tmdb.Pages[s2Key]
	e.page(tmdb.SeasonPath("713", 2), tmdb.SeasonQuery(), string(emptyS2))
	e.scan()
	harbor := e.itemIn("Glass Harbor (2020) [tmdbid-713]")
	var ep71ID int64
	for _, it := range e.episodes() {
		if it.SeriesID == harbor.ID && it.Absolute == 71 {
			ep71ID = it.ID
			if it.Title != "Episode 71" {
				t.Fatalf("setup harbor: abs 71 got %q, want Episode 71", it.Title)
			}
		}
	}
	// Put the full season 2 body in cache (as an already-updated server has
	// after the bug) and advance the fetcher's clock past 30 days.
	if err := e.db.CachePut(ctx, "tmdb", s2Key, 200, []byte(fullS2), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(Every + time.Minute)
	queued, err = e.f.Queue(ctx, e.lib.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if queued != 2 {
		t.Fatalf("after 30 days, Queue queued %d fetches, want 2", queued)
	}
	e.drain()
	card, err := e.db.Item(ctx, ep71ID, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Invented S2E71" {
		t.Fatalf("after 30-day refresh: harbor abs 71 got %q, want Invented S2E71", card.Title)
	}
}
