// SPDX-License-Identifier: GPL-3.0-or-later

package meta

// A film or a series that was one title and becomes another, by a match
// made by hand, by a match forgotten, or by an id put in its folder's name,
// ends as one that was the right title from the start (D86).

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/meta/tmdb"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
)

// meanwhile is the provider, which does something while its answer to one
// path is on the way, once.
type meanwhile struct {
	Provider
	path string
	do   func()
}

func (m *meanwhile) Get(ctx context.Context, path string, q url.Values, age time.Duration) (db.Cached, error) {
	ans, err := m.Provider.Get(ctx, path, q, age)
	if path == m.path && m.do != nil {
		do := m.do
		m.do = nil
		do()
	}
	return ans, err
}

// fingerprinted gives every file of the library's first root its
// fingerprint, as its probe does.
func (e *fetchEnv) fingerprinted() {
	e.t.Helper()
	ctx := context.Background()
	known, err := e.db.KnownFiles(ctx, e.lib.Roots[0].ID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, k := range known {
		p := filepath.Join(e.root, filepath.FromSlash(k.RelPath))
		fp, err := scan.Fingerprint(p)
		if err != nil {
			e.t.Fatal(err)
		}
		if _, err := e.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Path: p, Size: k.Size, MtimeNS: k.MtimeNS},
			model.Probe{}, fp, probe.Version, 1); err != nil {
			e.t.Fatal(err)
		}
	}
}

// TestMatchChangedDuringAFetch: a film matched to another title while the
// old one is fetched shows the new one, whether the build that the change
// asks for runs before the old answer is back or after it.
func TestMatchChangedDuringAFetch(t *testing.T) {
	for name, buildFirst := range map[string]bool{"the build after the answer": false, "the build before the answer": true} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e := newFetchEnv(t, "movies")
			e.put("Quiet Station (2012)/Quiet Station (2012).mkv")
			e.page("/movie/101", tmdb.MovieQuery(), movieJSON(101, "Copper Tower", "The wrong one.", "2007-01-01"))
			e.page("/movie/102", tmdb.MovieQuery(), movieJSON(102, "Quiet Station", "The right one.", "2012-05-01"))
			e.scan()
			film := e.item("movie", "Quiet Station")
			byHand := func(id string) {
				if _, err := e.db.SetOverride(ctx, film.ID, db.Override{Provider: "tmdb", Value: id}, time.Now().UnixMilli()); err != nil {
					t.Error(err)
				}
			}
			e.f.provider = &meanwhile{Provider: e.f.provider, path: "/movie/101", do: func() {
				byHand("102")
				if buildFirst {
					if _, err := library.BuildIn(ctx, e.db, e.lib.ID, nil, 2); err != nil {
						t.Error(err)
					}
				}
				// As the item's Refresh does, which can be pressed at
				// any moment.
				if err := e.f.Refresh(ctx, film.ID, e.lib.ID); err != nil {
					t.Error(err)
				}
			}}
			byHand("101")
			e.scan()
			e.scan()
			got, err := e.db.Item(ctx, film.ID, db.AllAccess())
			if err != nil {
				t.Fatal(err)
			}
			if got.Title != "Quiet Station" || got.Overview != "The right one." || got.Year != 2012 {
				t.Errorf("the film shows %q (%d), %q: the title it was matched to is 102", got.Title, got.Year, got.Overview)
			}
			if m := e.match(film.ID); m.State != "manual" || m.ExternalIDs["tmdb"] != "102" {
				t.Errorf("its match: %+v", m)
			}
		})
	}
}

// TestForgottenMatchIsSearchedByItsNames: a match that is forgotten is
// searched for again only once the item is titled from its names: a search
// before that asks for the title of the forgotten match, and finds it.
func TestForgottenMatchIsSearchedByItsNames(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "movies")
	e.withMatcher()
	e.put("Salt Road (2010)/Salt Road (2010).mkv")
	e.searched(false, "Salt Road", 2010, hit{id: 202, title: "Salt Road", date: "2010-06-01"})
	e.searched(false, "Copper Tower", 2007, hit{id: 303, title: "Copper Tower", date: "2007-01-01"})
	e.page("/movie/202", tmdb.MovieQuery(), movieJSON(202, "Salt Road", "A road by the sea.", "2010-06-01"))
	e.page("/movie/303", tmdb.MovieQuery(), movieJSON(303, "Copper Tower", "The wrong one.", "2007-01-01"))
	e.scan()
	film := e.item("movie", "Salt Road")
	if _, err := e.db.SetOverride(ctx, film.ID, db.Override{Provider: "tmdb", Value: "303"}, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.item("movie", "Copper Tower")

	if err := e.db.ForgetMatch(ctx, film.ID); err != nil {
		t.Fatal(err)
	}
	// Whatever asks for a search before the build gets none.
	if err := e.f.Refresh(ctx, film.ID, e.lib.ID); err != nil {
		t.Fatal(err)
	}
	e.drain()
	e.scan()
	if m := e.match(film.ID); m.State != "matched" || m.ExternalIDs["tmdb"] != "202" {
		t.Errorf("after forgetting the wrong match: %+v, want a search's match to 202", m)
	}
	if got := e.item("movie", "Salt Road"); got.Overview != "A road by the sea." {
		t.Errorf("the film: %+v", got)
	}
}

// TestAnotherTitleKeepsNothingOfTheOld: a series that becomes another
// title loses what the old one gave and the new one has not: the names of
// episodes, and pictures.
func TestAnotherTitleKeepsNothingOfTheOld(t *testing.T) {
	const folder = "Harbor Lantern (2021) [tmdbid-500]"
	for name, byName := range map[string]bool{"a match by hand": false, "an id put in the folder's name": true} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e := newFetchEnv(t, "shows")
			e.put(folder + "/Season 01/Harbor Lantern - S01E01.mkv")
			e.put(folder + "/Season 01/Harbor Lantern - S01E02.mkv")
			series := func(id int, name, overview string) string {
				b, _ := json.Marshal(map[string]any{"id": id, "name": name, "original_name": name, "overview": overview,
					"first_air_date": "2021-04-05", "seasons": []any{map[string]any{"season_number": 1, "episode_count": 2}},
					"aggregate_credits": map[string]any{"cast": []any{}, "crew": []any{}}})
				return string(b)
			}
			season := func(names ...string) string {
				var eps []any
				for i, n := range names {
					eps = append(eps, map[string]any{"episode_number": i + 1, "name": n})
				}
				b, _ := json.Marshal(map[string]any{"season_number": 1, "name": "Season 1", "episodes": eps})
				return string(b)
			}
			e.page("/tv/500", tmdb.SeriesQuery(), series(500, "Harbor Lantern", "A harbor town."))
			e.page("/tv/500/season/1", tmdb.SeasonQuery(), season("Old One", "Old Two"))
			e.page("/tv/501", tmdb.SeriesQuery(), series(501, "Salt Road", ""))
			e.page("/tv/501/season/1", tmdb.SeasonQuery(), season("New One"))
			e.scan()
			s := e.item("series", "Harbor Lantern")
			e.item("episode", "Old Two")
			if _, err := e.db.SetProviderImage(ctx, s.ID, "logo", "tmdb", db.ImageSet{Key: "aabbccdd", Widths: []int{500}}, "/logo.png"); err != nil {
				t.Fatal(err)
			}

			if byName {
				// A probe gives each file the fingerprint that tells a
				// renamed one from a new one.
				e.fingerprinted()
				renamed := strings.Replace(folder, "500", "501", 1)
				if err := os.Rename(filepath.Join(e.root, folder), filepath.Join(e.root, renamed)); err != nil {
					t.Fatal(err)
				}
			} else if _, err := e.db.SetOverride(ctx, s.ID, db.Override{Provider: "tmdb", Value: "501"}, time.Now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
			e.scan()

			got := e.item("series", "Salt Road")
			if got.ID != s.ID || got.Overview != "" {
				t.Errorf("the series: id %d (was %d), overview %q", got.ID, s.ID, got.Overview)
			}
			e.item("episode", "New One")
			e.item("episode", "Episode 2")
			if _, ok, err := e.db.ImageOfItem(ctx, s.ID, "logo", "aabbccdd"); err != nil || ok {
				t.Errorf("the old title's logo is still there: %v %v", ok, err)
			}
		})
	}
}
