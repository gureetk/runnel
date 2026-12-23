// SPDX-License-Identifier: GPL-3.0-or-later

package api

// A copy that a client keeps up to date from /changes must equal a copy made
// from zero (docs/01-roadmap.md, section 4, exit criterion 4). A card shows
// more than its own row: whether it is available, its series' title, how
// many versions it has, and the counts of what it holds. These tests change
// what a card shows by something other than a change to the card's own
// row, and compare the copies.

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
)

// syncFixture is a server with a films library, a shows library and another films
// library, from rows alone: every file is probed with one video stream.
type syncFixture struct {
	*browse
	films, shows, more model.Library
	unprobed           map[string]bool // "root id/rel path" of files not probed yet
}

var keptFilms = []string{
	"Twin Film (2020)/Twin Film (2020).mkv",
	"Twin Film (2020)/Twin Film (2020) - 720p.mkv",
	"Twin Film (2020)/Twin Film (2020) - 480p.mkv",
	"Paper Comets (2019)/Paper Comets (2019).mkv",
	"The Salt Road (2005)/The Salt Road (2005).mkv",
}

var keptShows = []string{
	"Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E01.mkv",
	"Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E02.mkv",
	"Harbor Lantern (2021)/Season 02/Harbor Lantern - S02E01.mkv",
	"Night Desk (2015)/Season 01/Night Desk - S01E01.mkv",
}

func newSyncFixture(t *testing.T) *syncFixture {
	t.Helper()
	ts := newTestServer(t)
	k := &syncFixture{browse: &browse{testServer: ts}, unprobed: map[string]bool{}}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	k.token = a.Token
	ctx := context.Background()
	for _, l := range []struct {
		lib   *model.Library
		name  string
		kind  string
		roots []string
		files []string
	}{
		{&k.films, "Films", "movies", []string{"/kept/films"}, keptFilms},
		{&k.shows, "Shows", "shows", []string{"/kept/shows"}, keptShows},
		{&k.more, "More films", "movies", []string{"/kept/more"}, []string{"Extra Film (2001)/Extra Film (2001).mkv"}},
	} {
		lib, err := ts.db.CreateLibrary(ctx, l.name, l.kind, "default", l.roots, 1)
		if err != nil {
			t.Fatal(err)
		}
		*l.lib = lib
		k.add(t, lib, l.files...)
		k.probe(t, lib)
	}
	return k
}

// add scans files in as new, and builds the library.
func (k *syncFixture) add(t *testing.T, lib model.Library, rels ...string) {
	t.Helper()
	var seen []db.SeenFile
	for _, rel := range rels {
		seen = append(seen, db.SeenFile{RelPath: rel, Kind: "video", Size: int64(1000 + len(k.unprobed)), MtimeNS: 1})
		k.unprobed[fmt.Sprint(lib.Roots[0].ID, "/", rel)] = true
	}
	k.applyAndBuild(t, lib, db.ScanChanges{New: seen}, 0)
}

// probe stores a probe for every file of the library that has none.
func (k *syncFixture) probe(t *testing.T, lib model.Library) {
	t.Helper()
	known, err := k.db.KnownFiles(context.Background(), lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for rel, f := range known {
		key := fmt.Sprint(lib.Roots[0].ID, "/", rel)
		if !k.unprobed[key] {
			continue
		}
		p := model.Probe{Container: "matroska", DurationMS: 60_000, Streams: []model.Stream{{Kind: "video", Codec: "h264", Profile: "High", BitDepth: 8}}}
		if _, err := k.db.SaveProbe(context.Background(), db.ProbeTarget{FileID: f.ID, Size: f.Size, MtimeNS: f.MtimeNS}, p, "", 1, 1); err != nil {
			t.Fatal(err)
		}
		delete(k.unprobed, key)
	}
}

// ids are the ids of the files of the library whose paths hold text.
func (k *syncFixture) ids(t *testing.T, lib model.Library, text string) []int64 {
	t.Helper()
	known, err := k.db.KnownFiles(context.Background(), lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for rel, f := range known {
		if strings.Contains(rel, text) {
			ids = append(ids, f.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// seriesOf finds a series of the shows library by its title.
func (k *syncFixture) seriesOf(t *testing.T, title string) cardBody {
	t.Helper()
	var page itemsPage
	k.call(t, "GET", "/api/v1/items?library="+idStr(k.shows.ID), k.token, "", nil, &page)
	for _, c := range page.Items {
		if c.Title == title {
			return c
		}
	}
	t.Fatalf("no series %q", title)
	return cardBody{}
}

// filmOf finds a film of the library by its title.
func (k *syncFixture) filmOf(t *testing.T, lib model.Library, title string) cardBody {
	t.Helper()
	c, ok := k.findFilm(t, lib, title)
	if !ok {
		t.Fatalf("no film %q", title)
	}
	return c
}

// findFilm is filmOf for a film that may not be there.
func (k *syncFixture) findFilm(t *testing.T, lib model.Library, title string) (cardBody, bool) {
	t.Helper()
	var page itemsPage
	k.call(t, "GET", "/api/v1/items?library="+idStr(lib.ID), k.token, "", nil, &page)
	for _, c := range page.Items {
		if c.Title == title {
			return c, true
		}
	}
	return cardBody{}, false
}

// same brings the kept copy up to date, makes another from zero, and fails
// when they differ.
func (k *syncFixture) same(t *testing.T, what string, kc *localCopy, limit int) {
	t.Helper()
	k.sync(t, k.token, limit, kc)
	fresh := newCopy()
	k.sync(t, k.token, 2000, fresh)
	if d := kc.diff(fresh); d != "" {
		t.Fatalf("%s: the copy kept up to date differs from one made from zero: %s", what, d)
	}
}

// Whether a season and a series are available follows the files of their
// episodes, and so does a collection's.
func TestACopyFollowsFilesThatGoMissingAndComeBack(t *testing.T) {
	k := newSyncFixture(t)
	kc := newCopy()
	k.same(t, "first", kc, 2000)

	ids := k.ids(t, k.shows, "Harbor Lantern")
	k.applyAndBuild(t, k.shows, db.ScanChanges{Missing: ids}, 0)
	k.same(t, "every file of a series missing", kc, 2000)
	if c := kc.items[k.seriesOf(t, "Harbor Lantern").ID]; !strings.Contains(string(c), `"available":false`) {
		t.Fatalf("the series is still available in the copy: %s", c)
	}

	back := make([]db.SeenFile, len(ids))
	for i, id := range ids {
		back[i] = db.SeenFile{ID: id}
	}
	k.applyAndBuild(t, k.shows, db.ScanChanges{Back: back}, 0)
	k.same(t, "the files back", kc, 2000)
}

// A series' title is on each of its seasons and episodes.
func TestACopyFollowsASeriesWhoseTitleChanges(t *testing.T) {
	k := newSyncFixture(t)
	kc := newCopy()
	k.same(t, "first", kc, 2000)

	series := k.seriesOf(t, "Harbor Lantern")
	if err := k.db.ApplyMetadata(context.Background(), series.ID,
		db.Metadata{Title: "Lantern of the Harbor", SortTitle: "lantern of the harbor"}, k.now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	k.same(t, "a provider's title", kc, 2000)
	n := 0
	for _, raw := range kc.items {
		if strings.Contains(string(raw), "Lantern of the Harbor") {
			n++
		}
	}
	if n != 6 {
		t.Fatalf("the series' title is on %d cards of the copy, want its series, 2 seasons and 3 episodes", n)
	}

	// A folder renamed: the series is another title in the build.
	k.applyAndBuild(t, k.shows, db.ScanChanges{Missing: k.ids(t, k.shows, "Night Desk")}, 0)
	k.applyAndBuild(t, k.shows, db.ScanChanges{New: []db.SeenFile{{RelPath: "Night Desk Again (2015)/Season 01/Night Desk Again - S01E01.mkv",
		Kind: "video", Size: 77, MtimeNS: 1}}}, 0)
	k.same(t, "a series' folder renamed", kc, 2000)
}

// A version that stays missing for 30 days is deleted, and the film has one
// version fewer.
func TestACopyFollowsAVersionThatIsPurged(t *testing.T) {
	k := newSyncFixture(t)
	kc := newCopy()
	k.same(t, "first", kc, 2000)
	twin := k.filmOf(t, k.films, "Twin Film")
	if twin.Play == nil || twin.Play.Versions != 3 {
		t.Fatalf("the film's versions: %+v", twin.Play)
	}

	k.applyAndBuild(t, k.films, db.ScanChanges{Missing: k.ids(t, k.films, "480p")}, 0)
	k.same(t, "a version missing", kc, 2000)
	k.advance(time.Hour)
	k.applyAndBuild(t, k.films, db.ScanChanges{}, k.now().UnixMilli())
	k.same(t, "the version purged", kc, 2000)
	if got := k.filmOf(t, k.films, "Twin Film"); got.Play == nil || got.Play.Versions != 2 {
		t.Fatalf("after the purge: %+v", got.Play)
	}
}

// A film that moves to another library keeps what people hung on it, for a
// copy that reads the removal of its old library before the move.
func TestACopyKeepsWhatHangsOnAFilmThatMovesWhileItsLibraryIsRemoved(t *testing.T) {
	k := newSyncFixture(t)
	ctx := context.Background()
	film := k.filmOf(t, k.films, "Paper Comets")
	k.call(t, "PUT", "/api/v1/items/"+idStr(film.ID)+"/played", k.token, "", nil, nil)
	k.call(t, "PUT", "/api/v1/items/"+idStr(film.ID)+"/list", k.token, "", nil, nil)
	kc := newCopy()
	k.same(t, "first", kc, 2000)
	if len(kc.state) == 0 || len(kc.list) == 0 {
		t.Fatalf("the copy holds %d states and %d listings", len(kc.state), len(kc.list))
	}

	// Another film changes in a page of its own, then the film moves, and
	// the library it left is removed.
	k.applyAndBuild(t, k.more, db.ScanChanges{New: []db.SeenFile{{RelPath: "Another Film (2002)/Another Film (2002).mkv",
		Kind: "video", Size: 5, MtimeNS: 1}}}, 0)
	known, err := k.db.KnownFiles(ctx, k.films.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	f := known["Paper Comets (2019)/Paper Comets (2019).mkv"]
	now := k.now().UnixMilli()
	moved := db.SeenFile{ID: f.ID, RelPath: "Paper Comets (2019)/Paper Comets (2019).mkv", Kind: "video", Size: f.Size, MtimeNS: f.MtimeNS}
	if err := k.db.ApplyScan(ctx, k.more.Roots[0].ID, db.ScanChanges{Moved: []db.SeenFile{moved}}, now, 0); err != nil {
		t.Fatal(err)
	}
	k.build(t, k.more)
	k.build(t, k.films)
	if _, err := k.db.DeleteLibrary(ctx, k.films.ID); err != nil {
		t.Fatal(err)
	}
	// One value at a time: the page that removes the library is not the one
	// that moves the film.
	k.same(t, "the film moved, its old library removed", kc, 1)
	if len(kc.state) == 0 || len(kc.list) == 0 {
		t.Fatalf("the copy lost the film's state or its place on the list")
	}
}

func (k *syncFixture) build(t *testing.T, lib model.Library) {
	t.Helper()
	k.applyAndBuild(t, lib, db.ScanChanges{}, 0)
}

// A collection counts the films of a library; removing a folder of the
// library takes some of them.
func TestACopyFollowsACollectionWhoseFilmsLoseTheirFolder(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	lib, err := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{"/kept/a", "/kept/b"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	k := &syncFixture{browse: &browse{testServer: ts}, films: lib, unprobed: map[string]bool{}}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	k.token = a.Token
	now := ts.now().UnixMilli()
	for i, name := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
		root := lib.Roots[i/2].ID
		seen := []db.SeenFile{{RelPath: name + " (2000)/" + name + " (2000).mkv", Kind: "video", Size: int64(10 + i), MtimeNS: 1}}
		if err := ts.db.ApplyScan(ctx, root, db.ScanChanges{New: seen}, now, 0); err != nil {
			t.Fatal(err)
		}
	}
	k.build(t, lib)
	var page itemsPage
	k.call(t, "GET", "/api/v1/items?library="+idStr(lib.ID), k.token, "", nil, &page)
	for _, c := range page.Items {
		if err := ts.db.ApplyMetadata(ctx, c.ID, db.Metadata{Title: c.Title, SortTitle: strings.ToLower(c.Title),
			IDs: map[string]string{"tmdb_collection": "900"}}, 1); err != nil {
			t.Fatal(err)
		}
	}
	if made, err := ts.db.SyncCollections(ctx, lib.ID, nil, map[string]string{"900": "The Collection"}, strings.ToLower, 1); err != nil || len(made) != 1 {
		t.Fatalf("collections made: %v %v", made, err)
	}
	kc := newCopy()
	k.same(t, "first", kc, 2000)

	// The second folder holds two of the four films.
	if _, err := ts.db.ChangeLibrary(ctx, lib.ID, db.LibraryChange{RemoveRoots: []int64{lib.Roots[1].ID}}, now); err != nil {
		t.Fatal(err)
	}
	k.same(t, "a folder removed", kc, 2000)
	var counted bool
	for _, raw := range kc.items {
		counted = counted || strings.Contains(string(raw), `"counts":{"films":2}`)
	}
	if !counted {
		t.Fatalf("no collection of two films in the copy: %v", kc.items)
	}
}

// TestACopyKeptUpToDateEqualsOneMadeFromZero changes a small library at
// random, and after every change brings a copy up to date, as a client
// does, in pages of every size, and compares it with a copy made from zero.
func TestACopyKeptUpToDateEqualsOneMadeFromZero(t *testing.T) {
	steps := 40
	if testing.Short() {
		steps = 10
	}
	for seed := int64(1); seed <= 4; seed++ {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			k := newSyncFixture(t)
			ctx := context.Background()
			kc := newCopy()
			k.same(t, "first", kc, 2000)
			var trail []string
			libs := []model.Library{k.films, k.shows, k.more}
			titles := 0
			for step := 1; step <= steps; step++ {
				lib := libs[rng.Intn(len(libs))]
				known, err := k.db.KnownFiles(ctx, lib.Roots[0].ID)
				if err != nil {
					t.Fatal(err)
				}
				var there, away []db.KnownFile
				for _, f := range known {
					if f.MissingSince == 0 {
						there = append(there, f)
					} else {
						away = append(away, f)
					}
				}
				slices.SortFunc(there, func(a, b db.KnownFile) int { return int(a.ID - b.ID) })
				slices.SortFunc(away, func(a, b db.KnownFile) int { return int(a.ID - b.ID) })
				var what string
				switch op := rng.Intn(9); {
				case op <= 1 && len(there) > 0:
					f := there[rng.Intn(len(there))]
					what = "missing " + f.RelPath
					k.applyAndBuild(t, lib, db.ScanChanges{Missing: []int64{f.ID}}, 0)
				case op == 2 && len(away) > 0:
					f := away[rng.Intn(len(away))]
					what = "back " + f.RelPath
					k.applyAndBuild(t, lib, db.ScanChanges{Back: []db.SeenFile{{ID: f.ID}}}, 0)
				case op == 3:
					what = "purge"
					k.advance(time.Hour)
					k.applyAndBuild(t, lib, db.ScanChanges{}, k.now().UnixMilli())
				case op == 4:
					series, ok := k.firstSeries(t)
					if !ok {
						continue
					}
					titles++
					what = fmt.Sprint("retitle ", series.ID)
					title := fmt.Sprint("Renamed ", titles)
					if err := k.db.ApplyMetadata(ctx, series.ID, db.Metadata{Title: title, SortTitle: strings.ToLower(title)}, k.now().UnixMilli()); err != nil {
						t.Fatal(err)
					}
				case op == 5:
					what = fmt.Sprint("new in ", lib.Name)
					rel := fmt.Sprintf("New %d (2010)/New %d (2010).mkv", step, step)
					if lib.ID == k.shows.ID {
						rel = fmt.Sprintf("Night Desk (2015)/Season 02/Night Desk - S02E%02d.mkv", step)
					}
					k.add(t, lib, rel)
					if rng.Intn(2) == 0 {
						k.probe(t, lib)
					}
				case op == 6:
					k.probe(t, lib)
					what = "probe"
				case op == 7:
					film, ok := k.findFilm(t, k.films, "Paper Comets")
					if !ok {
						continue
					}
					files := k.detail(t, k.token, film.ID).Files
					if files == nil || len(*files) == 0 {
						continue
					}
					state := []string{"playing", "paused", "stopped"}[rng.Intn(3)]
					what = "progress " + state
					report := map[string]any{"session": fmt.Sprint("s", step), "seq": 1, "item_id": film.ID, "file_id": (*files)[0].ID,
						"state": state, "mode": "direct", "position_ms": 1000 * (1 + rng.Intn(60))}
					if code := k.call(t, "POST", "/api/v1/progress", k.token, "", report, nil).Code; code != 204 {
						t.Fatalf("progress: %d", code)
					}
				default:
					film, ok := k.findFilm(t, k.films, "Paper Comets")
					if !ok {
						continue
					}
					what = "played"
					method := []string{"PUT", "DELETE"}[rng.Intn(2)]
					k.call(t, method, "/api/v1/items/"+idStr(film.ID)+"/played", k.token, "", nil, nil)
					k.call(t, "PUT", "/api/v1/items/"+idStr(film.ID)+"/list", k.token, "", nil, nil)
				}
				trail = append(trail, what)
				k.same(t, fmt.Sprint("step ", step, ", after: ", strings.Join(trail[max(0, len(trail)-4):], "; ")), kc, []int{1, 3, 50, 2000}[rng.Intn(4)])
			}
		})
	}
}

// firstSeries is the first series of the shows library, as it lists them.
func (k *syncFixture) firstSeries(t *testing.T) (cardBody, bool) {
	t.Helper()
	var page itemsPage
	k.call(t, "GET", "/api/v1/items?library="+idStr(k.shows.ID), k.token, "", nil, &page)
	if len(page.Items) == 0 {
		return cardBody{}, false
	}
	return page.Items[0], true
}

// TestAStateCanComeOnAPageBeforeItsItem pins what the document says of
// the order of a user's rows (docs/04-api.md, section 5): they come by their
// own sequence value, so a state saved before its item last changed is on an
// earlier page than the item, from 0 with a small limit. A client that keeps
// a foreign key from a state to its item must hold the row until the item
// arrives.
func TestAStateCanComeOnAPageBeforeItsItem(t *testing.T) {
	k := newSyncFixture(t)
	ctx := context.Background()
	film := k.filmOf(t, k.films, "Paper Comets")
	if rec := k.call(t, "PUT", "/api/v1/items/"+idStr(film.ID)+"/played", k.token, "", nil, nil); rec.Code != 204 {
		t.Fatalf("played: %d", rec.Code)
	}
	// Something later changes the film's card: a provider's answer.
	if err := k.db.ApplyMetadata(ctx, film.ID, db.Metadata{Title: "Paper Comets", SortTitle: "paper comets", Overview: "new overview"}, k.now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	early := 0
	copyOf := newCopy()
	for {
		var p changesPage
		target := "/api/v1/changes?since=" + idStr(copyOf.latest) + "&limit=1"
		if copyOf.latest > 0 {
			target += "&epoch=" + copyOf.epoch
		}
		k.call(t, "GET", target, k.token, "", nil, &p)
		for _, raw := range p.Items {
			seen[decodeRow(t, raw).ID] = true
		}
		for _, raw := range p.State {
			if !seen[decodeRow(t, raw).ItemID] {
				early++
			}
		}
		copyOf.latest, copyOf.epoch = p.Upto, p.Epoch
		if p.Upto == p.Latest {
			break
		}
	}
	if early == 0 {
		t.Fatal("no state came before its item: the document's sentence on the order of the rows (5) is no longer true")
	}
}
