// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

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

// exec writes to the database behind the server's back.
func (e *fetchEnv) exec(q string, args ...any) {
	e.t.Helper()
	raw, err := sql.Open("sqlite3", e.path+"?_busy_timeout=5000")
	if err != nil {
		e.t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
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

// TestNotListedInAnExistingLibrary: a library from before `listed` learns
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
	e.exec(`ALTER TABLE items DROP COLUMN listed`)
	e.exec(`DROP INDEX user_state_file`)  // of 0021
	e.exec(`DROP INDEX items_split_from`) // of 0022
	e.exec(`ALTER TABLE items DROP COLUMN split_from`)
	e.exec(`UPDATE meta SET value = '19' WHERE key = 'schema_version'`)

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

// TestNotListedIsNotReadFromAnOldAnswer: a file that comes because its
// episode did is not said to be unlisted from an answer that is older than
// the episode: one more than a day old is asked for again, once, and only
// where it lacks the episode.
func TestNotListedIsNotReadFromAnOldAnswer(t *testing.T) {
	e := newFetchEnv(t, "shows")
	e.withRemap()
	const dir = "Salt Road (2010) [tmdbid-700]/"
	e.put(dir + "Season 01/Salt Road - S01E11.mkv")
	e.running(700, 12)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	asked := func(what string, want int) {
		t.Helper()
		before := e.requests()
		e.scan()
		if got := e.requests() - before; got != want {
			t.Errorf("%s: %d requests, want %d", what, got, want)
		}
	}
	e.exec(`UPDATE provider_cache SET fetched_at = fetched_at - ?`, (3 * 24 * time.Hour).Milliseconds())
	e.put(dir + "Season 01/Salt Road - S01E12.mkv")
	asked("one that the old answer has", 0)
	e.running(700, 13, 6)
	e.put(dir + "Season 01/Salt Road - S01E13.mkv")
	asked("one added since", 1)
	e.wantUnlisted("one added since", id, 0)
	e.put(dir + "Season 02/Salt Road - S02E01.mkv")
	asked("a season added since", 2)
	e.wantUnlisted("a season added since", id, 0)
	e.exec(`UPDATE provider_cache SET fetched_at = fetched_at - ?`, (3 * 24 * time.Hour).Milliseconds())
	e.put(dir + "Season 01/Salt Road - S01E14.mkv")
	asked("one that is not there", 1)
	e.wantUnlisted("one that is not there", id, 1, "S1E14")
	asked("again", 0)
}

// TestNotListedComesBack: an episode whose file went and comes back is
// asked about again, since the provider may list it by then.
func TestNotListedComesBack(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	const dir = "Salt Road (2010) [tmdbid-700]/Season 01/"
	e.put(dir + "Salt Road - S01E01.mkv")
	e.put(dir + "Salt Road - S01E13.mkv")
	e.running(700, 12)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	e.wantUnlisted("there", id, 1, "S1E13")
	gone, err := e.db.Unlisted(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// As the build leaves it 30 days after the file went, and as the sweep
	// has not taken it yet.
	e.exec(`UPDATE items SET gone_since = ? WHERE id = ?`, time.Now().UnixMilli(), gone[0].ID)
	e.exec(`INSERT INTO gone_files (item_id, file_id) SELECT item_id, file_id FROM item_files WHERE item_id = ?`, gone[0].ID)
	e.exec(`DELETE FROM item_files WHERE item_id = ?`, gone[0].ID)
	e.wantUnlisted("gone", id, 0)
	e.running(700, 13)
	e.refresh(id)
	e.scan()
	e.wantUnlisted("back", id, 0)
	if c, err := e.db.Item(ctx, gone[0].ID, db.AllAccess()); err != nil || c.Title != "Invented S1E13" {
		t.Errorf("back: %+v %v", c, err)
	}
}

// TestRunningCountListedBeforeItsBuild: an episode of a running count
// that the provider's new counts have a place for is listed, though the
// build that moves it there waits: the series does not stay on the list,
// and is not fetched over and over.
func TestRunningCountListedBeforeItsBuild(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "shows")
	e.withRemap()
	for _, n := range []int{1, 2, 25} {
		e.put(fmt.Sprintf("Salt Road (2010) [tmdbid-700]/[Grp] Salt Road - %03d.mkv", n))
	}
	e.running(700, 12, 12)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	e.f.Remap = nil
	e.running(700, 12, 12, 12)
	e.refresh(id)
	if it, _ := e.onReview(id); it.Unlisted != 0 {
		t.Errorf("%d episodes, though the provider has them all", it.Unlisted)
	}
	if n, err := e.f.Queue(ctx, 0, false); err != nil || n != 0 {
		t.Errorf("queued %d fetches again (%v)", n, err)
	}
}

// aged makes every answer kept three days old.
func (e *fetchEnv) aged() {
	e.t.Helper()
	e.exec(`UPDATE provider_cache SET fetched_at = fetched_at - ?`, (3 * 24 * time.Hour).Milliseconds())
}

// TestRunningCountNotReadFromAnOldAnswer: a new episode of a running count
// that the provider's counts have a place for, and the season kept does
// not, has that season asked for again too.
func TestRunningCountNotReadFromAnOldAnswer(t *testing.T) {
	e := newFetchEnv(t, "shows")
	e.withRemap()
	file := func(n int) string { return fmt.Sprintf("Salt Road (2010) [tmdbid-700]/[Grp] Salt Road - %03d.mkv", n) }
	for _, n := range []int{1, 13, 24} {
		e.put(file(n))
	}
	e.running(700, 12, 12)
	e.scan()
	id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
	e.aged()
	e.running(700, 12, 13)
	e.put(file(25))
	before := e.requests()
	e.scan()
	if got := e.requests() - before; got != 2 {
		t.Errorf("%d requests, want the details and the one season", got)
	}
	e.wantUnlisted("added since", id, 0)
	if ep := e.episodes()[25]; ep.Title != "Invented S2E13" {
		t.Errorf("the new episode: %+v", ep)
	}
}

// TestAFailedRecheckKeepsTheAnswerAtHand: while the provider fails, a
// fetch writes what the answers kept hold, and says nothing of an episode
// that they lack, which is asked about later. So for a season's answer, and
// for the series' details.
func TestAFailedRecheckKeepsTheAnswerAtHand(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ name, file, title, grown string }{
		{"a season", "Season 01/Salt Road - S01E13", "Episode 13", "Invented S1E13"},
		{"the details", "Season 02/Salt Road - S02E01", "Episode 1", "Invented S2E1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newFetchEnv(t, "shows")
			e.withRemap()
			const dir = "Salt Road (2010) [tmdbid-700]/"
			e.put(dir + "Season 01/Salt Road - S01E11.mkv")
			e.running(700, 12)
			e.scan()
			id := e.itemIn("Salt Road (2010) [tmdbid-700]").ID
			e.aged()
			e.put(dir + "Season 01/Salt Road - S01E12.mkv")
			e.put(dir + c.file + ".mkv")
			e.tmdb.Fail = 500
			e.scan()
			e.wantUnlisted("while TMDB fails", id, 0)
			titles := func() (out []string) {
				items, err := e.db.LibraryItems(ctx, e.lib.ID)
				if err != nil {
					t.Fatal(err)
				}
				for _, it := range items {
					if it.Type == "episode" {
						out = append(out, it.Title)
					}
				}
				slices.Sort(out)
				return out
			}
			want := []string{c.title, "Invented S1E11", "Invented S1E12"}
			if got := titles(); !slices.Equal(got, want) {
				t.Errorf("while TMDB fails: %v, want %v", got, want)
			}

			e.tmdb.Fail = 0
			e.running(700, 13, 6)
			if n, err := e.f.Queue(ctx, 0, true); err != nil || n != 1 {
				t.Errorf("queued %d fetches (%v), want the one that failed", n, err)
			}
			e.exec(`UPDATE tasks SET run_after = 0`)
			e.drain()
			e.wantUnlisted("asked again", id, 0)
			if got := titles(); !slices.Contains(got, c.grown) {
				t.Errorf("asked again: %v, want %s", got, c.grown)
			}
		})
	}
}

// TestOneFailingSeasonStopsNoOther: a season that the provider always
// fails on does not keep a later one, whose kept answer lacks a new
// episode, from being asked for again.
func TestOneFailingSeasonStopsNoOther(t *testing.T) {
	e := newFetchEnv(t, "shows")
	e.withRemap()
	broken := func(counts ...int) {
		e.running(700, counts...)
		e.page(tmdb.SeasonPath("700", 1), tmdb.SeasonQuery(), `not what it should be`)
	}
	const dir = "Salt Road (2010) [tmdbid-700]/"
	e.put(dir + "Season 01/Salt Road - S01E01.mkv")
	e.put(dir + "Season 02/Salt Road - S02E06.mkv")
	broken(12, 6)
	e.scan()
	e.aged()
	broken(12, 7)
	e.put(dir + "Season 02/Salt Road - S02E07.mkv")
	e.scan()
	e.exec(`UPDATE tasks SET run_after = 0`) // the try after the one that failed
	e.drain()
	if ep := e.itemAt(2, 7); ep.Title != "Invented S2E7" {
		t.Errorf("the new episode: %+v", ep)
	}
}

func (e *fetchEnv) itemAt(season, episode int) db.ItemSummary {
	e.t.Helper()
	items, err := e.db.LibraryItems(context.Background(), e.lib.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, it := range items {
		if it.Type == "episode" && it.Season == season && it.Episode == episode {
			return it
		}
	}
	e.t.Fatalf("no episode S%dE%d", season, episode)
	return db.ItemSummary{}
}
