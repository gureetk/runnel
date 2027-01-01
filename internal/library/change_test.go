// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/scan"
)

// A folder that is taken out of its library, and the titles that follow
// their files out of it (docs/06-library-and-metadata.md, section 2.1, "A
// folder taken out"). TestAFolderEmptiedIntoAnother has the plain case.

// drained empties the library's first folder, as far as it holds videos.
func (e *env) drained() {
	e.t.Helper()
	entries, err := os.ReadDir(e.root)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, d := range entries {
		if err := os.RemoveAll(filepath.Join(e.root, d.Name())); err != nil {
			e.t.Fatal(err)
		}
	}
}

// byNumber gives the library's episodes' ids by season and number.
func (e *env) byNumber() map[string]int64 {
	out := map[string]int64{}
	for _, it := range e.items() {
		if it.Type == "episode" {
			out[fmt.Sprintf("S%02dE%02d", it.Season, it.Episode)] = it.ID
		}
	}
	return out
}

// TestAFolderEmptiedIntoAnotherLibrary: the files of a folder that is
// taken out may be in another library. The series follows them there, as
// it follows a move that a scan sees.
func TestAFolderEmptiedIntoAnotherLibrary(t *testing.T) {
	a := newEnv(t, "shows")
	first := a.lib.Roots[0].ID
	a.folder()
	b := a.library("Other", "mixed")
	w := a.watch("Tidewater")
	rename(t, filepath.Join(a.root, "Tidewater"), filepath.Join(b.root, "Tidewater"))
	a.drained()
	a.scan()
	b.scan()
	if f := a.takeOut(first, b); f.Files != 3 || !reflect.DeepEqual(f.Libraries, []int64{b.lib.ID}) {
		t.Fatalf("what followed: %+v, want the 3 files, in the other library", f)
	}
	if n, err := a.db.SweepGone(context.Background(), 1<<62); err != nil || n != 5 {
		t.Fatalf("the sweep removed %d (%v), want the 5 items the moved files had made", n, err)
	}
	b.same(w, b.lib.Roots[0].ID, "with the emptied folder taken out")
	a.empty("with the emptied folder taken out")
}

// TestAFolderTakenOutWithHalfOfATitle: what of a title was moved follows
// its files, though the rest of it is nowhere: a film with one of its two
// versions, and a series with one of its two seasons. The film's missing
// version holds the lower file id, which would keep it at its old folder.
// The episodes that were found nowhere go, kept for 30 days with what was
// watched of them, as those of a series that loses files do.
func TestAFolderTakenOutWithHalfOfATitle(t *testing.T) {
	t.Run("a film", func(t *testing.T) {
		e := newEnv(t, "movies")
		first := e.lib.Roots[0].ID
		second, more := e.folder()
		for _, f := range []string{"Paper Relay (2001).mkv", "Paper Relay (2001) - Extended.mkv"} {
			e.put("Paper Relay (2001)/" + f)
			e.scan()
		}
		e.probed()
		user := e.user()
		played := e.playAll(user)
		film := byTitle(e.items(), "movie", "Paper Relay")
		e.list(user, film.ID, 7)
		rename(t, filepath.Join(e.root, "Paper Relay (2001)", "Paper Relay (2001) - Extended.mkv"),
			filepath.Join(more, "Paper Relay (2001)", "Paper Relay (2001) - Extended.mkv"))
		e.drained()
		e.scan()
		e.takeOut(first)
		got := byTitle(e.items(), "movie", "Paper Relay")
		if got == nil || got.ID != film.ID || got.RootID != second || len(got.FileIDs) != 1 || len(e.items()) != 1 {
			t.Fatalf("the film: %+v of %d, want film %d with one file in folder %d", got, len(e.items()), film.ID, second)
		}
		if !maps.Equal(e.marks(user), played) || e.listed(user, film.ID) != 7 {
			t.Errorf("played %v, on My list since %d", e.marks(user), e.listed(user, film.ID))
		}
		e.unchanged("with the folder taken out")
	})
	t.Run("a series", func(t *testing.T) {
		e := newEnv(t, "shows")
		first := e.lib.Roots[0].ID
		second, more := e.folder()
		user := e.user()
		series, episodes := e.seasons(user)
		e.list(user, series, 7)
		rename(t, filepath.Join(e.root, "Tidewater", "Season 02"), filepath.Join(more, "Tidewater", "Season 02"))
		aside := filepath.Join(t.TempDir(), "Season 01")
		copyTree(t, filepath.Join(e.root, "Tidewater", "Season 01"), aside)
		e.drained()
		e.scan()
		e.takeOut(first)
		got := byTitle(e.items(), "series", "Tidewater")
		if got == nil || got.ID != series || got.RootID != second || e.listed(user, series) != 7 {
			t.Fatalf("the series: %+v, on My list since %d; want series %d in folder %d, since 7", got, e.listed(user, series), series, second)
		}
		want := map[string]int64{"S02E01": episodes["S02E01"], "S02E02": episodes["S02E02"]}
		if now := e.byNumber(); !maps.Equal(now, want) {
			t.Errorf("the episodes are %v, want %v", now, want)
		}
		gone := map[int64]bool{}
		for _, g := range e.gone() {
			gone[g.ID] = true
		}
		if !gone[episodes["S01E01"]] || !gone[episodes["S01E02"]] {
			t.Errorf("gone: %v, want the episodes that are nowhere kept, %v", gone, episodes)
		}
		// Found later, they are the same episodes, as they were watched.
		rename(t, aside, filepath.Join(more, "Tidewater", "Season 01"))
		e.scan()
		if now := e.byNumber(); !maps.Equal(now, episodes) {
			t.Errorf("with the first season found: the episodes are %v, want %v", now, episodes)
		}
		for name, id := range episodes {
			if !e.marks(user)[id] {
				t.Errorf("%s lost its played mark", name)
			}
		}
	})
}

// TestAFolderTakenOutWhoseCopySomeoneWatched: when a folder was emptied
// into another, people see its titles twice, and may have gone on
// watching the new ones. What they did there is kept, and so is what they
// did before.
func TestAFolderTakenOutWhoseCopySomeoneWatched(t *testing.T) {
	emptied := func(t *testing.T) (e *env, w watched, first, second, copied int64, episodes map[string]int64) {
		e = newEnv(t, "shows")
		first = e.lib.Roots[0].ID
		second, more := e.folder()
		w = e.watch("Tidewater")
		rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
		e.drained()
		e.scan()
		episodes = map[string]int64{}
		for _, it := range e.items() {
			if it.RootID == second {
				copied = it.ID
			}
		}
		for _, it := range e.items() {
			if it.Type == "episode" && it.SeriesID == copied {
				episodes[fmt.Sprintf("S%02dE%02d", it.Season, it.Episode)] = it.ID
			}
		}
		if copied == 0 || len(episodes) != 3 {
			t.Fatalf("the new series: %d with %v", copied, episodes)
		}
		return e, w, first, second, copied, episodes
	}

	// One new episode was played, by someone else: the watched series takes
	// its folder all the same, with its place on My list and its match, and
	// each person has what they did.
	t.Run("an episode", func(t *testing.T) {
		e, w, first, second, _, episodes := emptied(t)
		other := e.another()
		file := itemOf(e.items(), episodes["S01E02"]).FileIDs[0]
		if _, err := e.db.SaveProgress(context.Background(), other, db.Progress{ItemID: episodes["S01E02"], FileID: file, PositionMS: 60_000, At: 9}, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
		e.takeOut(first)
		if _, err := e.db.SweepGone(context.Background(), 1<<62); err != nil {
			t.Fatal(err)
		}
		e.same(w, second, "with the folder taken out")
		id := e.byNumber()["S01E12"]
		got := e.state(other, id)
		if got.PositionMS != 60_000 || got.Played || got.FileID != itemOf(e.items(), id).FileIDs[0] {
			t.Errorf("the other person is at %+v, want at 60000 of the file that is there", got)
		}
	})

	// Every new episode was played by someone else, and again marked as not
	// played, which leaves a row that says nothing.
	for _, undone := range []bool{false, true} {
		t.Run(fmt.Sprintf("every episode, undone %v", undone), func(t *testing.T) {
			e, w, first, second, copied, _ := emptied(t)
			other := e.another()
			for _, played := range []bool{true, false} {
				if !played && !undone {
					break
				}
				if _, err := e.db.MarkPlayed(context.Background(), other, []int64{copied}, played, 9, db.AllAccess()); err != nil {
					t.Fatal(err)
				}
			}
			e.takeOut(first)
			if _, err := e.db.SweepGone(context.Background(), 1<<62); err != nil {
				t.Fatal(err)
			}
			e.same(w, second, "with the folder taken out")
			if got := e.marks(other); (len(got) == 3) == undone {
				t.Errorf("the other person played %v", got)
			}
		})
	}

	// The new series was put on My list, later and by someone else too, who
	// chose its tracks: all of that is the watched series' now.
	t.Run("the series", func(t *testing.T) {
		e, w, first, second, copied, _ := emptied(t)
		other := e.another()
		e.list(w.user, copied, 9)
		e.list(other, copied, 8)
		if err := e.db.SetItemPrefs(context.Background(), other, copied, db.Prefs{AudioLang: "ja", SubMode: "off"}, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
		e.takeOut(first)
		got := byTitle(e.items(), "series", "Tidewater")
		if got == nil || got.ID != w.series || got.RootID != second || e.listed(w.user, w.series) != 9 || e.listed(other, w.series) != 8 {
			t.Fatalf("the series: %+v, on My list since %d and %d; want %d, since 9 and 8", got, e.listed(w.user, w.series), e.listed(other, w.series), w.series)
		}
		if !maps.Equal(e.marks(w.user), w.played) {
			t.Errorf("played %v, want %v", e.marks(w.user), w.played)
		}
		if p := e.tracks(other, w.series); p.AudioLang != "ja" {
			t.Errorf("the other person's tracks: %+v, want Japanese", p)
		}
	})

	// The new series was matched by hand, which is the later word: it keeps
	// its folder and its match, and is given the rest.
	t.Run("the series, matched by hand", func(t *testing.T) {
		e, w, first, second, copied, _ := emptied(t)
		if _, err := e.db.SetOverride(context.Background(), copied, db.Override{Provider: "tmdb", Value: "9"}, 9); err != nil {
			t.Fatal(err)
		}
		e.scan()
		e.takeOut(first)
		got := byTitle(e.items(), "series", "Tidewater")
		if got == nil || got.ID != copied || got.RootID != second || e.listed(w.user, copied) != 7 {
			t.Fatalf("the series: %+v, on My list since %d; want the new one, %d, since 7", got, e.listed(w.user, copied), copied)
		}
		now := e.byNumber()
		if marks := e.marks(w.user); len(now) != 3 || now["S01E01"] == 0 || len(marks) != 3 {
			t.Errorf("the episodes are %v, played %v; want the three, as the new match numbers them, played", now, marks)
		}
	})

	// A film that one person is watching again at the new place is the film
	// they listed, and they go on from where they are: it is not played
	// while they do, as when they start any film again.
	t.Run("a film", func(t *testing.T) {
		e := newEnv(t, "movies")
		first := e.lib.Roots[0].ID
		second, more := e.folder()
		e.put("Salt Road (2005)/Salt Road (2005).mkv")
		e.scan()
		e.probed()
		user := e.user()
		film := e.items()[0].ID
		e.playAll(user)
		e.list(user, film, 7)
		rename(t, filepath.Join(e.root, "Salt Road (2005)"), filepath.Join(more, "Salt Road (2005)"))
		e.drained()
		e.scan()
		for _, it := range e.items() {
			if it.RootID == second {
				if _, err := e.db.SaveProgress(context.Background(), user, db.Progress{ItemID: it.ID, FileID: it.FileIDs[0], PositionMS: 60_000, At: 90}, db.AllAccess()); err != nil {
					t.Fatal(err)
				}
			}
		}
		e.takeOut(first)
		it := e.items()
		if len(it) != 1 || it[0].ID != film || e.listed(user, film) != 7 {
			t.Fatalf("%+v, on My list since %d: want film %d, since 7", it, e.listed(user, film), film)
		}
		if got := e.state(user, film); got.Played || got.PlayCount != 1 || got.PositionMS != 60_000 || got.FileID != it[0].FileIDs[0] || got.LastPlayedAt != 90 {
			t.Errorf("the state is %+v, want one play, and 60000 of the next", got)
		}
	})
}

// another makes one more person.
func (e *env) another() int64 {
	e.t.Helper()
	u, err := e.db.CreateUser(context.Background(), "mara", nil, false, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

// state is a person's watch state of an item.
func (e *env) state(user, item int64) db.State {
	e.t.Helper()
	s, err := e.db.StatesOf(context.Background(), user, []int64{item}, db.AllAccess())
	if err != nil {
		e.t.Fatal(err)
	}
	return s[item]
}

func itemOf(items []db.ItemSummary, id int64) db.ItemSummary {
	it, _ := byID(items, id)
	return it
}

// TestAFolderTakenOutWhoseTitleGrewSince: a file came to the title where
// its files are now, before the folder was taken out: a new episode, a
// better version, or what had always been on that disk. The watched title
// takes the folder all the same.
func TestAFolderTakenOutWhoseTitleGrewSince(t *testing.T) {
	series := func(t *testing.T, before, after func(e *env, more string)) (*env, watched) {
		e := newEnv(t, "shows")
		first := e.lib.Roots[0].ID
		second, more := e.folder()
		w := e.watch("Tidewater")
		before(e, more)
		e.scan()
		rename(t, filepath.Join(e.root, "Tidewater", "Season 01"), filepath.Join(more, "Tidewater", "Season 01"))
		e.drained()
		e.scan()
		after(e, more)
		e.scan()
		e.probed()
		e.takeOut(first)
		got := byTitle(e.items(), "series", "Tidewater")
		if got == nil || got.ID != w.series || got.RootID != second || e.listed(w.user, w.series) != 7 {
			t.Fatalf("the series: %+v, on My list since %d; want %d in folder %d, since 7", got, e.listed(w.user, w.series), w.series, second)
		}
		if !maps.Equal(e.marks(w.user), w.played) {
			t.Errorf("played %v, want %v", e.marks(w.user), w.played)
		}
		return e, w
	}
	nothing := func(*env, string) {}
	t.Run("a new episode", func(t *testing.T) {
		e, _ := series(t, nothing, func(e *env, more string) { e.putIn(more, "Tidewater/Season 01/Tidewater S01E04.mkv") })
		if now := e.byNumber(); len(now) != 4 || now["S01E14"] == 0 {
			t.Errorf("the episodes are %v, want four, as the match numbers them", now)
		}
	})
	t.Run("a better version of an episode", func(t *testing.T) {
		e, w := series(t, nothing, func(e *env, more string) {
			os.Remove(filepath.Join(more, "Tidewater/Season 01/Tidewater S01E03.mkv"))
			e.putIn(more, "Tidewater/Season 01/Tidewater S01E03 2160p.mkv")
		})
		if now := e.byNumber(); len(now) != 3 || !w.played[now["S01E13"]] {
			t.Errorf("the episodes are %v, want the three that were played, %v", now, w.played)
		}
	})
	t.Run("a season that was there before", func(t *testing.T) {
		e, _ := series(t, func(e *env, more string) { e.putIn(more, "Tidewater/Season 02/Tidewater S02E01.mkv") }, nothing)
		if now := e.byNumber(); len(now) != 4 {
			t.Errorf("the episodes are %v, want four", now)
		}
	})
	t.Run("a version of a film", func(t *testing.T) {
		e := newEnv(t, "movies")
		first := e.lib.Roots[0].ID
		_, more := e.folder()
		e.put("Salt Road (2005)/Salt Road (2005).mkv")
		e.scan()
		e.probed()
		user := e.user()
		film := e.items()[0].ID
		e.playAll(user)
		e.list(user, film, 7)
		rename(t, filepath.Join(e.root, "Salt Road (2005)"), filepath.Join(more, "Salt Road (2005)"))
		e.drained()
		e.scan()
		e.putIn(more, "Salt Road (2005)/Salt Road (2005) - 2160p.mkv")
		e.scan()
		e.probed()
		e.takeOut(first)
		if it := e.items(); len(it) != 1 || it[0].ID != film || len(it[0].FileIDs) != 2 || !e.marks(user)[film] || e.listed(user, film) != 7 {
			t.Errorf("%+v, played %v, on My list since %d: want film %d with two versions", it, e.marks(user), e.listed(user, film), film)
		}
	})
}

// TestAFolderTakenOutAfterALongUpgrade: more episodes than a build may
// make go have better versions where they are now, and the moved files are
// deleted there. The titles that the copies made go, and that holds
// nothing: no folder is refused for what it asks to go.
func TestAFolderTakenOutAfterALongUpgrade(t *testing.T) {
	e := newEnv(t, "shows")
	first := e.lib.Roots[0].ID
	second, more := e.folder()
	name := func(i int) string { return fmt.Sprintf("Tidewater/Season 01/Tidewater S01E%02d", i) }
	for i := 1; i <= 15; i++ {
		e.put(name(i) + ".mkv")
	}
	e.scan()
	e.probed()
	user := e.user()
	played := e.playAll(user)
	rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.drained()
	e.scan()
	e.probed()
	for i := 1; i <= 14; i++ {
		if err := os.Remove(filepath.Join(more, name(i)+".mkv")); err != nil {
			t.Fatal(err)
		}
		e.putIn(more, name(i)+" 2160p.mkv")
	}
	e.scan()
	e.probed()
	e.takeOut(first)
	if got := byTitle(e.items(), "series", "Tidewater"); got == nil || got.RootID != second || len(e.byNumber()) != 15 || !maps.Equal(e.marks(user), played) {
		t.Errorf("the series %+v with %d episodes, %d played; want 15, all played", got, len(e.byNumber()), len(e.marks(user)))
	}
}

// TestAFolderTakenOutWhoseCopiesWereNeverRead: the files were found where
// they were moved to, and moved on before anything read them. Each is
// known by its size and its name.
func TestAFolderTakenOutWhoseCopiesWereNeverRead(t *testing.T) {
	e := newEnv(t, "shows")
	first := e.lib.Roots[0].ID
	second, more := e.folder()
	w := e.watch("Tidewater")
	rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.drained()
	e.scan()
	rename(t, filepath.Join(more, "Tidewater"), filepath.Join(more, "shelf", "Tidewater"))
	lib, f, err := Change(context.Background(), e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{first}}, scan.FindCopies, 5)
	if err != nil || f.Files != 3 {
		t.Fatalf("what followed: %+v (%v)", f, err)
	}
	e.lib = lib
	e.scan()
	if _, err := e.db.SweepGone(context.Background(), 1<<62); err != nil {
		t.Fatal(err)
	}
	e.same(w, second, "moved on before it was read")
}

// TestAFolderTakenOutWithTwoFilmsPutTogether: two versions of a film were
// two films, and were put into one folder on the way. What was watched of
// the one that goes is the other's.
func TestAFolderTakenOutWithTwoFilmsPutTogether(t *testing.T) {
	e := newEnv(t, "movies")
	first := e.lib.Roots[0].ID
	_, more := e.folder()
	one, two := "Salt Road (2005) 1080p/Salt Road (2005).mkv", "Salt Road (2005) 2160p/Salt Road (2005) - 2160p.mkv"
	e.put(one)
	e.scan()
	e.put(two)
	e.scan()
	e.probed()
	user, other := e.user(), e.another()
	for _, it := range e.items() {
		who := user
		if it.PathKey == filepath.Dir(two) {
			who = other
		}
		e.list(who, it.ID, 7)
		if _, err := e.db.MarkPlayed(context.Background(), who, []int64{it.ID}, true, 5, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{one, two} {
		rename(t, filepath.Join(e.root, f), filepath.Join(more, "Salt Road (2005)", filepath.Base(f)))
	}
	e.drained()
	e.scan()
	e.takeOut(first)
	it := e.items()
	if len(it) != 1 || len(it[0].FileIDs) != 2 {
		t.Fatalf("%+v, want one film with two versions", it)
	}
	for _, who := range []int64{user, other} {
		if !e.marks(who)[it[0].ID] || e.listed(who, it[0].ID) != 7 {
			t.Errorf("person %d: played %v, on My list since %d", who, e.marks(who), e.listed(who, it[0].ID))
		}
	}
}

// TestAFolderTakenOutWithIdenticalFiles: of two files with the same bytes,
// the one that was watched comes first, and each goes to the copy that has
// its name.
func TestAFolderTakenOutWithIdenticalFiles(t *testing.T) {
	two := func(t *testing.T, kind, a, b string) (e *env, user int64, ids map[string]int64) {
		e = newEnv(t, kind)
		e.put(a)
		copyTree(t, filepath.Join(e.root, filepath.Dir(a)), filepath.Join(e.root, filepath.Dir(b)))
		if err := os.Rename(filepath.Join(e.root, filepath.Dir(b), filepath.Base(a)), filepath.Join(e.root, b)); err != nil {
			t.Fatal(err)
		}
		e.scan()
		e.probed()
		ids = map[string]int64{}
		for _, it := range e.items() {
			ids[it.Title+" in "+filepath.Dir(it.PathKey)] = it.ID
		}
		return e, e.user(), ids
	}
	t.Run("one was moved", func(t *testing.T) {
		e, user, ids := two(t, "movies", "Inbox/Salt Road (2005)/Salt Road (2005).mkv", "Shelf/Salt Road (2005)/Salt Road (2005).mkv")
		first := e.lib.Roots[0].ID
		_, more := e.folder()
		film := ids["Salt Road in Shelf"]
		if _, err := e.db.MarkPlayed(context.Background(), user, []int64{film}, true, 5, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
		e.list(e.another(), ids["Salt Road in Inbox"], 8)
		e.list(user, film, 7)
		copyTree(t, filepath.Join(e.root, "Shelf"), filepath.Join(more, "Shelf"))
		e.drained()
		e.scan()
		e.takeOut(first)
		it := e.items()
		if len(it) != 1 || !e.marks(user)[it[0].ID] || e.listed(user, it[0].ID) != 7 {
			t.Fatalf("%+v: want one film, played and on My list", it)
		}
	})
	for _, kind := range []string{"movies", "videos", "movies, to a disk that is away now"} {
		t.Run("both were moved, "+kind, func(t *testing.T) {
			kind, _, away := strings.Cut(kind, ",")
			e, user, _ := two(t, kind, "Alpha (2001)/Alpha (2001).mkv", "Beta (2002)/Beta (2002).mkv")
			first := e.lib.Roots[0].ID
			_, more := e.folder()
			var alpha db.ItemSummary
			for _, it := range e.items() {
				if filepath.Dir(it.PathKey) == "Alpha (2001)" || it.PathKey == "Alpha (2001)" {
					alpha = it
				}
			}
			if _, err := e.db.MarkPlayed(context.Background(), user, []int64{alpha.ID}, true, 5, db.AllAccess()); err != nil {
				t.Fatal(err)
			}
			for _, n := range []string{"Alpha (2001)", "Beta (2002)"} {
				rename(t, filepath.Join(e.root, n), filepath.Join(more, n))
			}
			e.drained()
			e.scan()
			if away {
				e.probed()
				rename(t, more, more+" away")
				lib, f, err := Change(context.Background(), e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{first}}, scan.FindCopies, 5)
				if err != nil || f.Files != 2 {
					t.Fatalf("what followed: %+v (%v), want both", f, err)
				}
				e.lib = lib
			} else {
				e.takeOut(first)
			}
			if got := itemOf(e.items(), alpha.ID); got.Title != alpha.Title || len(e.items()) != 2 || !e.marks(user)[alpha.ID] {
				t.Errorf("the watched one is %+v, was %q", got, alpha.Title)
			}
		})
	}
}

// TestAFolderTakenOutWithAMovedOne: in the call that takes the folder
// out, the one that its files went to is given its new path. The files are
// not probed yet, and are read where they are.
func TestAFolderTakenOutWithAMovedOne(t *testing.T) {
	e := newEnv(t, "shows")
	first := e.lib.Roots[0].ID
	second, more := e.folder()
	w := e.watch("Tidewater")
	rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.drained()
	e.scan()
	rename(t, more, more+" now")
	lib, f, err := Change(context.Background(), e.db, e.lib.ID,
		db.LibraryChange{RemoveRoots: []int64{first}, MoveRoots: []db.RootMove{{ID: second, Path: more + " now"}}}, scan.FindCopies, 5)
	if err != nil || f.Files != 3 {
		t.Fatalf("what followed: %+v (%v)", f, err)
	}
	e.lib = lib
	e.scan()
	if _, err := e.db.SweepGone(context.Background(), 1<<62); err != nil {
		t.Fatal(err)
	}
	e.same(w, second, "with the other folder moved")
}

// TestAFolderTakenOutForAnotherLibrarysTitle: what the title's copy in
// another library is there stays as it is where it says more: a match,
// against a title that was left unmatched, and a library that reads the
// file as a film comes before one that reads it as a home video.
func TestAFolderTakenOutForAnotherLibrarysTitle(t *testing.T) {
	const film = "Salt Road (2005)"
	ctx := context.Background()
	t.Run("matched there", func(t *testing.T) {
		a := newEnv(t, "movies")
		first := a.lib.Roots[0].ID
		a.folder()
		b := a.library("Other", "movies")
		a.put(film + "/" + film + ".mkv")
		a.scan()
		a.probed()
		user := a.user()
		a.playAll(user)
		if _, err := a.db.SetOverride(ctx, a.items()[0].ID, db.Override{Provider: "none"}, 1); err != nil {
			t.Fatal(err)
		}
		a.scan()
		copyTree(t, filepath.Join(a.root, film), filepath.Join(b.root, film+" [tmdbid-77]"))
		b.scan()
		there := b.items()[0].ID
		a.takeOut(first, b)
		it := b.items()
		if m, err := b.db.MatchOf(ctx, it[0].ID, db.AllAccess()); err != nil || it[0].ID != there || m.State != "matched" || !b.marks(user)[there] {
			t.Errorf("%+v, %+v (%v), played %v: want the matched film %d, played", it, m, err, b.marks(user), there)
		}
	})
	t.Run("a home video there", func(t *testing.T) {
		a := newEnv(t, "movies")
		first := a.lib.Roots[0].ID
		a.folder()
		b := a.library("Archive", "movies")
		c := a.library("Home", "videos")
		a.put(film + "/" + film + ".mkv")
		a.scan()
		a.probed()
		user := a.user()
		id := a.items()[0].ID
		a.playAll(user)
		copyTree(t, filepath.Join(a.root, film), filepath.Join(c.root, film))
		rename(t, filepath.Join(a.root, film), filepath.Join(b.root, film))
		a.drained()
		for _, e := range []*env{a, b, c} {
			e.scan()
		}
		a.takeOut(first, b, c)
		if it := b.items(); len(it) != 1 || it[0].ID != id || !b.marks(user)[id] || len(c.items()) != 1 {
			t.Errorf("%+v, played %v: want film %d in the films' library", it, b.marks(user), id)
		}
	})
}

// TestAFolderTakenOutWhileItsTitlesWaitInIt: a scan has found the files
// where they are now, and the titles are in the folder still: a build
// that lets them follow is held, or has not run yet.
func TestAFolderTakenOutWhileItsTitlesWaitInIt(t *testing.T) {
	ctx := context.Background()
	t.Run("held", func(t *testing.T) {
		e := newEnv(t, "movies")
		first := e.lib.Roots[0].ID
		_, more := e.folder()
		keep(t, e.root)
		films := e.films("films", 4)
		e.probed()
		user := e.user()
		played := e.playAll(user)
		e.putIn(more, "films/stray.mkv")
		e.scan()
		rename(t, filepath.Join(e.root, "films"), filepath.Join(more, "films", "x"))
		moved, err := os.ReadDir(filepath.Join(more, "films", "x"))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range moved {
			rename(t, filepath.Join(more, "films", "x", d.Name()), filepath.Join(more, "films", d.Name()))
		}
		e.scan()
		before := e.seq()
		if _, _, err := Change(ctx, e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{first}}, scan.FindCopies, 5); !errors.Is(err, db.ErrFollowHeld) && !errors.Is(err, db.ErrFollowAstray) {
			t.Fatalf("taking the folder out: %v, want it refused", err)
		}
		if e.seq() != before || !maps.Equal(e.marks(user), played) {
			t.Fatalf("refused, and yet: played %v, sequence %d, was %d", e.marks(user), e.seq(), before)
		}
		os.Remove(filepath.Join(more, "films", "stray.mkv"))
		e.scan()
		e.letGoOfMissing()
		e.takeOut(first)
		if now := titled(e.items(), "movie"); !maps.Equal(now, films) || !maps.Equal(e.marks(user), played) {
			t.Errorf("the films are %v, played %v; want %v, all played", now, e.marks(user), films)
		}
	})
	t.Run("not built yet", func(t *testing.T) {
		e := newEnv(t, "shows")
		first := e.lib.Roots[0].ID
		second, more := e.folder()
		w := e.watch("Tidewater")
		rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
		built := e.s.Built
		e.s.Built = func(ctx context.Context, id int64, scope db.Scope, allow db.Allowed) error {
			e.s.Built = built
			lib, f, err := Change(ctx, e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{first}}, scan.FindCopies, 5)
			if err != nil || f.Files != 3 {
				t.Fatalf("what followed: %+v (%v)", f, err)
			}
			e.lib = lib
			return built(ctx, id, scope, allow)
		}
		e.scan()
		if _, err := e.db.SweepGone(ctx, 1<<62); err != nil {
			t.Fatal(err)
		}
		e.same(w, second, "taken out between the scan and the build")
	})
}

// TestAFolderTakenOutWhoseMovedFilesAreMissing: a scan found the files of
// a series where they were moved to, no build has run since, and the next
// scan does not find them there. The title is in the folder still when it
// is taken out. It is kept with its missing files at the folder they were
// moved to, as it is when a build runs between the two scans, and has
// everything back once the files are.
func TestAFolderTakenOutWhoseMovedFilesAreMissing(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	first := e.lib.Roots[0].ID
	second, more := e.folder()
	keep(t, e.root)
	keep(t, more)
	w := e.watch("Tidewater")
	rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	built := e.s.Built
	e.s.Built = func(context.Context, int64, db.Scope, db.Allowed) error { return nil }
	e.scan()
	elsewhere := filepath.Join(t.TempDir(), "Tidewater")
	rename(t, filepath.Join(more, "Tidewater"), elsewhere)
	e.scan()
	e.s.Built = built
	if all, missing := e.files(); missing != 3 {
		t.Fatalf("%d of %d files are missing, want the 3 that were moved twice", missing, all)
	}
	e.takeOut(first)
	if _, err := e.db.SweepGone(ctx, 1<<62); err != nil {
		t.Fatal(err)
	}
	rename(t, elsewhere, filepath.Join(more, "Tidewater"))
	e.scan()
	e.same(w, second, "taken out while its files were missing where they went")
}

// TestAFolderTakenOutWaitsForNoOtherBuild: taking a folder out waits for
// its own library's build, which may have read the files of the folder
// already, and for those of the libraries that its titles follow into. It
// waits for no other.
func TestAFolderTakenOutWaitsForNoOtherBuild(t *testing.T) {
	setup := func(t *testing.T) (e, other, third *env, user int64, played map[int64]bool) {
		e = newEnv(t, "movies")
		e.folder()
		other, third = e.library("Other", "movies"), e.library("Third", "movies")
		e.films("films", 3)
		e.probed()
		user = e.user()
		return e, other, third, user, e.playAll(user)
	}
	locked := func(t *testing.T, e *env, libs ...*env) func() {
		t.Helper()
		var all []func()
		for _, l := range libs {
			unlock, err := e.db.LockBuild(context.Background(), l.lib.ID)
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, unlock)
		}
		return func() {
			for _, f := range all {
				f()
			}
		}
	}
	change := func(e *env, wait time.Duration) (db.Followed, error) {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		_, f, err := Change(ctx, e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{e.lib.Roots[0].ID}}, scan.FindCopies, 5)
		return f, err
	}
	t.Run("nothing follows", func(t *testing.T) {
		e, other, third, _, _ := setup(t)
		unlock := locked(t, e, e)
		if f, err := change(e, 300*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) || len(e.items()) != 3 {
			t.Fatalf("while it is being built: %+v (%v), %d films left, want it to wait", f, err, len(e.items()))
		}
		unlock()
		defer locked(t, e, other, third)()
		if f, err := change(e, 10*time.Second); err != nil || f.Files != 0 || len(e.items()) != 0 {
			t.Fatalf("with the other libraries being built: %+v (%v), %d films left", f, err, len(e.items()))
		}
	})
	t.Run("its films follow", func(t *testing.T) {
		e, other, third, user, played := setup(t)
		rename(t, filepath.Join(e.root, "films"), filepath.Join(other.root, "films"))
		e.drained()
		e.scan()
		other.scan()
		other.probed()
		for _, l := range []*env{e, other} {
			unlock := locked(t, e, l)
			if f, err := change(e, 300*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("with %s being built: %+v (%v), want it to wait", l.lib.Name, f, err)
			}
			unlock()
		}
		if got := e.marks(user); !maps.Equal(got, played) {
			t.Fatalf("played %v, were %v", got, played)
		}
		defer locked(t, e, third)()
		if f, err := change(e, 10*time.Second); err != nil || f.Files != 3 || !reflect.DeepEqual(f.Libraries, []int64{other.lib.ID}) {
			t.Fatalf("with a third library being built: %+v (%v), want the 3 films to follow", f, err)
		}
		if got := other.marks(user); !maps.Equal(got, played) || len(other.items()) != 3 {
			t.Errorf("played %v, were %v, %d films in the other library", got, played, len(other.items()))
		}
	})
}

// tracks is a person's own track choice for a series, if they made one.
func (e *env) tracks(user, series int64) db.Prefs {
	e.t.Helper()
	levels, err := e.db.PrefLevels(context.Background(), user, db.PrefsAt{Series: series}, db.AllAccess())
	if err != nil {
		e.t.Fatal(err)
	}
	if levels[0].Level != db.LevelSeries {
		return db.Prefs{}
	}
	return levels[0].Prefs
}

// season is the id of a season of a series, by its number.
func (e *env) season(series int64, n int) int64 {
	e.t.Helper()
	for _, it := range e.items() {
		if it.Type == "season" && it.SeriesID == series && it.Season == n {
			return it.ID
		}
	}
	e.t.Fatalf("no season %d of series %d", n, series)
	return 0
}

// TestAFolderTakenOutWithWhatSomeoneTookBack: of a title and the one that
// its copies made, a person listed and took off My list, or chose tracks
// for and reset, one or the other. What they did last holds, also where
// the title goes to another library, which stamps what hangs on it, or had
// gone to one before.
func TestAFolderTakenOutWithWhatSomeoneTookBack(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name            string
		old, new        string // what is done with each, in order: "on" and "off"
		newFirst, holds bool
		by              string // whose track choice holds
	}{
		{name: "the copies' listed and taken off", old: "on", new: "on off"},
		{name: "the title's taken off after the copies' was listed", old: "on off", new: "on", newFirst: true},
		{name: "the title's listed after the copies' was taken off", old: "on", new: "on off", newFirst: true, holds: true, by: "old"},
		{name: "the copies' listed after the title's was taken off", old: "on off", new: "on", holds: true, by: "new"},
		{name: "the copies' after the title's", old: "on", new: "on", holds: true, by: "new"},
	} {
		for _, to := range []string{"another folder", "another library", "another library, and came from one"} {
			if to == "another library, and came from one" && (c.by != "new" || c.old == "on") {
				// The stamp of a title that is listed when it moves says no
				// more when that was.
				continue
			}
			t.Run(c.name+", to "+to, func(t *testing.T) {
				e := newEnv(t, "shows")
				_, more := e.folder()
				now := e
				if to != "another folder" {
					now = e.library("Other", "shows")
					more = now.root
				}
				keep(t, e.root)
				for _, f := range []string{"Tidewater S01E01.mkv", "Tidewater S01E02.mkv"} {
					e.put("Tidewater/Season 01/" + f)
				}
				e.scan()
				e.probed()
				user := e.user()
				old := byTitle(e.items(), "series", "Tidewater").ID
				copyTree(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
				e.scan()
				now.scan()
				now.probed()
				var made int64
				for _, it := range now.items() {
					if it.Type == "series" && it.ID != old {
						made = it.ID
					}
				}
				if made == 0 {
					t.Fatalf("no series of the copies: %+v", now.items())
				}
				do := func(id int64, what, lang string) {
					for _, w := range strings.Fields(what) {
						if err := e.db.SetListed(ctx, user, id, w == "on", 7, db.AllAccess()); err != nil {
							t.Fatal(err)
						}
						p := db.Prefs{AudioLang: lang, SubMode: "off"}
						if w == "off" {
							p = db.Prefs{}
						}
						if err := e.db.SetItemPrefs(ctx, user, id, p, db.AllAccess()); err != nil {
							t.Fatal(err)
						}
					}
				}
				if c.newFirst {
					do(made, c.new, "new")
					do(old, c.old, "old")
				} else {
					do(old, c.old, "old")
					do(made, c.new, "new")
				}
				from := e
				if to == "another library, and came from one" {
					from = e.library("Third", "shows")
					rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(from.root, "Tidewater"))
					from.scan()
					e.scan()
					from.folder()
					from.lib, _ = e.db.Library(ctx, from.lib.ID, db.AllAccess())
				}
				from.drained()
				from.scan()
				if now == from {
					from.takeOut(from.lib.Roots[0].ID)
				} else {
					from.takeOut(from.lib.Roots[0].ID, now)
				}
				s := byTitle(now.items(), "series", "Tidewater")
				if s == nil {
					t.Fatalf("no series: %+v", now.items())
				}
				if got := e.listed(user, s.ID) != 0; got != c.holds {
					t.Errorf("on My list: %v, want %v", got, c.holds)
				}
				if got := e.tracks(user, s.ID); got.AudioLang != c.by {
					t.Errorf("track choices: %+v, want %q", got, c.by)
				}
			})
		}
	}
}

// TestAFolderTakenOutWithAnotherTitleTakenOff: two films are put into one
// folder and are one film there. That someone took the one off My list
// last does not take the other off.
func TestAFolderTakenOutWithAnotherTitleTakenOff(t *testing.T) {
	e := newEnv(t, "movies")
	first := e.lib.Roots[0].ID
	_, more := e.folder()
	films := map[string]string{"Glass Harbor": "Glass Harbor (2002)/Glass Harbor (2002).mkv", "Paper Relay": "Paper Relay (2001)/Paper Relay (2001).mkv"}
	for _, f := range films {
		e.put(f)
	}
	e.scan()
	e.probed()
	user := e.user()
	e.list(user, byTitle(e.items(), "movie", "Paper Relay").ID, 7)
	off := byTitle(e.items(), "movie", "Glass Harbor").ID
	e.list(user, off, 8)
	if err := e.db.SetListed(context.Background(), user, off, false, 9, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
	for _, f := range films {
		rename(t, filepath.Join(e.root, f), filepath.Join(more, "Paper Relay (2001)", filepath.Base(f)))
	}
	e.drained()
	e.scan()
	e.takeOut(first)
	it := e.items()
	if len(it) != 1 || e.listed(user, it[0].ID) != 7 {
		t.Fatalf("%+v: want one film, on My list since 7", it)
	}
}

// TestAFolderTakenOutWhoseTitlesGoAstray: where the files are now they are
// not read as the titles they were: a stray video lies beside them, so
// that the folder that holds them is one film, or one series with a
// version of an episode from each; or episodes lie in no folder of their
// own and make nothing. They were never titles there, so no build was
// held. The folder is not taken out, and nothing is changed; once that is
// put right, it is.
func TestAFolderTakenOutWhoseTitlesGoAstray(t *testing.T) {
	for _, c := range []struct {
		name, kind string
		files      []string // in the folder that is taken out
		to         string   // where they are moved to
		stray      string
		watched    int // how many of the titles, 0 for all
	}{
		{name: "films", kind: "movies", files: []string{"films/Film 1 (1981)/Film 1 (1981).mkv", "films/Film 2 (1982)/Film 2 (1982).mkv",
			"films/Film 3 (1983)/Film 3 (1983).mkv"}, stray: "films/stray.mkv"},
		{name: "films, one watched", kind: "movies", files: []string{"films/Film 1 (1981)/Film 1 (1981).mkv", "films/Film 2 (1982)/Film 2 (1982).mkv",
			"films/Film 3 (1983)/Film 3 (1983).mkv"}, stray: "films/stray.mkv", watched: 1},
		{name: "series", kind: "shows", files: []string{"TV/Alpha/Season 01/Alpha S01E01.mkv", "TV/Beta/Season 01/Beta S01E01.mkv",
			"TV/Gamma/Season 01/Gamma S01E01.mkv"}, stray: "TV/stray S01E09.mkv"},
		{name: "loose episodes", kind: "shows", files: []string{"Alpha/Season 01/Alpha S01E01.mkv", "Alpha/Season 01/Alpha S01E02.mkv"}, to: "."},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t, c.kind)
			first := e.lib.Roots[0].ID
			_, more := e.folder()
			for _, f := range c.files {
				e.put(f)
			}
			e.scan()
			e.probed()
			user := e.user()
			for i, it := range e.items() {
				if it.Type != "season" && it.Type != "episode" {
					e.list(user, it.ID, 7)
				}
				if c.watched == 0 || i >= len(e.items())-c.watched {
					if _, err := e.db.MarkPlayed(ctx, user, []int64{it.ID}, true, 5, db.AllAccess()); err != nil {
						t.Fatal(err)
					}
				}
			}
			was, played := e.items(), e.marks(user)
			for _, f := range c.files {
				to := f
				if c.to != "" {
					to = filepath.Join(c.to, filepath.Base(f))
				}
				rename(t, filepath.Join(e.root, f), filepath.Join(more, to))
			}
			if c.stray != "" {
				e.putIn(more, c.stray)
			}
			e.drained()
			e.scan()
			before := e.seq()
			if _, _, err := Change(ctx, e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{first}}, scan.FindCopies, 5); !errors.Is(err, db.ErrFollowAstray) {
				t.Fatalf("taking the folder out: %v, want that its titles go astray", err)
			}
			if e.seq() != before || !maps.Equal(e.marks(user), played) {
				t.Fatalf("refused, and yet: played %v, sequence %d, was %d", e.marks(user), e.seq(), before)
			}
			if c.stray != "" {
				os.Remove(filepath.Join(more, c.stray))
			} else {
				for _, f := range c.files {
					rename(t, filepath.Join(more, c.to, filepath.Base(f)), filepath.Join(more, f))
				}
			}
			e.scan()
			e.letGoOfMissing()
			e.takeOut(first)
			for _, it := range was {
				now := itemOf(e.items(), it.ID)
				if now.Title != it.Title || (now.Type != "season" && now.Type != "episode" && e.listed(user, it.ID) != 7) {
					t.Errorf("%s %q is %+v now", it.Type, it.Title, now)
				}
			}
			if !maps.Equal(e.marks(user), played) {
				t.Errorf("played %v, want %v", e.marks(user), played)
			}
		})
	}
}

// TestAFolderTakenOutWhileItsTitlesCannotFollow: where a build is held
// over the folder that the files were moved to, the titles cannot follow
// them, and the folder is not taken out: nothing at all is changed, and
// nothing is lost. Once the stray video is out of the way, it is.
func TestAFolderTakenOutWhileItsTitlesCannotFollow(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	first := e.lib.Roots[0].ID
	second, more := e.folder()
	e.put("Salt Road (2005)/Salt Road (2005).mkv")
	for i := 1; i <= 4; i++ {
		e.putIn(more, fmt.Sprintf("films/Amber Atlas %d (1969)/Amber Atlas %d (1969).mkv", i, i))
	}
	e.scan()
	e.probed()
	user := e.user()
	film := byTitle(e.items(), "movie", "Salt Road")
	played := e.playAll(user)
	e.list(user, film.ID, 7)

	// A stray video makes the category one title, and that is held.
	e.putIn(more, "films/stray.mkv")
	rename(t, filepath.Join(e.root, "Salt Road (2005)"), filepath.Join(more, "films", "Salt Road (2005)"))
	e.drained()
	e.scan()
	if e.held() == nil {
		t.Fatal("the category is not held")
	}
	before := e.seq()
	if _, _, err := Change(ctx, e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{first}}, scan.FindCopies, 5); !errors.Is(err, db.ErrFollowHeld) {
		t.Fatalf("taking the folder out: %v, want that the build is held", err)
	}
	if !maps.Equal(e.marks(user), played) || e.listed(user, film.ID) != 7 || e.seq() != before {
		t.Fatalf("refused, and yet: played %v, on My list since %d, sequence %d, was %d", e.marks(user), e.listed(user, film.ID), e.seq(), before)
	}
	if lib, _ := e.db.Library(ctx, e.lib.ID, db.AllAccess()); len(lib.Roots) != 2 {
		t.Fatalf("refused, and yet the library has the folders %+v", lib.Roots)
	}

	os.Remove(filepath.Join(more, "films", "stray.mkv"))
	if err := e.db.ApplyScan(ctx, second, db.ScanChanges{}, 1, 0); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.letGoOfMissing()
	e.takeOut(first)
	got := byTitle(e.items(), "movie", "Salt Road")
	if got == nil || got.ID != film.ID || got.RootID != second || !e.marks(user)[film.ID] || e.listed(user, film.ID) != 7 {
		t.Errorf("the film: %+v, played %v, on My list since %d", got, e.marks(user), e.listed(user, film.ID))
	}
}

// letGoOfMissing removes the rows of missing files, as 30 days do, and
// scans.
func (e *env) letGoOfMissing() {
	e.t.Helper()
	for _, r := range e.lib.Roots {
		if err := e.db.ApplyScan(context.Background(), r.ID, db.ScanChanges{}, 1, 1<<62); err != nil {
			e.t.Fatal(err)
		}
	}
	e.scan()
}

// TestAFolderTakenOutWithManyTitles: taking out a folder of more titles
// than a build may make go is not held, whether their files were moved or
// not: the admin asked for it.
func TestAFolderTakenOutWithManyTitles(t *testing.T) {
	e := newEnv(t, "movies")
	first := e.lib.Roots[0].ID
	_, more := e.folder()
	moved := e.films("films", 20)
	left := e.films("more films", 20)
	e.probed()
	user := e.user()
	e.playAll(user)
	rename(t, filepath.Join(e.root, "films"), filepath.Join(more, "films"))
	e.drained()
	e.scan()
	if f := e.takeOut(first); f.Files != 20 {
		t.Fatalf("what followed: %+v, want 20 files", f)
	}
	now := titled(e.items(), "movie")
	if len(now) != 20 || e.held() != nil {
		t.Fatalf("%d films, held %+v; want the 20 that were moved", len(now), e.held())
	}
	marks := e.marks(user)
	for title, id := range now {
		if _, was := left[title]; (was && moved[title] == 0) || moved[title] != id || !marks[id] {
			t.Errorf("%s is %d, was %d, played %v", title, id, moved[title], marks[id])
		}
	}
}

// TestAFolderTakenOutForOneThatIsAway: the files that were moved are
// known in a folder whose disk is not mounted now, or are not where the
// last scan found them, as when they were moved on since. They are not
// lost: the titles follow them to where they were found last, and the
// next scan finds them from there.
func TestAFolderTakenOutForOneThatIsAway(t *testing.T) {
	for _, away := range []string{"its disk is not mounted", "moved on since"} {
		t.Run(away, func(t *testing.T) {
			e := newEnv(t, "shows")
			first := e.lib.Roots[0].ID
			second, more := e.folder()
			w := e.watch("Tidewater")
			rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
			e.drained()
			e.scan()
			e.probed()
			if away == "moved on since" {
				rename(t, filepath.Join(more, "Tidewater"), filepath.Join(more, "shelf", "Tidewater"))
			} else {
				rename(t, more, more+" away")
				os.MkdirAll(more, 0o755)
				lib, _ := e.db.Library(context.Background(), e.lib.ID, db.AllAccess())
				e.s.ScanLibrary(context.Background(), lib)
			}
			lib, f, err := Change(context.Background(), e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{first}}, scan.FindCopies, 5)
			if err != nil || f.Files != 3 {
				t.Fatalf("what followed: %+v (%v)", f, err)
			}
			e.lib = lib
			if away != "moved on since" {
				os.Remove(more)
				rename(t, more+" away", more)
			}
			e.scan()
			if _, err := e.db.SweepGone(context.Background(), 1<<62); err != nil {
				t.Fatal(err)
			}
			e.same(w, second, away)
		})
	}
}

// TestAFolderTakenOutWithChoicesForSeasons: of a series and the one that
// its copies made, a person chose tracks for seasons or for the whole. Each
// season keeps its last choice, and a choice for the whole of either ends
// those made before it.
func TestAFolderTakenOutWithChoicesForSeasons(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name          string
		did           string // in order: which series, "1" or "2" of its seasons or "all", and the language, or "-" for a reset
		whole         string
		first, second string
	}{
		{"a season of each", "old:1:ja new:2:fr", "fr", "ja", "fr"},
		{"the same season, the copies' last", "old:1:ja new:1:fr", "fr", "fr", ""},
		{"the same season, the title's last", "new:1:fr old:1:ja", "ja", "ja", ""},
		{"the whole of the copies' last", "old:1:ja old:2:de new:all:fr", "fr", "", ""},
		{"the whole of the title's last", "new:1:fr old:all:ja", "ja", "", ""},
		{"a season after the whole of the other", "old:all:ja new:1:fr", "fr", "fr", ""},
		{"a reset of the whole last", "old:1:ja new:all:fr new:all:-", "", "", ""},
		{"a reset of the whole, and its season, last", "old:1:ja new:2:fr new:all:-", "", "", ""},
		{"a reset of the same season last", "new:1:fr old:1:ja old:1:-", "ja", "", ""},
	} {
		for _, to := range []string{"another folder", "another library"} {
			t.Run(c.name+", to "+to, func(t *testing.T) {
				e := newEnv(t, "shows")
				_, more := e.folder()
				now := e
				if to != "another folder" {
					now = e.library("Other", "shows")
					more = now.root
				}
				keep(t, e.root)
				for _, f := range []string{"Season 01/Tidewater S01E01.mkv", "Season 01/Tidewater S01E02.mkv", "Season 02/Tidewater S02E01.mkv"} {
					e.put("Tidewater/" + f)
				}
				e.scan()
				e.probed()
				user := e.user()
				ids := map[string]int64{}
				series := map[string]int64{"old": byTitle(e.items(), "series", "Tidewater").ID}
				copyTree(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
				e.scan()
				now.scan()
				now.probed()
				for _, it := range append(e.items(), now.items()...) {
					if it.Type == "series" && it.ID != series["old"] {
						series["new"] = it.ID
					}
				}
				for which, id := range series {
					ids[which+":all"] = id
					for n := 1; n <= 2; n++ {
						of := e
						if which == "new" {
							of = now
						}
						ids[fmt.Sprintf("%s:%d", which, n)] = of.season(id, n)
					}
				}
				for _, d := range strings.Fields(c.did) {
					at := strings.LastIndex(d, ":")
					p := db.Prefs{AudioLang: d[at+1:], SubMode: "off"}
					if p.AudioLang == "-" {
						p = db.Prefs{}
					}
					if err := e.db.SetItemPrefs(ctx, user, ids[d[:at]], p, db.AllAccess()); err != nil {
						t.Fatal(d, err)
					}
				}
				e.drained()
				e.scan()
				if now == e {
					e.takeOut(e.lib.Roots[0].ID)
				} else {
					e.takeOut(e.lib.Roots[0].ID, now)
				}
				s := byTitle(now.items(), "series", "Tidewater")
				if s == nil {
					t.Fatalf("no series: %+v", now.items())
				}
				got := []string{e.tracks(user, s.ID).AudioLang}
				for n := 1; n <= 2; n++ {
					var own string
					levels, err := e.db.PrefLevels(ctx, user, db.PrefsAt{Season: now.season(s.ID, n)}, db.AllAccess())
					if err != nil {
						t.Fatal(err)
					}
					if levels[0].Level == db.LevelSeason {
						own = levels[0].AudioLang
					}
					got = append(got, own)
				}
				if want := []string{c.whole, c.first, c.second}; !slices.Equal(got, want) {
					t.Errorf("the series and its seasons: %q, want %q", got, want)
				}
			})
		}
	}
}

// TestAFolderTakenOutWithAChoiceForASeasonAlone: a choice for a season is
// something that a person did with the series, also where the series itself
// has none: it is the one that is kept, and not its copies' that someone
// listed.
func TestAFolderTakenOutWithAChoiceForASeasonAlone(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	_, more := e.folder()
	keep(t, e.root)
	e.put("Tidewater/Season 01/Tidewater S01E01.mkv")
	e.scan()
	e.probed()
	old, user := byTitle(e.items(), "series", "Tidewater").ID, e.user()
	if err := e.db.SetSeasonOnlyPrefs(ctx, user, e.season(old, 1), db.Prefs{AudioLang: "ja", SubMode: "off"}, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
	copyTree(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.scan()
	e.probed()
	for _, it := range e.items() {
		if it.Type == "series" && it.ID != old {
			e.list(user, it.ID, 9)
		}
	}
	e.drained()
	e.scan()
	e.takeOut(e.lib.Roots[0].ID)
	s := byTitle(e.items(), "series", "Tidewater")
	if s == nil || s.ID != old || e.listed(user, old) != 9 {
		t.Fatalf("the series: %+v, want %d, on My list", s, old)
	}
	levels, err := e.db.PrefLevels(ctx, user, db.PrefsAt{Season: e.season(old, 1)}, db.AllAccess())
	if err != nil || levels[0].Level != db.LevelSeason || levels[0].AudioLang != "ja" {
		t.Errorf("the season's tracks: %+v (%v), want Japanese", levels, err)
	}
}
