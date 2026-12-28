// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/probe"
)

// A folder that is copied to another root and then deleted, with scans
// in between (docs/06-library-and-metadata.md, section 2.1).

// twoRoots is a shows library with two roots, whose items each scan
// builds, and a series of three episodes in the first.
type twoRoots struct {
	*env
	second  int64
	more    string
	series  int64
	episode map[string]int64 // the first series' episodes, by file name
	bytes   map[string][]byte
}

func newTwoRoots(t *testing.T) *twoRoots {
	t.Helper()
	ctx := context.Background()
	e := &twoRoots{env: newEnv(t, "shows"), episode: map[string]int64{}, bytes: map[string][]byte{}}
	e.more = filepath.Join(t.TempDir(), "more")
	// Something that is no video stays in each root: one that held files
	// and lists empty is away.
	for _, dir := range []string{e.root, e.more} {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("kept"), 0o644)
	}
	lib, err := e.db.ChangeLibrary(ctx, e.lib.ID, db.LibraryChange{AddRoots: []string{e.more}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	e.lib, e.second = lib, lib.Roots[1].ID
	e.s.Built = func(ctx context.Context, id int64, scope db.Scope, allow db.Allowed) error {
		_, err := library.BuildWith(ctx, e.db, id, db.BuildOptions{Scope: scope, Allow: allow}, e.now.UnixMilli())
		return err
	}
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("Tidewater S01E%02d.mkv", i)
		p := e.put("Tidewater/Season 01/"+name, 3000+i)
		e.bytes[name], _ = os.ReadFile(p)
	}
	e.scanAll()
	e.probed()
	items, _ := e.db.LibraryItems(ctx, e.lib.ID)
	for _, it := range items {
		switch it.Type {
		case "series":
			e.series = it.ID
		case "episode":
			e.episode[fmt.Sprintf("Tidewater S01E%02d.mkv", it.Episode)] = it.ID
		}
	}
	if e.series == 0 || len(e.episode) != 3 {
		t.Fatalf("the series as it was made: %d, %v", e.series, e.episode)
	}
	return e
}

func (e *twoRoots) scanAll() {
	e.t.Helper()
	lib, _ := e.db.Library(context.Background(), e.lib.ID, db.AllAccess())
	if _, err := e.s.ScanLibrary(context.Background(), lib); err != nil {
		e.t.Fatal(err)
	}
}

// probed stores the fingerprint of each file that is there and has none.
func (e *twoRoots) probed() {
	e.t.Helper()
	ctx := context.Background()
	for _, r := range e.lib.Roots {
		known, _ := e.db.KnownFiles(ctx, r.ID)
		for _, k := range known {
			if k.MissingSince != 0 || k.Fingerprint != "" {
				continue
			}
			p := filepath.Join(r.Path, filepath.FromSlash(k.RelPath))
			fp, err := Fingerprint(p)
			if err != nil {
				e.t.Fatal(err)
			}
			e.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Path: p, Size: k.Size, MtimeNS: k.MtimeNS}, model.Probe{}, fp, probe.Version, 1)
		}
	}
}

// arrive writes a copy of an episode's file into the second root.
func (e *twoRoots) arrive(name string) {
	e.t.Helper()
	p := filepath.Join(e.more, "Tidewater", "Season 01", name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, e.bytes[name], 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// files counts the library's files by root, and those that are missing.
func (e *twoRoots) files() (first, second, missing int) {
	e.t.Helper()
	files, err := e.db.LibraryFiles(context.Background(), e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, f := range files {
		if f.RootID == e.second {
			second++
		} else {
			first++
		}
		if f.MissingSince != 0 {
			missing++
		}
	}
	return
}

// where gives, for each episode of the first series by file name, the
// root of the file it plays, 0 for one that is missing, and the series
// each is in.
func (e *twoRoots) where() (roots map[string]int64, series map[string]int64) {
	e.t.Helper()
	ctx := context.Background()
	at := map[int64]db.LibraryFile{}
	files, _ := e.db.LibraryFiles(ctx, e.lib.ID)
	for _, f := range files {
		at[f.ID] = f
	}
	items, err := e.db.LibraryItems(ctx, e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	roots, series = map[string]int64{}, map[string]int64{}
	for name, id := range e.episode {
		for _, it := range items {
			if it.ID != id {
				continue
			}
			series[name] = it.SeriesID
			if len(it.FileIDs) == 1 && at[it.FileIDs[0]].MissingSince == 0 {
				roots[name] = at[it.FileIDs[0]].RootID
			}
		}
	}
	return roots, series
}

// TestAFolderBeingMovedIsNotSplit: two of a series' three files have
// been copied to the second root when a scan runs, and then all three
// are gone from the first while the third copy is still on its way.
// Nothing is given a new place yet: the series is not split between
// where it was and where it is going. Once the third copy is there, the
// three files take their copies' places together, and the series is the
// one it was, in the second root.
func TestAFolderBeingMovedIsNotSplit(t *testing.T) {
	e := newTwoRoots(t)
	e.arrive("Tidewater S01E01.mkv")
	e.arrive("Tidewater S01E02.mkv")
	e.scanAll()
	os.RemoveAll(filepath.Join(e.root, "Tidewater"))
	e.scanAll()
	if first, second, missing := e.files(); first != 3 || second != 2 || missing != 3 {
		t.Fatalf("%d files in the first root, %d in the second, %d missing: want 3, 2 and 3 while the last is on its way", first, second, missing)
	}
	// The folder is looked at again once the file has been missing for
	// as long as a move is waited for.
	at, ok := e.s.nextLater()
	if want := e.now.Add(settleFor).UnixMilli(); !ok || at < want || at > want+2000 {
		t.Fatalf("the next look is at %d (%v), want %d or a little after", at, ok, want)
	}

	e.arrive("Tidewater S01E03.mkv")
	e.scanAll()
	if first, second, missing := e.files(); first != 0 || second != 3 || missing != 0 {
		t.Fatalf("%d files in the first root, %d in the second, %d missing: want the 3 in the second", first, second, missing)
	}
	roots, series := e.where()
	for name := range e.episode {
		if roots[name] != e.second || series[name] != e.series {
			t.Errorf("%s: its episode plays a file of root %d, in series %d; want root %d and series %d",
				name, roots[name], series[name], e.second, e.series)
		}
	}
	items, _ := e.db.LibraryItems(context.Background(), e.lib.ID)
	if len(items) != 5 {
		t.Fatalf("%d items, want the series, its season and its 3 episodes", len(items))
	}
}

// TestAFileDeletedInAMoveIsNotWaitedForForEver: the third file never
// arrives. Once it has been missing for as long as a move is waited for,
// the other two take their copies' places, and their episodes keep their
// ids; the third is missing where it was, as a deleted file is.
func TestAFileDeletedInAMoveIsNotWaitedForForEver(t *testing.T) {
	e := newTwoRoots(t)
	e.arrive("Tidewater S01E01.mkv")
	e.arrive("Tidewater S01E02.mkv")
	e.scanAll()
	os.RemoveAll(filepath.Join(e.root, "Tidewater"))
	e.scanAll()
	e.now = e.now.Add(settleFor + 2*1e9)
	// The scanner's own later look does it, as its loop runs it.
	if !e.s.runAsked(context.Background()) {
		t.Fatal("nothing was scanned when the wait was over")
	}
	if first, second, missing := e.files(); first != 1 || second != 2 || missing != 1 {
		t.Fatalf("%d files in the first root, %d in the second, %d missing: want 1, 2 and 1", first, second, missing)
	}
	roots, _ := e.where()
	if roots["Tidewater S01E01.mkv"] != e.second || roots["Tidewater S01E02.mkv"] != e.second || roots["Tidewater S01E03.mkv"] != 0 {
		t.Fatalf("the episodes play files of roots %v: want the first two in root %d, and the third missing", roots, e.second)
	}
}

// TestTheNearestCopiesAreGivenOutFirst: two libraries each hold the same
// film as identical files, and both files are deleted, the one in Films
// after it was copied to the second folder of Films. Two files are then
// missing, and one copy is there. It is the place of the file that was
// in its library, and not of the one with the lower id, which another
// library had: the nearest copies are given out first, over all the
// missing files. The other stays missing, as a deleted file is.
func TestTheNearestCopiesAreGivenOutFirst(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	e.s.Built = func(ctx context.Context, id int64, scope db.Scope, allow db.Allowed) error {
		_, err := library.BuildWith(ctx, e.db, id, db.BuildOptions{Scope: scope, Allow: allow}, e.now.UnixMilli())
		return err
	}
	// Something that is no video stays in each folder: one that held
	// files and lists empty is away.
	more, kidsRoot := filepath.Join(t.TempDir(), "more"), filepath.Join(t.TempDir(), "kids")
	for _, dir := range []string{e.root, more, kidsRoot} {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("kept"), 0o644)
	}
	films, err := e.db.ChangeLibrary(ctx, e.lib.ID, db.LibraryChange{AddRoots: []string{more}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	kids, err := e.db.CreateLibrary(ctx, "Kids", "movies", "default", []string{kidsRoot}, 1)
	if err != nil {
		t.Fatal(err)
	}
	scan := func(lib model.Library) {
		t.Helper()
		lib, _ = e.db.Library(ctx, lib.ID, db.AllAccess())
		if _, err := e.s.ScanLibrary(ctx, lib); err != nil {
			t.Fatal(err)
		}
	}
	// The file is one of a library when it has its bytes: Kids' first,
	// so that it has the lower id.
	const name = "Low Tide (2001)/Low Tide (2001).mkv"
	bytes := make([]byte, 4000)
	rand.Read(bytes)
	write := func(root string) string {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, bytes, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	inKids := write(kidsRoot)
	scan(kids)
	inFilms := write(e.root)
	scan(films)
	// Their fingerprints, as their probes would store them.
	for _, root := range []model.Root{kids.Roots[0], films.Roots[0]} {
		known, _ := e.db.KnownFiles(ctx, root.ID)
		k := known[name]
		p := filepath.Join(root.Path, filepath.FromSlash(name))
		fp, err := Fingerprint(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Path: p, Size: k.Size, MtimeNS: k.MtimeNS}, model.Probe{}, fp, probe.Version, 1); err != nil {
			t.Fatal(err)
		}
	}
	id := func(root model.Root) int64 {
		known, _ := e.db.KnownFiles(ctx, root.ID)
		return known[name].ID
	}
	kidsFile, filmsFile := id(kids.Roots[0]), id(films.Roots[0])
	if kidsFile == 0 || filmsFile == 0 || kidsFile > filmsFile {
		t.Fatalf("the files: %d in Kids and %d in Films, want Kids' the lower", kidsFile, filmsFile)
	}

	// The copy in the second folder of Films is found, and then both
	// files are deleted, and found missing before a copy is looked for.
	write(more)
	scan(films)
	os.Remove(inKids)
	os.Remove(inFilms)
	for _, lib := range []model.Library{kids, films} {
		for _, root := range lib.Roots {
			if _, err := e.s.scanRoot(ctx, root, lib.Kind, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := e.s.reunite(ctx, films); err != nil {
		t.Fatal(err)
	}

	second, _ := e.db.KnownFiles(ctx, films.Roots[1].ID)
	if got := second[name]; got.ID != filmsFile || got.MissingSince != 0 {
		t.Errorf("the file in the second folder of Films is %+v, want file %d, which was in Films, and there", got, filmsFile)
	}
	inKidsNow, _ := e.db.KnownFiles(ctx, kids.Roots[0].ID)
	if got := inKidsNow[name]; got.ID != kidsFile || got.MissingSince == 0 {
		t.Errorf("Kids' file is %+v, want file %d, missing where it was", got, kidsFile)
	}
}
