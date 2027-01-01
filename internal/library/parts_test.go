// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// A title that is moved in parts, with a scan in between
// (docs/06-library-and-metadata.md, section 5, "A title moved in parts";
// D111).

// swept lets the items that went go for good, as 30 days do.
func (e *env) swept() {
	e.t.Helper()
	if _, err := e.db.SweepGone(context.Background(), 1<<62); err != nil {
		e.t.Fatal(err)
	}
}

// TestASeriesMovedInParts: a series that is played, on My list and matched
// by hand with an episode offset is moved one file at a time, by a rename
// or by a copy and a delete, to another folder of its library or to
// another library, with a scan after each step. It is the same series at
// the end: its id, its place on My list, its match, and the numbers that
// the match gives. Which file goes first, and which library is scanned
// first, makes no difference.
func TestASeriesMovedInParts(t *testing.T) {
	for _, c := range []struct {
		name                    string
		copied, library, newest bool // how, where to, and the last file first
		targetFirst             bool // the library it goes to is scanned first
	}{
		{name: "renamed"},
		{name: "renamed, the last first", newest: true},
		{name: "copied and deleted", copied: true},
		{name: "to another library", library: true},
		{name: "to another library, which is scanned first", library: true, targetFirst: true},
		{name: "to another library, copied, the last first", library: true, copied: true, newest: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, "shows")
			at, to, root := e, "", int64(0)
			if c.library {
				at = e.library("Other", "mixed")
				to, root = at.root, at.lib.Roots[0].ID
			} else {
				root, to = e.folder()
			}
			w := e.watch("Tidewater")
			scan := func() {
				t.Helper()
				order := []*env{e}
				if c.library {
					order = append(order, at)
				}
				if c.targetFirst {
					slices.Reverse(order)
				}
				for _, o := range order {
					o.scan()
				}
			}
			files := []int{1, 2, 3}
			if c.newest {
				slices.Reverse(files)
			}
			for i, n := range files {
				f := fmt.Sprintf("Tidewater/Season 01/Tidewater S01E%02d.mkv", n)
				if c.copied {
					os.MkdirAll(filepath.Join(to, filepath.Dir(f)), 0o755)
					copyTree(t, filepath.Join(e.root, f), filepath.Join(to, f))
					scan()
					os.Remove(filepath.Join(e.root, f))
				} else {
					rename(t, filepath.Join(e.root, f), filepath.Join(to, f))
				}
				scan()
				if i < len(files)-1 {
					// Until the last has left, the series is where it was.
					it, ok := byID(e.items(), w.series)
					if !ok || it.RootID != e.lib.Roots[0].ID || e.listed(w.user, w.series) != 7 {
						t.Fatalf("after %d files: the series is %+v, want it where it was", i+1, it)
					}
				}
			}
			at.swept()
			at.same(w, root, c.name)
			at.unchanged(c.name)
			if c.library {
				e.empty(c.name)
			}
		})
	}
}

// TestASeasonAtATimeAsACopyAndADelete: the same for a series of two
// seasons, each copied, scanned, deleted and scanned, as `mv Show/*` does
// it between two file systems, to another library.
func TestASeasonAtATimeAsACopyAndADelete(t *testing.T) {
	a := newEnv(t, "shows")
	b := a.library("Other", "shows")
	user := a.user()
	series, episodes := a.seasons(user)
	ctx := context.Background()
	if err := a.db.SetOverride(ctx, series, db.Override{Provider: "tmdb", Value: "7", EpisodeOffset: 10}, 1); err != nil {
		t.Fatal(err)
	}
	a.scan()
	a.list(user, series, 7)
	want := a.byNumber()
	for s := 1; s <= 2; s++ {
		season := filepath.Join("Tidewater", fmt.Sprintf("Season %02d", s))
		copyTree(t, filepath.Join(a.root, season), filepath.Join(b.root, season))
		b.scan()
		os.RemoveAll(filepath.Join(a.root, season))
		a.scan()
		b.scan()
	}
	b.swept()
	got := byTitle(b.items(), "series", "Tidewater")
	if got == nil || got.ID != series || a.listed(user, series) != 7 || len(b.marks(user)) != len(episodes) {
		t.Fatalf("the series: %+v, on My list since %d, played %v; want series %d, since 7, and %d episodes played",
			got, a.listed(user, series), b.marks(user), series, len(episodes))
	}
	if now := b.byNumber(); !maps.Equal(now, want) || now["S01E11"] == 0 {
		t.Errorf("the episodes are %v, want %v", now, want)
	}
	if m, err := b.db.MatchOf(ctx, series, db.AllAccess()); err != nil || m.State != "manual" {
		t.Errorf("the match is %+v (%v), want the one made by hand", m, err)
	}
	a.empty("moved season by season")
	b.unchanged("moved season by season")
}

// TestAFilmOfTwoFilesMovedOneAtATime: a film of several files, versions or
// parts, moved one file at a time is the film it was, with what people
// watched of it, which is on the film itself.
func TestAFilmOfTwoFilesMovedOneAtATime(t *testing.T) {
	for _, files := range [][]string{
		{"Paper Relay (2001).mkv", "Paper Relay (2001) - Extended.mkv"},
		{"Paper Relay (2001) part1.mkv", "Paper Relay (2001) part2.mkv"},
	} {
		for _, how := range []string{"whole", "one file at a time", "one file at a time, the last first", "one file at a time, copied and deleted"} {
			t.Run(files[1]+" "+how, func(t *testing.T) {
				e := newEnv(t, "movies")
				second, more := e.folder()
				keep(t, e.root)
				for _, f := range files {
					e.put("Paper Relay (2001)/" + f)
				}
				e.scan()
				e.probed()
				user := e.user()
				played := e.playAll(user)
				film := byTitle(e.items(), "movie", "Paper Relay")
				if film == nil || len(film.FileIDs) != 2 || len(played) != 1 {
					t.Fatalf("the film as it was made: %+v, played %v", film, played)
				}
				e.list(user, film.ID, 7)
				from, to := filepath.Join(e.root, "Paper Relay (2001)"), filepath.Join(more, "Paper Relay (2001)")
				if how == "whole" {
					rename(t, from, to)
					e.scan()
				} else {
					order := slices.Clone(files)
					if how == "one file at a time, the last first" {
						slices.Reverse(order)
					}
					for _, f := range order {
						if how == "one file at a time, copied and deleted" {
							os.MkdirAll(to, 0o755)
							copyTree(t, filepath.Join(from, f), filepath.Join(to, f))
							e.scan()
							os.Remove(filepath.Join(from, f))
						} else {
							rename(t, filepath.Join(from, f), filepath.Join(to, f))
						}
						e.scan()
					}
				}
				e.swept()
				got := byTitle(e.items(), "movie", "Paper Relay")
				if got == nil || got.ID != film.ID || got.RootID != second || len(got.FileIDs) != 2 || len(e.items()) != 1 {
					t.Fatalf("the film: %+v of %d items, want film %d of two files in folder %d", got, len(e.items()), film.ID, second)
				}
				if !maps.Equal(e.marks(user), played) || e.listed(user, film.ID) != 7 {
					t.Errorf("played %v, on My list since %d; want %v, since 7", e.marks(user), e.listed(user, film.ID), played)
				}
				e.unchanged(how)
			})
		}
	}
}

// TestASeriesMovedInPartsTwice: the first part is moved on to a third
// folder before the last has left the first, so that the third folder's
// series was split from one that was split from the watched one.
func TestASeriesMovedInPartsTwice(t *testing.T) {
	for _, through := range []bool{false, true} {
		t.Run(fmt.Sprintf("all through the second %v", through), func(t *testing.T) {
			e := newEnv(t, "shows")
			_, more := e.folder()
			third, last := e.folder()
			w := e.watch("Tidewater")
			f := func(n int) string { return fmt.Sprintf("Tidewater/Season 01/Tidewater S01E%02d.mkv", n) }
			step := func(from, to string, n int) {
				t.Helper()
				rename(t, filepath.Join(from, f(n)), filepath.Join(to, f(n)))
				e.scan()
			}
			step(e.root, more, 1)
			step(e.root, more, 2)
			step(more, last, 1)
			if through {
				step(e.root, more, 3)
				step(more, last, 2)
				step(more, last, 3)
			} else {
				step(e.root, last, 3)
				step(more, last, 2)
			}
			e.swept()
			e.same(w, third, "moved through a second folder")
			e.unchanged("moved through a second folder")
		})
	}
}

// TestASeriesMovedInPartsThatSomeoneTook: where something of a person's
// hangs on the series that the first files made, it keeps its folder. The
// watched series goes, as it did before, and is kept for 30 days with what
// hangs on it; its episodes are in the new one.
func TestASeriesMovedInPartsThatSomeoneTook(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"listed", "matched by hand", "tracks chosen", "listed and taken off again"} {
		t.Run(how, func(t *testing.T) {
			e := newEnv(t, "shows")
			second, more := e.folder()
			w := e.watch("Tidewater")
			first := "Tidewater/Season 01/Tidewater S01E01.mkv"
			rename(t, filepath.Join(e.root, first), filepath.Join(more, first))
			e.scan()
			var there int64
			for _, it := range e.items() {
				if it.Type == "series" && it.RootID == second {
					there = it.ID
				}
			}
			var err error
			switch how {
			case "listed":
				e.list(w.user, there, 9)
			case "matched by hand":
				err = e.db.SetOverride(ctx, there, db.Override{Provider: "tmdb", Value: "9"}, 9)
			case "tracks chosen":
				err = e.db.SetSeriesPrefs(ctx, w.user, there, db.Prefs{AudioLang: "ja", SubMode: "off"}, db.AllAccess())
			default:
				e.list(w.user, there, 9)
				err = e.db.SetListed(ctx, w.user, there, false, 10, db.AllAccess())
			}
			if err != nil {
				t.Fatal(err)
			}
			rename(t, filepath.Join(e.root, "Tidewater", "Season 01"), filepath.Join(more, "x"))
			for i := 2; i <= 3; i++ {
				f := fmt.Sprintf("Tidewater S01E%02d.mkv", i)
				rename(t, filepath.Join(more, "x", f), filepath.Join(more, "Tidewater", "Season 01", f))
			}
			e.scan()
			if how == "listed and taken off again" {
				e.swept()
				e.same(w, second, how)
				return
			}
			got := byTitle(e.items(), "series", "Tidewater")
			if got == nil || got.ID != there || !maps.Equal(e.marks(w.user), w.played) || len(e.byNumber()) != 3 {
				t.Fatalf("the series: %+v, played %v, episodes %v; want the new one, %d, with the watched episodes", got, e.marks(w.user), e.byNumber(), there)
			}
			if !slices.ContainsFunc(e.gone(), func(g db.ItemSummary) bool { return g.ID == w.series }) || e.listed(w.user, w.series) != 7 {
				t.Errorf("the watched series is not kept with its place on My list: gone %+v", e.gone())
			}
			e.unchanged(how)
		})
	}
}

// TestASeriesMovedInPartsIntoAnother: a folder that held a series of its
// own, or that the files of two series made, is no part of the one that
// is moved into it: it is numbered as it was, and not by the incoming
// series' match.
func TestASeriesMovedInPartsIntoAnother(t *testing.T) {
	for _, c := range []struct {
		name string
		own  bool // the folder's series was there before
	}{{"which was there", true}, {"which both made", false}} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, "shows")
			_, more := e.folder()
			w := e.watch("Tidewater")
			joined := func(s string) string { return filepath.Join(more, "Joined", s) }
			e.put("Harbor/Season 02/Harbor S02E01.mkv")
			e.put("Harbor/Season 02/Harbor S02E02.mkv")
			e.scan()
			e.probed()
			if c.own {
				rename(t, filepath.Join(e.root, "Harbor"), joined(""))
				e.scan()
			}
			harbor := byTitle(e.items(), "series", "Harbor")
			if c.own {
				harbor = byTitle(e.items(), "series", "Joined")
			}
			if harbor == nil {
				t.Fatalf("no second series in %+v", e.items())
			}
			for i := 1; i <= 3; i++ {
				f := fmt.Sprintf("Season 01/Tidewater S01E%02d.mkv", i)
				rename(t, filepath.Join(e.root, "Tidewater", f), joined(f))
				e.scan()
				if i == 1 && !c.own {
					rename(t, filepath.Join(e.root, "Harbor/Season 02/Harbor S02E01.mkv"), joined("Season 02/Harbor S02E01.mkv"))
					e.scan()
				}
			}
			if !c.own {
				rename(t, filepath.Join(e.root, "Harbor/Season 02/Harbor S02E02.mkv"), joined("Season 02/Harbor S02E02.mkv"))
				e.scan()
			}
			now := e.byNumber()
			if len(now) != 5 || now["S01E01"] == 0 || now["S02E01"] == 0 || now["S01E11"] != 0 {
				t.Errorf("the episodes are %v, want the names' numbers and not the match's", now)
			}
			if !maps.Equal(e.marks(w.user), w.played) {
				t.Errorf("played %v, want %v", e.marks(w.user), w.played)
			}
			if c.own {
				if it, ok := byID(e.items(), harbor.ID); !ok || it.Title != harbor.Title {
					t.Errorf("the series that was there is %+v", it)
				}
			}
			e.unchanged(c.name)
		})
	}
}

// TestASeriesMovedInPartsOutOfAFolderTakenOut: some of its files were
// moved, and scanned, before the rest, and then the folder that they left
// lists empty and is taken out.
func TestASeriesMovedInPartsOutOfAFolderTakenOut(t *testing.T) {
	e := newEnv(t, "shows")
	first := e.lib.Roots[0].ID
	second, more := e.folder()
	w := e.watch("Tidewater")
	for i := 1; i <= 3; i++ {
		f := fmt.Sprintf("Tidewater/Season 01/Tidewater S01E%02d.mkv", i)
		rename(t, filepath.Join(e.root, f), filepath.Join(more, f))
		if i == 1 {
			e.scan()
		}
	}
	e.drained()
	e.scan()
	e.takeOut(first)
	e.swept()
	e.same(w, second, "moved in parts, and the folder taken out")
}

// tide is the n-th file of the series that watch makes.
func tide(n int) string { return fmt.Sprintf("Tidewater/Season 01/Tidewater S01E%02d.mkv", n) }

// mv moves a file, and scans.
func (e *env) mv(from, to, file string) {
	e.t.Helper()
	rename(e.t, filepath.Join(from, file), filepath.Join(to, file))
	e.scan()
}

// in gives the id of the series in a folder of the library.
func (e *env) in(root int64) int64 {
	e.t.Helper()
	for _, it := range e.items() {
		if it.Type == "series" && it.RootID == root {
			return it.ID
		}
	}
	e.t.Fatalf("no series in folder %d", root)
	return 0
}

// TestASeriesMovedInPartsByRoundaboutWays: what a person does on the way
// does not make the series that holds the first files a title of its own:
// a first folder with a wrong name, whose file is then put right, each
// file by way of another folder, or the title in the middle gone for good.
func TestASeriesMovedInPartsByRoundaboutWays(t *testing.T) {
	type move struct {
		from, to string // "old", "new" or "other"
		n        int    // 0: 30 days pass
	}
	for _, c := range []struct {
		name  string
		moves []move
	}{
		{"a wrong name first", []move{{"old", "other", 1}, {"old", "new", 2}, {"other", "new", 1}, {"old", "new", 3}}},
		{"each by way of another", []move{{"old", "other", 1}, {"other", "new", 1}, {"old", "other", 2}, {"other", "new", 2}, {"old", "other", 3}, {"other", "new", 3}}},
		{"the one between is swept", []move{{"old", "other", 1}, {"old", "other", 2}, {"other", "new", 2}, {"other", "old", 1}, {}, {"old", "new", 1}, {"old", "new", 3}}},
		{"there, and back", []move{{"old", "other", 3}, {"old", "other", 2}, {"old", "other", 1}, {"other", "old", 2}, {"other", "old", 3}, {"other", "old", 1},
			{"old", "new", 1}, {"old", "new", 2}, {"old", "new", 3}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, "shows")
			second, more := e.folder()
			w := e.watch("Tidewater")
			at := map[string]string{"old": e.root, "new": more, "other": filepath.Join(more, "other")}
			for _, m := range c.moves {
				if m.n == 0 {
					e.swept()
					continue
				}
				e.mv(at[m.from], at[m.to], tide(m.n))
			}
			e.swept()
			e.same(w, second, c.name)
			e.unchanged(c.name)
		})
	}
}

// TestATitleMovedInPartsAndRenamedBack: a folder that an old title took
// from the one that was split from it is renamed, and renamed back. The
// one that went is still kept, with this folder and with these files, and
// does not come back in the old one's stead: a film, and a series with an
// episode in two versions.
func TestATitleMovedInPartsAndRenamedBack(t *testing.T) {
	for _, c := range []struct {
		kind, folder string
		files        []string
	}{
		{"movies", "Paper Relay (2001)", []string{"Paper Relay (2001).mkv", "Paper Relay (2001) - Extended.mkv"}},
		{"shows", "Tidewater", []string{"Season 01/Tidewater S01E01 720p.mkv", "Season 01/Tidewater S01E01 1080p.mkv", "Season 01/Tidewater S01E02.mkv"}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			e := newEnv(t, c.kind)
			_, more := e.folder()
			keep(t, e.root)
			for _, f := range c.files {
				e.put(filepath.Join(c.folder, f))
			}
			e.scan()
			e.probed()
			user := e.user()
			title := e.items()[0].ID
			if c.kind == "shows" {
				if err := e.db.SetOverride(context.Background(), title, db.Override{Provider: "tmdb", Value: "7", EpisodeOffset: 10}, 1); err != nil {
					t.Fatal(err)
				}
				e.scan()
			}
			e.list(user, title, 7)
			for _, f := range c.files {
				e.mv(e.root, more, filepath.Join(c.folder, f))
			}
			played := e.playAll(user)
			for _, to := range []string{filepath.Join(more, "Elsewhere"), filepath.Join(more, c.folder)} {
				from := filepath.Join(more, c.folder)
				if to == from {
					from = filepath.Join(more, "Elsewhere")
				}
				rename(t, from, to)
				e.scan()
				if it, ok := byID(e.items(), title); !ok || !maps.Equal(e.marks(user), played) || e.listed(user, title) != 7 {
					t.Fatalf("in %s: the title is %+v, played %v, on My list since %d; want %d, %v, since 7", to, it, e.marks(user), e.listed(user, title), title, played)
				}
				e.unchanged(to)
			}
		})
	}
}

// TestAnEpisodeWatchedWhileItsSeriesMoves: an episode that the new series
// was given, as a better version or as the first of two to arrive, is
// watched there. The old series has that episode too. What was watched is
// its, once it has the folder.
func TestAnEpisodeWatchedWhileItsSeriesMoves(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	second, more := e.folder()
	keep(t, e.root)
	two := "Tidewater/Season 01/Tidewater S01E02 1080p.mkv"
	for _, f := range []string{tide(1), tide(2), two, tide(3)} {
		e.put(f)
	}
	e.scan()
	e.probed()
	user := e.user()
	series := e.in(e.lib.Roots[0].ID)
	e.mv(e.root, more, tide(3))
	e.putIn(more, "Tidewater/Season 01/Tidewater S01E01 2160p.mkv")
	e.mv(e.root, more, two)
	e.probed()
	for _, it := range e.items() {
		if it.Type != "episode" || it.SeriesID != e.in(second) || it.Episode == 3 {
			continue
		}
		if _, err := e.db.SaveProgress(ctx, user, db.Progress{ItemID: it.ID, FileID: it.FileIDs[0], PositionMS: int64(it.Episode) * 60_000, At: 9}, db.AllAccess()); err != nil {
			t.Fatal(err)
		}
	}
	e.mv(e.root, more, tide(1))
	e.mv(e.root, more, tide(2))
	if got := e.in(second); got != series {
		t.Fatalf("the series is %d, want %d", got, series)
	}
	for n, id := range e.byNumber() {
		want := map[string]int64{"S01E01": 60_000, "S01E02": 120_000}[n]
		if got := e.state(user, id); got.PositionMS != want {
			t.Errorf("%s is at %d, want %d", n, got.PositionMS, want)
		}
	}
	e.unchanged("watched on the way")
}

// TestTwoShowsTakenApart: one folder held two shows, and was matched by
// hand as the second. The first is taken out of it, a season at a time,
// and matched as what it is: it keeps its folder and its match.
func TestTwoShowsTakenApart(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	keep(t, e.root)
	for s := 1; s <= 3; s++ {
		e.put(fmt.Sprintf("Galaxy/Season %02d/Galaxy S%02dE01.mkv", s, s))
	}
	e.scan()
	e.probed()
	if err := e.db.SetOverride(ctx, e.items()[0].ID, db.Override{Provider: "tmdb", Value: "2003"}, 1); err != nil {
		t.Fatal(err)
	}
	e.scan()
	season := func(s int, to string) {
		rename(t, filepath.Join(e.root, "Galaxy", fmt.Sprintf("Season %02d", s)), filepath.Join(e.root, to, fmt.Sprintf("Season %02d", s)))
		e.scan()
	}
	first := func() db.ItemSummary {
		for _, it := range e.items() {
			if it.PathKey == "Galaxy (1978)" {
				return it
			}
		}
		t.Fatalf("no first show in %+v", e.items())
		return db.ItemSummary{}
	}
	season(1, "Galaxy (1978)")
	was := first()
	if ok, err := e.db.ApplySearch(ctx, was.ID, was.Title, was.Year, db.SearchOutcome{Provider: "tmdb", Value: "1978", Score: 1, Candidates: 1}); err != nil || !ok {
		t.Fatalf("the first show is not matched: %v", err)
	}
	season(3, "Galaxy (2003)")
	season(2, "Galaxy (1978)")
	if m, err := e.db.MatchOf(ctx, first().ID, db.AllAccess()); err != nil || first().ID != was.ID || m.ExternalIDs["tmdb"] != "1978" {
		t.Errorf("the first show is %+v, matched %+v (%v); want it as it was", first(), m, err)
	}
	e.unchanged("taken apart")
}

// TestASeriesMovedInPartsWhoseNewOneWasMatchedWrong: the automatic match is
// wrong, which is why the series was matched by hand, and it is made again
// for the series that the first files make. The old one takes the folder,
// and what was fetched for the episodes meanwhile is fetched anew.
func TestASeriesMovedInPartsWhoseNewOneWasMatchedWrong(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	second, more := e.folder()
	keep(t, e.root)
	for n := 1; n <= 3; n++ {
		e.put(tide(n))
	}
	e.scan()
	e.probed()
	fetched := func(id int64, name string) {
		t.Helper()
		e.db.ApplyMetadata(ctx, id, db.Metadata{Title: name, SortTitle: name}, 1000)
		m := db.SeasonMetadata{Number: 1, Title: "Season 1"}
		for n := 1; n <= 3; n++ {
			m.Episodes = append(m.Episodes, db.EpisodeMetadata{Number: n, Title: fmt.Sprintf("%s %d", name, n)})
		}
		if _, err := e.db.ApplySeason(ctx, id, m, func(s string) string { return s }, 1000); err != nil {
			t.Fatal(err)
		}
	}
	series := e.items()[0].ID
	if err := e.db.SetOverride(ctx, series, db.Override{Provider: "tmdb", Value: "7"}, 1); err != nil {
		t.Fatal(err)
	}
	e.scan()
	fetched(series, "Right")
	e.mv(e.root, more, tide(1))
	e.mv(e.root, more, tide(2))
	there := itemOf(e.items(), e.in(second))
	if ok, err := e.db.ApplySearch(ctx, there.ID, there.Title, there.Year, db.SearchOutcome{Provider: "tmdb", Value: "9", Score: 1, Candidates: 1}); err != nil || !ok {
		t.Fatalf("the new series is not matched: %v", err)
	}
	fetched(there.ID, "Wrong")
	e.mv(e.root, more, tide(3))
	if got := e.in(second); got != series {
		t.Fatalf("the series is %d, want %d", got, series)
	}
	for _, it := range e.items() {
		if it.Type == "episode" && it.Episode < 3 && it.Title != fmt.Sprintf("Episode %d", it.Episode) {
			t.Errorf("episode %d is titled %q, want what its name says until it is fetched", it.Episode, it.Title)
		}
	}
	if n, err := e.db.QueueFetches(ctx, e.lib.ID, 1<<40, 1<<40, true, 2000); err != nil || n != 1 {
		t.Errorf("%d fetches are queued (%v), want the series'", n, err)
	}
}

// TestASeriesCopiedInPartsWithANewEpisode: a new episode is put beside the
// copies of the first season before the originals are deleted.
func TestASeriesCopiedInPartsWithANewEpisode(t *testing.T) {
	e := newEnv(t, "shows")
	second, more := e.folder()
	user := e.user()
	series, _ := e.seasons(user)
	e.list(user, series, 7)
	for s := 1; s <= 2; s++ {
		season := filepath.Join("Tidewater", fmt.Sprintf("Season %02d", s))
		copyTree(t, filepath.Join(e.root, season), filepath.Join(more, season))
		if s == 1 {
			e.putIn(more, "Tidewater/Season 03/Tidewater S03E01.mkv")
		}
		e.scan()
		e.probed()
		os.RemoveAll(filepath.Join(e.root, season))
		e.scan()
	}
	if got := e.in(second); got != series || e.listed(user, series) != 7 || len(e.byNumber()) != 5 || len(e.marks(user)) != 4 {
		t.Errorf("the series is %d, with %v, played %v; want %d with five episodes, four played", got, e.byNumber(), e.marks(user), series)
	}
	e.unchanged("copied with a new episode")
}

// TestASeriesCopiedInPartsToALibraryScannedFirst: each file is copied and
// deleted before any scan, and the library it goes to is scanned first, so
// that one file is found as a copy and the next as a move.
func TestASeriesCopiedInPartsToALibraryScannedFirst(t *testing.T) {
	a := newEnv(t, "shows")
	b := a.library("Other", "shows")
	w := a.watch("Tidewater")
	copied := func(n int) {
		os.MkdirAll(filepath.Join(b.root, filepath.Dir(tide(n))), 0o755)
		copyTree(t, filepath.Join(a.root, tide(n)), filepath.Join(b.root, tide(n)))
	}
	copied(1)
	b.scan()
	a.scan()
	os.Remove(filepath.Join(a.root, tide(1)))
	for n := 2; n <= 3; n++ {
		copied(n)
		os.Remove(filepath.Join(a.root, tide(n)))
		b.scan()
		a.scan()
	}
	b.scan()
	b.swept()
	b.same(w, b.lib.Roots[0].ID, "copied to a library that is scanned first")
}

// TestASeriesWhoseFirstFileReadsAsAFilm: in a mixed library, the first
// file of a series without season folders makes a film at the new folder,
// until there is a second.
func TestASeriesWhoseFirstFileReadsAsAFilm(t *testing.T) {
	e := newEnv(t, "mixed")
	second, more := e.folder()
	keep(t, e.root)
	file := func(n int) string { return fmt.Sprintf("Tidewater/Tidewater - %02d.mkv", n) }
	for n := 1; n <= 4; n++ {
		e.put(file(n))
	}
	e.scan()
	e.probed()
	user := e.user()
	series := e.in(e.lib.Roots[0].ID)
	played := e.playAll(user)
	e.list(user, series, 7)
	for n := 1; n <= 4; n++ {
		e.mv(e.root, more, file(n))
		if n == 1 && byTitle(e.items(), "movie", "Tidewater") == nil {
			t.Fatalf("the first file is no film: %+v", e.items())
		}
	}
	if got := e.in(second); got != series || e.listed(user, series) != 7 || !maps.Equal(e.marks(user), played) {
		t.Errorf("the series is %d, on My list since %d, played %v; want %d, since 7, %v", got, e.listed(user, series), e.marks(user), series, played)
	}
}

// TestASeasonCopiedBack: a season is moved to another folder, and copied
// back to where the rest of its series still is, which is on My list. The
// watched episodes are the series' again.
func TestASeasonCopiedBack(t *testing.T) {
	e := newEnv(t, "shows")
	_, more := e.folder()
	user := e.user()
	series, episodes := e.seasons(user)
	e.list(user, series, 7)
	season := filepath.Join("Tidewater", "Season 01")
	e.mv(e.root, more, season)
	copyTree(t, filepath.Join(more, season), filepath.Join(e.root, season))
	e.scan()
	os.RemoveAll(filepath.Join(more, season))
	e.scan()
	if now := e.byNumber(); !maps.Equal(now, episodes) || len(e.marks(user)) != 4 || e.listed(user, series) != 7 {
		t.Errorf("the episodes are %v, played %v; want %v, all played", now, e.marks(user), episodes)
	}
	for _, it := range e.items() {
		if it.Type == "episode" && it.SeriesID != series {
			t.Errorf("%+v is not the series'", it)
		}
	}
}
