// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// What a build holds, and what it builds all the same (D59;
// docs/06-library-and-metadata.md, sections 4.9 and 5).

// TestAHeldFolderLeavesTheRestBuilt: a build that is held writes nothing
// below the top folders where the items would go, and builds everything
// else it read. A scan of the whole library, which is all that a root on
// a network share ever gets, then still makes the items of a new folder
// elsewhere. Before, one held folder stopped every build of the library
// that read it.
func TestAHeldFolderLeavesTheRestBuilt(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	e.fingerprint()
	e.put("films/Stray.mkv")
	e.scan()
	if e.built.Held != 29 {
		t.Fatalf("held %d, want 29", e.built.Held)
	}
	since := e.held().Since

	// A new film beside the category, and a scan of everything.
	e.put("Paper Comets (2019)/Paper Comets (2019).mkv")
	e.scan()
	if e.built != (db.BuildResult{Added: 1, Held: 29}) {
		t.Fatalf("the build of everything: %+v, want one film added and 29 held", e.built)
	}
	if byTitle(e.items(), "movie", "Paper Comets") == nil {
		t.Error("the film beside the held folder was not built")
	}
	sameFilms(t, e, user, ids, played, "under a held build")
	if h := e.held(); h == nil || h.Removes() != 29 || h.Since != since || len(h.Folders) != 1 || h.Folders[0].Top != "films" {
		t.Errorf("held after the rest was built: %+v, want films as before", h)
	}
	e.unchanged("with the rest built")

	// A film deleted elsewhere goes, gone, though a folder is held.
	e.put("Lone Lantern (1999)/Lone Lantern (1999).mkv")
	e.scan()
	e.remove("Paper Comets (2019)")
	e.scan()
	e.purge()
	if g := e.gone(); len(g) != 1 || g[0].Title != "Paper Comets" {
		t.Errorf("gone under a held build: %+v, want the film that was deleted", g)
	}

	// A film moved out of the held folder: its item is to follow its
	// file, so its new folder waits with the folder that is held, and the
	// film stays as it was. Another new folder of the same scan is built.
	e.move("films/Film 20 (2000)", "Film 20 (2000)")
	e.put("Slow Tide (2011)/Slow Tide (2011).mkv")
	e.scan()
	if e.built.Held == 0 || e.built.Added != 1 || e.built.Changed+e.built.Removed != 0 {
		t.Fatalf("the build with a film moved out of the held folder: %+v, want one film added and the rest held", e.built)
	}
	if byTitle(e.items(), "movie", "Slow Tide") == nil {
		t.Error("a new folder was not built beside the held folder and the folder that waits with it")
	}
	if f := byTitle(e.items(), "movie", "Film 20"); f == nil || f.ID != ids["Film 20"] || f.PathKey != "films/Film 20 (2000)" {
		t.Errorf("the film moved out of the held folder: %+v, want it as it was, id %d", f, ids["Film 20"])
	}
	e.unchanged("with a folder that waits")

	// Put right, everything is built, and the film has followed its file.
	e.remove("films/Stray.mkv")
	e.scan()
	if e.built.Held != 0 || e.held() != nil {
		t.Fatalf("after the stray file went: %+v, held %+v", e.built, e.held())
	}
	sameFilms(t, e, user, ids, played, "after the stray file went")
	if f := byTitle(e.items(), "movie", "Film 20"); f == nil || f.PathKey != "Film 20 (2000)" {
		t.Errorf("the film moved out: %+v, want it in its new folder", f)
	}
	e.unchanged("put right")
}

// TestAFolderThatWaitedIsBuiltWithTheHeldOne: a film moved out of a held
// folder waits with it, and its item keeps the folder it had. When the
// held folder is put right and scanned by itself, as a change on disk
// asks for, the build reads the folder the film's file is in now as
// well, and the film follows its file. Before, a build of the folder
// that was held made the film go, until the next walk of everything
// brought it back.
func TestAFolderThatWaitedIsBuiltWithTheHeldOne(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	e.fingerprint()
	e.put("films/Stray.mkv")
	e.scan()
	if e.built.Held != 29 {
		t.Fatalf("held %d, want 29", e.built.Held)
	}
	e.move("films/Film 20 (2000)", "Film 20 (2000)")
	e.scanFolders("films", "Film 20 (2000)")
	if e.built.Held == 0 || e.built.Added+e.built.Changed+e.built.Removed != 0 {
		t.Fatalf("the build with a film moved out of the held folder: %+v, want it held and nothing written", e.built)
	}

	e.remove("films/Stray.mkv")
	e.scanFolders("films")
	if e.built != (db.BuildResult{Changed: 1}) || e.held() != nil {
		t.Fatalf("the build of the folder put right: %+v, held %+v; want the film that moved changed, and nothing held", e.built, e.held())
	}
	sameFilms(t, e, user, ids, played, "after the stray file went")
	if f := byTitle(e.items(), "movie", "Film 20"); f == nil || f.PathKey != "Film 20 (2000)" {
		t.Errorf("the film moved out: %+v, want it in its new folder", f)
	}
	if g := e.gone(); len(g) != 0 {
		t.Errorf("gone: %+v, want none", g)
	}
	e.unchanged("put right")
}

// TestAHeldFolderLeavesTheRestOfAScopeBuilt: the same for a build of some
// folders, as after changes in two of them at once.
func TestAHeldFolderLeavesTheRestOfAScopeBuilt(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	e.put("films/Stray.mkv")
	e.put("Paper Comets (2019)/Paper Comets (2019).mkv")
	e.scanFolders("films", "Paper Comets (2019)")
	if e.built != (db.BuildResult{Added: 1, Held: 29}) {
		t.Fatalf("the build of two folders: %+v, want one film added and 29 held", e.built)
	}
	sameFilms(t, e, user, ids, played, "under a held build")
}

// TestASmallCategoryIsHeld: ten items is far more than a small category
// holds, so a category is also held when most of its titles would go,
// from two. Before, eleven films became one with nothing held, and then
// three did, two of them gone with nobody told.
func TestASmallCategoryIsHeld(t *testing.T) {
	for _, c := range []struct {
		films, held int
	}{{11, 10}, {8, 7}, {4, 3}, {3, 2}} {
		t.Run(fmt.Sprintf("%d films", c.films), func(t *testing.T) {
			e := newEnv(t, "movies")
			ids := e.films("films", c.films)
			e.put("Lone Lantern (1999)/Lone Lantern (1999).mkv")
			e.scan()
			e.put("films/Stray.mkv")
			e.scan()
			if e.built != (db.BuildResult{Held: c.held}) {
				t.Fatalf("the build with the stray file: %+v, want %d held and nothing written", e.built, c.held)
			}
			h := e.held()
			if h == nil || h.Removes() != c.held || len(h.Folders) != 1 || h.Folders[0].Top != "films" {
				t.Fatalf("held: %+v, want %d in films", h, c.held)
			}
			now := titled(e.items(), "movie")
			for title, id := range ids {
				if now[title] != id {
					t.Errorf("%s has id %d under a held build, want %d", title, now[title], id)
				}
			}
			if g := e.gone(); len(g) != 0 {
				t.Errorf("gone under a held build: %+v", g)
			}
			e.unchanged("held")
			e.remove("films/Stray.mkv")
			e.scan()
			if e.built.Held != 0 || e.held() != nil {
				t.Errorf("after the stray file went: %+v, held %+v", e.built, e.held())
			}
		})
	}

	// A small category inside a large one: most of its own titles would
	// go, though they are few of the top folder's.
	t.Run("5 films in a category of a category", func(t *testing.T) {
		e := newEnv(t, "movies")
		for i := 1; i <= 5; i++ {
			e.put(fmt.Sprintf("all/classics/Classic %02d (%d)/Classic %02d (%d).mkv", i, 1990+i, i, 1990+i))
		}
		for i := 1; i <= 20; i++ {
			e.put(fmt.Sprintf("all/films/Film %02d (%d)/Film %02d (%d).mkv", i, 1980+i, i, 1980+i))
		}
		e.scan()
		ids := titled(e.items(), "movie")
		if len(ids) != 25 {
			t.Fatalf("%d films, want 25", len(ids))
		}
		e.put("all/classics/Stray.mkv")
		e.scan()
		if e.built != (db.BuildResult{Held: 4}) {
			t.Fatalf("the build with the stray file: %+v, want 4 held and nothing written", e.built)
		}
		if h := e.held(); h == nil || len(h.Folders) != 1 || h.Folders[0].Top != "all" || h.Examples[0].Into != "all/classics" {
			t.Errorf("held: %+v, want the top folder, with titles going into all/classics", h)
		}
		// Three of the twenty made versions of one film: few of their
		// category, and no build holds that.
		e.remove("all/classics/Stray.mkv")
		e.scan()
		e.fingerprint()
		for i := 2; i <= 4; i++ {
			e.move(fmt.Sprintf("all/films/Film %02d (%d)/Film %02d (%d).mkv", i, 1980+i, i, 1980+i),
				fmt.Sprintf("all/films/Film 01 (1981)/Film 01 (1981) - Cut %d.mkv", i))
		}
		e.scan()
		if e.built.Held != 0 || e.built.Removed != 3 {
			t.Fatalf("three films of twenty made versions of another: %+v, want three gone and nothing held", e.built)
		}
		if now := titled(e.items(), "movie"); now["Film 01"] != ids["Film 01"] || len(now) != 22 {
			t.Errorf("%d films, the first with id %d; want 22, and %d", len(now), now["Film 01"], ids["Film 01"])
		}
	})

	// A category of two is the one that no count can hold: one title
	// goes, as when two versions of a film are put into one folder. It
	// goes without an admin, and comes back as it was.
	t.Run("2 films", func(t *testing.T) {
		e := newEnv(t, "movies")
		user := e.user()
		ids := e.films("films", 2)
		played := e.playAll(user)
		e.list(user, ids["Film 02"], 4)
		e.put("films/Stray.mkv")
		e.scan()
		if e.built.Held != 0 || e.built.Removed != 1 {
			t.Fatalf("two films and a stray file: %+v, want one gone and nothing held", e.built)
		}
		if g := e.gone(); len(g) != 1 || g[0].ID != ids["Film 02"] {
			t.Fatalf("gone: %+v, want the second film", g)
		}
		e.remove("films/Stray.mkv")
		e.scan()
		now := titled(e.items(), "movie")
		for title, id := range ids {
			if now[title] != id {
				t.Errorf("%s has id %d, want %d", title, now[title], id)
			}
		}
		marks := e.marks(user)
		for id := range played {
			if !marks[id] {
				t.Errorf("film %d lost its played mark", id)
			}
		}
		if at := e.listed(user, ids["Film 02"]); at != 4 {
			t.Errorf("the second film's place on My list: %d, want 4", at)
		}
		e.unchanged("back")
	})

	// Three films made one by hand, as versions, in a category of three:
	// two titles go, most of the category, and that is asked about. In a
	// category of four it is not: two are not more than half.
	for _, c := range []struct {
		films int
		held  bool
	}{{3, true}, {4, false}} {
		t.Run(fmt.Sprintf("three of %d made one", c.films), func(t *testing.T) {
			e := newEnv(t, "movies")
			e.films("films", c.films)
			e.fingerprint()
			for i := 2; i <= 3; i++ {
				e.move(fmt.Sprintf("films/Film %02d (%d)/Film %02d (%d).mkv", i, 1980+i, i, 1980+i),
					fmt.Sprintf("films/Film 01 (1981)/Film 01 (1981) - Cut %d.mkv", i))
			}
			e.scan()
			if c.held && e.built != (db.BuildResult{Held: 2}) {
				t.Fatalf("three films of three made one: %+v, want two held and nothing written", e.built)
			}
			if !c.held && (e.built.Held != 0 || e.built.Removed != 2) {
				t.Fatalf("three films of four made one: %+v, want two gone and nothing held", e.built)
			}
		})
	}

	// A film replaced by another in a small category, or two versions put
	// into one folder there, takes one title out and needs no admin.
	t.Run("one of four", func(t *testing.T) {
		e := newEnv(t, "movies")
		e.films("films", 4)
		e.fingerprint()
		e.move("films/Film 02 (1982)/Film 02 (1982).mkv", "films/Film 01 (1981)/Film 01 (1981) - Extended.mkv")
		e.scan()
		if e.built.Held != 0 || e.built.Removed != 1 {
			t.Fatalf("one film made a version of another: %+v, want one gone and nothing held", e.built)
		}
	})
}

// TestATitleThatLeavesItsCategoryIsNotOfIt: the titles of a grouping
// folder, of which more than half must go for a build to be held, are
// those that stay in it and those that would go. A title that follows its
// files out of the folder in the same build is neither. Before, it was
// counted with those that stay. So with four films and a stray video
// held, moving one film to another category made the two that would still
// go no more than half of four: the build went through, the record was
// cleared, and two films went with nobody told while the stray video was
// still there. The same when the film was moved in the scan that found
// the stray video.
func TestATitleThatLeavesItsCategoryIsNotOfIt(t *testing.T) {
	for _, heldFirst := range []bool{true, false} {
		name := "moved in the scan that finds the stray video"
		if heldFirst {
			name = "moved while the folder is held"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "movies")
			user := e.user()
			e.films("films", 4)
			e.put("more/Other 01 (1951)/Other 01 (1951).mkv")
			e.scan()
			ids := titled(e.items(), "movie")
			played := e.playAll(user)
			e.list(user, ids["Film 03"], 7)
			e.fingerprint()
			same := func(when string) {
				t.Helper()
				now := titled(e.items(), "movie")
				for title, id := range ids {
					if now[title] != id {
						t.Errorf("%s: %s has id %d, want %d", when, title, now[title], id)
					}
				}
				if len(now) != len(ids) {
					t.Errorf("%s: %d films, want %d", when, len(now), len(ids))
				}
				marks := e.marks(user)
				for id := range played {
					if !marks[id] {
						t.Errorf("%s: film %d lost its played mark", when, id)
					}
				}
				if at := e.listed(user, ids["Film 03"]); at != 7 {
					t.Errorf("%s: the third film's place on My list: %d, want 7", when, at)
				}
				if g := e.gone(); len(g) != 0 {
					t.Errorf("%s: gone: %+v, want none", when, g)
				}
			}

			e.put("films/Stray.mkv")
			if heldFirst {
				e.scan()
				if e.built != (db.BuildResult{Held: 3}) {
					t.Fatalf("four films and a stray video: %+v, want three held and nothing written", e.built)
				}
			}
			// The second film goes to another category. Its item follows
			// its file there, so two of the category's titles would go and
			// none would stay.
			e.move("films/Film 02 (1982)", "more/Film 02 (1982)")
			e.scan()
			if e.built != (db.BuildResult{Held: 2}) {
				t.Fatalf("with a film moved out of the category: %+v, want two held and nothing written", e.built)
			}
			h := e.held()
			if h == nil || h.Removes() != 2 || len(h.Folders) != 1 || h.Folders[0].Top != "films" {
				t.Fatalf("held: %+v, want two below films", h)
			}
			same("held")
			e.unchanged("held")

			// Put right, the film that moved has followed its file, and
			// the others are as they were.
			e.remove("films/Stray.mkv")
			e.scan()
			if e.built.Held != 0 || e.held() != nil {
				t.Fatalf("after the stray video went: %+v, held %+v", e.built, e.held())
			}
			same("put right")
			if f := byTitle(e.items(), "movie", "Film 02"); f == nil || f.PathKey != "more/Film 02 (1982)" {
				t.Errorf("the film moved to another category: %+v, want it there", f)
			}
			e.unchanged("put right")
		})
	}
}

// TestSeriesWhoseEpisodesFollowAreHeld: eight series whose seasons have
// different numbers, read as one series, keep every episode, which
// follows its file, so only the seven series would go. That is below ten
// items, and most of the category.
func TestSeriesWhoseEpisodesFollowAreHeld(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	user := e.user()
	for s := 1; s <= 8; s++ {
		for n := 1; n <= 3; n++ {
			e.put(fmt.Sprintf("series/Show %02d (%d)/Season %02d/Show %02d - S%02dE%02d.mkv", s, 2000+s, s, s, s, n))
		}
	}
	e.scan()
	before := keyed(e.items())
	played := e.playAll(user)
	chosen := before["series series/Show 04 (2004)"].ID
	e.list(user, chosen, 9)
	same := func(when string) {
		t.Helper()
		now := keyed(e.items())
		if len(now) != len(before) {
			t.Errorf("%s: %d items, want %d", when, len(now), len(before))
		}
		for k, was := range before {
			if now[k].ID != was.ID {
				t.Errorf("%s: %s has id %d, want %d", when, k, now[k].ID, was.ID)
			}
		}
		marks := e.marks(user)
		for id := range played {
			if !marks[id] {
				t.Errorf("%s: episode %d lost its played mark", when, id)
			}
		}
		if at := e.listed(user, chosen); at != 9 {
			t.Errorf("%s: the series' place on My list: %d, want 9", when, at)
		}
	}

	e.put("series/Stray - S20E01.mkv")
	e.scan()
	if e.built != (db.BuildResult{Held: 7}) {
		t.Fatalf("the build with the stray file: %+v, want the seven series held", e.built)
	}
	same("held")

	// Let through and put right, every series is the item it was.
	e.letThrough()
	if e.built.Held != 0 || len(titled(e.items(), "series")) != 1 {
		t.Fatalf("let through: %+v, %d series", e.built, len(titled(e.items(), "series")))
	}
	e.remove("series/Stray - S20E01.mkv")
	e.scan()
	same("back")
	if levels, err := e.db.PrefLevels(ctx, user, db.PrefsAt{Series: chosen}, db.AllAccess()); err != nil {
		t.Errorf("the series' track choices: %+v (%v)", levels, err)
	}
	e.unchanged("back")
}

// TestASeasonFolderInACategoryIsHeld: a season folder put straight into a
// category of series makes the category one series, as a video put into
// it does, and is held the same way.
func TestASeasonFolderInACategoryIsHeld(t *testing.T) {
	e := newEnv(t, "shows")
	for s := 1; s <= 4; s++ {
		for n := 1; n <= 3; n++ {
			e.put(fmt.Sprintf("series/Show %02d (%d)/Season 01/Show %02d - S01E%02d.mkv", s, 2000+s, s, n))
		}
	}
	e.scan()
	before := keyed(e.items())
	e.put("series/Season 01/Other - S01E01.mkv")
	e.scan()
	// Three series would go, each with its three episodes.
	if e.built != (db.BuildResult{Held: 12}) {
		t.Fatalf("the build with the season folder: %+v, want 12 held and nothing written", e.built)
	}
	if h := e.held(); h == nil || len(h.Folders) != 1 || h.Folders[0].Top != "series" || len(h.Examples) != 3 || h.Examples[0].Into != "series" {
		t.Errorf("held: %+v, want three series going into series", h)
	}
	e.remove("series/Season 01")
	e.scan()
	if e.built.Held != 0 || e.held() != nil {
		t.Fatalf("after the season folder went: %+v, held %+v", e.built, e.held())
	}
	now := keyed(e.items())
	for k, was := range before {
		if now[k].ID != was.ID {
			t.Errorf("%s has id %d, want %d", k, now[k].ID, was.ID)
		}
	}
}

// TestLetThroughIsForWhatWasRead: what an admin lets through is the
// record that was read, folder by folder. A change that came between the
// answer and the scan, in another folder, is held as any other.
func TestLetThroughIsForWhatWasRead(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	e.put("films/Stray.mkv")
	e.scan()
	read := e.held()
	if read == nil || read.Removes() != 29 {
		t.Fatalf("held: %+v", read)
	}

	// Before the scan that was let through runs, the first category is
	// put right and another one goes wrong.
	for i := 1; i <= 20; i++ {
		e.put(fmt.Sprintf("more/Other %02d (%d)/Other %02d (%d).mkv", i, 1950+i, i, 1950+i))
	}
	e.scanFolders("more")
	e.remove("films/Stray.mkv")
	e.put("more/Stray.mkv")
	e.allow = read.Folders
	e.scan()
	e.allow = nil
	if e.built.Held != 19 || e.built.Removed != 0 {
		t.Fatalf("a scan let through for 29 in films, with 19 to go in more: %+v, want the 19 held", e.built)
	}
	if h := e.held(); h == nil || len(h.Folders) != 1 || h.Folders[0].Top != "more" {
		t.Errorf("held: %+v, want more, and films no longer", h)
	}
	sameFilms(t, e, user, ids, played, "after the scan")
	if n := len(titled(e.items(), "movie")); n != 50 {
		t.Errorf("%d films, want 50", n)
	}
}

// TestAFolderHeldEarlierKeepsItsTitlesNamed: a build of some folders that
// holds one of them leaves on the record what an earlier build held of a
// folder it did not read: how many would go there, and the titles named
// for it. The five titles a record names are shared between its folders,
// and a build of everything names the same. Before, the record kept the
// earlier folder's count and named only the titles of the last build's
// folders.
func TestAFolderHeldEarlierKeepsItsTitlesNamed(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	e.films("films", 5)
	for i := 1; i <= 5; i++ {
		e.put(fmt.Sprintf("more/Other %02d (%d)/Other %02d (%d).mkv", i, 1950+i, i, 1950+i))
	}
	e.scan()
	// The builds of the folders alone, without the build of everything
	// that the env runs after each.
	checked := e.s.Built
	e.s.Built = func(ctx context.Context, id int64, scope db.Scope, _ db.Allowed) error {
		res, err := BuildIn(ctx, e.db, id, scope, 1)
		e.built = res
		return err
	}
	e.put("films/Stray.mkv")
	e.scanFolders("films")
	if h := e.held(); e.built.Held != 4 || h == nil || len(h.Folders) != 1 || len(h.Examples) != 4 {
		t.Fatalf("the build of films: %+v, held %+v; want four held and named", e.built, h)
	}
	e.put("more/Stray.mkv")
	e.scanFolders("more")
	h := e.held()
	if e.built.Held != 4 || h == nil || len(h.Folders) != 2 || h.Removes() != 8 {
		t.Fatalf("the build of more: %+v, held %+v; want four held there, and the four of films kept", e.built, h)
	}
	var named []string
	for _, x := range h.Examples {
		named = append(named, x.Key)
	}
	want := []string{"films/Film 02 (1982)", "more/Other 02 (1952)", "films/Film 03 (1983)", "more/Other 03 (1953)", "films/Film 04 (1984)"}
	if !slices.Equal(named, want) {
		t.Errorf("the titles named: %q, want those of both folders in turn, %q", named, want)
	}
	// A build of everything holds both folders, and writes the same.
	if _, err := Build(ctx, e.db, e.lib.ID, 1); err != nil {
		t.Fatal(err)
	}
	if again := e.held(); !reflect.DeepEqual(again, h) {
		t.Errorf("held after a build of everything: %+v, want it as the builds of the folders left it, %+v", again, h)
	}

	// The first folder put right, the second keeps its titles, and has
	// room for all four.
	e.s.Built = checked
	e.remove("films/Stray.mkv")
	e.scanFolders("films")
	h = e.held()
	if h == nil || len(h.Folders) != 1 || h.Folders[0].Top != "more" || len(h.Examples) < 2 {
		t.Fatalf("held after films was put right: %+v, want more, with its titles", h)
	}
	for _, x := range h.Examples {
		if db.Top(x.Key) != "more" {
			t.Errorf("a title named for a folder that is held no more: %+v", x)
		}
	}
}

// TestAGoneFilmOfAHeldFolderFollowsItsFile: an item that is gone comes
// back to the first title that asks for it, by its folder before its
// file. While its folder is held, no title there is built, so a title
// elsewhere that is made of its file takes it. With nothing held, a
// title in its old folder comes first. Either way the row is back, with
// what hangs on it, on a title of the film it was.
func TestAGoneFilmOfAHeldFolderFollowsItsFile(t *testing.T) {
	for _, held := range []bool{false, true} {
		name := "nothing held"
		if held {
			name = "its folder held"
		}
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "movies")
			user := e.user()
			ids := e.films("films", 5)
			e.put("Lone Lantern (1999)/Lone Lantern (1999).mkv")
			e.scan()
			e.list(user, ids["Film 02"], 6)
			e.fingerprint()
			// The second film's file is made a version of another film,
			// outside the category: the second film goes.
			e.move("films/Film 02 (1982)/Film 02 (1982).mkv", "Lone Lantern (1999)/Lone Lantern (1999) - Extended.mkv")
			e.scan()
			if g := e.gone(); len(g) != 1 || g[0].ID != ids["Film 02"] {
				t.Fatalf("gone: %+v, want the second film", g)
			}
			// Then a new copy is put where it was, and the file it played
			// gets a folder of its own, in one scan.
			e.put("films/Film 02 (1982)/Film 02 (1982).mkv")
			e.move("Lone Lantern (1999)/Lone Lantern (1999) - Extended.mkv", "Second Copy (1982)/Second Copy (1982).mkv")
			if held {
				e.put("films/Stray.mkv")
			}
			e.scan()
			if held {
				if e.built.Held != 3 {
					t.Fatalf("the build with the stray file: %+v, want three held", e.built)
				}
				e.remove("films/Stray.mkv")
				e.scan()
			}
			now := titled(e.items(), "movie")
			back, other := "Film 02", "Second Copy"
			if held {
				back, other = other, back
			}
			if now[back] != ids["Film 02"] {
				t.Errorf("%s has id %d, want the row that went, %d", back, now[back], ids["Film 02"])
			}
			if now[other] == 0 || now[other] == ids["Film 02"] {
				t.Errorf("%s has id %d, want a new item", other, now[other])
			}
			if at := e.listed(user, ids["Film 02"]); at != 6 {
				t.Errorf("the place on My list of the row that went: %d, want 6", at)
			}
			if g := e.gone(); len(g) != 0 {
				t.Errorf("gone: %+v, want none", g)
			}
			e.unchanged("back")
		})
	}
}
