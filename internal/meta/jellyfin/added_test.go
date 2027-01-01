// SPDX-License-Identifier: GPL-3.0-or-later

package jellyfin

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/meta/jellyfin/standin"
	"github.com/gureetk/runnel/internal/model"
)

// dated gives an item of the stand-in the day it was added there.
func (e *importEnv) dated(id, date string) {
	e.t.Helper()
	for i := range e.jf.Items {
		if e.jf.Items[i].ID == id {
			e.jf.Items[i].DateCreated = date
			return
		}
	}
	e.t.Fatalf("no item %s", id)
}

// favorite marks an item of the stand-in as a user's favourite.
func (e *importEnv) favorite(id, user string) {
	e.t.Helper()
	for i := range e.jf.Items {
		it := &e.jf.Items[i]
		if it.ID != id {
			continue
		}
		if it.UserData == nil {
			it.UserData = map[string]standin.UserData{}
		}
		d := it.UserData[user]
		d.IsFavorite = true
		it.UserData[user] = d
		return
	}
	e.t.Fatalf("no item %s", id)
}

// added is when each item of the three libraries was added, by id.
func (e *importEnv) added() map[int64]int64 {
	e.t.Helper()
	out := map[int64]int64{}
	for _, lib := range []model.Library{e.films, e.shows, e.home} {
		items, err := e.db.LibraryItems(context.Background(), lib.ID)
		if err != nil {
			e.t.Fatal(err)
		}
		for _, it := range items {
			out[it.ID] = it.AddedAt
		}
	}
	return out
}

// rebuilt builds every library again, which must change nothing.
func (e *importEnv) rebuilt() {
	e.t.Helper()
	ctx := context.Background()
	before, _ := e.db.Seq(ctx)
	for _, lib := range []model.Library{e.films, e.shows, e.home} {
		if _, err := library.Build(ctx, e.db, lib.ID, 3); err != nil {
			e.t.Fatal(err)
		}
	}
	if after, _ := e.db.Seq(ctx); after != before {
		e.t.Fatalf("the build after the import moved the sequence from %d to %d", before, after)
	}
}

func at(date string) int64 {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		panic(err)
	}
	return t.UnixMilli()
}

// TestImportBringsTheDayAdded: the items that join are as old here as in
// Jellyfin, and stay so when the library is built again; a season and a
// series are as new as their newest episode; a day that Jellyfin has not
// got, or that is yet to come, changes nothing. A dry run counts what the
// import writes, and a second import writes nothing.
func TestImportBringsTheDayAdded(t *testing.T) {
	e := newImportEnv(t,
		standin.Item{ID: "v1", Type: "Video", Path: "/media/home/2019/Lake Day.mp4", DateCreated: "2019-08-01T00:00:00.0000000Z"},
		standin.Item{ID: "v2", Type: "Video", Path: "/media/home/First Steps.mov", DateCreated: "0001-01-01T00:00:00.0000000Z"})
	ctx := context.Background()
	e.dated("a1", "2020-03-01T00:00:00.0000000Z")
	e.dated("a2", "2199-01-01T00:00:00.0000000Z")
	e.dated("s1", "2001-01-01T00:00:00.0000000Z")
	e.dated("e1", "2021-05-01T00:00:00.0000000Z")
	e.dated("e2", "2022-06-01T00:00:00.0000000Z")
	// A second version of Low Water, which Jellyfin does not list: older
	// here than the day Jellyfin gives the film.
	if err := e.db.ApplyScan(ctx, e.films.Roots[0].ID, db.ScanChanges{New: []db.SeenFile{
		{RelPath: "Low Water (2001)/Low Water (2001) - 720p.mkv", Kind: "video", Size: 77, MtimeNS: 1}}}, 4, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Build(ctx, e.db, e.films.ID, 4); err != nil {
		t.Fatal(err)
	}
	was := e.added()

	if rep := e.run(e.request(true)); rep.State != "done" || rep.Added != 4 {
		t.Fatalf("the dry run: %+v", rep)
	}
	if !maps.Equal(e.added(), was) {
		t.Fatal("a dry run wrote a day")
	}
	if rep := e.run(e.request(false)); rep.State != "done" || rep.Added != 4 {
		t.Fatalf("the import: %+v", rep)
	}
	check := func(when string) {
		t.Helper()
		now := e.added()
		for path, want := range map[string]int64{
			"Low Water (2001)/Low Water (2001).mkv":                       at("2020-03-01"),
			"Salt Road (2004)/Salt Road (2004).mkv":                       2,
			"Harbor Lantern (2010)/Season 01/Harbor Lantern - S01E01.mkv": at("2021-05-01"),
			"Harbor Lantern (2010)/Season 01/Harbor Lantern - S01E02.mkv": at("2022-06-01"),
			"Harbor Lantern (2010)":                                       at("2022-06-01"),
			"2019/Lake Day.mp4":                                           at("2019-08-01"),
			"First Steps.mov":                                             2,
		} {
			if got := now[e.itemOfPath[path]]; got != want {
				t.Errorf("%s, %s: added at %d, want %d", when, path, got, want)
			}
		}
	}
	check("after the import")
	e.rebuilt()
	check("after a build")

	seq, _ := e.db.Seq(ctx)
	if rep := e.run(e.request(false)); rep.Added != 0 {
		t.Fatalf("a second import: %+v", rep)
	}
	if after, _ := e.db.Seq(ctx); after != seq {
		t.Fatalf("a second import moved the sequence from %d to %d", seq, after)
	}
}

// TestTwoOfJellyfinsItemsOfOneTitle: where two of Jellyfin's items are one
// film here, as two versions that it lists apart, the earliest day counts,
// whatever their order.
func TestTwoOfJellyfinsItemsOfOneTitle(t *testing.T) {
	for _, days := range [][2]string{{"2018-01-01", "2020-01-01"}, {"2020-01-01", "2018-01-01"}} {
		e := newImportEnv(t, standin.Item{ID: "a1b", Type: "Movie", DateCreated: days[1] + "T00:00:00.0000000Z",
			Path: "/media/films/Low Water (2001)/Low Water (2001).mkv"})
		e.dated("a1", days[0]+"T00:00:00.0000000Z")
		if rep := e.run(e.request(false)); rep.Added != 1 {
			t.Fatalf("%+v", rep)
		}
		if got := e.added()[e.itemOfPath["Low Water (2001)/Low Water (2001).mkv"]]; got != at("2018-01-01") {
			t.Errorf("%v: added at %d", days, got)
		}
	}
}

// TestAFilmInACollectionIsImported: Jellyfin gives a collection in the
// place of its films unless it is asked not to, which would leave the films
// out of the import.
func TestAFilmInACollectionIsImported(t *testing.T) {
	e := newImportEnv(t)
	for i := range e.jf.Items {
		e.jf.Items[i].InBoxSet = e.jf.Items[i].ID == "a1"
	}
	checkCounts(t, e.run(e.request(true)), 3, 3, 1)
}

// list is a person's My list, in its order.
func (e *importEnv) list(user int64) []int64 {
	e.t.Helper()
	page, _, err := e.db.ListItems(context.Background(), db.ListQuery{UserID: user, Listed: true, Played: -1, Sort: "listed", Desc: true},
		nil, 0, 100, db.AllAccess())
	if err != nil {
		e.t.Fatal(err)
	}
	var out []int64
	for _, c := range page {
		out = append(out, c.ID)
	}
	return out
}

// TestImportPutsFavouritesOnMyList: a film, a series or a home video that
// someone has as a favourite there goes onto their own My list, the one
// added last first, as the day it was added there says, or else here. What
// does not go on My list is counted. A dry run counts what the import
// writes.
func TestImportPutsFavouritesOnMyList(t *testing.T) {
	e := newImportEnv(t,
		standin.Item{ID: "v1", Type: "Video", Path: "/media/home/2019/Lake Day.mp4"},
		standin.Item{ID: "x1", Type: "Season", Path: "/media/shows/Harbor Lantern (2010)/Season 01"})
	ctx := context.Background()
	e.dated("a1", "2020-03-01T00:00:00.0000000Z")
	e.dated("a2", "2021-03-01T00:00:00.0000000Z")
	e.dated("s1", "2019-03-01T00:00:00.0000000Z")
	for _, id := range []string{"a1", "a2", "a3", "s1", "v1", "e1", "x1"} {
		e.favorite(id, adaJF)
	}
	e.favorite("a1", noorJF)
	e.jf.People = map[string]int{adaJF: 3}
	low, salt := e.itemOfPath["Low Water (2001)/Low Water (2001).mkv"], e.itemOfPath["Salt Road (2004)/Salt Road (2004).mkv"]
	series, lake := e.itemOfPath["Harbor Lantern (2010)"], e.itemOfPath["2019/Lake Day.mp4"]

	for _, dry := range []bool{true, false} {
		// An episode, a season and three people of Ada's are left out.
		rep := e.run(e.request(dry))
		if rep.State != "done" || rep.Listed["ada"] != 4 || rep.Listed["noor"] != 1 || len(rep.Listed) != 2 || rep.LeftOut == nil || *rep.LeftOut != 5 {
			t.Fatalf("dry %v: %+v", dry, rep)
		}
		if dry && len(e.list(e.ada.ID)) != 0 {
			t.Fatal("a dry run put something on My list")
		}
	}
	// Lake Day has no day there: it stands at the day it has here.
	if got, want := e.list(e.ada.ID), []int64{salt, low, series, lake}; !slices.Equal(got, want) {
		t.Errorf("Ada's list: %v, want %v", got, want)
	}
	if got := e.list(e.noor.ID); !slices.Equal(got, []int64{low}) {
		t.Errorf("Noor's list: %v", got)
	}

	// Again: nothing twice, and what Ada took off stays off.
	if err := e.db.SetListed(ctx, e.ada.ID, low, false, 0, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
	seq, _ := e.db.Seq(ctx)
	if rep := e.run(e.request(false)); rep.Listed["ada"] != 0 || rep.Listed["noor"] != 0 || rep.LeftOut == nil || *rep.LeftOut != 5 {
		t.Fatalf("a second import: %+v", rep)
	}
	if after, _ := e.db.Seq(ctx); after != seq {
		t.Errorf("a second import moved the sequence from %d to %d", seq, after)
	}
	if got, want := e.list(e.ada.ID), []int64{salt, series, lake}; !slices.Equal(got, want) {
		t.Errorf("Ada's list after a second import: %v, want %v", got, want)
	}
}

// TestFavouritesOfTwoUsersOfOnePerson: two of Jellyfin's users who are one
// person here have one list, and a title that both like is counted once.
func TestFavouritesOfTwoUsersOfOnePerson(t *testing.T) {
	for _, dry := range []bool{true, false} {
		e := newImportEnv(t)
		e.favorite("a1", adaJF)
		e.favorite("a1", noorJF)
		e.favorite("a2", noorJF)
		req := e.request(dry)
		req.Users = map[string]string{"Ada": "ada", "Noor": "ada"}
		if rep := e.run(req); rep.State != "done" || rep.Listed["ada"] != 2 {
			t.Errorf("dry %v: %+v", dry, rep)
		}
	}
}

// TestACountThatFailsDoesNotFailTheImport: how many favourites are left out
// only informs. Where Jellyfin cannot say, the import does all the rest, and
// its report has no number in place of one that is too low.
func TestACountThatFailsDoesNotFailTheImport(t *testing.T) {
	for _, status := range []int{500, 403} {
		e := newImportEnv(t)
		e.dated("a1", "2020-03-01T00:00:00.0000000Z")
		e.favorite("a1", adaJF)
		e.jf.People = map[string]int{adaJF: 3}
		e.jf.FailCounts = status
		rep := e.run(e.request(false))
		checkCounts(t, rep, 3, 3, 1)
		if rep.LeftOut != nil || rep.Added != 1 || rep.Listed["ada"] != 1 {
			t.Errorf("%d: %+v", status, rep)
		}
	}
}
