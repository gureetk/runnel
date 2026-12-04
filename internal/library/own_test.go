// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"fmt"
	"testing"
)

// Which row a title takes back when a folder that was read as one title
// is read apart again (D59; docs/06-library-and-metadata.md, section 5).

// films puts n films below a folder and scans.
func (e *env) films(folder string, n int) map[string]int64 {
	e.t.Helper()
	for i := 1; i <= n; i++ {
		e.put(fmt.Sprintf("%s/Film %02d (%d)/Film %02d (%d).mkv", folder, i, 1980+i, i, 1980+i))
	}
	e.scan()
	ids := titled(e.items(), "movie")
	if len(ids) != n {
		e.t.Fatalf("%d films, want %d", len(ids), n)
	}
	return ids
}

func (e *env) list(user, item, at int64) {
	e.t.Helper()
	if err := e.db.SetListed(context.Background(), user, item, true, at); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) listed(user int64, item int64) int64 {
	e.t.Helper()
	on, err := e.db.ListedOf(context.Background(), user, []int64{item})
	if err != nil {
		e.t.Fatal(err)
	}
	return on[item]
}

// TestEachFilmTakesItsOwnRowBack: a category read as one title leaves one
// item, the one that held the lowest file, playing every file of it. Read
// apart again, each film takes back the row that is its own by its folder
// and its file, whatever has become of the lowest file meanwhile. Before,
// the item that was left followed its lowest file into another film's
// folder, with the first film's watch state, and that film's own row
// stayed gone until the sweep.
func TestEachFilmTakesItsOwnRowBack(t *testing.T) {
	check := func(t *testing.T, e *env, user int64, ids map[string]int64, first int64) {
		t.Helper()
		now := titled(e.items(), "movie")
		for title, id := range ids {
			if title != "Film 01" && now[title] != id {
				t.Errorf("%s has id %d, want its own, %d (the first film's was %d)", title, now[title], id, first)
			}
		}
		if at := e.listed(user, ids["Film 02"]); at != 8 {
			t.Errorf("the second film's place on My list: %d, want 8, its own", at)
		}
		for _, g := range e.gone() {
			if g.ID != first {
				t.Errorf("%s %q (%d) is still gone", g.Type, g.Title, g.ID)
			}
		}
		e.unchanged("read apart again")
	}

	// A category of three: two would go, which no build holds. The first
	// film is moved out of the category while it is one title.
	t.Run("the first film moved out, with no admin", func(t *testing.T) {
		e := newEnv(t, "movies")
		user := e.user()
		ids := e.films("films", 3)
		e.list(user, ids["Film 01"], 7)
		e.list(user, ids["Film 02"], 8)
		e.fingerprint()
		e.put("films/Stray.mkv")
		e.scan()
		if e.built.Held != 0 || e.built.Removed != 2 {
			t.Fatalf("the category read as one title: %+v, want two films gone and nothing held", e.built)
		}
		e.move("films/Film 01 (1981)", "Film 01 (1981)")
		e.scan()
		e.remove("films/Stray.mkv")
		e.scan()
		check(t, e, user, ids, ids["Film 01"])
		// The first film was moved while its row was the folder's, so it
		// is a new item, and the row is kept, gone, for 30 days.
		if f := byTitle(e.items(), "movie", "Film 01"); f == nil || f.ID == ids["Film 02"] || f.ID == ids["Film 03"] {
			t.Errorf("the first film: %+v, want an item that is no other film's", f)
		}
	})

	// The same after an admin let a category of thirty through.
	t.Run("the first film moved out", func(t *testing.T) {
		e := newEnv(t, "movies")
		user := e.user()
		ids, _ := thirtyFilms(e, user)
		e.list(user, ids["Film 01"], 7)
		e.list(user, ids["Film 02"], 8)
		e.fingerprint()
		e.put("films/Stray.mkv")
		e.scan()
		e.letThrough()
		if e.built.Removed != 29 {
			t.Fatalf("let through: %+v", e.built)
		}
		e.move("films/Film 01 (1981)", "other/Film 01 (1981)")
		e.scan()
		e.remove("films/Stray.mkv")
		e.scan()
		check(t, e, user, ids, ids["Film 01"])
	})

	// The first film deleted while the category is one title, and its
	// file's row gone after 30 days: the row that was left is the first
	// film's, and goes, and every other film has its own.
	t.Run("the first film's file gone", func(t *testing.T) {
		e := newEnv(t, "movies")
		user := e.user()
		ids, played := thirtyFilms(e, user)
		e.list(user, ids["Film 02"], 8)
		e.fingerprint()
		e.put("films/Stray.mkv")
		e.scan()
		e.letThrough()
		e.remove("films/Film 01 (1981)")
		e.scan()
		e.purge()
		e.remove("films/Stray.mkv")
		e.scan()
		check(t, e, user, ids, ids["Film 01"])
		marks := e.marks(user)
		for id := range played {
			if id != ids["Film 01"] && !marks[id] {
				t.Errorf("film %d lost its played mark", id)
			}
		}
		if g := e.gone(); len(g) != 1 || g[0].ID != ids["Film 01"] {
			t.Errorf("gone: %+v, want the first film's row only", g)
		}
	})

	// Nothing moved: the row that was left follows its own file back.
	t.Run("nothing moved", func(t *testing.T) {
		e := newEnv(t, "movies")
		user := e.user()
		ids := e.films("films", 3)
		e.list(user, ids["Film 01"], 7)
		e.list(user, ids["Film 02"], 8)
		e.put("films/Stray.mkv")
		e.scan()
		e.remove("films/Stray.mkv")
		e.scan()
		check(t, e, user, ids, 0)
		if now := titled(e.items(), "movie"); now["Film 01"] != ids["Film 01"] || e.listed(user, ids["Film 01"]) != 7 {
			t.Errorf("the first film: id %d, listed at %d; want %d, at 7", now["Film 01"], e.listed(user, ids["Film 01"]), ids["Film 01"])
		}
	})
}

// TestEachEpisodeTakesItsOwnRowBack is the same for episodes: three
// series read as one give their first episodes to one episode, the first
// series'. With that series' first episode deleted meanwhile, the episode
// that was left is free to follow the second series' file, and must not:
// the second series' own episode comes back.
func TestEachEpisodeTakesItsOwnRowBack(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	user := e.user()
	for s := 1; s <= 3; s++ {
		for n := 1; n <= 3; n++ {
			e.put(fmt.Sprintf("series/Show %02d (%d)/Season 01/Show %02d - S01E%02d.mkv", s, 2000+s, s, n))
		}
	}
	e.scan()
	before := keyed(e.items())
	first := before["episode series/Show 01 (2001) 1 1 Episode 1"]
	second := before["episode series/Show 02 (2002) 1 1 Episode 1"]
	if first.ID == 0 || second.ID == 0 {
		t.Fatalf("the first episodes: %+v and %+v", first, second)
	}
	// Only the second series' first episode is played.
	if _, err := e.db.MarkPlayed(ctx, user, []int64{second.ID}, true, 5); err != nil {
		t.Fatal(err)
	}
	e.fingerprint()

	e.put("series/Stray - S01E04.mkv")
	e.scan()
	if e.built.Held != 0 || len(titled(e.items(), "series")) != 1 {
		t.Fatalf("three series read as one: %+v, %d series; want one, and nothing held", e.built, len(titled(e.items(), "series")))
	}
	e.remove("series/Show 01 (2001)/Season 01/Show 01 - S01E01.mkv")
	e.scan()
	e.purge()
	e.remove("series/Stray - S01E04.mkv")
	e.scan()

	now := keyed(e.items())
	for k, was := range before {
		if k == "episode series/Show 01 (2001) 1 1 Episode 1" {
			continue
		}
		if now[k].ID != was.ID {
			t.Errorf("%s has id %d, want its own, %d", k, now[k].ID, was.ID)
		}
	}
	if !e.isPlayed(user, second.ID) || e.isPlayed(user, first.ID) {
		t.Errorf("played: the second series' first episode %v, the first series' %v; want only the second's",
			e.isPlayed(user, second.ID), e.isPlayed(user, first.ID))
	}
	e.unchanged("read apart again")
}
