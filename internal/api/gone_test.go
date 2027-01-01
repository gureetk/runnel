// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/parse"
)

// An item that no file makes any more is gone, not deleted (D59): it
// keeps its row and what hangs on it, and is in no answer of the API
// until a build takes it back. Every title that goes in these tests holds
// the word Zebra, and nothing else does.

type goneLibraries struct {
	*browse
	films, shows, videos model.Library
	user                 model.User
	ids                  map[string]int64 // by title; an episode by "series SxxEyy"
	person, lonePerson   int64
}

// newGoneLibraries makes three libraries from rows alone, nothing probed:
// films, two of them in a collection with a third that will go; a series
// that stays, with an episode and a season that will go, and a series
// that will go; and home videos. Ada has watch state, listings and a track choice on
// what will go and on what stays.
func newGoneLibraries(t *testing.T) *goneLibraries {
	t.Helper()
	ctx := context.Background()
	ts := newTestServer(t)
	g := &goneLibraries{browse: &browse{testServer: ts}, ids: map[string]int64{}}
	mk := func(name, kind string, files ...string) model.Library {
		lib, err := ts.db.CreateLibrary(ctx, name, kind, "default", []string{"/gone/" + strings.ToLower(name)}, 1)
		if err != nil {
			t.Fatal(err)
		}
		g.add(t, lib, files...)
		return lib
	}
	g.films = mk("Films", "movies",
		"Keeps (2001)/Keeps (2001).mkv", "Stays (2003)/Stays (2003).mkv",
		"Zebra One (2002)/Zebra One (2002).mkv", "Zebra Two (2004)/Zebra Two (2004).mkv")
	g.shows = mk("Shows", "shows",
		"Stays Show (2010)/Season 01/Stays Show - S01E01.mkv", "Stays Show (2010)/Season 01/Stays Show - S01E02.mkv",
		"Stays Show (2010)/Season 01/Stays Show - S01E03.mkv", "Stays Show (2010)/Season 02/Stays Show - S02E01.mkv",
		"Zebra Show (2011)/Season 01/Zebra Show - S01E01.mkv", "Zebra Show (2011)/Season 01/Zebra Show - S01E02.mkv")
	g.videos = mk("Clips", "videos", "trip/Keeps clip.mp4", "trip/Zebra clip.mp4", "zebra days/Zebra walk.mp4")
	g.readIDs(t)

	// Metadata: genres, a collection of three films, and people.
	meta := func(title, date, collection string, genres ...string) {
		ids := map[string]string{}
		if collection != "" {
			ids["tmdb_collection"] = collection
		}
		if err := ts.db.ApplyMetadata(ctx, g.ids[title], db.Metadata{Title: title, SortTitle: parse.SortTitle(title), Date: date,
			Genres: genres, IDs: ids}, 1); err != nil {
			t.Fatal(err)
		}
	}
	meta("Keeps", "2001-01-01", "900", "Drama")
	meta("Stays", "2003-01-01", "900", "Drama")
	meta("Zebra One", "2002-01-01", "900", "Drama", "Zebrafilm")
	meta("Zebra Two", "2004-01-01", "", "Zebrafilm")
	meta("Zebra Show", "2011-01-01", "", "Zebrafilm")
	made, err := ts.db.SyncCollections(ctx, g.films.ID, nil, map[string]string{"900": "Keeps Collection"}, parse.SortTitle, 1)
	if err != nil || len(made) != 1 {
		t.Fatalf("collections made: %v (%v)", made, err)
	}
	g.ids["Keeps Collection"] = made[0]
	credit := func(id, name string) db.CreditIn {
		return db.CreditIn{ProviderID: id, Name: name, KnownFor: "Acting", Kind: "cast", Role: "A part"}
	}
	for title, cast := range map[string][]db.CreditIn{
		"Keeps":     {credit("811", "Ilse Varga")},
		"Zebra One": {credit("811", "Ilse Varga"), credit("812", "Odd Person")},
	} {
		if err := ts.db.ApplyCredits(ctx, g.ids[title], "tmdb", cast); err != nil {
			t.Fatal(err)
		}
	}
	for title, into := range map[string]*int64{"Keeps": &g.person, "Zebra One": &g.lonePerson} {
		credits, err := ts.db.Credits(ctx, g.ids[title], db.AllAccess())
		if err != nil || len(credits) == 0 {
			t.Fatalf("credits of %s: %v (%v)", title, credits, err)
		}
		*into = credits[len(credits)-1].PersonID
	}

	// Ada: played, in progress, listed, and a track choice.
	g.user = ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	g.token = a.Token
	played := []int64{g.ids["Keeps"], g.ids["Zebra One"], g.ids["Stays Show S01E01"], g.ids["Stays Show S01E03"],
		g.ids["Zebra Show S01E01"], g.ids["Zebra clip"]}
	if _, err := ts.db.MarkPlayed(ctx, g.user.ID, played, true, 50, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Zebra Two", "Zebra Show S01E02"} {
		file := g.fileOfItem(t, g.ids[title])
		if _, err := ts.db.SaveProgress(ctx, g.user.ID, db.Progress{ItemID: g.ids[title], FileID: file, PositionMS: 60_000, At: 60}, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	for _, title := range []string{"Stays", "Zebra Two", "Zebra Show", "Zebra walk"} {
		if err := ts.db.SetListed(ctx, g.user.ID, g.ids[title], true, 70, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	for _, title := range []string{"Stays Show", "Zebra Show"} {
		if err := ts.db.SetSeriesPrefs(ctx, g.user.ID, g.ids[title], db.Prefs{AudioLang: "jpn", SubLang: "eng", SubMode: "on"}, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

// add adds files to a library as a scan would, and builds its items.
func (g *goneLibraries) add(t *testing.T, lib model.Library, files ...string) {
	t.Helper()
	var seen []db.SeenFile
	for i, rel := range files {
		seen = append(seen, db.SeenFile{RelPath: rel, Kind: "video", Size: int64(1000 + i), MtimeNS: 1})
	}
	g.advance(time.Second)
	g.applyAndBuild(t, lib, db.ScanChanges{New: seen}, 0)
}

// lose makes files of a library go: missing, and then, as after 30 days,
// their rows removed, and the items built again.
func (g *goneLibraries) lose(t *testing.T, lib model.Library, files ...string) {
	t.Helper()
	known, err := g.db.KnownFiles(context.Background(), lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var missing []int64
	for _, rel := range files {
		f, ok := known[rel]
		if !ok {
			t.Fatalf("no file %s", rel)
		}
		missing = append(missing, f.ID)
	}
	g.advance(time.Second)
	g.applyAndBuild(t, lib, db.ScanChanges{Missing: missing}, 0)
	g.advance(time.Second)
	g.applyAndBuild(t, lib, db.ScanChanges{}, g.now().UnixMilli())
}

func (g *goneLibraries) fileOfItem(t *testing.T, item int64) int64 {
	t.Helper()
	for _, lib := range []model.Library{g.films, g.shows, g.videos} {
		items, err := g.db.LibraryItems(context.Background(), lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.ID == item && len(it.FileIDs) > 0 {
				return it.FileIDs[0]
			}
		}
	}
	t.Fatalf("item %d plays no file", item)
	return 0
}

// readIDs reads the ids of the items that are there, by title.
func (g *goneLibraries) readIDs(t *testing.T) {
	t.Helper()
	for _, lib := range []model.Library{g.films, g.shows, g.videos} {
		items, err := g.db.LibraryItems(context.Background(), lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		series := map[int64]string{}
		for _, it := range items {
			if it.Type == "series" {
				series[it.ID] = it.Title
			}
		}
		for _, it := range items {
			switch it.Type {
			case "episode":
				g.ids[fmt.Sprintf("%s S%02dE%02d", series[it.SeriesID], it.Season, it.Episode)] = it.ID
			case "season":
				g.ids[fmt.Sprintf("%s S%02d", series[it.SeriesID], it.Season)] = it.ID
			default:
				g.ids[it.Title] = it.ID
			}
		}
	}
}

// goneFiles are the files whose items go.
var goneFiles = map[string][]string{
	"films": {"Zebra One (2002)/Zebra One (2002).mkv", "Zebra Two (2004)/Zebra Two (2004).mkv"},
	"shows": {"Stays Show (2010)/Season 01/Stays Show - S01E03.mkv", "Stays Show (2010)/Season 02/Stays Show - S02E01.mkv",
		"Zebra Show (2011)/Season 01/Zebra Show - S01E01.mkv", "Zebra Show (2011)/Season 01/Zebra Show - S01E02.mkv"},
	"videos": {"trip/Zebra clip.mp4", "zebra days/Zebra walk.mp4"},
}

// goneTitles are the items that go with them, as readIDs names them.
var goneTitles = []string{"Zebra One", "Zebra Two", "Stays Show S01E03", "Stays Show S02", "Stays Show S02E01", "Zebra Show",
	"Zebra Show S01", "Zebra Show S01E01", "Zebra Show S01E02", "Zebra clip", "Zebra walk"}

func (g *goneLibraries) loseAll(t *testing.T) {
	t.Helper()
	g.lose(t, g.films, goneFiles["films"]...)
	g.lose(t, g.shows, goneFiles["shows"]...)
	g.lose(t, g.videos, goneFiles["videos"]...)
}

func (g *goneLibraries) bringBack(t *testing.T) {
	t.Helper()
	g.add(t, g.films, goneFiles["films"]...)
	g.add(t, g.shows, goneFiles["shows"]...)
	g.add(t, g.videos, goneFiles["videos"]...)
}

// get is the body of a GET, which must answer with status.
func (g *goneLibraries) get(t *testing.T, target, token string, status int) string {
	t.Helper()
	rec := g.call(t, "GET", "/api/v1"+target, token, "127.0.0.1:40000", nil, nil)
	if rec.Code != status {
		t.Errorf("GET %s: %d %s, want %d", target, rec.Code, rec.Body.String(), status)
	}
	return rec.Body.String()
}

// TestGoneItemsAreInNoAnswer asks every GET of the API, with every
// parameter that selects items, and every write that names an item, once
// the items are gone: none names a gone item, counts leave them out, and
// a call for one answers as for an item that does not exist.
func TestGoneItemsAreInNoAnswer(t *testing.T) {
	g := newGoneLibraries(t)
	ctx := context.Background()
	local := "127.0.0.1:40000"

	// Before: everything is there, so the checks below are not empty.
	if body := g.get(t, "/search?q=zebra&types=movie,series,video", g.token, 200); strings.Count(body, `"title":"Zebra`) != 5 {
		t.Fatalf("a search before: %s, want two films, a series and two videos", body)
	}
	g.loseAll(t)

	gone := map[int64]bool{}
	for _, title := range goneTitles {
		if g.ids[title] == 0 {
			t.Fatalf("no id for %s", title)
		}
		gone[g.ids[title]] = true
	}
	var rows int
	for _, lib := range []model.Library{g.films, g.shows, g.videos} {
		items, err := g.db.GoneItems(ctx, lib.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			rows++
			if !gone[it.ID] {
				t.Errorf("gone, and not expected to be: %+v", it)
			}
		}
	}
	if rows != len(goneTitles) {
		t.Fatalf("%d items gone, want %d", rows, len(goneTitles))
	}

	film, show, videos := idStr(g.films.ID), idStr(g.shows.ID), idStr(g.videos.ID)
	stays, season := idStr(g.ids["Stays Show"]), idStr(g.ids["Stays Show S01"])
	var all []string
	for _, id := range g.ids {
		all = append(all, idStr(id))
	}
	// Every list and every detail a person can ask for, with every
	// parameter that selects items, each with the status it must have: a
	// parameter this test gets wrong is a 400, and fails it.
	type ask struct {
		target string
		status int
	}
	var asks []ask
	for _, target := range []string{
		"/libraries", "/home", "/home?library=" + film, "/home?library=" + show, "/home?library=" + videos, "/genres", "/genres?library=" + film,
		"/items?library=" + film, "/items?library=" + show, "/items?library=" + videos,
		"/items?library=" + film + "&sort=added&order=desc", "/items?library=" + show + "&sort=added", "/items?library=" + film + "&sort=date",
		"/items?library=" + film + "&sort=rating", "/items?list=true", "/items?list=true&sort=title",
		"/items?library=" + film + "&played=true", "/items?library=" + film + "&played=false", "/items?library=" + show + "&played=true",
		"/items?library=" + show + "&played=false", "/items?library=" + videos + "&played=true",
		"/items?genre=Zebrafilm", "/items?genre=Drama", "/items?collection=" + idStr(g.ids["Keeps Collection"]),
		"/items?person=" + idStr(g.person), "/items?person=" + idStr(g.lonePerson),
		"/items?parent=" + stays, "/items?parent=" + season, "/items?series=" + stays, "/items?ids=" + strings.Join(all, ","),
		"/items?library=" + videos + "&folder=", "/items?library=" + videos + "&folder=trip", "/items?library=" + videos + "&folder=zebra%20days",
		"/items/letters?library=" + film, "/items/letters?library=" + show, "/items/letters?list=true", "/items/letters?genre=Zebrafilm",
		"/items/folders?library=" + videos, "/items/folders?library=" + videos + "&folder=trip",
		"/search?q=zebra", "/search?q=ze", "/search?q=z", "/search?q=zebra&types=movie,series,video,episode,collection",
		"/search?q=episode&types=episode", "/search?q=season&types=season",
		"/items/" + stays, "/items/" + season, "/items/" + idStr(g.ids["Keeps"]), "/items/" + idStr(g.ids["Keeps Collection"]),
		"/items/" + idStr(g.ids["Stays Show S01E02"]), "/items/" + idStr(g.ids["Keeps clip"]),
		"/people/" + idStr(g.person), "/people/" + idStr(g.lonePerson),
		"/changes?since=0", "/auth/me/prefs", "/auth/me",
	} {
		asks = append(asks, ask{target, 200})
	}
	for _, target := range []string{
		"/items?parent=" + idStr(g.ids["Zebra Show"]), "/items?parent=" + idStr(g.ids["Zebra Show S01"]),
		"/items?parent=" + idStr(g.ids["Stays Show S02"]), "/items?series=" + idStr(g.ids["Zebra Show"]),
		"/items/folders?library=" + videos + "&folder=zebra%20days",
	} {
		asks = append(asks, ask{target, 404})
	}
	users := len(asks)
	for _, target := range []string{"/admin/libraries", "/admin/review", "/admin/review?state=unmatched", "/admin/review?state=review",
		"/admin/stats", "/admin/parse-report", "/admin/parse-report?class=all", "/admin/tasks", "/admin/sessions", "/admin/playlog"} {
		asks = append(asks, ask{target, 200})
	}
	// Every other GET that takes an id, asked with each gone id: whatever
	// it answers, it names no gone item.
	wildcard := regexp.MustCompile(`\{[^}/]+\}`)
	var others []string
	for _, pattern := range g.patterns {
		method, path, _ := strings.Cut(pattern, " ")
		if method != "GET" || !strings.Contains(path, "{id}") {
			continue
		}
		for id := range gone {
			others = append(others, strings.TrimPrefix(wildcard.ReplaceAllString(strings.Replace(path, "{id}", idStr(id), 1), "1"), Prefix))
		}
	}
	if len(others) < 5*len(gone) {
		t.Fatalf("only %d other calls: are the routes still read?", len(others))
	}
	for _, target := range others {
		asks = append(asks, ask{target, 0})
	}
	goneID := regexp.MustCompile(`"(?:id|item_id|series_id|parent_id|collection_id)":(\d+)`)
	for i, a := range asks {
		token := g.token
		if i >= users && strings.HasPrefix(a.target, "/admin/") {
			token = g.adminToken
		}
		req := httptest.NewRequest("GET", "/api/v1"+a.target, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.RemoteAddr = local
		rec := httptest.NewRecorder()
		g.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code == 500 || (a.status != 0 && rec.Code != a.status) {
			t.Errorf("GET %s: %d %s, want %d", a.target, rec.Code, body, a.status)
		}
		if strings.HasPrefix(a.target, "/changes") {
			// The feed names the gone items in deleted, and nowhere else;
			// a library has an id of its own.
			var feed map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
				t.Fatal(err)
			}
			delete(feed, "deleted")
			delete(feed, "libraries")
			rest, err := json.Marshal(feed)
			if err != nil {
				t.Fatal(err)
			}
			body = string(rest)
		}
		if strings.Contains(strings.ToLower(body), "zebra") {
			t.Errorf("GET %s names a gone item: %s", a.target, body)
		}
		// Ids of items only: a person, a library and a file have ids too.
		if strings.HasPrefix(a.target, "/items") || strings.HasPrefix(a.target, "/home") || strings.HasPrefix(a.target, "/search") ||
			strings.HasPrefix(a.target, "/changes") || strings.HasPrefix(a.target, "/admin/review") {
			for _, m := range goneID.FindAllStringSubmatch(body, -1) {
				var id int64
				fmt.Sscan(m[1], &id)
				if gone[id] {
					t.Errorf("GET %s holds the gone item %d: %s", a.target, id, body)
				}
			}
		}
	}

	// A call for a gone item answers as for one that does not exist.
	for id := range gone {
		s := idStr(id)
		for _, c := range []struct {
			method, target, token string
			body                  any
			status                int
		}{
			{"GET", "/items/" + s, g.token, nil, 404},
			{"PUT", "/items/" + s + "/played", g.token, nil, 404},
			{"DELETE", "/items/" + s + "/played", g.token, nil, 404},
			{"PUT", "/items/" + s + "/list", g.token, nil, 404},
			{"DELETE", "/items/" + s + "/list", g.token, nil, 404},
			{"PUT", "/items/" + s + "/prefs", g.token, map[string]any{"sub_mode": "off"}, 404},
			{"DELETE", "/items/" + s + "/prefs", g.token, nil, 404},
			{"POST", "/progress", g.token, map[string]any{"session": "s" + s, "item_id": id, "file_id": 1, "position_ms": 1000,
				"state": "stopped", "mode": "direct"}, 404},
			{"POST", "/admin/items/" + s + "/refresh", g.adminToken, nil, 404},
			{"GET", "/admin/items/" + s + "/candidates", g.adminToken, nil, 404},
			{"GET", "/admin/items/" + s + "/match", g.adminToken, nil, 404},
			{"PUT", "/admin/items/" + s + "/match", g.adminToken, map[string]any{"provider": "none"}, 404},
			{"DELETE", "/admin/items/" + s + "/match", g.adminToken, nil, 404},
			{"GET", "/admin/items/" + s + "/unlisted", g.adminToken, nil, 404},
			{"PUT", "/admin/items/" + s + "/unlisted", g.adminToken, map[string]any{"left": true}, 404},
		} {
			if rec := g.call(t, c.method, "/api/v1"+c.target, c.token, local, c.body, nil); rec.Code != c.status {
				t.Errorf("%s %s for a gone item: %d %s, want %d", c.method, c.target, rec.Code, rec.Body.String(), c.status)
			}
		}
	}
	// Marking many skips them, and Undo does not write them.
	var ids []int64
	for id := range gone {
		ids = append(ids, id)
	}
	if rec := g.call(t, "PUT", "/api/v1/items/played", g.token, local, map[string]any{"ids": ids, "played": false}, nil); rec.Code != 204 {
		t.Errorf("unmark gone items: %d %s", rec.Code, rec.Body.String())
	}
	if st, err := g.db.StatesOf(ctx, g.user.ID, []int64{g.ids["Zebra One"]}, db.AllAccess()); err != nil || !st[g.ids["Zebra One"]].Played {
		t.Errorf("a gone film's played mark after it was unmarked with others: %+v (%v)", st, err)
	}

	// Counts leave them out.
	var libs struct {
		Libraries []struct {
			ID       int64 `json:"id"`
			Unplayed int   `json:"unplayed"`
		} `json:"libraries"`
	}
	g.call(t, "GET", "/api/v1/libraries", g.token, "", nil, &libs)
	for _, l := range libs.Libraries {
		// Films: Stays. Shows: Stays Show, with an episode not played.
		// Clips: Keeps clip.
		if l.Unplayed != 1 {
			t.Errorf("library %d: %d unplayed, want 1", l.ID, l.Unplayed)
		}
	}
	var page itemsPage
	g.call(t, "GET", "/api/v1/items?library="+film, g.token, "", nil, &page)
	if page.Total == nil || *page.Total != 2 {
		t.Errorf("the films library's total: %v, want 2", page.Total)
	}
	var coll cardBody
	g.call(t, "GET", "/api/v1/items/"+idStr(g.ids["Keeps Collection"]), g.token, "", nil, &coll)
	if coll.Counts == nil || coll.Counts.Films == nil || *coll.Counts.Films != 2 {
		t.Errorf("the collection's count: %+v, want its two films that are there", coll.Counts)
	}
	var series cardBody
	g.call(t, "GET", "/api/v1/items/"+stays, g.token, "", nil, &series)
	if c := series.Counts; c == nil || c.Episodes == nil || *c.Episodes != 2 || c.Unplayed == nil || *c.Unplayed != 1 ||
		c.Seasons == nil || *c.Seasons != 1 {
		t.Errorf("the series' counts: %+v, want two episodes, one of them not played, in one season", series.Counts)
	}
	var adminLibs struct {
		Libraries []libraryStateBody `json:"libraries"`
	}
	g.call(t, "GET", "/api/v1/admin/libraries", g.adminToken, local, nil, &adminLibs)
	for _, l := range adminLibs.Libraries {
		if want := map[int64]int{g.films.ID: 2, g.shows.ID: 1, g.videos.ID: 1}[l.ID]; l.Items != want {
			t.Errorf("admin: library %d holds %d items, want %d", l.ID, l.Items, want)
		}
		if l.Held != nil {
			t.Errorf("admin: library %d has a held build: %+v", l.ID, l.Held)
		}
	}
	if body := g.get(t, "/people/"+idStr(g.person), g.token, 200); !strings.Contains(body, `"titles":1`) {
		t.Errorf("a person of one film that is there and one that is gone: %s", body)
	}
	if body := g.get(t, "/people/"+idStr(g.lonePerson), g.token, 200); !strings.Contains(body, `"titles":0`) {
		t.Errorf("a person of a gone film only: %s", body)
	}
}

// TestGoneItemsInChanges: an item that goes is in deleted, with nothing
// else of it, and a client drops what the user had on it. When it comes
// back it is in items again, with every row the user had on it, and a
// client that had not read that it went never sees it leave. A copy kept
// up to date equals a fresh one at each point (docs/04-api.md, section 5).
func TestGoneItemsInChanges(t *testing.T) {
	g := newGoneLibraries(t)
	ctx := context.Background()
	follows, sleeps := newCopy(), newCopy()
	g.sync(t, g.token, 500, follows)
	g.sync(t, g.token, 500, sleeps)
	before := newCopy()
	g.sync(t, g.token, 500, before)

	g.loseAll(t)
	g.sync(t, g.token, 500, follows)
	fresh := newCopy()
	g.sync(t, g.token, 500, fresh)
	if d := follows.diff(fresh); d != "" {
		t.Fatalf("with the items gone, the copy kept up to date differs from a fresh one: %s", d)
	}
	for _, title := range goneTitles {
		id := g.ids[title]
		if _, ok := fresh.items[id]; ok {
			t.Errorf("%s is gone, and in a fresh copy", title)
		}
		if _, ok := fresh.state[id]; ok {
			t.Errorf("the watch state of %s is in a fresh copy", title)
		}
		if _, ok := fresh.list[id]; ok {
			t.Errorf("the listing of %s is in a fresh copy", title)
		}
		if _, ok := fresh.prefs[id]; ok {
			t.Errorf("the track choice of %s is in a fresh copy", title)
		}
	}
	var page changesPage
	g.call(t, "GET", "/api/v1/changes?since="+idStr(before.latest)+"&epoch="+testEpoch, g.token, "", nil, &page)
	deleted := map[int64]bool{}
	for _, id := range page.Deleted {
		deleted[id] = true
	}
	for _, title := range goneTitles {
		if !deleted[g.ids[title]] {
			t.Errorf("%s is gone, and not in deleted: %v", title, page.Deleted)
		}
	}
	if len(page.Deleted) != len(goneTitles) {
		t.Errorf("deleted: %v, want the %d items that went", page.Deleted, len(goneTitles))
	}

	g.bringBack(t)
	for _, c := range []*localCopy{follows, sleeps} {
		g.sync(t, g.token, 500, c)
	}
	fresh = newCopy()
	g.sync(t, g.token, 500, fresh)
	if d := follows.diff(fresh); d != "" {
		t.Fatalf("with the items back, the copy that read they went differs from a fresh one: %s", d)
	}
	if d := sleeps.diff(fresh); d != "" {
		t.Fatalf("with the items back, the copy that never read they went differs from a fresh one: %s", d)
	}
	// Everything is back as it was: the same ids, and the same rows of
	// Ada's on them, whatever their sequence values are now. A state's
	// file is not: the files' rows were deleted after their 30 days, and
	// the files that came back are new ones, so no state names a file.
	if len(fresh.items) != len(before.items) || len(fresh.state) != len(before.state) || len(fresh.list) != len(before.list) ||
		len(fresh.prefs) != len(before.prefs) {
		t.Errorf("back: %d items, %d states, %d listings, %d choices; before: %d, %d, %d, %d", len(fresh.items), len(fresh.state),
			len(fresh.list), len(fresh.prefs), len(before.items), len(before.state), len(before.list), len(before.prefs))
	}
	seq := regexp.MustCompile(`"seq":\d+`)
	file := regexp.MustCompile(`"file_id":(\d+|null)`)
	for id, was := range before.state {
		now := fresh.state[id]
		if file.ReplaceAllString(seq.ReplaceAllString(string(now), ""), "") != file.ReplaceAllString(seq.ReplaceAllString(string(was), ""), "") {
			t.Errorf("the watch state of item %d: %s, was %s", id, now, was)
		}
		if !strings.Contains(string(now), `"file_id":null`) {
			t.Errorf("the watch state of item %d names a file that was deleted: %s", id, now)
		}
	}
	for id, was := range before.list {
		if now := fresh.list[id]; seq.ReplaceAllString(string(now), "") != seq.ReplaceAllString(string(was), "") {
			t.Errorf("the listing of item %d: %s, was %s", id, now, was)
		}
	}
	for id, was := range before.prefs {
		if now := fresh.prefs[id]; seq.ReplaceAllString(string(now), "") != seq.ReplaceAllString(string(was), "") {
			t.Errorf("the track choice of series %d: %s, was %s", id, now, was)
		}
	}
	for _, title := range goneTitles {
		if _, ok := fresh.items[g.ids[title]]; !ok {
			t.Errorf("%s is not back with its id %d", title, g.ids[title])
		}
	}
	// The copy that slept was never told that they went.
	g.call(t, "GET", "/api/v1/changes?since="+idStr(before.latest)+"&epoch="+testEpoch, g.token, "", nil, &page)
	if len(page.Deleted) != 0 {
		t.Errorf("deleted after the items came back: %v", page.Deleted)
	}

	// The sweep removes for good what has been gone for 30 days, and says
	// nothing new: the items' markers were written when they went.
	g.loseAll(t)
	g.sync(t, g.token, 500, follows)
	latest := follows.latest
	n, err := g.db.SweepGone(ctx, g.now().UnixMilli()+1)
	if err != nil || n != len(goneTitles) {
		t.Fatalf("the sweep removed %d (%v), want %d", n, err, len(goneTitles))
	}
	g.sync(t, g.token, 500, follows)
	fresh = newCopy()
	g.sync(t, g.token, 500, fresh)
	if d := follows.diff(fresh); d != "" || follows.latest != latest {
		t.Errorf("after the sweep: %s; the sequence went from %d to %d", d, latest, follows.latest)
	}
}

// TestAHeldBuildIsShownAndLetThrough: a build that would make many items
// go at once is in GET /admin/libraries with what it would do, in paths
// on the server, and POST /admin/scan lets it through with the number the
// admin read, which stands for the record as it is: another number, or a
// library with nothing held, lets nothing through (docs/04-api.md,
// section 8.2).
func TestAHeldBuildIsShownAndLetThrough(t *testing.T) {
	ts := newTestServer(t)
	scans := &scansAsked{}
	ts.scans = scans
	b := &browse{testServer: ts}
	ctx := context.Background()
	local := "127.0.0.1:40000"
	lib, err := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{"/held"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	var seen []db.SeenFile
	for i := 1; i <= 12; i++ {
		seen = append(seen, db.SeenFile{RelPath: fmt.Sprintf("films/Film %02d (%d)/Film %02d (%d).mkv", i, 1980+i, i, 1980+i),
			Kind: "video", Size: int64(1000 + i), MtimeNS: 1})
	}
	b.applyAndBuild(t, lib, db.ScanChanges{New: seen}, 0)
	// A file put into the category itself: it would become one film.
	b.advance(time.Second)
	b.applyAndBuild(t, lib, db.ScanChanges{New: []db.SeenFile{{RelPath: "films/Stray.mkv", Kind: "video", Size: 1, MtimeNS: 1}}}, 0)

	var libs struct {
		Libraries []libraryStateBody `json:"libraries"`
	}
	ts.call(t, "GET", "/api/v1/admin/libraries", ts.adminToken, local, nil, &libs)
	if len(libs.Libraries) != 1 || libs.Libraries[0].Held == nil {
		t.Fatalf("the library has no held build: %+v", libs.Libraries)
	}
	l := libs.Libraries[0]
	h := l.Held
	if l.Items != 12 {
		t.Errorf("the library holds %d items while its build is held, want its 12 films", l.Items)
	}
	// Eleven would go: the twelfth, whose file is the first, would be the
	// category's one film, with its id.
	if h.Removes != 11 || h.Since != b.now().UnixMilli() {
		t.Errorf("the held build: %d items since %d, want 11 since %d", h.Removes, h.Since, b.now().UnixMilli())
	}
	if len(h.Folders) != 1 || h.Folders[0] != (heldFolderBody{RootID: lib.Roots[0].ID, Path: "/held/films", Removes: 11}) {
		t.Errorf("the held folders: %+v, want the category on the server", h.Folders)
	}
	if len(h.Examples) == 0 || len(h.Examples) > 12 {
		t.Fatalf("the held build shows %d examples", len(h.Examples))
	}
	if x := h.Examples[0]; x.Type != "movie" || x.Title != "Film 02" || x.Path != "/held/films/Film 02 (1982)" || x.Removes != 1 ||
		x.Into == nil || *x.Into != "/held/films" {
		t.Errorf("the first example: %+v, want the second film, going into the category", x)
	}

	// The confirmation is the number, and belongs to one library. It is
	// the number of what is held now: one that the record does not say,
	// as after the record changed, is refused, and so is any number for
	// a library with nothing held.
	calm, err := ts.db.CreateLibrary(ctx, "More films", "movies", "default", []string{"/calm"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		body map[string]any
		code int
	}{
		"no library":      {map[string]any{"allow_removes": 11}, 400},
		"zero":            {map[string]any{"library_id": lib.ID, "allow_removes": 0}, 400},
		"below zero":      {map[string]any{"library_id": lib.ID, "allow_removes": -3}, 400},
		"not a number":    {map[string]any{"library_id": lib.ID, "allow_removes": "all"}, 400},
		"true":            {map[string]any{"library_id": lib.ID, "allow_removes": true}, 400},
		"another library": {map[string]any{"library_id": lib.ID + 9, "allow_removes": 11}, 404},
		"one fewer":       {map[string]any{"library_id": lib.ID, "allow_removes": 10}, 409},
		"more":            {map[string]any{"library_id": lib.ID, "allow_removes": 5000}, 409},
		"nothing held":    {map[string]any{"library_id": calm.ID, "allow_removes": 11}, 409},
	} {
		var fail struct {
			Error struct{ Code string } `json:"error"`
		}
		rec := ts.call(t, "POST", "/api/v1/admin/scan", ts.adminToken, local, c.body, &fail)
		if rec.Code != c.code || (c.code == 409 && fail.Error.Code != "conflict") {
			t.Errorf("allow_removes, %s: %d %s, want %d", name, rec.Code, rec.Body.String(), c.code)
		}
	}
	if len(scans.applied) != 0 || len(scans.got()) != 0 {
		t.Fatalf("a refused request asked for a scan: %v %v", scans.applied, scans.got())
	}
	ts.addUser(t, "ada", "correct horse", true)
	ts.addUser(t, "bo", "correct horse", false)
	var bo loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("bo", "correct horse", "d"), &bo)
	if rec := ts.call(t, "POST", "/api/v1/admin/scan", bo.Token, local, map[string]any{"library_id": lib.ID, "allow_removes": 11}, nil); rec.Code != 403 {
		t.Errorf("a user who is no admin lets a build through: %d", rec.Code)
	}
	if rec := ts.call(t, "POST", "/api/v1/admin/scan", ts.adminToken, local, map[string]any{"library_id": lib.ID, "allow_removes": 11}, nil); rec.Code != 202 {
		t.Fatalf("let it through: %d %s", rec.Code, rec.Body.String())
	}
	// What the scan is given is the record, folder by folder, and not the
	// bare number.
	want := db.Allowed{{Root: lib.Roots[0].ID, Top: "films", Removes: 11}}
	if len(scans.applied) != 1 || scans.applied[0].library != lib.ID || !slices.Equal(scans.applied[0].allow, want) || len(scans.got()) != 0 {
		t.Errorf("the scan asked for: %+v, and plain ones %v; want one for the library that lets 11 go below films", scans.applied, scans.got())
	}
}

// TestWhyAStrayTitleIsOnReview: the review list says of a title whose
// folder fits no rule that it is one, as the reason when the matcher gave
// none, and beside the matcher's reason otherwise.
func TestWhyAStrayTitleIsOnReview(t *testing.T) {
	for _, c := range []struct {
		it   db.ReviewItem
		want string
	}{
		{db.ReviewItem{Type: "movie", Stray: true}, `{"reason":"stray","stray":true}`},
		{db.ReviewItem{Type: "movie", Stray: true, Note: `{"title":"unsorted","year":0,"at":5}`}, `{"reason":"stray","stray":true}`},
		{db.ReviewItem{Type: "series", Stray: true, Note: `{"reason":"no_results","candidates":0,"title":"unsorted","at":5}`},
			`{"candidates":0,"reason":"no_results","stray":true}`},
		{db.ReviewItem{Type: "movie"}, `{"reason":"not_searched"}`},
		{db.ReviewItem{Type: "movie", Note: `{"reason":"too_close","candidates":2,"title":"x"}`}, `{"candidates":2,"reason":"too_close"}`},
		{db.ReviewItem{Type: "episode"}, `{"reason":"unnumbered"}`},
	} {
		if got := string(why(c.it)); got != c.want {
			t.Errorf("why(%+v) = %s, want %s", c.it, got, c.want)
		}
	}
}
