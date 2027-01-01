// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// goneFixture makes, with invented titles, items that are there beside
// items that are gone (D59). Every id of a gone item begins with 777, a
// gone film, series or video is titled with Zebra, a gone item was added
// at 777000, and nothing else holds either:
//
//   - shows, with the anime profile: the series 10, "Harbor Lantern",
//     whose season 11 holds the episodes 101 and 103 and the gone 777102
//     between them, and whose season 2, 77712, is gone with its episode
//     777201; the series 30, "Paper Kites", whose season 31 holds the gone
//     episode 777301 and then 302; and the gone series 77720 with its
//     season 77721 and episode 777211;
//   - films: 50 and 51 in the collection 70 with the gone 77760, 52 in the
//     collection 71 with the gone 77761;
//   - home videos: 80 in the folder trip, with the gone 77781, and the
//     gone 77782 alone in its folder;
//   - four users: ada plays a film and gone items; bo played episode 101
//     and, after it, the gone 777201; cy is part way through the gone
//     777102; di played 302.
func goneFixture(t *testing.T) *DB {
	t.Helper()
	d, _ := openTemp(t)
	exec(t, d, `INSERT INTO libraries (id, name, kind, profile, created_at, updated_seq) VALUES
		(1, 'Shows', 'shows', 'anime', 1, 1), (2, 'Films', 'movies', 'default', 1, 1), (3, 'Clips', 'videos', 'default', 1, 1)`)
	exec(t, d, `INSERT INTO roots (id, library_id, path) VALUES (1, 1, '/shows'), (2, 2, '/films'), (3, 3, '/clips')`)
	exec(t, d, `INSERT INTO users (id, name, created_at) VALUES (1, 'ada', 1), (2, 'bo', 1), (3, 'cy', 1), (4, 'di', 1)`)
	exec(t, d, `INSERT INTO tokens (id, hash, user_id, device_id, device_name, client, created_at)
		VALUES (7, x'01', 1, 'd1', 'Living room TV', 'runnel-test/1.0', 1)`)
	// Series, seasons and episodes.
	exec(t, d, `INSERT INTO items (id, library_id, type, parent_id, series_id, season_number, episode_number, root_id, path_key,
		  title, sort_title, added_at, updated_seq, match_state, refreshed_at, gone_since) VALUES
		(10, 1, 'series', NULL, NULL, NULL, NULL, 1, 'Harbor Lantern', 'Harbor Lantern', 'harbor lantern', 1, 2, 'matched', 1, NULL),
		(11, 1, 'season', 10, 10, 1, NULL, NULL, NULL, 'Season 1', 'season 1', 1, 2, 'unmatched', 1, NULL),
		(101, 1, 'episode', 11, 10, 1, 1, NULL, NULL, 'Episode 1', 'episode 1', 10, 2, 'unmatched', 1, NULL),
		(103, 1, 'episode', 11, 10, 1, 3, NULL, NULL, 'Episode 3', 'episode 3', 11, 2, 'unmatched', 1, NULL),
		(777102, 1, 'episode', 11, 10, 1, 2, NULL, NULL, 'Episode 2', 'episode 2', 777000, 4, 'unmatched', NULL, 5),
		(77712, 1, 'season', 10, 10, 2, NULL, NULL, NULL, 'Season 2', 'season 2', 777000, 4, 'unmatched', NULL, 5),
		(777201, 1, 'episode', 77712, 10, 2, 1, NULL, NULL, 'Episode 1', 'episode 1', 777000, 4, 'unmatched', NULL, 5),
		(30, 1, 'series', NULL, NULL, NULL, NULL, 1, 'Paper Kites', 'Paper Kites', 'paper kites', 1, 2, 'matched', 1, NULL),
		(31, 1, 'season', 30, 30, 1, NULL, NULL, NULL, 'Season 1', 'season 1', 1, 2, 'unmatched', 1, NULL),
		(302, 1, 'episode', 31, 30, 1, 2, NULL, NULL, 'Episode 2', 'episode 2', 12, 2, 'unmatched', 1, NULL),
		(777301, 1, 'episode', 31, 30, 1, 1, NULL, NULL, 'Episode 1', 'episode 1', 777000, 4, 'unmatched', NULL, 5),
		(77720, 1, 'series', NULL, NULL, NULL, NULL, 1, 'Zebra Days', 'Zebra Days', 'zebra days', 777000, 4, 'matched', NULL, 5),
		(77721, 1, 'season', 77720, 77720, 1, NULL, NULL, NULL, 'Season 1', 'season 1', 777000, 4, 'unmatched', NULL, 5),
		(777211, 1, 'episode', 77721, 77720, 1, 1, NULL, NULL, 'Episode 1', 'episode 1', 777000, 4, 'unmatched', NULL, 5)`)
	exec(t, d, `UPDATE items SET listed = 1 WHERE type = 'episode' AND refreshed_at IS NOT NULL`)
	// Collections, films and home videos.
	exec(t, d, `INSERT INTO items (id, library_id, type, root_id, path_key, title, sort_title, added_at, updated_seq,
		  match_state, refreshed_at, collection_id, gone_since) VALUES
		(70, 2, 'collection', NULL, NULL, 'Road Collection', 'road collection', 1, 2, 'matched', 1, NULL, NULL),
		(71, 2, 'collection', NULL, NULL, 'Lane Collection', 'lane collection', 1, 2, 'matched', 1, NULL, NULL),
		(50, 2, 'movie', 2, 'Paper Comets (2019)', 'Paper Comets', 'paper comets', 10, 2, 'matched', 1, 70, NULL),
		(51, 2, 'movie', 2, 'Salt Road (2005)', 'Salt Road', 'salt road', 11, 2, 'unmatched', NULL, 70, NULL),
		(52, 2, 'movie', 2, 'Tin Lane (2007)', 'Tin Lane', 'tin lane', 12, 2, 'matched', 1, 71, NULL),
		(77760, 2, 'movie', 2, 'Zebra Road (2006)', 'Zebra Road', 'zebra road', 777000, 4, 'matched', NULL, 70, 5),
		(77761, 2, 'movie', 2, 'Zebra Lane (2008)', 'Zebra Lane', 'zebra lane', 777000, 4, 'unmatched', NULL, 71, 5),
		(80, 3, 'video', 3, 'trip/Day one.mp4', 'Day one', 'day one', 10, 8, 'unmatched', NULL, NULL, NULL),
		(77781, 3, 'video', 3, 'trip/Zebra day.mp4', 'Zebra day', 'zebra day', 777000, 4, 'unmatched', NULL, NULL, 5),
		(77782, 3, 'video', 3, 'zebra walks/Zebra walk.mp4', 'Zebra walk', 'zebra walk', 777000, 4, 'unmatched', NULL, NULL, 5)`)
	exec(t, d, `INSERT INTO items_fts (rowid, title) SELECT id, title FROM items WHERE type IN ('movie', 'series', 'video', 'collection')`)
	exec(t, d, `INSERT INTO files (id, root_id, rel_path, size, mtime_ns, first_seen_at, duration_ms) VALUES
		(1101, 1, 'e101.mkv', 1, 1, 1, 1440000), (1103, 1, 'e103.mkv', 1, 1, 1, 1440000), (1302, 1, 'e302.mkv', 1, 1, 1, 1440000),
		(500, 2, 'f50.mkv', 1, 1, 1, 6000000), (510, 2, 'f51.mkv', 1, 1, 1, 6000000), (520, 2, 'f52.mkv', 1, 1, 1, 6000000),
		(800, 3, 'trip/Day one.mp4', 1, 1, 1, 60000)`)
	exec(t, d, `INSERT INTO item_files (item_id, file_id) VALUES (101, 1101), (103, 1103), (302, 1302), (50, 500), (51, 510), (52, 520), (80, 800)`)
	exec(t, d, `INSERT INTO external_ids (item_id, provider, value) VALUES
		(10, 'anidb', '1'), (77720, 'anidb', '2'), (10, 'tmdb', '10'), (30, 'tmdb', '30'), (77720, 'tmdb', '20'),
		(50, 'tmdb', '50'), (52, 'tmdb', '52'), (77760, 'tmdb', '60'),
		(50, 'tmdb_collection', '900'), (51, 'tmdb_collection', '900'), (77760, 'tmdb_collection', '900'),
		(52, 'tmdb_collection', '901'), (77761, 'tmdb_collection', '901'),
		(70, 'tmdb_collection', '900'), (71, 'tmdb_collection', '901')`)
	exec(t, d, `INSERT INTO item_genres (item_id, genre) VALUES (50, 'Drama'), (77760, 'Drama'), (77760, 'Zebrafilm'), (77720, 'Zebrafilm')`)
	exec(t, d, `INSERT INTO people (id, provider, provider_id, name) VALUES (1, 'tmdb', '811', 'Ilse Varga')`)
	exec(t, d, `INSERT INTO credits (item_id, ord, person_id, kind) VALUES (50, 0, 1, 'cast'), (77760, 0, 1, 'cast'), (77720, 0, 1, 'cast')`)
	exec(t, d, `INSERT INTO images (id, item_id, kind, key, widths, source) VALUES
		(1, 50, 'poster', '000000000000000000000000000000aa', '[342]', 'local'),
		(2, 77760, 'poster', '000000000000000000000000000000bb', '[342]', 'local')`)
	exec(t, d, `INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq) VALUES
		(1, 101, 0, 1, 1, 10, 3), (1, 50, 600000, 0, 0, 30, 3), (1, 77760, 600000, 0, 0, 40, 5), (1, 777211, 600000, 0, 0, 45, 5),
		(1, 77781, 0, 1, 1, 46, 5),
		(2, 101, 0, 1, 1, 10, 3), (2, 777201, 0, 1, 1, 20, 5),
		(3, 777102, 600000, 0, 0, 50, 5),
		(4, 302, 0, 1, 1, 10, 3)`)
	exec(t, d, `INSERT INTO user_list (user_id, item_id, listed_at, updated_seq) VALUES (1, 51, 5, 3), (1, 77760, 6, 6), (1, 77720, 7, 6)`)
	exec(t, d, `INSERT INTO series_prefs (user_id, series_id, audio_lang, sub_lang, sub_mode, updated_seq) VALUES
		(1, 10, 'jpn', 'eng', 'on', 3), (1, 77720, 'jpn', 'eng', 'on', 7)`)
	exec(t, d, `INSERT INTO season_prefs (user_id, season_id, audio_lang, sub_lang, sub_mode, updated_seq) VALUES
		(1, 11, 'jpn', 'eng', 'on', 3), (1, 77712, 'jpn', 'eng', 'on', 7), (1, 77721, 'jpn', 'eng', 'on', 7)`)
	exec(t, d, `INSERT INTO tasks (kind, key, state, run_after, created_at) VALUES
		('image', 'tmdb:101:thumb', 'queued', 1, 1), ('image', 'tmdb:777102:thumb', 'queued', 1, 1)`)
	exec(t, d, `UPDATE meta SET value = '8' WHERE key = 'seq'`)
	return d
}

// goneIDs are the items of goneFixture that are gone.
var goneIDs = []int64{777102, 77712, 777201, 777301, 77720, 77721, 777211, 77760, 77761, 77781, 77782}

// noGone fails when what a reader answered names an item that is gone.
func noGone(t *testing.T, what string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if s := string(b); strings.Contains(s, "777") || strings.Contains(strings.ToLower(s), "zebra") {
		t.Errorf("%s names an item that is gone: %s", what, s)
	}
}

func cardIDs(cards []Card) []int64 {
	ids := []int64{}
	for _, c := range cards {
		ids = append(ids, c.ID)
	}
	return ids
}

// TestNoReaderSeesAGoneItem calls every function of this package that
// reads items, on a database that holds gone items beside the others:
// none answers with a gone item, counts leave them out, and one asked for
// by its id is not found. With TestWhatReadsItems, which finds the queries
// in the source, it is how "a gone item is in no answer" is kept.
func TestNoReaderSeesAGoneItem(t *testing.T) {
	ctx := context.Background()
	d := goneFixture(t)
	check := func(what string, v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		noGone(t, what, v)
	}
	same := func(what string, got, want any) {
		t.Helper()
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("%s: %s, want %s", what, g, w)
		}
	}

	// Lists of cards.
	all := []string{"movie", "series", "video"}
	trip, top := "trip", ""
	total := 0
	for name, q := range map[string]ListQuery{
		"a library of films":       {LibraryID: 2, Types: all, Played: -1},
		"a library of shows":       {LibraryID: 1, Types: all, Played: -1},
		"a library of home videos": {LibraryID: 3, Types: all, Played: -1},
		"every library":            {Types: all, Played: -1},
		"by date added":            {Types: all, Played: -1, Sort: "added", Desc: true},
		"by date":                  {Types: all, Played: -1, Sort: "date"},
		"by rating":                {Types: all, Played: -1, Sort: "rating"},
		"My list":                  {Types: all, Played: -1, Listed: true, Sort: "listed"},
		"a genre":                  {Types: all, Played: -1, Genre: "Drama"},
		"a genre of gone items":    {Types: all, Played: -1, Genre: "Zebrafilm"},
		"a collection":             {Types: all, Played: -1, Collection: 70},
		"a person":                 {Types: all, Played: -1, Person: 1},
		"a folder":                 {LibraryID: 3, Types: all, Played: -1, Folder: &trip},
		"the top folder":           {LibraryID: 3, Types: all, Played: -1, Folder: &top},
		"played":                   {Types: all, Played: 1},
		"not played":               {Types: all, Played: 0},
	} {
		q.UserID = 1
		cards, keys, err := d.ListItems(ctx, q, nil, 0, 100, AllAccess())
		check("ListItems, "+name, []any{cards, keys}, err)
		letters, n, err := d.Letters(ctx, q, AllAccess())
		check("Letters, "+name, letters, err)
		if n != len(cards) {
			t.Errorf("Letters, %s: %d items, and the list holds %d", name, n, len(cards))
		}
		total += len(cards)
	}
	if total < 20 {
		t.Fatalf("the lists hold %d cards in all: the fixture lost its items", total)
	}
	// A series was added when its newest episode that is there was, and
	// is played when each of those is.
	cards, keys, err := d.ListItems(ctx, ListQuery{UserID: 4, LibraryID: 1, Types: all, Played: 1, Sort: "added"}, nil, 0, 100, AllAccess())
	check("ListItems, the series di played", []any{cards, keys}, err)
	same("the series di played", cardIDs(cards), []int64{30})

	cards, err = d.ItemsByTitle(ctx, 2, "movie", "", 0, 100, AllAccess())
	check("ItemsByTitle", cards, err)
	same("ItemsByTitle", cardIDs(cards), []int64{50, 51, 52})
	n, err := d.CountByType(ctx, 2, "movie", AllAccess())
	same("CountByType", []any{n, err}, []any{3, nil})
	cards, err = d.ItemsByID(ctx, append([]int64{50, 10, 101}, goneIDs...), AllAccess())
	check("ItemsByID", cards, err)
	same("ItemsByID", cardIDs(cards), []int64{50, 10, 101})
	cards, err = d.EpisodesOfSeries(ctx, 10, EpisodeKey{}, 100, AllAccess())
	check("EpisodesOfSeries", cards, err)
	same("EpisodesOfSeries", cardIDs(cards), []int64{101, 103})
	n, err = d.CountEpisodes(ctx, 10, AllAccess())
	same("CountEpisodes", []any{n, err}, []any{2, nil})
	cards, err = d.SeasonsOf(ctx, 10, SeasonKey{}, 100, AllAccess())
	check("SeasonsOf", cards, err)
	same("SeasonsOf", cardIDs(cards), []int64{11})
	cards, err = d.EpisodesOfSeason(ctx, 11, NumberKey{}, 100, AllAccess())
	check("EpisodesOfSeason", cards, err)
	same("EpisodesOfSeason", cardIDs(cards), []int64{101, 103})
	n, err = d.CountChildren(ctx, 10, "season", AllAccess())
	same("CountChildren of a series", []any{n, err}, []any{1, nil})
	n, err = d.CountChildren(ctx, 11, "episode", AllAccess())
	same("CountChildren of a season", []any{n, err}, []any{2, nil})

	// A card's counts, and an episode's neighbours.
	series, err := d.Item(ctx, 10, AllAccess())
	check("Item, a series", series, err)
	same("a series' seasons and episodes", []int{series.Seasons, series.Episodes}, []int{1, 2})
	season, err := d.Item(ctx, 11, AllAccess())
	check("Item, a season", season, err)
	same("a season's episodes", season.Episodes, 2)
	collection, err := d.Item(ctx, 70, AllAccess())
	check("Item, a collection", collection, err)
	same("a collection's films", collection.Episodes, 2)
	first, err := d.Item(ctx, 101, AllAccess())
	check("Item, an episode", first, err)
	prev, next, err := d.Neighbours(ctx, first, AllAccess())
	check("Neighbours", []Card{prev, next}, err)
	same("the episode after the first", next.ID, 103)
	last, err := d.Item(ctx, 103, AllAccess())
	check("Item, the last episode", last, err)
	prev, next, err = d.Neighbours(ctx, last, AllAccess())
	check("Neighbours of the last episode", []Card{prev, next}, err)
	same("the episodes around the last", []int64{prev.ID, next.ID}, []int64{101, 0})

	// Search, genres, folders, people, counts.
	for _, q := range []string{"zebra", "ze", "road", "ro", "days", "collection"} {
		cards, err = d.Search(ctx, q, []string{"movie", "series", "video", "collection", "episode", "season"}, 100, AllAccess())
		check("Search for "+q, cards, err)
		ids, err := d.SearchTitles(ctx, q)
		check("SearchTitles for "+q, ids, err)
	}
	if cards, _ = d.Search(ctx, "road", []string{"movie", "collection"}, 100, AllAccess()); len(cards) != 2 {
		t.Errorf("a search for road: %v, want a film and a collection", cardIDs(cards))
	}
	if ids, _ := d.SearchTitles(ctx, "road"); len(ids) != 2 {
		t.Errorf("titles with road: %v, want a film and a collection", ids)
	}
	genres, err := d.Genres(ctx, 0, AllAccess())
	check("Genres", genres, err)
	same("Genres", genres, []Genre{{Name: "Drama", Items: 1, Libraries: []int64{2}}})
	folders, videos, err := d.FoldersIn(ctx, 3, "", AllAccess())
	check("FoldersIn", folders, err)
	same("FoldersIn", []any{folders, videos}, []any{[]Folder{{Name: "trip", Path: "trip", Videos: 1}}, 0})
	if _, _, err := d.FoldersIn(ctx, 3, "zebra walks", AllAccess()); !errors.Is(err, ErrNotFound) {
		t.Errorf("FoldersIn, a folder of gone videos: %v, want ErrNotFound", err)
	}
	person, err := d.PersonOf(ctx, 1, AllAccess())
	check("PersonOf", person, err)
	same("a person's titles", person.Titles, 1)
	counts, err := d.ItemCounts(ctx, AllAccess())
	check("ItemCounts", counts, err)
	same("ItemCounts", counts, map[int64]int{1: 2, 2: 3, 3: 1})
	libs, err := d.AdminLibraries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	same("AdminLibraries", []int{libs[0].Items, libs[1].Items, libs[2].Items}, []int{2, 3, 1})
	stats, err := d.StatsOf(ctx)
	same("StatsOf", []any{stats.Movies, stats.Series, stats.Episodes, stats.Videos, err}, []any{3, 2, 3, 1, nil})
	for lib := int64(1); lib <= 3; lib++ {
		items, err := d.LibraryItems(ctx, lib)
		check("LibraryItems", items, err)
		gone, err := d.GoneItems(ctx, lib)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range gone {
			if !slices.Contains(goneIDs, it.ID) || it.GoneSince != 5 {
				t.Errorf("GoneItems holds %+v", it)
			}
		}
		if want := map[int64]int{1: 7, 2: 2, 3: 2}[lib]; len(gone) != want {
			t.Errorf("GoneItems of library %d: %d, want %d", lib, len(gone), want)
		}
	}

	// Home, at one card a row: a gone item takes no place of another's.
	home, err := d.HomeOf(ctx, 1, 0, 0, 1, AllAccess())
	check("HomeOf", home, err)
	same("Continue", cardIDs(home.Continue), []int64{50})
	same("Next up", cardIDs(home.NextUp), []int64{103})
	same("Recently added", cardIDs(home.Recent), []int64{52})
	home, err = d.HomeOf(ctx, 1, 0, 0, 100, AllAccess())
	check("HomeOf, long rows", home, err)
	same("new episodes", home.NewEpisodes, map[int64]int{10: 2, 30: 1})
	home, err = d.HomeOf(ctx, 2, 1, 0, 100, AllAccess())
	check("HomeOf, bo", home, err)
	same("Next up after a gone episode was played last", cardIDs(home.NextUp), []int64{103})

	// Watch state.
	unplayed, err := d.Unplayed(ctx, 1, []int64{10, 30, 77720}, []int64{11, 31, 77712, 77721}, AllAccess())
	check("Unplayed", unplayed, err)
	same("Unplayed", unplayed, map[int64]int{10: 1, 30: 1, 11: 1, 31: 1})
	byLibrary, err := d.UnplayedByLibrary(ctx, 1, AllAccess())
	check("UnplayedByLibrary", byLibrary, err)
	same("UnplayedByLibrary", byLibrary, map[int64]int{1: 2, 2: 3, 3: 1})
	// di played the one episode of a series that is there: its gone
	// episode does not make the series one with something to play.
	byLibrary, err = d.UnplayedByLibrary(ctx, 4, AllAccess())
	check("UnplayedByLibrary, di", byLibrary, err)
	same("UnplayedByLibrary, di", byLibrary, map[int64]int{1: 1, 2: 3, 3: 1})
	for user, want := range map[int64]int64{1: 103, 2: 103, 3: 101} {
		r, ok, err := d.ResumeOf(ctx, user, 10, AllAccess())
		check("ResumeOf", r, err)
		if !ok || r.ID != want {
			t.Errorf("user %d resumes the series at %+v (%v), want episode %d", user, r, ok, want)
		}
	}
	if r, ok, err := d.ResumeOf(ctx, 4, 30, AllAccess()); err != nil || !ok || r.ID != 302 {
		t.Errorf("a series whose first episode is gone starts at %+v (%v, %v), want 302", r, ok, err)
	}
	if _, ok, err := d.ResumeOf(ctx, 1, 77720, AllAccess()); err != nil || ok {
		t.Errorf("a gone series resumes (%v, %v)", ok, err)
	}
	prefs, err := d.AllPrefs(ctx, 1, AllAccess())
	check("AllPrefs", prefs, err)
	same("AllPrefs", []int{len(prefs.Series), len(prefs.Seasons), len(prefs.Libraries)}, []int{1, 1, 0})

	// The feed: no row of a gone item, and none counted into a page.
	page := readPage(t, d, 1, 0, 1000)
	noGone(t, "the feed's items", page.items)
	rows := len(page.items) + page.states + page.prefs + page.seasonPrefs + page.list + len(page.libraries)
	same("the feed's rows", []int{len(page.items), page.states, page.prefs, page.seasonPrefs, page.list, len(page.libraries)}, []int{13, 2, 1, 1, 1, 3})
	c, err := d.Changes(ctx, 1, 0, 1000, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.States(ctx, func(s ChangedState) error { noGone(t, "the feed's watch state", s); return nil })
	c.Prefs(ctx, func(p ChangedPrefs) error { noGone(t, "the feed's track choices", p); return nil })
	c.SeasonPrefs(ctx, func(p ChangedPrefs) error { noGone(t, "the feed's track choices of seasons", p); return nil })
	c.List(ctx, func(l ChangedListing) error { noGone(t, "the feed's My list", l); return nil })
	c.Close()
	if page = readPage(t, d, 1, 0, rows); page.upto != page.latest {
		t.Errorf("a page of %d rows ends at %d of %d: rows of gone items were counted into it", rows, page.upto, page.latest)
	}
	// A gone episode brings no series and no season onto a page that
	// ends before they changed.
	exec(t, d, `UPDATE items SET updated_seq = 8 WHERE id IN (30, 31)`)
	exec(t, d, `INSERT INTO user_state (user_id, item_id, played, play_count, last_played_at, updated_seq) VALUES (1, 52, 1, 1, 60, 5)`)
	if page = readPage(t, d, 1, 3, 1); page.upto != 7 || len(page.items) != 0 || page.states != 1 {
		t.Errorf("a page that ends before a gone episode's series changed: up to %d, items %v, %d rows of watch state; want up to 7, none, 1",
			page.upto, page.items, page.states)
	}

	// Metadata work selects none.
	animes, err := d.AnimeSeries(ctx)
	check("AnimeSeries", animes, err)
	same("AnimeSeries", animes, [][2]int64{{1, 10}})
	target, err := d.FetchTargetOf(ctx, 10)
	check("FetchTargetOf", target, err)
	same("the seasons to fetch", target.Seasons, []int{1})
	images, err := d.LocalImages(ctx, 2)
	check("LocalImages", images, err)
	same("LocalImages", len(images), 1)
	if j, err := d.SeriesOfFolder(ctx, 1, "Harbor Lantern"); err != nil || j.ItemID != 10 {
		t.Errorf("SeriesOfFolder: %+v (%v)", j, err)
	}
	if past, err := d.RunsPast(ctx, 10, SeasonCounts{{1, 3}, {2, 0}}); err != nil || past {
		t.Errorf("RunsPast: %v (%v)", past, err)
	}
	exec(t, d, `UPDATE items SET episode_number = 9 WHERE id = 777102`)
	if past, err := d.RunsPast(ctx, 10, SeasonCounts{{1, 3}}); err != nil || past {
		t.Errorf("RunsPast, a gone episode past the season's count: %v (%v)", past, err)
	}
	exec(t, d, `UPDATE items SET episode_number = 2 WHERE id = 777102`)
	review, err := d.Review(ctx, true, true, nil, 100)
	check("Review", review, err)
	same("Review", len(review), 1)
	unmatched, inReview, err := d.ReviewCounts(ctx)
	same("ReviewCounts", []any{unmatched, inReview, err}, []any{1, 0, nil})

	// By id, a gone item is not found.
	for _, id := range goneIDs {
		for what, err := range map[string]error{
			"Item":               second(d.Item(ctx, id, AllAccess())),
			"MatchOf":            second(d.MatchOf(ctx, id, AllAccess())),
			"FetchTargetOf":      second(d.FetchTargetOf(ctx, id)),
			"MatchTargetOf":      second(d.MatchTargetOf(ctx, id)),
			"MatchNote":          second(d.MatchNote(ctx, id)),
			"FetchOwner":         third(d.FetchOwner(ctx, id)),
			"ScopeOfItem":        second(d.ScopeOfItem(ctx, id)),
			"FolderOf":           third(d.FolderOf(ctx, id)),
			"SetListed":          d.SetListed(ctx, 1, id, true, 9, AllAccess()),
			"SetItemPrefs":       d.SetItemPrefs(ctx, 1, id, Prefs{SubMode: "off"}, AllAccess()),
			"SetSeasonOnlyPrefs": d.SetSeasonOnlyPrefs(ctx, 1, id, Prefs{SubMode: "off"}, AllAccess()),
			"SaveProgress":       second(d.SaveProgress(ctx, 1, Progress{ItemID: id, FileID: 500, PositionMS: 700000, At: 60}, AllAccess())),
			"SetOverride":        second(d.SetOverride(ctx, id, Override{Provider: "tmdb", Value: "1"}, 9)),
			"ForgetMatch":        d.ForgetMatch(ctx, id),
		} {
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("%s of the gone item %d: %v, want ErrNotFound", what, id, err)
			}
		}
		if p, err := d.PlayingOf(ctx, 7, id, 0); err != nil || p.ItemID != 0 || p.Title != "" {
			t.Errorf("PlayingOf the gone item %d: %+v (%v)", id, p, err)
		}
	}
	for _, key := range []string{"Zebra Days", "Zebra Road (2006)"} {
		if _, err := d.SeriesOfFolder(ctx, 1, key); !errors.Is(err, ErrNotFound) {
			t.Errorf("SeriesOfFolder of %s: %v, want ErrNotFound", key, err)
		}
	}
}

func second[A any](_ A, err error) error        { return err }
func third[A, B any](_ A, _ B, err error) error { return err }

// TestNoWriterReachesAGoneItem: what marks many items, queues work or
// writes what a provider says leaves the gone items as they are.
func TestNoWriterReachesAGoneItem(t *testing.T) {
	ctx := context.Background()
	d := goneFixture(t)
	before := count(t, d, `SELECT count(*) FROM user_state WHERE item_id > 77700`)

	// Marking a series, a season and gone items themselves.
	done, err := d.MarkPlayed(ctx, 3, append([]int64{10, 31}, goneIDs...), true, 90, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	states := done.Previous
	noGone(t, "MarkPlayed", states)
	var marked []int64
	for _, s := range states {
		marked = append(marked, s.ItemID)
	}
	slices.Sort(marked)
	if !slices.Equal(marked, []int64{101, 103, 302}) {
		t.Errorf("marking a series and a season wrote %v, want their episodes that are there", marked)
	}
	if _, err := d.RestoreStates(ctx, 3, []State{{ItemID: 777102, Played: true, PlayCount: 1}, {ItemID: 77760, PositionMS: 5000}}, nil, AllAccess()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM user_state WHERE item_id > 77700`); n != before {
		t.Errorf("%d rows of watch state on gone items, %d before", n, before)
	}
	if n := count(t, d, `SELECT count(*) FROM user_state WHERE item_id > 77700 AND updated_seq > 7`); n != 0 {
		t.Errorf("%d rows of watch state on gone items were written again", n)
	}

	// Queued work.
	if _, err := d.QueueFetches(ctx, 0, 1000, 1000, true, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := d.QueueMatches(ctx, 0, true, 1000, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := d.QueueAnimeMatches(ctx, 0, 2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM tasks WHERE kind IN ('fetch', 'match') AND key LIKE '%777%'`); n != 0 {
		t.Errorf("%d tasks for gone items", n)
	}
	// The series whose only children not fetched are gone needs no fetch;
	// the unmatched film that is there is searched for.
	if n := count(t, d, `SELECT count(*) FROM tasks WHERE kind = 'fetch'`); n != 0 {
		t.Errorf("%d fetches queued, want none: everything that is there is fetched", n)
	}
	if n := count(t, d, `SELECT count(*) FROM tasks WHERE kind = 'match'`); n != 1 {
		t.Errorf("%d searches queued, want the one for the unmatched film", n)
	}
	if err := d.HurryThumbs(ctx, 11); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT run_after FROM tasks WHERE key = 'tmdb:101:thumb'`); n != 0 {
		t.Errorf("the thumb of an episode that is there was not hurried")
	}
	if n := count(t, d, `SELECT run_after FROM tasks WHERE key = 'tmdb:777102:thumb'`); n != 1 {
		t.Errorf("the thumb of a gone episode was hurried")
	}

	// A provider's season: the gone season takes nothing, and neither
	// does the gone episode of a season that is there.
	lower := func(s string) string { return strings.ToLower(s) }
	w, err := d.ApplySeason(ctx, 10, SeasonMetadata{Number: 2, Title: "Second", Episodes: []EpisodeMetadata{{Number: 1, Title: "Told"}}}, lower, 9)
	if err != nil || w.SeasonID != 0 {
		t.Errorf("a gone season was written: %+v (%v)", w, err)
	}
	w, err = d.ApplySeason(ctx, 10, SeasonMetadata{Number: 1, Title: "First", Episodes: []EpisodeMetadata{
		{Number: 1, Title: "One"}, {Number: 2, Title: "Two"}, {Number: 3, Title: "Three"}}}, lower, 9)
	if err != nil || w.SeasonID != 11 {
		t.Fatalf("a season was not written: %+v (%v)", w, err)
	}
	if n := count(t, d, `SELECT count(*) FROM items WHERE gone_since IS NOT NULL AND (title IN ('Two', 'Told', 'Second') OR refreshed_at IS NOT NULL)`); n != 0 {
		t.Errorf("%d gone items took a provider's words", n)
	}
	if n := count(t, d, `SELECT count(*) FROM items WHERE id IN (101, 103) AND title IN ('One', 'Three')`); n != 2 {
		t.Errorf("the episodes that are there did not take theirs")
	}

	// A start in the log names no gone item.
	if _, err := d.LogPlay(ctx, PlayStart{At: 5, UserID: 1, TokenID: 7, ItemID: 77760, FileID: 500, Mode: "direct"}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM play_log WHERE detail LIKE '%Zebra%'`); n != 0 {
		t.Errorf("the log names a gone film")
	}

	// Collections: a gone film is neither counted nor moved, so the
	// collection left with one film goes, and the other keeps its two.
	if _, err := d.SyncCollections(ctx, 2, nil, map[string]string{"900": "Road Collection", "901": "Lane Collection"}, lower, 9); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM items WHERE type = 'collection'`); n != 1 {
		t.Errorf("%d collections, want the one with two films that are there", n)
	}
	if n := count(t, d, `SELECT count(*) FROM items WHERE id IN (77760, 77761) AND updated_seq = 4`); n != 2 {
		t.Errorf("a gone film was stamped with its collection")
	}
}

// TestAHeldRecordThatCannotBeRead: a library whose held record is not
// what a build writes is a library with none, to the list of libraries
// and to the next build.
func TestAHeldRecordThatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	d := goneFixture(t)
	for _, raw := range []string{"not json", "{}", `{"since": 5}`, `[1, 2]`} {
		exec(t, d, `UPDATE libraries SET held = ? WHERE id = 2`, raw)
		if h, err := d.HeldOf(ctx, 2); err != nil || h != nil {
			t.Errorf("the record %q reads as %+v (%v), want none", raw, h, err)
		}
		libs, err := d.AdminLibraries(ctx)
		if err != nil || len(libs) != 3 || libs[1].Held != nil {
			t.Errorf("the libraries with the record %q: %v (%v)", raw, libs, err)
		}
	}
}
