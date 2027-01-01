// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
)

// dated sets the pages of series 700, ended, with the dates of its
// seasons' episodes, from season 1 on, and of its specials. The numbers of
// a season run on from the one before with on.
func (e *fetchEnv) dated(on bool, specials []string, seasons ...[]string) {
	e.t.Helper()
	list := []any{}
	first := 1
	for n, dates := range append([][]string{specials}, seasons...) {
		if len(dates) == 0 {
			continue
		}
		list = append(list, map[string]any{"season_number": n, "episode_count": len(dates)})
		if !on || n <= 1 {
			first = 1
		}
		eps := []any{}
		for _, d := range dates {
			ep := map[string]any{"episode_number": first, "air_date": d, "name": fmt.Sprintf("Invented S%dE%d", n, first),
				"overview": "What happens there.", "runtime": 24, "vote_average": 7.0, "vote_count": 3}
			if d == "" {
				ep["air_date"] = nil
			}
			if n == 0 {
				ep["still_path"] = fmt.Sprintf("/special%d.jpg", first)
			}
			eps = append(eps, ep)
			first++
		}
		b, _ := json.Marshal(map[string]any{"season_number": n, "name": fmt.Sprintf("Season %d", n), "episodes": eps})
		e.page(tmdb.SeasonPath("700", n), tmdb.SeasonQuery(), string(b))
	}
	b, _ := json.Marshal(map[string]any{"id": 700, "name": "Salt Road", "first_air_date": "2010-01-01", "status": "Ended", "seasons": list,
		"aggregate_credits": map[string]any{"cast": []any{}, "crew": []any{}}, "images": map[string]any{}})
	e.page(tmdb.SeriesPath("700"), tmdb.SeriesQuery(), string(b))
}

// stills is what an item's images were asked for.
type stills map[int64]string

func (s stills) Want(_ context.Context, _, item int64, kind, ref string, _ ...db.Title) error {
	if kind == "thumb" && ref != "" {
		s[item] = ref
	}
	return nil
}

// decimal is the library's one episode without a number in a season.
func (e *fetchEnv) decimal() db.Card {
	e.t.Helper()
	items, err := e.db.LibraryItems(context.Background(), e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, it := range items {
		if it.Type == "episode" && it.Episode == 0 {
			c, err := e.db.Item(context.Background(), it.ID, db.AllAccess())
			if err != nil {
				e.t.Fatal(err)
			}
			return c
		}
	}
	e.t.Fatal("no episode without a number")
	return db.Card{}
}

const saltRoad = "Salt Road (2010) [tmdbid-700]/"

// TestDecimalEpisode: an episode such as 08.5 takes the title, the
// overview, the date and the still of the one special first shown between
// episodes 8 and 9. It keeps its id, its place and what was watched of it,
// and is not on the review list, whether a special is found or not
// (D122; 06 §6.9).
func TestDecimalEpisode(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	got := stills{}
	e.f.Images = got
	for _, n := range []string{"07", "08", "08.5", "09"} {
		e.put(saltRoad + "Season 01/Salt Road - " + n + ".mkv")
	}
	week := []string{"2010-01-01", "2010-01-08", "2010-01-15", "2010-01-22", "2010-01-29", "2010-02-05", "2010-02-12", "2010-02-19", "2010-02-26"}
	// None between them: one on each day itself, one before, one undated.
	e.dated(false, []string{"2010-02-19", "2010-02-26", "2009-12-31", ""}, week)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	named := e.decimal()
	check := func(what, title, overview, date string) {
		t.Helper()
		d := e.decimal()
		if d.Title != title || d.Overview != overview || d.Date != date {
			t.Errorf("%s: %q, %q, %q", what, d.Title, d.Overview, d.Date)
		}
		if d.ID != named.ID || d.Season != 1 || d.Place != 8.5 || d.RuntimeMS != 0 || d.Rating != 0 {
			t.Errorf("%s: %+v, was %+v", what, d, named)
		}
		if _, on := e.onReview(d.ID); on {
			t.Errorf("%s: it is on the review list", what)
		}
		if _, on := e.onReview(id); on {
			t.Errorf("%s: its series is on the review list", what)
		}
	}
	check("no special between", "Salt Road - 08.5", "", "")
	if n, err := e.f.Queue(ctx, 0, true); err != nil || n != 0 {
		t.Errorf("queued %d fetches again (%v)", n, err)
	}

	// Watched, and then the provider lists one.
	e.exec(`INSERT INTO users (id, name, created_at) VALUES (1, 'ada', 1)`)
	if _, err := e.db.MarkPlayed(ctx, 1, []int64{named.ID}, true, 5, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
	e.dated(false, []string{"2010-02-19", "2010-02-23", "2009-12-31", ""}, week)
	e.refresh(id)
	check("one between", "Invented S0E2", "What happens there.", "2010-02-23")
	if got[named.ID] != "/special2.jpg" {
		t.Errorf("its still: %v", got)
	}
	e.scan()
	check("one between, built again", "Invented S0E2", "What happens there.", "2010-02-23")
	e.dated(false, []string{"2010-02-20", "2010-02-23"}, week)
	e.refresh(id)
	check("two between", "Salt Road - 08.5", "", "")
	e.scan()
	check("two between, built again", "Salt Road - 08.5", "", "")
	e.dated(false, []string{"2010-02-20"}, append(append([]string{}, week[:8]...), ""))
	e.refresh(id)
	check("episode 9 without a date", "Salt Road - 08.5", "", "")

	// Two decimals at other places between the same two: neither is it.
	e.put(saltRoad + "Season 01/Salt Road - 08.7.mkv")
	e.dated(false, []string{"2010-02-20"}, week)
	e.scan()
	e.refresh(id)
	check("two decimals", "Salt Road - 08.5", "", "")
	if st, err := e.db.StatesOf(ctx, 1, []int64{named.ID}, db.AllAccess()); err != nil || !st[named.ID].Played {
		t.Errorf("what was watched of it: %+v %v", st, err)
	}
}

// TestDecimalInARunningCount: in one running count the episode before a
// decimal and the one after are found by where the count maps them, over
// the end of a season too, whether the provider's numbers begin again with
// each season or run on. The decimal is shown after the one it follows.
func TestDecimalInARunningCount(t *testing.T) {
	first, second := []string{"2010-01-01", "2010-01-08", "2010-01-15"}, []string{"2010-04-02", "2010-04-09", "2010-04-16"}
	specials := []string{"2010-02-10", "2010-04-12", "2010-07-01"}
	for _, c := range []struct {
		name   string
		file   string
		o      db.Override
		on     bool
		season int
		place  float64
		title  string
	}{
		{"within a season", "5.5", db.Override{}, false, 2, 2.5, "Invented S0E2"},
		{"within a season, numbers that run on", "5.5", db.Override{}, true, 2, 2.5, "Invented S0E2"},
		{"between two seasons", "3.5", db.Override{}, true, 1, 3.5, "Invented S0E1"},
		{"after the last", "6.5", db.Override{}, false, 2, 3.5, "Salt Road - 06.5"},
		{"moved by an offset", "4.5", db.Override{EpisodeOffset: 1}, false, 2, 2.5, "Invented S0E2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newFetchEnv(t, "shows")
			e.withRemap()
			for n := 1; n <= 6; n++ {
				e.put(fmt.Sprintf("%s[Grp] Salt Road - %02d.mkv", saltRoad, n))
			}
			e.put(saltRoad + "[Grp] Salt Road - 0" + c.file + ".mkv")
			e.dated(c.on, specials, first, second)
			e.scan()
			id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
			was := e.decimal().ID
			c.o.Provider, c.o.Value, c.o.Numbering = "tmdb", "700", "absolute"
			if _, err := e.db.SetOverride(context.Background(), id, c.o, 1); err != nil {
				t.Fatal(err)
			}
			e.scan()
			if d := e.decimal(); d.ID != was || d.Season != c.season || d.Place != c.place || d.Title != c.title {
				t.Errorf("S%d at %v, %q; want S%d at %v, %q", d.Season, d.Place, d.Title, c.season, c.place, c.title)
			}
		})
	}
}

// TestDecimalFollowsASeasonsOffset: offsets on a series numbered by season
// move a decimal with the episode before it, and what the provider said of
// its old place goes.
func TestDecimalFollowsASeasonsOffset(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, n := range []string{"01", "01.5", "02"} {
		e.put(saltRoad + "Season 01/Salt Road - " + n + ".mkv")
	}
	e.dated(false, []string{"2010-01-03", "2010-01-20", "2010-01-21"}, []string{"2010-01-01", "2010-01-08", "2010-01-15", "2010-01-29"})
	e.scan()
	id, was := e.itemIn("Salt Road (2010) [tmdbid-700]").ID, e.decimal()
	if was.Title != "Invented S0E1" || was.Place != 1.5 {
		t.Errorf("as the names say: %+v", was)
	}
	for _, c := range []struct {
		offset int
		place  float64
		title  string
	}{
		{2, 3.5, "Salt Road - 01.5"},
		// Before the first, where no episode is before it.
		{-1, 0.5, "Salt Road - 01.5"},
		{0, 1.5, "Invented S0E1"},
		// Below that there is no place: it stays, and what was shown
		// there is not its.
		{-2, 1.5, "Salt Road - 01.5"},
	} {
		if _, err := e.db.SetOverride(ctx, id, db.Override{Provider: "tmdb", Value: "700", EpisodeOffset: c.offset, Numbering: "seasons"}, 1); err != nil {
			t.Fatal(err)
		}
		e.scan()
		if d := e.decimal(); d.ID != was.ID || d.Place != c.place || d.Title != c.title || (c.offset == 2 && d.Overview != "") {
			t.Errorf("an offset of %d: at %v, %q, %q; want at %v, %q", c.offset, d.Place, d.Title, d.Overview, c.place, c.title)
		}
	}
}

// TestDecimalInAnExistingLibrary: a library from before reads its series
// with a decimal again at the next start, without a step by hand, and its
// folder, where a decimal had stayed behind when a match moved the others.
func TestDecimalInAnExistingLibrary(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, n := range []string{"01", "01.5", "02"} {
		e.put(saltRoad + "Season 01/Salt Road - " + n + ".mkv")
	}
	e.dated(false, []string{"2010-01-03", "2010-01-10"}, []string{"2010-01-01", "2010-01-08", "2010-01-15"})
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	for offset, want := range map[int]string{0: "Invented S0E1", 1: "Invented S0E2"} {
		if _, err := e.db.SetOverride(ctx, id, db.Override{Provider: "tmdb", Value: "700", EpisodeOffset: offset, Numbering: "seasons"}, 1); err != nil {
			t.Fatal(err)
		}
		e.scan()
		e.exec(`UPDATE items SET title = 'Salt Road - 01.5', overview = NULL, release_date = NULL, refreshed_at = NULL, listed = NULL,
			numbering = NULL, episode_order = 1.5 WHERE episode_order IS NOT NULL`)
		if n, err := e.f.Queue(ctx, 0, false); err != nil || n != 1 {
			t.Errorf("queued %d fetches (%v), want the series'", n, err)
		}
		e.drain()
		if d := e.decimal(); d.Title != want || d.Place != 1.5+float64(offset) {
			t.Errorf("with an offset of %d: %q at %v, want %q", offset, d.Title, d.Place, want)
		}
		if n, err := e.f.Queue(ctx, 0, false); err != nil || n != 0 {
			t.Errorf("queued %d fetches again (%v)", n, err)
		}
	}
}

// TestDecimalWhileTheSpecialsFail: while the provider fails on the
// specials, a decimal keeps what it took of them, and the fetch is tried
// again.
func TestDecimalWhileTheSpecialsFail(t *testing.T) {
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, n := range []string{"01", "01.5", "02"} {
		e.put(saltRoad + "Season 01/Salt Road - " + n + ".mkv")
	}
	e.dated(false, []string{"2010-01-03"}, []string{"2010-01-01", "2010-01-08"})
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	e.page(tmdb.SeasonPath("700", 0), tmdb.SeasonQuery(), `not what it should be`)
	err := e.f.fetch(context.Background(), id, true)
	if down := (*tmdb.UpstreamError)(nil); !errors.As(err, &down) {
		t.Errorf("the fetch: %v", err)
	}
	if d := e.decimal(); d.Title != "Invented S0E1" {
		t.Errorf("%+v", d)
	}
}

// TestDecimalsApart: what keeps one decimal from its special keeps no
// other from its own: a season that the provider fails on, or one that the
// count does not map and whose place is its name's.
func TestDecimalsApart(t *testing.T) {
	titled := func(e *fetchEnv, title string) bool {
		items, err := e.db.LibraryItems(context.Background(), e.lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(items, func(it db.ItemSummary) bool { return it.Type == "episode" && it.Title == title })
	}
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, f := range []string{"S01E01", "S01E01.5", "S01E02", "S02E01", "S02E01.5", "S02E02"} {
		e.put(saltRoad + "Season " + f[1:3] + "/Salt Road - " + f + ".mkv")
	}
	e.dated(false, []string{"2010-01-03", "2010-04-05"}, []string{"2010-01-01", "2010-01-08"}, []string{"2010-04-02", "2010-04-09"})
	e.page(tmdb.SeasonPath("700", 2), tmdb.SeasonQuery(), `not what it should be`)
	e.scan()
	if !titled(e, "Invented S0E1") || !titled(e, "Salt Road - S02E01.5") {
		t.Error("with season 2 failing, season 1's decimal has no details, or season 2's has")
	}

	e = newFetchEnv(t, "shows")
	e.withRemap()
	for _, f := range []string{"01", "02.3", "05", "05.5", "06"} {
		e.put(saltRoad + "[Grp] Salt Road - " + f + ".mkv")
	}
	e.dated(false, []string{"2010-01-09"}, []string{"2010-01-01", "2010-01-08", "2010-01-15", "2010-01-22"})
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	if _, err := e.db.SetOverride(context.Background(), id, db.Override{Provider: "tmdb", Value: "700", EpisodeOffset: -3, Numbering: "absolute"}, 1); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if !titled(e, "Invented S0E1") || !titled(e, "Salt Road - 02.3") {
		t.Error("beside one that the count does not map: no details")
	}
}

// TestDecimalPlacedAnewMeanwhile: a special chosen while a build read the
// decimal's place another way is not written, and is looked for again.
func TestDecimalPlacedAnewMeanwhile(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, n := range []string{"01", "01.5", "02"} {
		e.put(saltRoad + "Season 01/Salt Road - " + n + ".mkv")
	}
	e.dated(false, nil, []string{"2010-01-01", "2010-01-08"})
	e.scan()
	all, err := e.db.Decimals(ctx, e.itemIn("Salt Road (2010) [tmdbid-700]").ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("%v, %v", all, err)
	}
	e.exec(`UPDATE items SET numbering = 'absolute', listed = NULL WHERE id = ?`, all[0].ID)
	if _, err := e.db.ApplyDecimal(ctx, all[0], &db.EpisodeMetadata{Title: "Another's"}, func(s string) string { return s }, 1); err != nil {
		t.Fatal(err)
	}
	if n, err := e.f.Queue(ctx, 0, false); err != nil || n != 1 || e.decimal().Title != "Salt Road - 01.5" {
		t.Errorf("%q, queued %d (%v)", e.decimal().Title, n, err)
	}
}

// TestDecimalBesideOtherNumbers: in a series that its names make one
// running count, a decimal among files that a token numbers is one of that
// season's, by the provider's numbers, which here run on from the season
// before. One alone in its season folder is of the count, unless its own
// name has a token.
func TestDecimalBesideOtherNumbers(t *testing.T) {
	dates := [][]string{{"2010-01-01", "2010-01-08", "2010-01-15", "2010-01-22"}, {"2010-04-02", "2010-04-09", "2010-04-16", "2010-04-23"}}
	specials := []string{"2010-01-02", "2010-01-09", "2010-01-16", "2010-02-10", "2010-04-03", "2010-04-10", "2010-04-17"}
	for _, c := range []struct {
		name  string
		files []string // in season 2's folder
		place float64
		title string
	}{
		{"with tokens", []string{"S02E05", "05.5", "S02E06"}, 5.5, "Invented S0E5"},
		{"a token of its own", []string{"S02E06.5"}, 6.5, "Invented S0E6"},
		{"a token beside the count's", []string{"05", "S02E05.5", "06"}, 1.5, "Invented S0E5"},
		{"alone", []string{"06.5"}, 2.5, "Invented S0E6"},
		{"with the count's", []string{"05", "06", "06.5"}, 2.5, "Invented S0E6"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newFetchEnv(t, "shows")
			e.withRemap()
			for _, n := range []string{"01", "02", "101"} { // past 99 the names are one count
				e.put(saltRoad + "Season 01/Salt Road - " + n + ".mkv")
			}
			for _, n := range c.files {
				e.put(saltRoad + "Season 02/Salt Road - " + n + ".mkv")
			}
			e.dated(true, specials, dates...)
			e.scan()
			if d := e.decimal(); d.Season != 2 || d.Place != c.place || d.Title != c.title {
				t.Errorf("S%d at %v, %q; want S2 at %v, %q", d.Season, d.Place, d.Title, c.place, c.title)
			}
		})
	}
}

// TestDecimalNotOfTheCount: a decimal of a running count is given a
// special only where the count maps it, and is mapped beside a file of two
// episodes and without a neighbour too.
func TestDecimalNotOfTheCount(t *testing.T) {
	// A special between every two episodes, so that a wrong place shows.
	dates := [][]string{{"2010-01-01", "2010-01-08", "2010-01-15", "2010-01-22"}, {"2010-04-02", "2010-04-09", "2010-04-16", "2010-04-23"}}
	specials := []string{"2010-01-02", "2010-01-09", "2010-01-16", "2010-02-10", "2010-04-03", "2010-04-10", "2010-04-17"}
	for _, c := range []struct {
		name   string
		files  []string
		o      db.Override
		season int
		place  float64
		title  string
	}{
		{"past the last", []string{"01", "05", "05.5", "06"}, db.Override{SeasonOffset: 1}, 1, 5.5, "Salt Road - 05.5"},
		{"past the last, with a place before the count", []string{"01", "02", "02.5"}, db.Override{SeasonOffset: 1, EpisodeOffset: 3}, 1, 2.5, "Salt Road - 02.5"},
		{"below the first", []string{"01", "01.5", "02", "05"}, db.Override{EpisodeOffset: -2}, 1, 1.5, "Salt Road - 01.5"},
		{"mapped by a negative offset", []string{"01", "03", "03.5", "04"}, db.Override{EpisodeOffset: -2}, 1, 1.5, "Invented S0E1"},
		{"before the first", []string{"01", "01.5", "02", "05"}, db.Override{EpisodeOffset: -1}, 1, 0.5, "Salt Road - 01.5"},
		{"without a neighbour", []string{"01", "02.5", "04"}, db.Override{SeasonOffset: 1}, 2, 2.5, "Invented S0E6"},
		{"after two in one file", []string{"01", "02", "03", "04", "05-06", "06.5"}, db.Override{}, 2, 2.5, "Invented S0E6"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newFetchEnv(t, "shows")
			e.withRemap()
			for _, f := range c.files {
				e.put(saltRoad + "[Grp] Salt Road - " + f + ".mkv")
			}
			e.dated(false, specials, dates...)
			e.scan()
			c.o.Provider, c.o.Value, c.o.Numbering = "tmdb", "700", "absolute"
			if _, err := e.db.SetOverride(context.Background(), e.itemIn("Salt Road (2010) [tmdbid-700]").ID, c.o, 1); err != nil {
				t.Fatal(err)
			}
			e.scan()
			if d := e.decimal(); d.Season != c.season || d.Place != c.place || d.Title != c.title {
				t.Errorf("S%d at %v, %q; want S%d at %v, %q", d.Season, d.Place, d.Title, c.season, c.place, c.title)
			}
		})
	}
}

// TestDecimalTakesAnotherSpecial: when another special is the one between
// the two episodes, and has no picture, that of the first goes.
func TestDecimalTakesAnotherSpecial(t *testing.T) {
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, n := range []string{"01", "01.5", "02"} {
		e.put(saltRoad + "Season 01/Salt Road - " + n + ".mkv")
	}
	week := []string{"2010-01-01", "2010-01-08"}
	e.dated(false, []string{"2010-01-03"}, week)
	e.scan()
	d := e.decimal()
	e.exec(`INSERT INTO images (item_id, kind, source, source_ref, key, widths, rank) VALUES (?, 'thumb', 'tmdb', '/special1.jpg', 'invented', '[440]', 1)`, d.ID)
	e.exec(`INSERT INTO images (item_id, kind, source, source_ref, key, widths, rank) VALUES (?, 'backdrop', 'local', 'x', 'own', '[440]', 0)`, d.ID)
	e.page(tmdb.SeasonPath("700", 0), tmdb.SeasonQuery(), `{"season_number":0,"episodes":[{"episode_number":2,"name":"Another","air_date":"2010-01-04"}]}`)
	e.refresh(e.itemIn("Salt Road (2010) [tmdbid-700]").ID)
	d = e.decimal()
	if _, ok := d.Images["thumb"]; d.Title != "Another" || d.Overview != "" || ok || len(d.Images) != 1 {
		t.Errorf("%+v", d)
	}
}

// TestDecimalAmongTheSpecials: a decimal in the specials' folder is placed
// among them by its number: it is not on the review list, and keeps the
// title from its name.
func TestDecimalAmongTheSpecials(t *testing.T) {
	e := newFetchEnv(t, "shows")
	e.withRemap()
	e.put(saltRoad + "Season 01/Salt Road - 01.mkv")
	e.put(saltRoad + "Season 01/Salt Road - 02.mkv")
	e.put(saltRoad + "Specials/Salt Road - 01.5.mkv")
	e.dated(false, []string{"2010-01-03"}, []string{"2010-01-01", "2010-01-08"})
	e.scan()
	d := e.decimal()
	if _, on := e.onReview(d.ID); on || d.Season != 0 || d.Place != 1.5 || d.Title != "Salt Road - 01.5" {
		t.Errorf("on the review list %v: %+v", on, d)
	}
}
