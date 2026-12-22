// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
)

// animeEntry is an invented anime as the two files give it: its titles,
// and Anime-Lists' mapping (season -1 for none given).
type animeEntry struct {
	anidb          int
	typ            string
	year           int
	titles         []string
	tv             int
	season, offset int
	movies         string
}

// animeFiles reads invented entries into the database as the two files'
// import does, normalised as it normalises them; without mapped, only the
// titles' file is read.
func (e *fetchEnv) animeFiles(mapped bool, entries ...animeEntry) {
	e.t.Helper()
	ctx := context.Background()
	gen, err := e.db.BeginAnimeImport(ctx, "anime-offline-database.jsonl", "titles")
	if err != nil {
		e.t.Fatal(err)
	}
	var titles []db.AnimeTitle
	var maps []db.AnimeMap
	for _, a := range entries {
		for _, t := range a.titles {
			titles = append(titles, db.AnimeTitle{Title: normalise(t), AniDB: a.anidb, Type: a.typ, Year: a.year})
		}
		if a.tv > 0 || a.movies != "" {
			maps = append(maps, db.AnimeMap{AniDB: a.anidb, TMDBTV: a.tv, TMDBSeason: a.season, TMDBOffset: a.offset, TMDBMovies: a.movies})
		}
	}
	if err := e.db.AddAnimeTitles(ctx, gen, titles); err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.FinishAnimeImport(ctx, "anime-offline-database.jsonl", "titles", gen, "tag:test", len(entries), 1); err != nil {
		e.t.Fatal(err)
	}
	if !mapped {
		return
	}
	gen, err = e.db.BeginAnimeImport(ctx, "anime-list-master.xml", "map")
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.AddAnimeMaps(ctx, gen, maps); err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.FinishAnimeImport(ctx, "anime-list-master.xml", "map", gen, `"test"`, len(maps), 1); err != nil {
		e.t.Fatal(err)
	}
}

// asAnime gives the environment's library the anime profile.
func (e *fetchEnv) asAnime() {
	e.t.Helper()
	anime := "anime"
	if _, err := e.db.ChangeLibrary(context.Background(), e.lib.ID, db.LibraryChange{Profile: &anime}, 1); err != nil {
		e.t.Fatal(err)
	}
}

// inventedAnime: a series in two AniDB entries, the second of which is
// the second half of TMDB's season 2; an OVA that shares the first's
// title, mapped to TMDB's specials; a title two series share, a remake;
// a film, and a film whose entry names two TMDB films.
var inventedAnime = []animeEntry{
	{anidb: 9101, typ: "TV", year: 2010, titles: []string{"Kawa no Michi", "River Road"}, tv: 800, season: 1},
	{anidb: 9102, typ: "TV", year: 2012, titles: []string{"Kawa no Michi Ni", "River Road 2nd Season"}, tv: 800, season: 2, offset: 12},
	{anidb: 9103, typ: "OVA", year: 2011, titles: []string{"Kawa no Michi", "Kawa no Michi OVA"}, tv: 800, season: 0},
	{anidb: 9104, typ: "TV", year: 2001, titles: []string{"Hoshi Kaze"}, tv: 810, season: -1},
	{anidb: 9105, typ: "TV", year: 2020, titles: []string{"Hoshi Kaze"}, tv: 811, season: 1},
	{anidb: 9108, typ: "TV", year: 2022, titles: []string{"Hoshi Kaze Zoku"}, tv: 811, season: 2, offset: 3},
	{anidb: 9106, typ: "MOVIE", year: 2013, titles: []string{"Kawa no Michi Gekijouban", "River Road: The Film"}, movies: "900"},
	{anidb: 9107, typ: "MOVIE", year: 2015, titles: []string{"Tsuki Yoru"}, movies: "901,902"},
}

// TestMatchByAnimeFiles: in a library with the anime profile, once both
// files are held, a series is matched offline: its title among the
// titles and synonyms of the anime AniDB has, then through Anime-Lists to
// a TMDB series, with no search. A TV series' entry is taken before an
// OVA's of the same title; a title two entries share is told apart by the
// year, and without one is searched for by name. The series is fetched,
// and its running count mapped with Anime-Lists' season and offset before
// counting. Files read anew match what is left; files dropped map it
// again by counting alone, the match kept (06 §6.5; 01 §6, criterion 4).
func TestMatchByAnimeFiles(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.asAnime()
	m := e.withMatcher()
	e.withRemap()
	for _, n := range []int{1, 24, 25} {
		e.put(fmt.Sprintf("Kawa no Michi/[Grp] Kawa no Michi - %02d [1080p].mkv", n))
	}
	for _, n := range []int{1, 12, 13} {
		e.put(fmt.Sprintf("Kawa no Michi Ni/[Grp] Kawa no Michi Ni - %02d [1080p].mkv", n))
	}
	e.running(800, 24, 24)
	e.running(811, 10, 10)
	e.searched(true, "Kawa no Michi", 0)
	e.searched(true, "Kawa no Michi Ni", 0)
	e.searched(true, "Hoshi Kaze", 0, hit{id: 810, title: "Hoshi Kaze", date: "2001-04-01"}, hit{id: 811, title: "Hoshi Kaze", date: "2020-04-01"})

	// Only the titles' file held: a search by name, as in any library.
	e.animeFiles(false, inventedAnime...)
	e.scan()
	first := e.itemIn("Kawa no Michi")
	if got := e.match(first.ID); got.State != "unmatched" || got.Numbering != "seasons" || e.asked(tmdb.SeriesSearchPath) != 2 {
		t.Fatalf("without Anime-Lists: %+v, %d searches", got, e.asked(tmdb.SeriesSearchPath))
	}

	// Both files: the hook of a file read anew matches them again; what
	// comes later is matched by them at once.
	e.animeFiles(true, inventedAnime...)
	searches := e.asked(tmdb.SeriesSearchPath)
	if err := AnimeChanged(e.db, m, e.f.Remap)(ctx); err != nil {
		t.Fatal(err)
	}
	e.drain()
	e.put("Hoshi Kaze (2020)/Hoshi Kaze - S01E01.mkv")
	e.put("Hoshi Kaze/Hoshi Kaze - S01E01.mkv")
	e.put("Hoshi Kaze Zoku/Hoshi Kaze Zoku - S02E04.mkv")
	e.scan()
	// seasons are a series' episodes by their files' numbers.
	seasons := func(folder string) map[int]db.ItemSummary {
		series := e.itemIn(folder)
		items, err := e.db.LibraryItems(ctx, e.lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int]db.ItemSummary{}
		for _, it := range items {
			if it.Type == "episode" && it.SeriesID == series.ID {
				n := it.Absolute // the file's number: its running number, or its number in its season
				if n == 0 {
					n = it.Episode
				}
				out[n] = it
			}
		}
		return out
	}
	for folder, want := range map[string][2]string{
		"Kawa no Michi":     {"800", "9101"},
		"Kawa no Michi Ni":  {"800", "9102"},
		"Hoshi Kaze (2020)": {"811", "9105"},
	} {
		got := e.match(e.itemIn(folder).ID)
		if got.State != "matched" || got.Confidence != 0 || got.ExternalIDs["tmdb"] != want[0] || got.ExternalIDs["anidb"] != want[1] {
			t.Errorf("%s: %+v, want tmdb %s and anidb %s", folder, got, want[0], want[1])
		}
		if numbering := map[bool]string{true: "seasons", false: "absolute"}[folder == "Hoshi Kaze (2020)"]; got.Numbering != numbering {
			t.Errorf("%s: numbered %s, want %s", folder, got.Numbering, numbering)
		}
	}
	if got := e.match(e.itemIn("Hoshi Kaze").ID); got.State != "review" || got.ExternalIDs["anidb"] != "" {
		t.Errorf("a title two entries share, without a year: %+v", got)
	}
	// An explicit SxxEyy stands: Anime-Lists' season and offset are not
	// added to it.
	if got := e.match(e.itemIn("Hoshi Kaze Zoku").ID); got.ExternalIDs["anidb"] != "9108" || got.Numbering != "seasons" {
		t.Errorf("an entry with explicit numbers: %+v", got)
	} else if ep := seasons("Hoshi Kaze Zoku")[4]; ep.Season != 2 || ep.Episode != 4 || ep.Title != "Invented S2E4" {
		t.Errorf("an explicit S02E04: %+v", ep)
	}
	if got := e.asked(tmdb.SeriesSearchPath) - searches; got != 1 {
		t.Errorf("%d searches by name, want 1 (the title two entries share)", got)
	}

	// The first entry counts from TMDB's season 1; the second from season
	// 2 with 12 added, so that its 13th file falls past the last.
	want := map[string]map[int][2]int{
		"Kawa no Michi":    {1: {1, 1}, 24: {1, 24}, 25: {2, 1}},
		"Kawa no Michi Ni": {1: {2, 13}, 12: {2, 24}},
	}
	for folder, w := range want {
		got := seasons(folder)
		for n, se := range w {
			ep := got[n]
			if ep.Season != se[0] || ep.Episode != se[1] || ep.Title != fmt.Sprintf("Invented S%dE%d", se[0], se[1]) {
				t.Errorf("%s, file %d: S%dE%d %q, want S%dE%d", folder, n, ep.Season, ep.Episode, ep.Title, se[0], se[1])
			}
		}
	}
	second := e.itemIn("Kawa no Michi Ni")
	if n, _ := e.db.MatchNote(ctx, second.ID); n != `{"reason":"unmapped","files":1}` {
		t.Errorf("the second entry's note: %s", n)
	}
	if ep := seasons("Kawa no Michi Ni")[13]; ep.Title != "Episode 13" {
		t.Errorf("the file past the last: %+v", ep)
	}

	// Dropped: the matches stay, and the second entry is counted from
	// season 1, its 13 files all mapped.
	anime := NewAnime(e.db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	anime.Changed = AnimeChanged(e.db, m, e.f.Remap)
	anime.Queued = e.q.Wake
	e.q.Register(anime.Kind())
	if err := anime.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if got := seasons("Kawa no Michi Ni"); got[1].Season != 1 || got[1].Episode != 1 || got[13].Season != 1 || got[13].Episode != 13 {
		t.Errorf("counted without Anime-Lists: %+v", got)
	}
	if got := e.match(second.ID); got.State != "matched" || got.ExternalIDs["tmdb"] != "800" {
		t.Errorf("the match after the files were dropped: %+v", got)
	}
	if n, _ := e.db.MatchNote(ctx, second.ID); n != "" {
		t.Errorf("the note once all files map: %s", n)
	}
}

// TestAnimeMatchNumbersAtOnce: a series that the anime files match is
// numbered by its Anime-Lists entry when it is first fetched, not at the
// next scan: an entry that is a second season would meanwhile show the
// first season's titles (06 §6.5).
func TestAnimeMatchNumbersAtOnce(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.asAnime()
	e.withMatcher()
	e.withRemap()
	for _, n := range []int{1, 12} {
		e.put(fmt.Sprintf("Kawa no Michi Ni/[Grp] Kawa no Michi Ni - %02d [1080p].mkv", n))
	}
	e.running(800, 24, 24)
	e.animeFiles(true, inventedAnime...)
	e.scan()
	series := e.itemIn("Kawa no Michi Ni")
	items, err := e.db.LibraryItems(ctx, e.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]string{}
	for _, it := range items {
		if it.Type == "episode" && it.SeriesID == series.ID {
			got[it.Absolute] = fmt.Sprintf("S%dE%d %s", it.Season, it.Episode, it.Title)
		}
	}
	if want := map[int]string{1: "S2E13 Invented S2E13", 12: "S2E24 Invented S2E24"}; !maps.Equal(got, want) {
		t.Errorf("after the first scan: %v, want %v", got, want)
	}
}

// TestFilmsByAnimeFiles: a film is looked for among the films' entries
// only, and matched to the TMDB film Anime-Lists names; one whose entry
// names two is searched for by name; a series' title matches no film.
func TestFilmsByAnimeFiles(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "movies")
	e.asAnime()
	m := e.withMatcher()
	e.put("Kawa no Michi Gekijouban (2013)/Kawa no Michi Gekijouban (2013).mkv")
	e.put("Tsuki Yoru (2015)/Tsuki Yoru (2015).mkv")
	e.put("Kawa no Michi (2010)/Kawa no Michi (2010).mkv")
	e.page("/movie/900", tmdb.MovieQuery(), movieJSON(900, "River Road: The Film", "A road by a river.", "2013-08-01"))
	e.searched(false, "Tsuki Yoru", 2015, hit{id: 901, title: "Tsuki Yoru", date: "2015-01-01"}, hit{id: 902, title: "Tsuki Yoru", date: "2015-02-01"})
	e.searched(false, "Kawa no Michi", 2010)
	e.searched(false, "Kawa no Michi", 0)
	e.animeFiles(true, inventedAnime...)
	e.scan()
	if _, err := m.QueueAnime(ctx, 0); err != nil {
		t.Fatal(err)
	}
	e.drain()
	film := e.itemIn("Kawa no Michi Gekijouban (2013)")
	if got := e.match(film.ID); got.State != "matched" || got.ExternalIDs["tmdb"] != "900" || got.ExternalIDs["anidb"] != "9106" {
		t.Errorf("the film: %+v", got)
	}
	if c := e.itemIn("Kawa no Michi Gekijouban (2013)"); c.Title != "River Road: The Film" {
		t.Errorf("the film's title after its fetch: %q", c.Title)
	}
	if got := e.match(e.itemIn("Tsuki Yoru (2015)").ID); got.State != "review" || got.ExternalIDs["anidb"] != "" {
		t.Errorf("an entry of two films: %+v", got)
	}
	if got := e.match(e.itemIn("Kawa no Michi (2010)").ID); got.State != "unmatched" {
		t.Errorf("a series' title in a films library: %+v", got)
	}
	if got := e.asked(tmdb.MovieSearchPath); got != 3 {
		t.Errorf("%d searches, want 3: two of one film, one of the other", got)
	}
}
