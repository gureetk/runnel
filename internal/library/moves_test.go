// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
)

// An item follows its files to another folder of its library, and to
// another library (docs/06-library-and-metadata.md, sections 2.1 and 5):
// its id, and so the watch state, the place on My list and the match
// made by hand that hang on it.

// keep puts a file that is no video into a folder: something stays in it
// when a title leaves. A folder that held files and lists empty is away,
// as a disk that is not mounted is, and nothing is taken from one that
// is away.
func keep(t *testing.T, dir string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// folder adds a folder to the library, and gives its id and its path.
func (e *env) folder() (int64, string) {
	e.t.Helper()
	p := filepath.Join(e.t.TempDir(), "more")
	keep(e.t, p)
	lib, err := e.db.ChangeLibrary(context.Background(), e.lib.ID, db.LibraryChange{AddRoots: []string{p}}, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	e.lib = lib
	return lib.Roots[len(lib.Roots)-1].ID, p
}

// library adds a library on the same server, with one folder: it shares
// the database and the scanner.
func (e *env) library(name, kind string) *env {
	e.t.Helper()
	root := filepath.Join(e.t.TempDir(), "media")
	keep(e.t, root)
	lib, err := e.db.CreateLibrary(context.Background(), name, kind, "default", []string{root}, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	return &env{t: e.t, db: e.db, s: e.s, root: root, lib: lib}
}

// probed stores the fingerprint of every file of the library that is
// there and has none, as its probe would.
func (e *env) probed() {
	e.t.Helper()
	ctx := context.Background()
	lib, _ := e.db.Library(ctx, e.lib.ID, db.AllAccess())
	for _, r := range lib.Roots {
		known, _ := e.db.KnownFiles(ctx, r.ID)
		for _, k := range known {
			if k.MissingSince != 0 || k.Fingerprint != "" {
				continue
			}
			p := filepath.Join(r.Path, filepath.FromSlash(k.RelPath))
			fp, err := scan.Fingerprint(p)
			if err != nil {
				e.t.Fatal(err)
			}
			e.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Path: p, Size: k.Size, MtimeNS: k.MtimeNS}, model.Probe{}, fp, probe.Version, 1)
		}
	}
}

// files are the library's video files: how many, and how many of them
// are missing.
func (e *env) files() (all, missing int) {
	e.t.Helper()
	files, err := e.db.LibraryFiles(context.Background(), e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, f := range files {
		if f.MissingSince != 0 {
			missing++
		}
	}
	return len(files), missing
}

// rename moves a folder or a file, as a move within one file system does.
func rename(t *testing.T, from, to string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(to), 0o755)
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

// copyTree copies a folder's files, with their times, as the first half
// of a move between two file systems does.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(filepath.Join(to, rel))
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		return os.Chtimes(filepath.Join(to, rel), info.ModTime(), info.ModTime())
	})
	if err != nil {
		t.Fatal(err)
	}
}

// watched is a series of three episodes that a person has played, put on
// My list and matched by hand, with an offset that numbers its episodes.
type watched struct {
	user    int64
	series  int64
	ids     map[string]int64 // the series, its season and its episodes, by title
	played  map[int64]bool
	episode []int // the numbers its episodes are shown by
}

func (e *env) watch(folder string) watched {
	e.t.Helper()
	ctx := context.Background()
	keep(e.t, e.root)
	for i := 1; i <= 3; i++ {
		e.put(fmt.Sprintf("%s/Season 01/Tidewater S01E%02d.mkv", folder, i))
	}
	e.scan()
	e.probed()
	w := watched{user: e.user(), ids: map[string]int64{}}
	w.series = byTitle(e.items(), "series", "Tidewater").ID
	if _, err := e.db.SetOverride(ctx, w.series, db.Override{Provider: "tmdb", Value: "7", EpisodeOffset: 10}, 1); err != nil {
		e.t.Fatal(err)
	}
	e.scan()
	w.played = e.playAll(w.user)
	e.list(w.user, w.series, 7)
	for _, it := range e.items() {
		w.ids[it.Type+" "+it.Title] = it.ID
		if it.Type == "episode" {
			w.episode = append(w.episode, it.Episode)
		}
	}
	if len(w.ids) != 5 || len(w.played) != 3 || !reflect.DeepEqual(w.episode, []int{11, 12, 13}) {
		e.t.Fatalf("the series as it was made: %v, played %v, episodes %v", w.ids, w.played, w.episode)
	}
	return w
}

// same checks that the series is in the library as it was watched, in
// the given folder: every id, every played mark, its place on My list
// and its match, with no file missing, none twice, and nothing gone.
func (e *env) same(w watched, root int64, when string) {
	e.t.Helper()
	ctx := context.Background()
	ids, numbers := map[string]int64{}, []int(nil)
	for _, it := range e.items() {
		ids[it.Type+" "+it.Title] = it.ID
		if it.Type == "episode" {
			numbers = append(numbers, it.Episode)
		}
		if it.Type == "series" && it.RootID != root {
			e.t.Errorf("%s: the series is in folder %d, want %d", when, it.RootID, root)
		}
	}
	if !maps.Equal(ids, w.ids) {
		e.t.Errorf("%s: the items are %v, want %v", when, ids, w.ids)
	}
	if !reflect.DeepEqual(numbers, w.episode) {
		e.t.Errorf("%s: the episodes are numbered %v, want %v", when, numbers, w.episode)
	}
	if got := e.marks(w.user); !maps.Equal(got, w.played) {
		e.t.Errorf("%s: played %v, want %v", when, got, w.played)
	}
	if at := e.listed(w.user, w.series); at != 7 {
		e.t.Errorf("%s: on My list since %d, want 7", when, at)
	}
	if m, err := e.db.MatchOf(ctx, w.series, db.AllAccess()); err != nil || m.State != "manual" || m.ExternalIDs["tmdb"] != "7" {
		e.t.Errorf("%s: the match is %+v (%v), want the one made by hand", when, m, err)
	}
	if all, missing := e.files(); all != 3 || missing != 0 {
		e.t.Errorf("%s: %d files, %d of them missing, want the 3 that are there", when, all, missing)
	}
	if g := e.gone(); len(g) != 0 {
		e.t.Errorf("%s: %d items are gone, the first %+v", when, len(g), g[0])
	}
	before := e.seq()
	e.scan()
	if e.seq() != before {
		e.t.Errorf("%s: a second scan took the sequence from %d to %d", when, before, e.seq())
	}
}

// TestASeriesFollowsItsFilesToAnotherFolderOfItsLibrary: a watched series
// moved to the library's second folder is the same series: every id and
// every played mark, its place on My list and its match made by hand. It
// is so whichever of the two folders is scanned first, and when only the
// folder it moved to is scanned, as after the watcher saw it arrive.
// Before, a file that left one folder for another was a new file there
// and a missing one here: a new series without history beside the old
// one, which went with everyone's state 30 days on.
func TestASeriesFollowsItsFilesToAnotherFolderOfItsLibrary(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	first := e.lib.Roots[0].ID
	second, more := e.folder()
	w := e.watch("Tidewater")

	// The folder that holds it now is scanned second.
	rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.scan()
	e.same(w, second, "moved to the second folder")

	// And back: the folder that holds it now is scanned first, while the
	// one it left still lists its files as there.
	rename(t, filepath.Join(more, "Tidewater"), filepath.Join(e.root, "Tidewater"))
	e.scan()
	e.same(w, first, "moved back to the first folder")

	// Only the folder it arrived in is scanned, and under another name.
	rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "shelf", "Tidewater (2019)"))
	lib, _ := e.db.Library(ctx, e.lib.ID, db.AllAccess())
	if err := e.s.ScanFolders(ctx, lib, map[int64][]string{second: {"shelf"}}); err != nil {
		t.Fatal(err)
	}
	e.same(w, second, "moved to the second folder, which alone was scanned")
}

// TestAFileStillOnDiskDidNotMove: a file with the fingerprint of one that
// is still there, in another folder of the library, is a copy of it and
// a title of its own. And one that has the fingerprint of a file in a
// folder that is away is not taken from it: a folder that is away holds
// every file it held.
func TestAFileStillOnDiskDidNotMove(t *testing.T) {
	e := newEnv(t, "shows")
	_, more := e.folder()
	w := e.watch("Tidewater")

	copyTree(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.scan()
	if all, missing := e.files(); all != 6 || missing != 0 {
		t.Fatalf("%d files, %d missing, want the 3 and their 3 copies", all, missing)
	}
	series := 0
	for _, it := range e.items() {
		if it.Type == "series" {
			series++
		}
	}
	if series != 2 || !maps.Equal(e.marks(w.user), w.played) {
		t.Fatalf("%d series, played %v: the copy is a second series, and the first as it was", series, e.marks(w.user))
	}

	// The first folder goes away, as a disk that is not mounted: its
	// files are not taken for moved to where their copies are.
	away := e.root + " away"
	rename(t, e.root, away)
	os.MkdirAll(e.root, 0o755)
	os.RemoveAll(filepath.Join(more, "Tidewater"))
	copyTree(t, filepath.Join(away, "Tidewater"), filepath.Join(more, "Tidewater again"))
	lib, _ := e.db.Library(context.Background(), e.lib.ID, db.AllAccess())
	e.s.ScanLibrary(context.Background(), lib) // the folder that is away fails its scan
	if got := byTitle(e.items(), "series", "Tidewater"); got == nil || got.ID != w.series || got.RootID != e.lib.Roots[0].ID {
		t.Fatalf("the series of the folder that is away: %+v, want it where it was", got)
	}
	if !maps.Equal(e.marks(w.user), w.played) {
		t.Fatalf("played %v, want %v", e.marks(w.user), w.played)
	}
}

// TestASeriesCopiedAndThenDeletedIsTheSameSeries: a move between two file
// systems copies a folder whole and then deletes it where it was. A scan
// in between finds the copy as new files, which make a second series, and
// the next finds the first one's files missing. The files then take their
// copies' places, the first series follows them, and the second, which
// held nothing of anyone's, gives way. Before, the watched series showed
// as unavailable for 30 days beside a new one without history.
func TestASeriesCopiedAndThenDeletedIsTheSameSeries(t *testing.T) {
	e := newEnv(t, "shows")
	second, more := e.folder()
	w := e.watch("Tidewater")

	copyTree(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.scan()
	os.RemoveAll(filepath.Join(e.root, "Tidewater"))
	e.scan()
	// The second series went: it is the only thing gone.
	gone := e.gone()
	for _, g := range gone {
		if _, was := w.played[g.ID]; was || g.ID == w.series {
			t.Fatalf("an item of the watched series is gone: %+v", g)
		}
	}
	if len(gone) != 5 {
		t.Fatalf("%d items are gone, want the 5 of the series made of the copies", len(gone))
	}
	if n, err := e.db.SweepGone(context.Background(), 1<<62); err != nil || n != 5 {
		t.Fatalf("the sweep removed %d (%v), want the 5", n, err)
	}
	e.same(w, second, "copied to the second folder, then deleted in the first")
}

// TestACopySomeoneWatchedStaysItsOwnTitle: where a person has played the
// copy, it is a title in its own right, and nothing is taken from it: the
// original is then missing, as a deleted file is.
func TestACopySomeoneWatchedStaysItsOwnTitle(t *testing.T) {
	e := newEnv(t, "shows")
	second, more := e.folder()
	w := e.watch("Tidewater")

	copyTree(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
	e.scan()
	var copied []int64
	for _, it := range e.items() {
		if it.Type == "episode" && !w.played[it.ID] {
			copied = append(copied, it.ID)
		}
	}
	if len(copied) != 3 {
		t.Fatalf("%d episodes of the copy, want 3", len(copied))
	}
	if _, err := e.db.MarkPlayed(context.Background(), w.user, copied[:1], true, 9, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(e.root, "Tidewater"))
	e.scan()
	if all, missing := e.files(); all != 6 || missing != 3 {
		t.Fatalf("%d files, %d missing, want the 3 copies and the 3 originals missing", all, missing)
	}
	for _, it := range e.items() {
		if it.Type == "series" && it.ID != w.series && it.RootID != second {
			t.Fatalf("the copy's series: %+v", it)
		}
	}
	marks := e.marks(w.user)
	if !marks[copied[0]] || len(marks) != 4 {
		t.Fatalf("played %v, want the three of the original and one of the copy", marks)
	}
}

// empty checks that a library holds no item, gone or not, and no file.
func (e *env) empty(when string) {
	e.t.Helper()
	if it := e.items(); len(it) != 0 {
		e.t.Errorf("%s: %s holds %d items, the first %+v", when, e.lib.Name, len(it), it[0])
	}
	if g := e.gone(); len(g) != 0 {
		e.t.Errorf("%s: %d items of %s are gone, the first %+v", when, len(g), e.lib.Name, g[0])
	}
	if all, _ := e.files(); all != 0 {
		e.t.Errorf("%s: %s holds %d files", when, e.lib.Name, all)
	}
}

// TestASeriesFollowsItsFilesToAnotherLibrary: a watched series moved to a
// folder of another library, where it is read as a series again, is the
// same series there: every id, every played mark, its place on My list
// and its match made by hand, and nothing of it is left or gone in the
// library it came from. It is so whichever library is scanned first, and
// when the move was a copy and then a delete.
func TestASeriesFollowsItsFilesToAnotherLibrary(t *testing.T) {
	a := newEnv(t, "shows")
	b := a.library("Other", "mixed")
	w := a.watch("Tidewater")
	// The second library's items are read with the first one's helpers.
	in := func(e *env) *env { return &env{t: t, db: a.db, s: a.s, root: e.root, lib: e.lib} }

	// The library it left is scanned first: its files are missing there,
	// and then found in the other.
	rename(t, filepath.Join(a.root, "Tidewater"), filepath.Join(b.root, "Tidewater"))
	a.scan()
	b.scan()
	in(b).same(w, b.lib.Roots[0].ID, "moved to the other library")
	a.empty("moved to the other library")

	// Back: the library that holds it now is scanned first.
	rename(t, filepath.Join(b.root, "Tidewater"), filepath.Join(a.root, "shelf", "Tidewater"))
	a.scan()
	a.same(w, a.lib.Roots[0].ID, "moved back")
	b.scan()
	b.empty("moved back")
	a.same(w, a.lib.Roots[0].ID, "moved back, and the other library scanned")

	// A copy, a scan of both, and then the original deleted.
	copyTree(t, filepath.Join(a.root, "shelf", "Tidewater"), filepath.Join(b.root, "Tidewater"))
	a.scan()
	b.scan()
	if all, _ := b.files(); all != 3 || len(b.items()) != 5 {
		t.Fatalf("the copy in the other library: %d files, %d items", all, len(b.items()))
	}
	os.RemoveAll(filepath.Join(a.root, "shelf"))
	a.scan()
	if n, err := a.db.SweepGone(context.Background(), 1<<62); err != nil || n != 5 {
		t.Fatalf("the sweep removed %d (%v), want the 5 items made of the copies", n, err)
	}
	in(b).same(w, b.lib.Roots[0].ID, "copied to the other library, then deleted")
	a.empty("copied to the other library, then deleted")
}

// TestAnItemThatWentBeforeItsNewLibraryWasBuilt: the scan builds the
// library that holds the files now before the one they left. Were it the
// other way round, as when the server stopped between a scan and its
// build, the series would go from the library it left, and the build of
// the other takes it back from gone by the files it played, with what
// hangs on it.
func TestAnItemThatWentBeforeItsNewLibraryWasBuilt(t *testing.T) {
	ctx := context.Background()
	a := newEnv(t, "shows")
	b := a.library("Other", "shows")
	w := a.watch("Tidewater")

	// The files' rows take the other library's folder, as its scan
	// writes them, and no build follows.
	rename(t, filepath.Join(a.root, "Tidewater"), filepath.Join(b.root, "Tidewater"))
	files, _ := a.db.KnownFiles(ctx, a.lib.Roots[0].ID)
	var moved []db.SeenFile
	for _, f := range files {
		moved = append(moved, db.SeenFile{ID: f.ID, RelPath: f.RelPath, Kind: "video", Size: f.Size, MtimeNS: f.MtimeNS})
	}
	if err := a.db.ApplyScan(ctx, b.lib.Roots[0].ID, db.ScanChanges{Moved: moved}, 2, 0); err != nil {
		t.Fatal(err)
	}
	if res, err := Build(ctx, a.db, a.lib.ID, 3); err != nil || res.Removed != 5 || res.Held != 0 {
		t.Fatalf("the build of the library it left: %+v (%v), want the 5 items gone", res, err)
	}
	if g := a.gone(); len(g) != 5 {
		t.Fatalf("%d items gone from the library it left, want 5", len(g))
	}
	if res, err := Build(ctx, a.db, b.lib.ID, 4); err != nil || res.Added != 5 {
		t.Fatalf("the build of the library that holds the files: %+v (%v), want the 5 items back", res, err)
	}
	(&env{t: t, db: a.db, s: a.s, root: b.root, lib: b.lib}).same(w, b.lib.Roots[0].ID, "taken back from gone by the other library")
	a.empty("taken back from gone by the other library")
}

// TestManyFilmsMovedToAnotherLibraryAreNotHeld: a category of films moved
// whole to another library is the same films there, with every played
// mark, and neither library's build is held: nothing goes anywhere.
func TestManyFilmsMovedToAnotherLibraryAreNotHeld(t *testing.T) {
	a := newEnv(t, "movies")
	b := a.library("Other", "movies")
	keep(t, a.root)
	ids := a.films("films", 30)
	a.probed()
	user := a.user()
	played := a.playAll(user)

	check := func(e, left *env, when string) {
		t.Helper()
		if got := titled(e.items(), "movie"); !maps.Equal(got, ids) {
			t.Fatalf("%s: the films are %v, want %v", when, got, ids)
		}
		if got := e.marks(user); !maps.Equal(got, played) {
			t.Fatalf("%s: played %v, want %v", when, got, played)
		}
		for _, l := range []*env{e, left} {
			if h := l.held(); h != nil {
				t.Fatalf("%s: a build of %s is held: %+v", when, l.lib.Name, h)
			}
			if g := l.gone(); len(g) != 0 {
				t.Fatalf("%s: %d items of %s are gone", when, len(g), l.lib.Name)
			}
		}
		if it := left.items(); len(it) != 0 {
			t.Fatalf("%s: %s still holds %d items", when, left.lib.Name, len(it))
		}
	}
	// The library that holds them now is scanned first, and then the
	// other way round on the way back.
	rename(t, filepath.Join(a.root, "films"), filepath.Join(b.root, "films"))
	b.scan()
	a.scan()
	check(b, a, "moved to the other library")
	rename(t, filepath.Join(b.root, "films"), filepath.Join(a.root, "films"))
	b.scan()
	a.scan()
	check(a, b, "moved back")
}

// TestAFilmReadAsAnotherKindInAnotherLibrary: a film moved to a library
// that reads its folder as a series is a new title there, since a series
// is not a film. The film is gone from its library and is kept, as any
// gone item is, with what hangs on it: moved back, it is the same film
// again.
func TestAFilmReadAsAnotherKindInAnotherLibrary(t *testing.T) {
	ctx := context.Background()
	a := newEnv(t, "movies")
	b := a.library("Shows", "shows")
	a.put("Salt Road (2005)/Salt Road (2005).mkv")
	keep(t, a.root)
	a.scan()
	a.probed()
	film := byTitle(a.items(), "movie", "Salt Road")
	user := a.user()
	played := a.playAll(user)
	a.list(user, film.ID, 7)

	rename(t, filepath.Join(a.root, "Salt Road (2005)"), filepath.Join(b.root, "Salt Road (2005)"))
	b.scan()
	if got := byTitle(b.items(), "series", "Salt Road"); got == nil || got.ID == film.ID {
		t.Fatalf("the other library's title: %+v, want a new series", got)
	}
	if it := a.items(); len(it) != 0 {
		t.Fatalf("the films library holds %+v", it)
	}
	if g := a.gone(); len(g) != 1 || g[0].ID != film.ID {
		t.Fatalf("gone from the films library: %+v, want the film", g)
	}

	rename(t, filepath.Join(b.root, "Salt Road (2005)"), filepath.Join(a.root, "Salt Road (2005)"))
	a.scan()
	if got := byTitle(a.items(), "movie", "Salt Road"); got == nil || got.ID != film.ID {
		t.Fatalf("moved back: %+v, want film %d", got, film.ID)
	}
	if !maps.Equal(a.marks(user), played) || a.listed(user, film.ID) != 7 {
		t.Fatalf("moved back: played %v, on My list since %d", a.marks(user), a.listed(user, film.ID))
	}
	if it, err := a.db.LibraryItems(ctx, b.lib.ID); err != nil || len(it) != 0 {
		t.Fatalf("the shows library still holds %+v (%v)", it, err)
	}
}

// TestHalfASeriesMovedToAnotherLibrary: a series of which some files
// moved to another library is in two libraries, and stays where it was,
// with what hangs on it. The episodes that moved follow their files, with
// their ids and their played marks, into a new series there.
func TestHalfASeriesMovedToAnotherLibrary(t *testing.T) {
	a := newEnv(t, "shows")
	b := a.library("Other", "shows")
	w := a.watch("Tidewater")

	rename(t, filepath.Join(a.root, "Tidewater", "Season 01", "Tidewater S01E02.mkv"),
		filepath.Join(b.root, "Tidewater", "Season 01", "Tidewater S01E02.mkv"))
	rename(t, filepath.Join(a.root, "Tidewater", "Season 01", "Tidewater S01E03.mkv"),
		filepath.Join(b.root, "Tidewater", "Season 01", "Tidewater S01E03.mkv"))
	b.scan()
	a.scan()

	stayed := byTitle(a.items(), "series", "Tidewater")
	if stayed == nil || stayed.ID != w.series || a.listed(w.user, w.series) != 7 {
		t.Fatalf("the series in its own library: %+v, on My list since %d", stayed, a.listed(w.user, w.series))
	}
	there := b.items()
	if s := byTitle(there, "series", "Tidewater"); s == nil || s.ID == w.series {
		t.Fatalf("the series in the other library: %+v, want a new one", s)
	}
	moved := 0
	for _, it := range there {
		if it.Type == "episode" {
			if !w.played[it.ID] {
				t.Errorf("an episode of the other library is new: %+v", it)
			}
			moved++
		}
	}
	if moved != 2 {
		t.Fatalf("%d episodes in the other library, want 2", moved)
	}
	played := maps.Clone(a.marks(w.user))
	maps.Copy(played, b.marks(w.user))
	if !maps.Equal(played, w.played) {
		t.Fatalf("played %v over both libraries, want %v", played, w.played)
	}
	if g := append(a.gone(), b.gone()...); len(g) != 0 {
		t.Fatalf("gone: %+v", g)
	}
}

// seasons puts a series of two seasons of two episodes into the library,
// all played, and gives the episodes' ids by season and number.
func (e *env) seasons(user int64) (series int64, episodes map[string]int64) {
	e.t.Helper()
	keep(e.t, e.root)
	for s := 1; s <= 2; s++ {
		for i := 1; i <= 2; i++ {
			e.put(fmt.Sprintf("Tidewater/Season %02d/Tidewater S%02dE%02d.mkv", s, s, i))
		}
	}
	e.scan()
	e.probed()
	e.playAll(user)
	episodes = map[string]int64{}
	for _, it := range e.items() {
		switch it.Type {
		case "series":
			series = it.ID
		case "episode":
			episodes[fmt.Sprintf("S%02dE%02d", it.Season, it.Episode)] = it.ID
		}
	}
	if series == 0 || len(episodes) != 4 {
		e.t.Fatalf("the series as it was made: %d with episodes %v", series, episodes)
	}
	return series, episodes
}

// TestASeriesMovedSeasonBySeasonKeepsEveryEpisode: between two file
// systems, `mv Show/* /other/Show/` copies the first season and deletes
// it, then the second, and so on. With a scan after each step, as the
// watcher asks for, the first season's files take their copies' places,
// and its watched episodes follow them into the series that the copies
// made. That series then holds what people watched, and it still must
// give way for the next season: what is asked of it is that nobody has
// played the copies themselves, or put the series on a list or matched it
// by hand. Before, the whole series was asked, so every season after the
// first stayed missing beside unwatched copies, and its watch state went
// with it 30 days later.
func TestASeriesMovedSeasonBySeasonKeepsEveryEpisode(t *testing.T) {
	e := newEnv(t, "shows")
	second, more := e.folder()
	user := e.user()
	series, episodes := e.seasons(user)
	e.list(user, series, 7)

	for s := 1; s <= 2; s++ {
		season := fmt.Sprintf("Season %02d", s)
		copyTree(t, filepath.Join(e.root, "Tidewater", season), filepath.Join(more, "Tidewater", season))
		e.scan()
		os.RemoveAll(filepath.Join(e.root, "Tidewater", season))
		e.scan()
		if all, missing := e.files(); all != 4 || missing != 0 {
			t.Fatalf("after season %d was copied and deleted: %d files, %d of them missing, want the 4 that are there", s, all, missing)
		}
	}
	now := map[string]int64{}
	for _, it := range e.items() {
		if it.Type == "episode" {
			now[fmt.Sprintf("S%02dE%02d", it.Season, it.Episode)] = it.ID
		}
	}
	if !maps.Equal(now, episodes) {
		t.Errorf("the episodes are %v, want those that were watched, %v", now, episodes)
	}
	marks := e.marks(user)
	for name, id := range episodes {
		if !marks[id] {
			t.Errorf("%s lost its played mark", name)
		}
	}
	wentToo := false
	for _, g := range e.gone() {
		if g.Type == "episode" && marks[g.ID] {
			t.Errorf("a watched episode is gone: %+v", g)
		}
		wentToo = wentToo || g.ID == series
	}
	before := e.seq()
	e.scan()
	if e.seq() != before {
		t.Errorf("a second scan took the sequence from %d to %d", before, e.seq())
	}

	// What does not follow, as section 5 of the library document says
	// under that name: a series moved in parts is a new series. The
	// episodes are in the one that the first copies made, and the one
	// they were in went when its last file left, with what hangs on the
	// series itself, here its place on My list. It is kept for 30 days.
	// When that is built otherwise, this half is turned round.
	after := byTitle(e.items(), "series", "Tidewater")
	if after == nil || after.RootID != second {
		t.Fatalf("the series: %+v, want one in folder %d", after, second)
	}
	if after.ID == series || !wentToo || e.listed(user, after.ID) != 0 {
		t.Errorf("the series is %d, was %d (gone: %v), and is on My list since %d: the document says a series moved in parts is a new one, and the old one goes with its place on My list",
			after.ID, series, wentToo, e.listed(user, after.ID))
	}
	if at := e.listed(user, series); at != 7 {
		t.Errorf("the series that went is on My list since %d, want 7: it is kept with what hangs on it", at)
	}
}

// TestAFilmOfTwoFilesMovedOneAtATime states the same limit for a film
// of several files (docs/06-library-and-metadata.md, section 5, "What
// does not follow"): moved whole, it is the same film, and moved one
// file at a time, with a scan in between, the first file makes a new
// film at the new folder, the second joins it, and the film that people
// watched goes when its last file has left, kept for 30 days.
func TestAFilmOfTwoFilesMovedOneAtATime(t *testing.T) {
	files := []string{"Paper Relay (2001).mkv", "Paper Relay (2001) - Extended.mkv"}
	for _, whole := range []bool{true, false} {
		name := "one file at a time"
		if whole {
			name = "whole"
		}
		t.Run(name, func(t *testing.T) {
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
			if whole {
				rename(t, filepath.Join(e.root, "Paper Relay (2001)"), filepath.Join(more, "Paper Relay (2001)"))
				e.scan()
			} else {
				for _, f := range files {
					rename(t, filepath.Join(e.root, "Paper Relay (2001)", f), filepath.Join(more, "Paper Relay (2001)", f))
					e.scan()
				}
			}
			got := byTitle(e.items(), "movie", "Paper Relay")
			if got == nil || got.RootID != second || len(got.FileIDs) != 2 || len(e.items()) != 1 {
				t.Fatalf("the film: %+v of %d items, want one film of two files in folder %d", got, len(e.items()), second)
			}
			if whole {
				if got.ID != film.ID || !maps.Equal(e.marks(user), played) || len(e.gone()) != 0 {
					t.Errorf("moved whole: film %d, played %v, %d gone; want film %d, played %v and nothing gone",
						got.ID, e.marks(user), len(e.gone()), film.ID, played)
				}
				return
			}
			g := e.gone()
			if got.ID == film.ID || len(e.marks(user)) != 0 || len(g) != 1 || g[0].ID != film.ID {
				t.Errorf("moved one file at a time: film %d, played %v, gone %+v: the document says it is a new film, and the watched one, %d, goes",
					got.ID, e.marks(user), g, film.ID)
			}
		})
	}
}

// TestAnItemWithoutFilesGivesWay: an item that has a title's key and
// plays no file gives way to the item that played the title's files and
// follows them. Mostly it was made of copies. It can also be an item
// whose files' rows went after 30 days missing, when another film's file
// was put into its folder meanwhile: the film whose file is there takes
// the folder, with what hangs on it, and the one without files goes,
// kept for 30 days with what hangs on it. Before, the item that had the
// folder took the file, and the film that played it went.
func TestAnItemWithoutFilesGivesWay(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	e.put("Amber Atlas (1969)/Amber Atlas (1969).mkv")
	e.put("Salt Road (2005)/Salt Road (2005).mkv")
	e.scan()
	e.fingerprint()
	user := e.user()
	played := e.playAll(user)
	old, there := byTitle(e.items(), "movie", "Amber Atlas"), byTitle(e.items(), "movie", "Salt Road")
	e.list(user, old.ID, 4)
	e.list(user, there.ID, 7)

	// The first film's file is deleted, and its row goes 30 days later.
	// By then the second film's file is in the first one's folder.
	e.remove("Amber Atlas (1969)/Amber Atlas (1969).mkv")
	e.scan()
	if err := e.db.ApplyScan(ctx, e.lib.Roots[0].ID, db.ScanChanges{}, 1, 1<<62); err != nil {
		t.Fatal(err)
	}
	e.move("Salt Road (2005)/Salt Road (2005).mkv", "Amber Atlas (1969)/Amber Atlas (1969).mkv")
	e.scan()

	items := e.items()
	if len(items) != 1 || items[0].ID != there.ID || items[0].PathKey != "Amber Atlas (1969)" {
		t.Fatalf("the library holds %+v, want the film whose file is there, %d, in the folder its file is in", items, there.ID)
	}
	if g := e.gone(); len(g) != 1 || g[0].ID != old.ID {
		t.Fatalf("gone: %+v, want the film without files, %d", g, old.ID)
	}
	if got := e.marks(user); len(got) != 1 || !got[there.ID] || !played[there.ID] {
		t.Errorf("played %v, want the film whose file is there", got)
	}
	if e.listed(user, there.ID) != 7 || e.listed(user, old.ID) != 4 {
		t.Errorf("on My list since %d and %d, want 7 for the film that is there and 4 kept with the one that went",
			e.listed(user, there.ID), e.listed(user, old.ID))
	}
	e.unchanged("after the film without files gave way")
}

// TestAFileThatMovedTakesTheNearestCopy: a film is kept in two libraries,
// Films and Kids, as identical files, and the one in Films is watched
// and on My list. Then the file in Films is moved between two file
// systems, copied and then deleted. When it is missing, two files have
// its size and its fingerprint: the copy the move made, and the file
// that Kids has held all along. It takes the place of the nearest: the
// one in its own library, when it moved to another folder of Films, and
// otherwise the one a scan found last, when it moved to a third library.
// Before, it took the copy with the lowest id, which is the oldest: the
// watched film went to Kids in the place of Kids' own, and the file that
// had moved was a new film without history.
func TestAFileThatMovedTakesTheNearestCopy(t *testing.T) {
	for _, to := range []string{"another folder of its library", "a third library"} {
		t.Run(to, func(t *testing.T) {
			films := newEnv(t, "movies")
			kids := films.library("Kids", "movies")
			// Kids' copy is found by a later scan than its first, so it
			// was first seen then, and the copy in a folder never scanned
			// before when the file was last changed (D114): that one is
			// older by its date, and still the one found last.
			kids.scan()
			keep(t, films.root)
			films.put("Salt Road (2005)/Salt Road (2005).mkv")
			films.scan()
			films.probed()
			copyTree(t, filepath.Join(films.root, "Salt Road (2005)"), filepath.Join(kids.root, "Salt Road (2005)"))
			kids.scan()
			kids.probed()
			film, other := byTitle(films.items(), "movie", "Salt Road"), byTitle(kids.items(), "movie", "Salt Road")
			if film == nil || other == nil || film.ID == other.ID {
				t.Fatalf("the film in Films, %+v, and in Kids, %+v: want two films", film, other)
			}
			user := films.user()
			played := films.playAll(user)
			films.list(user, film.ID, 7)

			// Where it moves to, and the library that holds it then.
			now, root, dir := films, int64(0), ""
			if to == "a third library" {
				now = films.library("Archive", "movies")
				root, dir = now.lib.Roots[0].ID, now.root
			} else {
				root, dir = films.folder()
			}
			copyTree(t, filepath.Join(films.root, "Salt Road (2005)"), filepath.Join(dir, "Salt Road (2005)"))
			films.scan()
			now.scan()
			os.RemoveAll(filepath.Join(films.root, "Salt Road (2005)"))
			films.scan()
			now.scan()
			kids.scan()

			got := byTitle(now.items(), "movie", "Salt Road")
			if got == nil || got.ID != film.ID || got.RootID != root {
				t.Fatalf("the film that moved: %+v, want film %d in folder %d; Kids holds %+v", got, film.ID, root, kids.items())
			}
			if !maps.Equal(now.marks(user), played) || now.listed(user, film.ID) != 7 {
				t.Errorf("the film that moved: played %v, on My list since %d; want %v and 7", now.marks(user), now.listed(user, film.ID), played)
			}
			if it := kids.items(); len(it) != 1 || it[0].ID != other.ID {
				t.Errorf("Kids holds %+v, want its own film, %d, as it was", it, other.ID)
			}
			if g := kids.gone(); len(g) != 0 {
				t.Errorf("gone from Kids: %+v, want nothing", g)
			}
			for _, l := range []*env{films, kids, now} {
				if _, missing := l.files(); missing != 0 {
					t.Errorf("%s has %d files missing, want none", l.lib.Name, missing)
				}
			}
		})
	}
}

// takeOut takes a folder out of the library as the server does
// (PATCH /admin/libraries/{id}), and scans what it asks to scan.
func (e *env) takeOut(root int64, others ...*env) db.Followed {
	e.t.Helper()
	lib, followed, err := Change(context.Background(), e.db, e.lib.ID, db.LibraryChange{RemoveRoots: []int64{root}}, scan.FindCopies, 5)
	if err != nil {
		e.t.Fatal(err)
	}
	e.lib = lib
	before := e.seq()
	e.scan()
	for _, o := range others {
		o.scan()
	}
	if e.seq() != before {
		e.t.Errorf("the scan after folder %d was taken out took the sequence from %d to %d, want nothing left to change", root, before, e.seq())
	}
	return followed
}

// TestAFolderEmptiedIntoAnother: a folder of a library whose every file
// was moved into another folder, as when a disk is retired, lists empty,
// and a folder that held files and lists empty is one that is away, as a
// disk that is not mounted is: a scan takes nothing from it. The files
// are new files where they are now, and make new titles without history,
// beside the watched ones, which stay as files of the folder that is
// away. When an admin takes that folder out of the library, its files
// take the places of those that were found elsewhere, and the watched
// titles follow them, before the folder goes
// (docs/06-library-and-metadata.md, section 2.1, "A folder taken out").
// Before, they were deleted at once, with everything that hung on them.
func TestAFolderEmptiedIntoAnother(t *testing.T) {
	series := func(e *env) (n int) {
		for _, it := range e.items() {
			if it.Type == "series" {
				n++
			}
		}
		return n
	}
	for _, how := range []string{"renamed", "copied, and then deleted", "copied, and the files not probed yet"} {
		t.Run(how, func(t *testing.T) {
			e := newEnv(t, "shows")
			first := e.lib.Roots[0].ID
			second, more := e.folder()
			w := e.watch("Tidewater")
			from, to := filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater")
			if how == "renamed" {
				rename(t, from, to)
			} else {
				copyTree(t, from, to)
				e.scan()
				if how == "copied, and then deleted" {
					e.probed()
				}
				os.RemoveAll(from)
			}
			if err := os.Remove(filepath.Join(e.root, "notes.txt")); err != nil {
				t.Fatal(err)
			}
			e.scan()
			// A disk that is not mounted looks the same: the folder keeps
			// every file it held, until an admin takes it out.
			if got := byTitle(e.items(), "series", "Tidewater"); series(e) != 2 || got == nil || got.ID != w.series || got.RootID != first ||
				!maps.Equal(e.marks(w.user), w.played) || len(e.gone()) != 0 {
				t.Fatalf("with the first folder emptied: %d series, the first found %+v, played %v; want the watched one where it was, and a new one",
					series(e), got, e.marks(w.user))
			}

			if f := e.takeOut(first); f.Files != 3 || !reflect.DeepEqual(f.Libraries, []int64{e.lib.ID}) {
				t.Fatalf("what followed: %+v, want the 3 files, in this library", f)
			}
			// What went is the series that the files made as new files.
			for _, g := range e.gone() {
				if _, was := w.played[g.ID]; was || g.ID == w.series {
					t.Fatalf("an item of the watched series is gone: %+v", g)
				}
			}
			if n, err := e.db.SweepGone(context.Background(), 1<<62); err != nil || n != 5 {
				t.Fatalf("the sweep removed %d (%v), want the 5 items the moved files had made", n, err)
			}
			e.same(w, second, "with the emptied folder taken out")
		})
	}

	// What was found nowhere else goes with its folder, as it always did.
	t.Run("its files nowhere else", func(t *testing.T) {
		e := newEnv(t, "shows")
		first := e.lib.Roots[0].ID
		e.folder()
		w := e.watch("Tidewater")
		if f := e.takeOut(first); f.Files != 0 {
			t.Errorf("what followed: %+v, want nothing", f)
		}
		if got := e.marks(w.user); len(got) != 0 || len(e.items()) != 0 || len(e.gone()) != 0 || e.listed(w.user, w.series) != 0 {
			t.Errorf("played %v, %d items, %d gone: want nothing left of the folder", got, len(e.items()), len(e.gone()))
		}
	})

	// The way out of before still does what it did: with anything put into
	// the emptied folder, it is there, its files are missing, and a scan
	// gives them their places.
	t.Run("something put into it first", func(t *testing.T) {
		e := newEnv(t, "shows")
		first := e.lib.Roots[0].ID
		second, more := e.folder()
		w := e.watch("Tidewater")
		rename(t, filepath.Join(e.root, "Tidewater"), filepath.Join(more, "Tidewater"))
		os.Remove(filepath.Join(e.root, "notes.txt"))
		e.scan()
		keep(t, e.root)
		e.scan()
		if n, err := e.db.SweepGone(context.Background(), 1<<62); err != nil || n != 5 {
			t.Fatalf("the sweep removed %d (%v), want the 5 items the moved files had made", n, err)
		}
		e.same(w, second, "with something put into the emptied folder")
		e.takeOut(first)
		e.same(w, second, "with the emptied folder taken out after that")
	})
}

// TestAFilmMovedToAnotherFolderIsNotOfItsCategory: a film that follows
// its file to another folder of the library has left its category, as
// one moved to another category has (TestATitleThatLeavesItsCategoryIsNotOfIt).
// With four films and a stray video held, moving one film to the
// library's second folder leaves two that would go and none that would
// stay: the build is still held, and nothing goes. Before, the film that
// moved was counted with those that stay, the two were no more than half
// of four, and they went with nothing held.
func TestAFilmMovedToAnotherFolderIsNotOfItsCategory(t *testing.T) {
	e := newEnv(t, "movies")
	second, more := e.folder()
	keep(t, e.root)
	ids := e.films("films", 4)
	e.probed()
	user := e.user()
	played := e.playAll(user)
	same := func(when string) {
		t.Helper()
		if got := titled(e.items(), "movie"); !maps.Equal(got, ids) {
			t.Errorf("%s: the films are %v, want %v", when, got, ids)
		}
		if got := e.marks(user); !maps.Equal(got, played) {
			t.Errorf("%s: played %v, want %v", when, got, played)
		}
		if g := e.gone(); len(g) != 0 {
			t.Errorf("%s: gone: %+v, want none", when, g)
		}
	}

	e.put("films/Stray.mkv")
	e.scan()
	if e.built != (db.BuildResult{Held: 3}) {
		t.Fatalf("four films and a stray video: %+v, want three held and nothing written", e.built)
	}
	rename(t, filepath.Join(e.root, "films", "Film 02 (1982)"), filepath.Join(more, "Film 02 (1982)"))
	e.scan()
	if h := e.held(); e.built != (db.BuildResult{Held: 2}) || h == nil || h.Removes() != 2 {
		t.Fatalf("with a film moved to the second folder: %+v, held %+v; want two held and nothing written", e.built, h)
	}
	same("held")

	e.remove("films/Stray.mkv")
	e.scan()
	if e.built.Held != 0 || e.held() != nil {
		t.Fatalf("after the stray video went: %+v, held %+v", e.built, e.held())
	}
	same("put right")
	if f := byTitle(e.items(), "movie", "Film 02"); f == nil || f.RootID != second {
		t.Errorf("the film that moved: %+v, want it in folder %d", f, second)
	}
	e.unchanged("put right")
}
