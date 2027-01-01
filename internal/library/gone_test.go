// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// A build never deletes an item (D59; docs/06-library-and-metadata.md,
// sections 4.9 and 5).

// playAll marks every film and episode of the library played, and gives
// the ids it marked.
func (e *env) playAll(user int64) map[int64]bool {
	e.t.Helper()
	var ids []int64
	for _, it := range e.items() {
		if it.Type == "movie" || it.Type == "episode" {
			ids = append(ids, it.ID)
		}
	}
	if _, err := e.db.MarkPlayed(context.Background(), user, ids, true, 5, db.AllAccess()); err != nil {
		e.t.Fatal(err)
	}
	out := map[int64]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// marks are the ids of the items the person has played.
func (e *env) marks(user int64) map[int64]bool {
	e.t.Helper()
	var ids []int64
	for _, it := range e.items() {
		ids = append(ids, it.ID)
	}
	states, err := e.db.StatesOf(context.Background(), user, ids, db.AllAccess())
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[int64]bool{}
	for id, s := range states {
		if s.Played {
			out[id] = true
		}
	}
	return out
}

// titled are the ids of a type's items, by title.
func titled(items []db.ItemSummary, typ string) map[string]int64 {
	out := map[string]int64{}
	for _, it := range items {
		if it.Type == typ {
			out[it.Title] = it.ID
		}
	}
	return out
}

func (e *env) remove(rel string) {
	e.t.Helper()
	if err := os.RemoveAll(filepath.Join(e.root, filepath.FromSlash(rel))); err != nil {
		e.t.Fatal(err)
	}
}

// thirtyFilms puts 30 films below films/, scans, and marks them played.
func thirtyFilms(e *env, user int64) (ids map[string]int64, played map[int64]bool) {
	e.t.Helper()
	for i := 1; i <= 30; i++ {
		e.put(fmt.Sprintf("films/Film %02d (%d)/Film %02d (%d).mkv", i, 1980+i, i, 1980+i))
	}
	e.scan()
	ids = titled(e.items(), "movie")
	if len(ids) != 30 {
		e.t.Fatalf("%d films before, want 30", len(ids))
	}
	return ids, e.playAll(user)
}

// sameFilms holds the library to the 30 films it began with: every id,
// and every played mark.
func sameFilms(t *testing.T, e *env, user int64, ids map[string]int64, played map[int64]bool, when string) {
	t.Helper()
	now := titled(e.items(), "movie")
	for title, id := range ids {
		if now[title] != id {
			t.Errorf("%s: %q has id %d, want %d", when, title, now[title], id)
		}
	}
	marks := e.marks(user)
	for id := range played {
		if !marks[id] {
			t.Errorf("%s: item %d lost its played mark", when, id)
		}
	}
}

// One folder that fits no rule, dropped into a films library's category
// folder, leaves the category's films as they were: 30 titles, their ids
// and their played marks. The folder is a title of its own.
func TestStrayFolderKeepsFilms(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)

	e.put("films/unsorted/Stray.mkv")
	e.scan()
	items := e.items()
	if n := len(titled(items, "movie")); n != 31 {
		t.Errorf("%d films with the stray folder, want 31", n)
	}
	sameFilms(t, e, user, ids, played, "with the stray folder")
	stray := byTitle(items, "movie", "unsorted")
	if stray == nil || stray.PathKey != "films/unsorted" {
		t.Fatalf("the stray folder's film = %+v, want one keyed films/unsorted", stray)
	}

	// Named right, it is the same film still.
	e.fingerprint()
	e.move("films/unsorted", "films/Stray (2019)")
	e.scan()
	items = e.items()
	if n := len(titled(items, "movie")); n != 31 {
		t.Errorf("%d films after the rename, want 31", n)
	}
	sameFilms(t, e, user, ids, played, "after the rename")
	if s := byTitle(items, "movie", "Stray"); s == nil || s.ID != stray.ID {
		t.Errorf("the renamed film = %+v, want id %d", s, stray.ID)
	}
}

// Deleted instead, the stray folder leaves the 30 films too.
func TestStrayFolderDeleted(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)

	e.put("films/unsorted/Stray.mkv")
	e.scan()
	e.remove("films/unsorted")
	e.scan()
	sameFilms(t, e, user, ids, played, "after the stray folder was deleted")
}

// The shows variant: ten series of three episodes below series/, all
// played, and then a folder of loose episodes without a year or a season
// folder beside them.
func TestStrayFolderKeepsSeries(t *testing.T) {
	e := newEnv(t, "shows")
	user := e.user()
	for s := 1; s <= 10; s++ {
		for n := 1; n <= 3; n++ {
			e.put(fmt.Sprintf("series/Show %02d (%d)/Season 01/Show %02d - S01E%02d.mkv", s, 2000+s, s, n))
		}
	}
	e.scan()
	before := e.items()
	series, episodes := titled(before, "series"), map[int64]bool{}
	for _, it := range before {
		if it.Type == "episode" {
			episodes[it.ID] = true
		}
	}
	if len(series) != 10 || len(episodes) != 30 {
		t.Fatalf("%d series and %d episodes before, want 10 and 30", len(series), len(episodes))
	}
	played := e.playAll(user)

	e.put("series/New Show/New Show - 01.mkv")
	e.put("series/New Show/New Show - 02.mkv")
	e.scan()
	check := func(when string, want int) {
		t.Helper()
		items := e.items()
		now := titled(items, "series")
		if len(now) != want {
			t.Errorf("%s: %d series, want %d", when, len(now), want)
		}
		for title, id := range series {
			if now[title] != id {
				t.Errorf("%s: %q has id %d, want %d", when, title, now[title], id)
			}
		}
		have := map[int64]bool{}
		for _, it := range items {
			have[it.ID] = true
		}
		marks := e.marks(user)
		for id := range episodes {
			if !have[id] {
				t.Errorf("%s: episode %d is gone", when, id)
			}
			if played[id] && !marks[id] {
				t.Errorf("%s: episode %d lost its played mark", when, id)
			}
		}
	}
	check("with the stray folder", 11)
	if s := byTitle(e.items(), "series", "New Show"); s == nil || s.PathKey != "series/New Show" {
		t.Errorf("the stray folder's series = %+v, want one keyed series/New Show", s)
	}

	e.fingerprint()
	e.move("series/New Show", "series/New Show (2021)")
	e.scan()
	check("after the rename", 11)
}

// onReview are the ids of the items on the review list.
func (e *env) onReview() map[int64]string {
	e.t.Helper()
	list, err := e.db.Review(context.Background(), true, true, nil, 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[int64]string{}
	for _, it := range list {
		out[it.ID] = it.Path
	}
	return out
}

// unchanged runs a build of the whole library, which must do nothing and
// take no sequence value: a second build changes nothing.
func (e *env) unchanged(when string) {
	e.t.Helper()
	before := e.seq()
	if res := e.build(); res.Added+res.Changed+res.Removed != 0 || e.seq() != before {
		e.t.Errorf("%s: a second build did %+v, and the sequence went from %d to %d", when, res, before, e.seq())
	}
}

func (e *env) gone() []db.ItemSummary {
	e.t.Helper()
	g, err := e.db.GoneItems(context.Background(), e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return g
}

func (e *env) held() *db.Held {
	e.t.Helper()
	h, err := e.db.HeldOf(context.Background(), e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return h
}

// TestBuildNeverDeletesAnItem is the proof of D59: 30 films below films/,
// all played. A stray folder beside them leaves the 30 as they were, and
// is on the review list. The grouping folder taken away, for longer than
// a missing file is kept, and brought back: every id and every played
// mark as before, with what else hung on the films. And a second build
// changes nothing, at any point.
func TestBuildNeverDeletesAnItem(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	listed := ids["Film 07"]
	if err := e.db.SetListed(ctx, user, listed, true, 9, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.SetOverride(ctx, ids["Film 08"], db.Override{Provider: "tmdb", Value: "808"}, 9); err != nil {
		t.Fatal(err)
	}
	// A film beside the category: a folder that lists empty is read as
	// one that is away, and nothing in it as missing.
	e.put("Lone Lantern (1999)/Lone Lantern (1999).mkv")
	e.scan()
	e.unchanged("at first")

	e.put("films/unsorted/Stray.mkv")
	e.scan()
	items := e.items()
	if n := len(titled(items, "movie")); n != 32 {
		t.Fatalf("%d films with the stray folder, want 32", n)
	}
	sameFilms(t, e, user, ids, played, "with the stray folder")
	stray := byTitle(items, "movie", "unsorted")
	if stray == nil {
		t.Fatal("the stray folder made no film")
	}
	if p, ok := e.onReview()[stray.ID]; !ok || p != filepath.Join(e.root, "films", "unsorted") {
		t.Errorf("the stray folder's film on the review list: %q (%v), want its folder", p, ok)
	}
	if n := e.report()["films/unsorted/Stray.mkv"].Note; n == "" {
		t.Error("the parse report says nothing of the stray folder")
	}
	if g := e.gone(); len(g) != 0 {
		t.Errorf("gone with the stray folder: %+v", g)
	}
	e.unchanged("with the stray folder")

	// The grouping folder goes away: an unplugged disk's folder, or one
	// moved out by mistake. Its films stay, unavailable, while their
	// files are only missing.
	away := filepath.Join(t.TempDir(), "films")
	if err := os.Rename(filepath.Join(e.root, "films"), away); err != nil {
		t.Fatal(err)
	}
	e.scan()
	sameFilms(t, e, user, ids, played, "with the grouping folder away")
	e.unchanged("with the grouping folder away")

	// After 30 days the files' rows go, and the films with them: gone,
	// not deleted. They are in no list, and what hung on them is kept.
	e.purge()
	if got := kindsOf(e.items()); len(got) != 1 || got[0] != "movie Lone Lantern (1999)" {
		t.Fatalf("items after the files' rows went: %q, want the film beside the category only", got)
	}
	if g := e.gone(); len(g) != 31 {
		t.Fatalf("%d items gone, want the 31 films", len(g))
	}
	if e.held() != nil {
		t.Errorf("a build whose files' rows went was held: %+v", e.held())
	}
	if review := e.onReview(); len(review) != 1 {
		t.Errorf("the review list with the films gone: %v, want the film beside the category only", review)
	}
	e.unchanged("with the films gone")

	// Brought back, the folder makes the films again, and each is the
	// item it was.
	if err := os.Rename(away, filepath.Join(e.root, "films")); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if n := len(titled(e.items(), "movie")); n != 32 {
		t.Fatalf("%d films with the folder back, want 32", n)
	}
	sameFilms(t, e, user, ids, played, "with the folder back")
	if s := byTitle(e.items(), "movie", "unsorted"); s == nil || s.ID != stray.ID {
		t.Errorf("the stray folder's film with the folder back: %+v, want id %d", s, stray.ID)
	}
	if on, err := e.db.ListedOf(ctx, user, []int64{listed}, db.AllAccess()); err != nil || on[listed] != 9 {
		t.Errorf("My list with the folder back: %v (%v), want film %d listed at 9", on, err, listed)
	}
	if m := e.match(ids["Film 08"]); m.State != "manual" || m.ExternalIDs["tmdb"] != "808" {
		t.Errorf("the manual match with the folder back: %+v", m)
	}
	if g := e.gone(); len(g) != 0 {
		t.Errorf("still gone with the folder back: %+v", g)
	}
	e.unchanged("with the folder back")
}

// A video dropped straight into a category folder makes the folder read
// as one film's, with every film in it a version: such a build is held.
// It writes nothing, the library's row says what it would do, and a
// second build changes nothing. With the video taken out again the next
// scan builds, and nothing is held.
func TestStrayFileHoldsTheBuild(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	e.put("Lone Lantern (1999)/Lone Lantern (1999).mkv")
	e.scan()
	before := e.seq()

	e.put("films/Stray.mkv")
	e.scan()
	// The film with the lowest file would become the folder's film, and
	// the other 29 would go.
	if e.built.Held != 29 || e.built.Added+e.built.Changed+e.built.Removed != 0 {
		t.Fatalf("the build with the stray file: %+v, want 29 held and nothing written", e.built)
	}
	if e.seq() != before {
		t.Errorf("a held build took the sequence from %d to %d", before, e.seq())
	}
	if n := len(titled(e.items(), "movie")); n != 31 {
		t.Errorf("%d films under a held build, want 31", n)
	}
	sameFilms(t, e, user, ids, played, "under a held build")
	h := e.held()
	if h == nil || h.Removes() != 29 || len(h.Folders) != 1 || h.Folders[0] != (db.HeldFolder{Root: e.lib.Roots[0].ID, Top: "films", Removes: 29}) {
		t.Fatalf("held: %+v, want 29 in films", h)
	}
	if len(h.Examples) != 5 || h.Examples[0].Type != "movie" || h.Examples[0].Title != "Film 02" ||
		h.Examples[0].Key != "films/Film 02 (1982)" || h.Examples[0].Removes != 1 || h.Examples[0].Into != "films" {
		t.Errorf("examples: %+v, want five films, the first Film 02 going into films", h.Examples)
	}
	e.unchanged("under a held build")
	if again := e.held(); again == nil || again.Since != h.Since {
		t.Errorf("held after a second build: %+v, want it as it was", again)
	}

	// Another folder of the library is built all the same when a scan
	// looks at it alone, and what is held stays held.
	e.put("Paper Comets (2019)/Paper Comets (2019).mkv")
	e.scanFolders("Paper Comets (2019)")
	if byTitle(e.items(), "movie", "Paper Comets") == nil {
		t.Error("a folder scanned alone was not built while another is held")
	}
	if h := e.held(); h == nil || h.Removes() != 29 {
		t.Errorf("held after another folder's build: %+v", h)
	}

	// A scan an admin lets through for fewer items than would go is held
	// as before, and so is one let through for another folder.
	for _, allow := range []db.Allowed{
		{{Root: e.lib.Roots[0].ID, Top: "films", Removes: 28}},
		{{Root: e.lib.Roots[0].ID, Top: "Lone Lantern (1999)", Removes: 500}},
	} {
		e.allow = allow
		e.scan()
		if e.built.Held != 29 {
			t.Errorf("allowed %+v: %+v, want 29 held", allow, e.built)
		}
	}
	e.allow = nil

	// The video taken out, the folder is a category again at the next
	// scan, though the video's row stays for 30 days.
	e.remove("films/Stray.mkv")
	e.scan()
	if e.built.Held != 0 || e.held() != nil {
		t.Errorf("after the stray file went: built %+v, held %+v", e.built, e.held())
	}
	sameFilms(t, e, user, ids, played, "after the stray file went")
	if n := len(titled(e.items(), "movie")); n != 32 {
		t.Errorf("%d films after the stray file went, want 32", n)
	}
	if g := e.gone(); len(g) != 0 {
		t.Errorf("gone after the stray file went: %+v", g)
	}
	e.purge()
	sameFilms(t, e, user, ids, played, "after the stray file's row went")
}

// A held build that an admin lets through makes the items go, gone and
// not deleted: with the cause removed they come back, each the item it
// was, by its folder. One whose folder was renamed meanwhile comes back
// by its files. And after 30 days gone the sweep removes an item for
// good.
func TestLetThroughAndBack(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	e.fingerprint()

	e.put("films/Stray.mkv")
	e.scan()
	if e.built.Held != 29 {
		t.Fatalf("held %d, want 29", e.built.Held)
	}
	e.letThrough()
	if e.built.Held != 0 || e.built.Removed != 29 || e.held() != nil {
		t.Fatalf("let through: built %+v, held %+v", e.built, e.held())
	}
	if got := kindsOf(e.items()); len(got) != 1 || got[0] != "movie films" {
		t.Fatalf("items let through: %q, want the one film of the folder", got)
	}
	if g := e.gone(); len(g) != 29 {
		t.Fatalf("%d gone, want 29", len(g))
	}
	tombs, _ := e.db.TombstonesSince(ctx, 0, 100)
	if len(tombs) != 29 {
		t.Errorf("%d delete markers, want 29", len(tombs))
	}
	e.unchanged("let through")

	// A film moved out of the folder while it is gone comes back by its
	// file, under its new folder.
	e.move("films/Film 20 (2000)", "Film 20 (2000)")
	e.scan()
	if f := byTitle(e.items(), "movie", "Film 20"); f == nil || f.ID != ids["Film 20"] || f.PathKey != "Film 20 (2000)" {
		t.Errorf("the film moved out while gone: %+v, want id %d", f, ids["Film 20"])
	}
	if !e.isPlayed(user, ids["Film 20"]) {
		t.Error("the film moved out while gone lost its played mark")
	}

	// The stray file taken out: every film is back, the item it was.
	e.remove("films/Stray.mkv")
	e.scan()
	sameFilms(t, e, user, ids, played, "back")
	if n := len(titled(e.items(), "movie")); n != 30 {
		t.Errorf("%d films back, want 30", n)
	}
	if g := e.gone(); len(g) != 0 {
		t.Errorf("gone after all came back: %+v", g)
	}
	if tombs, _ := e.db.TombstonesSince(ctx, 0, 100); len(tombs) != 0 {
		t.Errorf("delete markers of items that came back: %+v", tombs)
	}
	e.unchanged("back")

	// A film whose folder is deleted goes when its file's row does, and
	// is removed for good 30 days after: here by a sweep of what went
	// before time 4, the purge's build being at 3.
	e.remove("films/Film 30 (2010)")
	e.scan()
	e.purge()
	if g := e.gone(); len(g) != 1 || g[0].ID != ids["Film 30"] || g[0].GoneSince != 3 {
		t.Fatalf("gone: %+v, want Film 30 since 3", g)
	}
	seq := e.seq()
	if n, err := e.db.SweepGone(ctx, 3); err != nil || n != 0 {
		t.Errorf("a sweep of what went before 3 removed %d (%v)", n, err)
	}
	if n, err := e.db.SweepGone(ctx, 4); err != nil || n != 1 {
		t.Errorf("a sweep of what went before 4 removed %d (%v), want 1", n, err)
	}
	if g := e.gone(); len(g) != 0 || e.seq() != seq {
		t.Errorf("after the sweep: gone %+v, sequence from %d to %d", g, seq, e.seq())
	}
	if st, _ := e.db.StatesOf(ctx, user, []int64{ids["Film 30"]}, db.AllAccess()); len(st) != 0 {
		t.Errorf("watch state of a swept film: %+v", st)
	}
	// Its folder made again is a new film.
	e.put("films/Film 30 (2010)/Film 30 (2010).mkv")
	e.scan()
	if f := byTitle(e.items(), "movie", "Film 30"); f == nil || f.ID == ids["Film 30"] {
		t.Errorf("a film made again after the sweep: %+v, want a new id", f)
	}
}

// The shows variant of a held build: a video dropped straight into a
// category of series makes it one series. Held, then let through, then
// put right: every series, season and episode is the item it was, with
// its played mark and a series' track choice.
func TestStrayFileAmongSeries(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	user := e.user()
	for s := 1; s <= 10; s++ {
		for n := 1; n <= 3; n++ {
			e.put(fmt.Sprintf("series/Show %02d (%d)/Season 01/Show %02d - S01E%02d.mkv", s, 2000+s, s, n))
		}
	}
	e.scan()
	before := keyed(e.items())
	if len(before) != 50 {
		t.Fatalf("%d items before, want 10 series, 10 seasons and 30 episodes", len(before))
	}
	played := e.playAll(user)
	prefs := db.Prefs{AudioLang: "jpn", SubLang: "eng", SubMode: "on"}
	chosen := before["series series/Show 04 (2004)"].ID
	if err := e.db.SetItemPrefs(ctx, user, chosen, prefs, db.AllAccess()); err != nil {
		t.Fatal(err)
	}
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
		if levels, err := e.db.PrefLevels(ctx, user, db.PrefsAt{Series: chosen}, db.AllAccess()); err != nil || levels[0].Prefs != prefs {
			t.Errorf("%s: the series' track choice: %+v (%v)", when, levels, err)
		}
	}

	e.put("series/Stray - S01E04.mkv")
	e.scan()
	// One series would become the folder's, with its three episodes; the
	// other nine and their 27 episodes would go.
	if e.built.Held != 36 {
		t.Fatalf("held %d, want 36", e.built.Held)
	}
	same("held")
	if h := e.held(); h == nil || len(h.Examples) != 5 || h.Examples[0].Type != "series" || h.Examples[0].Removes != 4 || h.Examples[0].Into != "series" {
		t.Errorf("held: %+v, want series of four items each going into series", h)
	}

	e.letThrough()
	if e.built.Held != 0 {
		t.Fatalf("let through: %+v", e.built)
	}
	if got := titled(e.items(), "series"); len(got) != 1 {
		t.Fatalf("series let through: %v, want one", got)
	}
	if g := e.gone(); len(g) != 9+9+27 {
		t.Errorf("%d gone, want nine series, their seasons and their 27 episodes", len(g))
	}
	e.unchanged("let through")

	e.remove("series/Stray - S01E04.mkv")
	e.scan()
	same("back")
	if g := e.gone(); len(g) != 1 {
		// The stray file's episode: its file is missing, in no folder of a
		// series, and makes no item.
		t.Errorf("gone after all came back: %+v, want the stray file's episode only", g)
	}
	e.unchanged("back")
}

// TestAStrayTitleIsOnTheReviewList: a title whose folder fits no rule of
// its grouping folder is on the review list whatever the matcher made of
// it, until an admin has matched it or its folder fits.
func TestAStrayTitleIsOnTheReviewList(t *testing.T) {
	e := newEnv(t, "movies")
	ctx := context.Background()
	thirtyFilms(e, e.user())
	e.put("films/unsorted/Stray.mkv")
	e.scan()
	stray := byTitle(e.items(), "movie", "unsorted")
	if stray == nil {
		t.Fatal("the stray folder made no film")
	}
	matched := func() {
		t.Helper()
		var in []db.ImportMatch
		for _, it := range e.items() {
			in = append(in, db.ImportMatch{ItemID: it.ID, IDs: map[string]string{"tmdb": fmt.Sprint(1000 + it.ID)}})
		}
		if _, err := e.db.ImportMatches(ctx, in, true); err != nil {
			t.Fatal(err)
		}
	}
	listed := func(when string, want bool) {
		t.Helper()
		list, err := e.db.Review(ctx, true, true, nil, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list {
			if it.ID != stray.ID {
				t.Errorf("%s: %q is on the review list", when, it.Title)
			} else if !it.Stray || it.State != "review" {
				t.Errorf("%s: the stray title is on the list as %+v, want as review, and stray", when, it)
			}
		}
		if (len(list) > 0) != want {
			t.Errorf("%s: %d items on the review list, want the stray title there: %v", when, len(list), want)
		}
		if _, review, err := e.db.ReviewCounts(ctx); err != nil || (review == 1) != want {
			t.Errorf("%s: the list counts %d on review (%v)", when, review, err)
		}
	}
	matched()
	listed("every film matched", true)
	e.unchanged("with a stray title matched")

	// An admin's match takes it off; forgetting the match and matching
	// it as a search would puts it back.
	if _, err := e.db.SetOverride(ctx, stray.ID, db.Override{Provider: "tmdb", Value: "77"}, 5); err != nil {
		t.Fatal(err)
	}
	listed("matched by an admin", false)
	e.scan()
	listed("matched by an admin, and built again", false)
	if err := e.db.ForgetMatch(ctx, stray.ID); err != nil {
		t.Fatal(err)
	}
	matched()
	listed("the admin's match forgotten", true)

	// Its folder given a year, it is a film like the others, the same one.
	e.fingerprint()
	e.move("films/unsorted", "films/Unsorted (2001)")
	e.scan()
	if it := byTitle(e.items(), "movie", "Unsorted"); it == nil || it.ID != stray.ID {
		t.Fatalf("the folder renamed made %+v, want the film %d", it, stray.ID)
	}
	listed("its folder renamed with a year", false)
	e.unchanged("with the folder renamed")
}
