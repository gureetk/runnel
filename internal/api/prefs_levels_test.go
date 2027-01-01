// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/model"
)

// choices is a server with a series of two seasons and specials in one
// library, a second library of shows and one of films, all with invented
// names, and two people.
type choices struct {
	*browse
	films, shows, anime model.Library
	film, series        int64
	seasons             map[int]int64 // by number
	episodes            map[int]int64 // the first episode of each season
	noor                string        // a token of a person limited to films and shows
	adaID, noorID       int64
}

func newChoices(t *testing.T) *choices {
	t.Helper()
	ts := newTestServer(t)
	ctx := context.Background()
	c := &choices{browse: &browse{testServer: ts}, seasons: map[int]int64{}, episodes: map[int]int64{}}
	for _, l := range []struct {
		name, kind string
		into       *model.Library
	}{{"Films", "movies", &c.films}, {"Shows", "shows", &c.shows}, {"Anime", "shows", &c.anime}} {
		lib, err := ts.db.CreateLibrary(ctx, l.name, l.kind, "default", []string{t.TempDir()}, 1)
		if err != nil {
			t.Fatal(err)
		}
		*l.into = lib
	}
	c.applyAndBuild(t, c.films, db.ScanChanges{New: filmFiles("Low Water (2001)")}, 0)
	var eps []db.SeenFile
	for i, name := range []string{"Season 01/Harbor Lantern - S01E01", "Season 01/Harbor Lantern - S01E02", "Season 02/Harbor Lantern - S02E01",
		"Specials/Harbor Lantern - S00E01"} {
		eps = append(eps, db.SeenFile{RelPath: "Harbor Lantern (2010)/" + name + ".mkv", Kind: "video", Size: int64(900 + i), MtimeNS: 1})
	}
	c.applyAndBuild(t, c.shows, db.ScanChanges{New: eps}, 0)

	ada := ts.person(t, "ada", true)
	c.adaID = ada.ID
	c.token = ts.token(t, ada, "ada-laptop", model.ScopeFull)
	limited := ts.person(t, "noor", false)
	if rec := c.call(t, "PATCH", "/api/v1/admin/users/"+idStr(limited.ID), c.token, "", map[string]any{"libraries": []int64{c.films.ID, c.shows.ID}}, nil); rec.Code != 200 {
		t.Fatalf("limit noor: %d %s", rec.Code, rec.Body.String())
	}
	c.noorID = limited.ID
	c.noor = ts.token(t, limited, "noor-phone", model.ScopePlayback)

	var page itemsPage
	c.call(t, "GET", "/api/v1/items?library="+idStr(c.films.ID), c.token, "", nil, &page)
	c.film = page.Items[0].ID
	c.call(t, "GET", "/api/v1/items?library="+idStr(c.shows.ID), c.token, "", nil, &page)
	c.series = page.Items[0].ID
	for _, s := range *c.detail(t, c.token, c.series).Seasons {
		c.seasons[s.Season] = s.ID
		c.call(t, "GET", "/api/v1/items?parent="+idStr(s.ID), c.token, "", nil, &page)
		c.episodes[s.Season] = page.Items[0].ID
	}
	if len(c.seasons) != 3 || len(c.episodes) != 3 {
		t.Fatalf("seasons %v, episodes %v", c.seasons, c.episodes)
	}
	return c
}

// lang is a whole choice in one language, as a client sends it.
func lang(l string) map[string]any {
	return map[string]any{"audio_lang": l, "audio_title": "Track " + l, "audio_channels": 2, "sub_lang": l, "sub_title": nil, "sub_forced": false, "sub_mode": "on"}
}

func (c *choices) send(t *testing.T, token, method, target string, body any, want int) {
	t.Helper()
	if rec := c.call(t, method, "/api/v1"+target, token, "", body, nil); rec.Code != want {
		t.Fatalf("%s %s: %d %s, want %d", method, target, rec.Code, strings.TrimSpace(rec.Body.String()), want)
	}
}

// levels is what a detail says of an item's choices, as "jpn season:…":
// the language of prefs, then each level of prefs_fallback with its own.
func (c *choices) levels(t *testing.T, token string, id int64) string {
	t.Helper()
	d := c.detail(t, token, id)
	if d.Prefs == nil || d.PrefsFallback == nil {
		t.Fatalf("no choices on %d: %+v %+v", id, d.Prefs, d.PrefsFallback)
	}
	out := textOf(d.Prefs.AudioLang)
	for _, l := range *d.PrefsFallback {
		out += " " + l.Level + ":" + textOf(l.AudioLang)
	}
	return out
}

// all is every choice of a person's that /auth/me/prefs lists, as
// "library 2 jpn; series 4 eng; season 5 eng".
func (c *choices) all(t *testing.T, token string) string {
	t.Helper()
	var m myPrefsBody
	c.call(t, "GET", "/api/v1/auth/me/prefs", token, "", nil, &m)
	var out []string
	for _, l := range m.Libraries {
		out = append(out, l.Name+" "+textOf(l.AudioLang))
	}
	for _, s := range m.Series {
		out = append(out, s.Title+" "+textOf(s.AudioLang))
	}
	for _, s := range m.Seasons {
		if s.SeriesID != c.series || c.seasons[s.Season] != s.SeasonID || s.Title == "" {
			t.Errorf("a season's row: %+v", s)
		}
		out = append(out, s.SeriesTitle+" "+strconv.Itoa(s.Season)+" "+textOf(s.AudioLang))
	}
	return strings.Join(out, "; ")
}

func (c *choices) expect(t *testing.T, when, token string, want map[int64]string, all string) {
	t.Helper()
	for _, id := range slices.Sorted(maps.Keys(want)) {
		if got := c.levels(t, token, id); got != want[id] {
			t.Errorf("%s: the choices for %d are %q, want %q", when, id, got, want[id])
		}
	}
	if got := c.all(t, token); got != all {
		t.Errorf("%s: every choice is %q, want %q", when, got, all)
	}
}

// TestTrackChoiceLevels goes through what each call writes and forgets
// (docs/04-api.md, section 7.8; D110): a pick in a season is the season's
// and the series', a season with its own keeps it, a pick in the specials
// is theirs alone, and a series' choice or reset forgets its seasons'.
func TestTrackChoiceLevels(t *testing.T) {
	c := newChoices(t)
	one, two, special := c.episodes[1], c.episodes[2], c.episodes[0]
	season := func(n int) string { return "/items/" + idStr(c.seasons[n]) + "/prefs" }
	series := "/items/" + idStr(c.series) + "/prefs"
	shows := "/libraries/" + idStr(c.shows.ID) + "/prefs"

	c.send(t, c.token, "PUT", "/auth/me/prefs", lang("eng"), 204)
	c.expect(t, "the general default", c.token, map[int64]string{one: "eng", c.series: "eng", c.film: "eng"}, "")

	c.send(t, c.token, "PUT", shows, lang("jpn"), 204)
	c.expect(t, "a library's default", c.token, map[int64]string{one: "jpn general:eng", special: "jpn general:eng", c.series: "jpn general:eng", c.film: "eng"}, "Shows jpn")
	c.send(t, c.token, "PUT", "/libraries/"+idStr(c.films.ID)+"/prefs", lang("fre"), 204)
	c.expect(t, "a film", c.token, map[int64]string{c.film: "fre general:eng", one: "jpn general:eng"}, "Films fre; Shows jpn")
	c.send(t, c.token, "DELETE", "/libraries/"+idStr(c.films.ID)+"/prefs", nil, 204)

	// The first pick in a season is the series' too, so another season follows it.
	c.send(t, c.token, "PUT", season(1), lang("ger"), 204)
	c.expect(t, "a pick in season 1", c.token, map[int64]string{
		one: "ger series:ger library:jpn general:eng", two: "ger library:jpn general:eng",
		special: "ger library:jpn general:eng", c.series: "ger library:jpn general:eng",
	}, "Shows jpn; Harbor Lantern ger; Harbor Lantern 1 ger")

	// A pick in another is the series' now, and season 1 keeps its own.
	c.send(t, c.token, "PUT", season(2), lang("spa"), 204)
	c.expect(t, "a pick in season 2", c.token, map[int64]string{
		one: "ger series:spa library:jpn general:eng", two: "spa series:spa library:jpn general:eng", special: "spa library:jpn general:eng",
	}, "Shows jpn; Harbor Lantern spa; Harbor Lantern 1 ger; Harbor Lantern 2 spa")

	// The specials are saved for themselves alone.
	c.send(t, c.token, "PUT", season(0), lang("ita"), 204)
	c.expect(t, "a pick in the specials", c.token, map[int64]string{
		one: "ger series:spa library:jpn general:eng", special: "ita series:spa library:jpn general:eng", c.series: "spa library:jpn general:eng",
	}, "Shows jpn; Harbor Lantern spa; Harbor Lantern 1 ger; Harbor Lantern 2 spa; Harbor Lantern 0 ita")

	// A season's reset is the season's alone, and season_only puts it back.
	c.send(t, c.token, "DELETE", season(1), nil, 204)
	c.expect(t, "a season reset", c.token, map[int64]string{one: "spa library:jpn general:eng"},
		"Shows jpn; Harbor Lantern spa; Harbor Lantern 2 spa; Harbor Lantern 0 ita")
	c.send(t, c.token, "PUT", season(1)+"?season_only=true", lang("ger"), 204)
	full := "Shows jpn; Harbor Lantern spa; Harbor Lantern 1 ger; Harbor Lantern 2 spa; Harbor Lantern 0 ita"
	c.expect(t, "a season put back", c.token, map[int64]string{one: "ger series:spa library:jpn general:eng"}, full)

	// A series' reset forgets its seasons' too, and Undo puts back both.
	c.send(t, c.token, "DELETE", series, nil, 204)
	c.expect(t, "the series reset", c.token, map[int64]string{one: "jpn general:eng", special: "jpn general:eng"}, "Shows jpn")
	c.send(t, c.token, "PUT", series, lang("spa"), 204)
	for n, l := range map[int]string{1: "ger", 2: "spa", 0: "ita"} {
		c.send(t, c.token, "PUT", season(n)+"?season_only=true", lang(l), 204)
	}
	c.expect(t, "the series put back", c.token, map[int64]string{one: "ger series:spa library:jpn general:eng", special: "ita series:spa library:jpn general:eng"}, full)

	// A series' choice replaces it and forgets its seasons'. This is all
	// that a client from before the levels sends, and its pick is then what
	// every episode starts on, in prefs, the one field it reads.
	c.send(t, c.token, "PUT", series, lang("por"), 204)
	c.expect(t, "a choice for the series", c.token, map[int64]string{
		one: "por library:jpn general:eng", two: "por library:jpn general:eng", special: "por library:jpn general:eng",
	}, "Shows jpn; Harbor Lantern por")

	c.send(t, c.token, "DELETE", shows, nil, 204)
	c.send(t, c.token, "DELETE", series, nil, 204)
	c.expect(t, "every reset", c.token, map[int64]string{one: "eng", c.film: "eng"}, "")

	// The whole choice is kept at each level, and given back as it was sent.
	c.send(t, c.token, "PUT", season(1), lang("ger"), 204)
	d := c.detail(t, c.token, one)
	if got, want := mustJSONString(*d.Prefs), `{"audio_lang":"ger","audio_title":"Track ger","audio_channels":2,"sub_lang":"ger","sub_title":null,"sub_forced":false,"sub_mode":"on"}`; got != want {
		t.Errorf("prefs: %s, want %s", got, want)
	}
	if got, want := mustJSONString((*d.PrefsFallback)[0]), `{"level":"series","audio_lang":"ger","audio_title":"Track ger","audio_channels":2,"sub_lang":"ger","sub_title":null,"sub_forced":false,"sub_mode":"on"}`; got != want {
		t.Errorf("prefs_fallback: %s, want %s", got, want)
	}
	if s := c.detail(t, c.token, c.seasons[1]); s.Prefs != nil || s.PrefsFallback != nil {
		t.Errorf("a season's detail has choices: %+v %+v", s.Prefs, s.PrefsFallback)
	}
}

// TestTrackChoicesRefused: what is not a season, a series or a library, and
// what is not a choice, is refused and writes nothing.
func TestTrackChoicesRefused(t *testing.T) {
	c := newChoices(t)
	before := c.seqNow(t)
	good := lang("eng")
	for _, r := range []struct {
		method, target string
		body           any
		want           int
	}{
		{"PUT", "/items/" + idStr(c.episodes[1]) + "/prefs", good, 404},
		{"PUT", "/items/" + idStr(c.film) + "/prefs", good, 404},
		{"PUT", "/items/" + idStr(c.series) + "/prefs?season_only=true", good, 404},
		{"PUT", "/items/" + idStr(c.seasons[1]) + "/prefs?season_only=1", good, 400},
		{"PUT", "/items/" + idStr(c.seasons[1]) + "/prefs?season_only=", good, 400},
		{"PUT", "/items/" + idStr(c.seasons[1]) + "/prefs?season_only=true&season_only=true", good, 400},
		{"PUT", "/items/" + idStr(c.seasons[1]) + "/prefs", map[string]any{"audio_lang": "eng"}, 400},
		{"PUT", "/libraries/99/prefs", good, 404},
		{"PUT", "/libraries/abc/prefs", good, 404},
		{"PUT", "/libraries/" + idStr(c.shows.ID) + "/prefs", map[string]any{"sub_mode": "sometimes"}, 400},
		{"DELETE", "/libraries/99/prefs", nil, 404},
		// A reset of what has no choice is no change.
		{"DELETE", "/libraries/" + idStr(c.shows.ID) + "/prefs", nil, 204},
		{"DELETE", "/items/" + idStr(c.seasons[1]) + "/prefs", nil, 204},
		{"DELETE", "/items/" + idStr(c.series) + "/prefs", nil, 204},
	} {
		c.send(t, c.token, r.method, r.target, r.body, r.want)
	}
	if got := c.seqNow(t); got != before {
		t.Errorf("the sequence went from %d to %d", before, got)
	}
	// season_only=false is as if it were left out.
	c.send(t, c.token, "PUT", "/items/"+idStr(c.seasons[1])+"/prefs?season_only=false", good, 204)
	if got := c.all(t, c.token); got != "Harbor Lantern eng; Harbor Lantern 1 eng" {
		t.Errorf("season_only=false wrote %q", got)
	}
}

func (c *choices) seqNow(t *testing.T) int64 {
	t.Helper()
	var p changesPage
	c.call(t, "GET", "/api/v1/changes?since=0", c.token, "", nil, &p)
	return p.Latest
}

// TestTrackChoicesAreAPersonsOwn: a limited person, with a token that
// browses and plays, sets their own choices at every level of what they
// see. Nobody sees another person's, and what is hidden from them later
// is in no answer until they see it again.
func TestTrackChoicesAreAPersonsOwn(t *testing.T) {
	c := newChoices(t)
	shows := "/libraries/" + idStr(c.shows.ID) + "/prefs"
	c.send(t, c.token, "PUT", shows, lang("fre"), 204)
	c.send(t, c.noor, "PUT", "/auth/me/prefs", lang("eng"), 204)
	c.send(t, c.noor, "PUT", shows, lang("jpn"), 204)
	c.send(t, c.noor, "PUT", "/items/"+idStr(c.seasons[1])+"/prefs", lang("ger"), 204)
	c.send(t, c.noor, "PUT", "/libraries/"+idStr(c.anime.ID)+"/prefs", lang("jpn"), 404)

	mine := "Shows jpn; Harbor Lantern ger; Harbor Lantern 1 ger"
	c.expect(t, "noor", c.noor, map[int64]string{c.episodes[1]: "ger series:ger library:jpn general:eng", c.film: "eng"}, mine)
	c.expect(t, "ada", c.token, map[int64]string{c.episodes[1]: "fre general:"}, "Shows fre")
	var feed changesPage
	c.call(t, "GET", "/api/v1/changes?since=0", c.token, "", nil, &feed)
	if len(feed.Prefs) != 0 || len(feed.SeasonPrefs) != 0 || len(feed.LibraryPrefs) != 1 {
		t.Errorf("ada's feed: %s %s %s", mustJSON(feed.Prefs), mustJSON(feed.SeasonPrefs), mustJSON(feed.LibraryPrefs))
	}

	// The library is taken away from noor: its choices are in no answer.
	limit := func(ids ...int64) {
		t.Helper()
		if rec := c.call(t, "PATCH", "/api/v1/admin/users/"+idStr(c.noorID), c.token, "", map[string]any{"libraries": ids}, nil); rec.Code != 200 {
			t.Fatalf("limit noor: %d", rec.Code)
		}
	}
	limit(c.films.ID)
	if got := c.all(t, c.noor); got != "" {
		t.Errorf("with the library hidden noor is listed %q", got)
	}
	feed = changesPage{}
	c.call(t, "GET", "/api/v1/changes?since=0", c.noor, "", nil, &feed)
	if len(feed.Prefs)+len(feed.SeasonPrefs)+len(feed.LibraryPrefs) != 0 {
		t.Errorf("with the library hidden noor's feed has %s %s %s", mustJSON(feed.Prefs), mustJSON(feed.SeasonPrefs), mustJSON(feed.LibraryPrefs))
	}
	for _, r := range []struct{ method, target string }{{"PUT", shows}, {"DELETE", shows}, {"PUT", "/items/" + idStr(c.seasons[1]) + "/prefs"}, {"DELETE", "/items/" + idStr(c.seasons[1]) + "/prefs"}} {
		c.send(t, c.noor, r.method, r.target, lang("ita"), 404)
	}
	// It comes back with the library, as it was.
	limit(c.films.ID, c.shows.ID)
	c.expect(t, "noor again", c.noor, map[int64]string{c.episodes[1]: "ger series:ger library:jpn general:eng"}, mine)

	// A person's choices go with them.
	c.send(t, c.token, "DELETE", "/admin/users/"+idStr(c.noorID), nil, 204)
	execCount := func(table string) (n int) {
		execSQL(t, c.path, func(tx *sql.Tx) error {
			return tx.QueryRow(`SELECT count(*) FROM ` + table + ` WHERE user_id = ` + idStr(c.noorID)).Scan(&n)
		})
		return n
	}
	for _, table := range []string{"season_prefs", "library_prefs", "series_prefs"} {
		if n := execCount(table); n != 0 {
			t.Errorf("%d rows of %s are left of a person removed", n, table)
		}
	}
}

// TestACopyFollowsTheTrackChoices: a copy kept up to date by /changes holds
// the choices that one made from nothing does, a page of one value at a
// time and a large one, through choices, resets, a series that goes and
// comes back, a move to another library and a library removed.
func TestACopyFollowsTheTrackChoices(t *testing.T) {
	c := newChoices(t)
	ctx := context.Background()
	small, large := newCopy(), newCopy()
	same := func(when string, seasons, series, libraries int) {
		t.Helper()
		fresh := newCopy()
		c.sync(t, c.token, 500, fresh)
		for _, kept := range []struct {
			copy  *localCopy
			limit int
		}{{small, 1}, {large, 500}} {
			c.sync(t, c.token, kept.limit, kept.copy)
			if d := kept.copy.diff(fresh); d != "" {
				t.Fatalf("%s: a copy kept %d rows at a time differs from a fresh one: %s", when, kept.limit, d)
			}
		}
		chosen := func(m map[int64]string) int { return len(m) }
		if got := []int{chosen(set(t, fresh.seasonPrefs)), chosen(set(t, fresh.prefs)), chosen(set(t, fresh.libraryPrefs))}; !slices.Equal(got, []int{seasons, series, libraries}) {
			t.Fatalf("%s: %v choices of seasons, series and libraries, want %v", when, got, []int{seasons, series, libraries})
		}
	}
	same("nothing chosen", 0, 0, 0)
	c.send(t, c.token, "PUT", "/libraries/"+idStr(c.shows.ID)+"/prefs", lang("jpn"), 204)
	c.send(t, c.token, "PUT", "/libraries/"+idStr(c.anime.ID)+"/prefs", lang("fre"), 204)
	c.send(t, c.token, "PUT", "/items/"+idStr(c.seasons[1])+"/prefs", lang("ger"), 204)
	c.send(t, c.token, "PUT", "/items/"+idStr(c.seasons[0])+"/prefs", lang("ita"), 204)
	same("chosen", 2, 1, 2)
	at := c.seqNow(t)
	c.send(t, c.token, "PUT", "/items/"+idStr(c.seasons[1])+"/prefs", lang("ger"), 204)
	if now := c.seqNow(t); now != at {
		t.Errorf("the same choice again took the sequence from %d to %d", at, now)
	}
	c.send(t, c.token, "PUT", "/items/"+idStr(c.series)+"/prefs", lang("spa"), 204)
	same("a choice for the series", 0, 1, 2)
	c.send(t, c.token, "DELETE", "/libraries/"+idStr(c.anime.ID)+"/prefs", nil, 204)
	c.send(t, c.token, "PUT", "/items/"+idStr(c.seasons[2])+"/prefs", lang("por"), 204)
	same("a library reset, and a season chosen", 1, 1, 1)

	// The whole series moves to the other library, whose default is then
	// the one behind its own.
	known, err := c.db.KnownFiles(ctx, c.shows.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var moved []db.SeenFile
	for rel, f := range known {
		moved = append(moved, db.SeenFile{ID: f.ID, RelPath: rel, Kind: "video", Size: f.Size, MtimeNS: f.MtimeNS})
	}
	now := c.now().UnixMilli()
	if err := c.db.ApplyScan(ctx, c.anime.Roots[0].ID, db.ScanChanges{Moved: moved}, now, 0); err != nil {
		t.Fatal(err)
	}
	for _, lib := range []model.Library{c.anime, c.shows} {
		if _, err := library.Build(ctx, c.db, lib.ID, now); err != nil {
			t.Fatal(err)
		}
	}
	same("the series in another library", 1, 1, 1)
	if got := c.levels(t, c.token, c.episodes[2]); got != "por series:por general:" {
		t.Errorf("after the move the choices are %q", got)
	}

	// Its files go, and come back: so do its choices.
	c.applyAndBuild(t, c.anime, db.ScanChanges{Missing: c.fileIDs(t, c.anime)}, 0)
	c.applyAndBuild(t, c.anime, db.ScanChanges{}, now+1)
	same("the series gone", 0, 0, 1)
	var again []db.SeenFile
	for rel, f := range known {
		again = append(again, db.SeenFile{RelPath: rel, Kind: "video", Size: f.Size, MtimeNS: f.MtimeNS})
	}
	c.applyAndBuild(t, c.anime, db.ScanChanges{New: again}, 0)
	same("the series back", 1, 1, 1)

	// A library removed takes its default, and the choices for what it held.
	c.send(t, c.token, "PUT", "/libraries/"+idStr(c.anime.ID)+"/prefs", lang("fre"), 204)
	same("its default", 1, 1, 2)
	if _, err := c.db.DeleteLibrary(ctx, c.anime.ID); err != nil {
		t.Fatal(err)
	}
	same("the library removed", 0, 0, 1)
	for _, table := range []string{"season_prefs", "series_prefs"} {
		var n int
		execSQL(t, c.path, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n) })
		if n != 0 {
			t.Errorf("%d rows of %s are left of a library removed", n, table)
		}
	}
}

// set are the rows of a copy that are choices, and not resets.
func set(t *testing.T, m map[int64]json.RawMessage) map[int64]string {
	t.Helper()
	out := map[int64]string{}
	for id, raw := range m {
		if !strings.Contains(string(raw), `"sub_mode":null`) {
			out[id] = string(raw)
		}
	}
	return out
}

func (c *choices) fileIDs(t *testing.T, lib model.Library) []int64 {
	t.Helper()
	known, err := c.db.KnownFiles(context.Background(), lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, f := range known {
		ids = append(ids, f.ID)
	}
	return ids
}

// TestASeriesChoiceReachesASeasonThatIsGone: a season whose files are away
// for good keeps its row for 30 days, and its choice is forgotten with the
// others meanwhile, so that it follows the series when it comes back.
func TestASeriesChoiceReachesASeasonThatIsGone(t *testing.T) {
	c := newChoices(t)
	c.send(t, c.token, "PUT", "/items/"+idStr(c.seasons[2])+"/prefs", lang("por"), 204)
	known, err := c.db.KnownFiles(context.Background(), c.shows.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	const rel = "Harbor Lantern (2010)/Season 02/Harbor Lantern - S02E01.mkv"
	now := c.now().UnixMilli()
	c.applyAndBuild(t, c.shows, db.ScanChanges{Missing: []int64{known[rel].ID}}, 0)
	c.applyAndBuild(t, c.shows, db.ScanChanges{}, now+1)
	c.send(t, c.token, "PUT", "/items/"+idStr(c.seasons[2])+"/prefs", lang("fre"), 404)
	if got := c.all(t, c.token); got != "Harbor Lantern por" {
		t.Errorf("with the season gone: %q", got)
	}
	c.send(t, c.token, "PUT", "/items/"+idStr(c.series)+"/prefs", lang("spa"), 204)
	c.applyAndBuild(t, c.shows, db.ScanChanges{New: []db.SeenFile{{RelPath: rel, Kind: "video", Size: known[rel].Size, MtimeNS: 2}}}, 0)
	c.expect(t, "the season back", c.token, map[int64]string{c.episodes[2]: "spa general:"}, "Harbor Lantern spa")
}

// TestManySeasonsForgottenAtOnce: a series' choice that forgets those of
// more seasons than one sequence value may be on still makes pages that
// split none.
func TestManySeasonsForgottenAtOnce(t *testing.T) {
	c := newChoices(t)
	var eps []db.SeenFile
	for n := 1; n <= db.StampBatch+20; n++ {
		eps = append(eps, db.SeenFile{RelPath: fmt.Sprintf("Long Tide (1990)/Season %d/Long Tide - S%dE01.mkv", n, n), Kind: "video", Size: int64(5000 + n), MtimeNS: 1})
	}
	c.applyAndBuild(t, c.anime, db.ScanChanges{New: eps}, 0)
	var page itemsPage
	c.call(t, "GET", "/api/v1/items?library="+idStr(c.anime.ID), c.token, "", nil, &page)
	long := page.Items[0].ID
	ctx := context.Background()
	for _, s := range *c.detail(t, c.token, long).Seasons {
		if err := c.db.SetSeasonOnlyPrefs(ctx, c.adaID, s.ID, db.Prefs{SubMode: "off"}, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	kept := newCopy()
	c.sync(t, c.token, 500, kept)
	if len(set(t, kept.seasonPrefs)) != len(eps) {
		t.Fatalf("%d choices of seasons, want %d", len(kept.seasonPrefs), len(eps))
	}
	c.send(t, c.token, "DELETE", "/items/"+idStr(long)+"/prefs", nil, 204)
	c.sync(t, c.token, 100, kept)
	if n := len(set(t, kept.seasonPrefs)); n != 0 {
		t.Errorf("%d choices are left", n)
	}
}
