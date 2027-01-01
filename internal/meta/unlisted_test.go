// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
)

// onReview is a title's row of the review list, and whether it is there.
func (e *fetchEnv) onReview(id int64) (db.ReviewItem, bool) {
	e.t.Helper()
	page, err := e.db.Review(context.Background(), false, true, nil, 50)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, it := range page {
		if it.ID == id {
			return it, true
		}
	}
	return db.ReviewItem{}, false
}

// unlisted are the episodes that the provider does not list, as SxEy, with
// a star for one that was left.
func (e *fetchEnv) unlisted(id int64) []string {
	e.t.Helper()
	eps, err := e.db.Unlisted(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	out := []string{}
	for _, ep := range eps {
		s := fmt.Sprintf("S%dE%d", ep.Season, ep.Episode)
		if ep.Left {
			s += "*"
		}
		out = append(out, s)
	}
	return out
}

func (e *fetchEnv) refresh(id int64) {
	e.t.Helper()
	if err := e.f.Refresh(context.Background(), id, e.lib.ID); err != nil {
		e.t.Fatal(err)
	}
	e.drain()
}

func (e *fetchEnv) wantUnlisted(what string, id int64, n int, want ...string) {
	e.t.Helper()
	it, on := e.onReview(id)
	if on != (n > 0) || it.Unlisted != n {
		e.t.Errorf("%s: on the review list %v with %d episodes, want %d", what, on, it.Unlisted, n)
	}
	if got := e.unlisted(id); !slices.Equal(got, append([]string{}, want...)) {
		e.t.Errorf("%s: the episodes are %v, want %v", what, got, want)
	}
	if m := e.match(id); n > 0 && m.State != "matched" && m.State != "manual" {
		e.t.Errorf("%s: the series is %s", what, m.State)
	}
}

// TestEpisodesNotListed: an episode with a number that the provider does
// not list puts its series on the review list, matched as it was, with how
// many there are; specials, an episode without a number and a file with
// one episode of its two listed do not. An admin leaves them as they are
// until another such episode comes. A later fetch that finds one takes it
// off, and a season the provider has none of counts
// (docs/06-library-and-metadata.md, section 6.8).
func TestEpisodesNotListed(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	const dir = "Salt Road (2010) [tmdbid-700]/"
	for _, f := range []string{"Season 01/Salt Road - S01E01", "Season 01/Salt Road - S01E02", "Season 01/Salt Road - S01E12-E13",
		"Season 01/Salt Road - Making of", "Specials/Salt Road - S00E09", "Season 02/Salt Road - S02E01"} {
		e.put(dir + f + ".mkv")
	}
	e.running(700, 12, 6)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	e.wantUnlisted("every number listed", id, 0)

	e.put(dir + "Season 01/Salt Road - S01E14.mkv")
	e.put(dir + "Season 03/Salt Road - S03E01.mkv")
	e.scan()
	e.wantUnlisted("two that are not", id, 2, "S1E14", "S3E1")
	eps, _ := e.db.Unlisted(ctx, id)
	if eps[0].Title != "Episode 14" || eps[0].Path != e.root+"/"+dir+"Season 01/Salt Road - S01E14.mkv" {
		t.Errorf("the first: %+v", eps[0])
	}

	// Left as they are, through a build and a fetch, until a third comes.
	left, err := e.db.LeaveUnlisted(ctx, id, nil, true)
	if err != nil || len(left) != 2 {
		t.Fatalf("left %v: %v", left, err)
	}
	e.wantUnlisted("left as they are", id, 0, "S1E14*", "S3E1*")
	e.scan()
	e.refresh(id)
	e.wantUnlisted("left, and fetched again", id, 0, "S1E14*", "S3E1*")
	e.put(dir + "Season 01/Salt Road - S01E15.mkv")
	e.scan()
	e.wantUnlisted("another one", id, 1, "S1E14*", "S1E15", "S3E1*")

	// The provider adds them: a later fetch takes the entry away. One that
	// it drops again is asked about again, left before or not.
	e.running(700, 15, 6)
	e.refresh(id)
	e.wantUnlisted("listed since", id, 0, "S3E1*")
	e.running(700, 13, 6)
	e.refresh(id)
	e.wantUnlisted("dropped again", id, 2, "S1E14", "S1E15", "S3E1*")

	// An Undo puts back the ones named, and no others.
	if got, err := e.db.LeaveUnlisted(ctx, id, nil, true); err != nil || len(got) != 2 {
		t.Fatalf("left %v: %v", got, err)
	}
	if got, err := e.db.LeaveUnlisted(ctx, id, []int64{eps[0].ID, 99999}, false); err != nil || !slices.Equal(got, []int64{eps[0].ID}) {
		t.Fatalf("put back %v: %v", got, err)
	}
	e.wantUnlisted("one put back", id, 1, "S1E14", "S1E15*", "S3E1*")
}

// TestNotListedAfterAChangeOfMatch: another numbering, and another title,
// ask anew what the provider lists: what was left as it was is not left
// under its new number.
func TestNotListedAfterAChangeOfMatch(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	const dir = "Salt Road (2010) [tmdbid-700]/Season 01/Salt Road - S01E"
	for _, n := range []int{11, 12, 13, 14} {
		e.put(fmt.Sprintf("%s%02d.mkv", dir, n))
	}
	e.running(700, 12, 12)
	e.running(701, 13)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	// Without this the series is one running count, and maps.
	e.put("Salt Road (2010) [tmdbid-700]/Season 02/Salt Road - S02E01.mkv")
	e.scan()
	e.wantUnlisted("numbered by season", id, 2, "S1E13", "S1E14")
	if _, err := e.db.LeaveUnlisted(ctx, id, nil, true); err != nil {
		t.Fatal(err)
	}
	change := func(o db.Override) {
		t.Helper()
		if _, err := e.db.SetOverride(ctx, id, o, 1); err != nil {
			t.Fatal(err)
		}
		e.scan()
	}
	change(db.Override{Provider: "tmdb", Value: "700", EpisodeOffset: 1, Numbering: "seasons"})
	e.wantUnlisted("an offset", id, 3, "S1E13", "S1E14", "S1E15")
	change(db.Override{Provider: "tmdb", Value: "700", EpisodeOffset: -2, Numbering: "seasons"})
	e.wantUnlisted("an offset that fits", id, 0)
	change(db.Override{Provider: "tmdb", Value: "700", Numbering: "seasons"})
	if _, err := e.db.LeaveUnlisted(ctx, id, nil, true); err != nil {
		t.Fatal(err)
	}
	change(db.Override{Provider: "tmdb", Value: "701", Numbering: "seasons"})
	e.wantUnlisted("another title", id, 2, "S1E14", "S2E1")
}

// TestRunningCountLeft: the episodes of a running count that do not map
// are left as they are too, until another comes.
func TestRunningCountLeft(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, n := range []int{1, 2, 25} {
		e.put(fmt.Sprintf("Salt Road (2010) [tmdbid-700]/[Grp] Salt Road - %03d.mkv", n))
	}
	e.running(700, 12, 12)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	if it, on := e.onReview(id); !on || it.Unlisted != 1 || it.Running != 1 {
		t.Errorf("one that does not map: %v %+v", on, it)
	}
	if got, err := e.db.LeaveUnlisted(ctx, id, nil, true); err != nil || len(got) != 1 {
		t.Fatalf("left %v: %v", got, err)
	}
	e.scan()
	if it, on := e.onReview(id); on {
		t.Errorf("left as it is, it is on the list: %+v", it)
	}
	e.put("Salt Road (2010) [tmdbid-700]/[Grp] Salt Road - 026.mkv")
	e.scan()
	if it, on := e.onReview(id); !on || it.Unlisted != 1 || it.Left != 1 {
		t.Errorf("another that does not map: %v %+v", on, it)
	}
}

// TestNotListedInAnExistingLibrary: a library from before 0018 learns
// which episodes the provider does not list at the next start, without a
// step by hand. Only the series that may have one are read again, from the
// answers kept, so nothing is asked of the provider (docs/03-data-model.md,
// section 3).
func TestNotListedInAnExistingLibrary(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	for _, f := range []string{"Salt Road (2010) [tmdbid-700]/Season 01/Salt Road - S01E01", "Salt Road (2010) [tmdbid-700]/Season 01/Salt Road - S01E03",
		"Ferry Signal (2012) [tmdbid-701]/Season 01/Ferry Signal - S01E01"} {
		e.put(f + ".mkv")
	}
	e.running(700, 2)
	e.running(701, 2)
	e.scan()
	id, whole := e.itemIn("Salt Road (2010) [tmdbid-700]").ID, e.itemIn("Ferry Signal (2012) [tmdbid-701]").ID
	e.db.Close()
	raw, err := sql.Open("sqlite3", e.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE items DROP COLUMN listed`, `UPDATE meta SET value = '17' WHERE key = 'schema_version'`} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()

	before := e.requests()
	e.open("http://127.0.0.1:1") // nobody answers there
	if n, err := e.f.Queue(ctx, 0, false); err != nil || n != 1 {
		t.Errorf("queued %d fetches (%v), want the one of the series with a title from its number", n, err)
	}
	e.drain()
	if got := e.requests(); got != before {
		t.Errorf("%d requests", got-before)
	}
	e.wantUnlisted("after the upgrade", id, 1, "S1E3")
	e.wantUnlisted("a series with nothing missing", whole, 0)
	if n, err := e.f.Queue(ctx, 0, false); err != nil || n != 0 {
		t.Errorf("queued %d fetches again (%v)", n, err)
	}
}

// TestSeasonNotAtTheProvider: an episode of a series of which the
// provider has no season at all is not listed either, and is asked for no
// more often than the series is.
func TestSeasonNotAtTheProvider(t *testing.T) {
	e := newFetchEnv(t, "shows")
	e.withRemap()
	e.put("Quiet Station (2013) [tmdbid-704]/Quiet Station - 01.mkv")
	e.page(tmdb.SeriesPath("704"), tmdb.SeriesQuery(), `{"id":704,"name":"Quiet Station","seasons":[],"aggregate_credits":{"cast":[],"crew":[]},"images":{}}`)
	e.scan()
	id := e.itemIn("Quiet Station (2013) [tmdbid-704]").ID
	if it, on := e.onReview(id); !on || it.Unlisted != 1 {
		t.Errorf("%v %+v", on, it)
	}
	if n, err := e.f.Queue(context.Background(), 0, true); err != nil || n != 0 {
		t.Errorf("queued %d fetches again (%v)", n, err)
	}
}
