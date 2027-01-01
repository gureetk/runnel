// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// TestANewNumberingKeepsWhatWasWatched: after a match is changed by hand,
// every episode goes with its file, whatever numbers the files take. An
// offset gives most files a number that another file had, and an episode
// that stayed with its number would give what was watched of one file to
// the next (docs/06-library-and-metadata.md, section 5).
func TestANewNumberingKeepsWhatWasWatched(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	for _, rel := range []string{
		"Season 01/Ferry Signal - S01E01", "Season 01/Ferry Signal - S01E02", "Season 01/Ferry Signal - S01E03",
		"Season 02/Ferry Signal - S02E01", "Season 02/Ferry Signal - S02E02",
	} {
		e.put("Ferry Signal (2016)/" + rel + ".mkv")
	}
	e.scan()
	series := byTitle(e.items(), "series", "Ferry Signal")
	_, eps := children(e.items(), series.ID)
	of := map[int64]db.ItemSummary{} // file id -> the episode that plays it
	for _, ep := range eps {
		of[ep.FileIDs[0]] = ep
	}

	check := func(what string, season, episode int) {
		t.Helper()
		e.scan()
		_, now := children(e.items(), series.ID)
		if len(now) != len(eps) {
			t.Fatalf("%s: %d episodes, were %d", what, len(now), len(eps))
		}
		for _, ep := range now {
			was := of[ep.FileIDs[0]]
			if ep.ID != was.ID {
				t.Errorf("%s: the file of S%dE%d is episode %d now, was %d", what, was.Season, was.Episode, ep.ID, was.ID)
			}
			if ep.Season != was.Season+season || ep.Episode != was.Episode+episode {
				t.Errorf("%s: S%dE%d is S%dE%d", what, was.Season, was.Episode, ep.Season, ep.Episode)
			}
		}
	}
	set := func(o db.Override) {
		t.Helper()
		o.Provider, o.Value = "tmdb", "7"
		if _, err := e.db.SetOverride(ctx, series.ID, o, 1); err != nil {
			t.Fatal(err)
		}
	}
	set(db.Override{EpisodeOffset: 1})
	check("an episode offset", 0, 1)
	set(db.Override{SeasonOffset: 1})
	check("a season offset", 1, 0)
	set(db.Override{})
	check("no offset again", 0, 0)
	set(db.Override{EpisodeOffset: 1})
	check("an episode offset again", 0, 1)
	if err := e.db.ForgetMatch(ctx, series.ID); err != nil {
		t.Fatal(err)
	}
	check("the match forgotten", 0, 0)
}

// TestTwoFilesOfOneNumberKeepTheirEpisodes: an offset that would take a
// file's number below 1 leaves it where it was, where another file can
// come to be. The two are told apart by their files at every build, so
// each keeps its episode and what was watched of it.
func TestTwoFilesOfOneNumberKeepTheirEpisodes(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "shows")
	for _, n := range []string{"01", "02", "03", "04"} {
		e.put("Ferry Signal (2016)/Season 01/Ferry Signal - S01E" + n + ".mkv")
	}
	e.scan()
	series := byTitle(e.items(), "series", "Ferry Signal")
	_, eps := children(e.items(), series.ID)
	user, err := e.db.CreateUser(ctx, "ada", nil, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	var watched int64       // the file of episode 2
	of := map[int64]int64{} // file id -> the episode that plays it
	for _, ep := range eps {
		of[ep.FileIDs[0]] = ep.ID
		if ep.Episode == 2 {
			watched = ep.FileIDs[0]
			if _, err := e.db.MarkPlayed(ctx, user.ID, []int64{ep.ID}, true, 1, db.AllAccess()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := e.db.SetOverride(ctx, series.ID, db.Override{Provider: "tmdb", Value: "7", EpisodeOffset: -1}, 1); err != nil {
		t.Fatal(err)
	}
	for round := range 4 {
		before := e.seq()
		e.scan()
		if round > 0 && e.seq() != before {
			t.Errorf("scan %d: the sequence went from %d to %d with nothing new", round, before, e.seq())
		}
		_, now := children(e.items(), series.ID)
		if len(now) != 4 {
			t.Fatalf("scan %d: %d episodes, want 4", round, len(now))
		}
		for _, ep := range now {
			if of[ep.FileIDs[0]] != ep.ID {
				t.Errorf("scan %d: file %d is episode %d, was %d", round, ep.FileIDs[0], ep.ID, of[ep.FileIDs[0]])
			}
			states, err := e.db.StatesOf(ctx, user.ID, []int64{ep.ID}, db.AllAccess())
			if err != nil {
				t.Fatal(err)
			}
			if got := states[ep.ID].Played; got != (ep.FileIDs[0] == watched) {
				t.Errorf("scan %d: file %d played: %v", round, ep.FileIDs[0], got)
			}
		}
	}
}

// TestTheOneLeftOfTwoOfOneNumber: when the file of one of two episodes
// that an offset gives one number is gone for good, the other keeps its
// own episode, and takes neither the item nor what was watched of the one
// that went. The file that comes back finds them again.
func TestTheOneLeftOfTwoOfOneNumber(t *testing.T) {
	for _, gone := range []string{"01", "02"} {
		t.Run(gone, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t, "shows")
			file := func(n string) string { return "Ferry Signal (2016)/Season 01/Ferry Signal - S01E" + n + ".mkv" }
			for _, n := range []string{"01", "02", "03"} {
				e.put(file(n))
			}
			e.scan()
			series := byTitle(e.items(), "series", "Ferry Signal")
			user := e.user()
			_, eps := children(e.items(), series.ID)
			of := map[string]int64{"01": eps[0].ID, "02": eps[1].ID}
			left := map[string]string{"01": "02", "02": "01"}[gone]
			e.played(user, &db.ItemSummary{ID: of[gone]})
			if _, err := e.db.SetOverride(ctx, series.ID, db.Override{Provider: "tmdb", Value: "7", EpisodeOffset: -1, Numbering: "seasons"}, 1); err != nil {
				t.Fatal(err)
			}
			e.scan()
			e.remove(file(gone))
			e.scan()
			e.purge()
			e.scan()
			check := func(when string) {
				t.Helper()
				for _, ep := range e.items() {
					if ep.Type == "episode" && ep.ID == of[left] {
						if e.isPlayed(user, ep.ID) {
							t.Errorf("%s: the file of episode %s shows as played", when, left)
						}
						return
					}
				}
				t.Errorf("%s: the file of episode %s has another item", when, left)
			}
			check("gone for good")
			if _, now := children(e.items(), series.ID); len(now) != 2 {
				t.Errorf("%d episodes, want 2", len(now))
			}
			e.scan()
			check("built again")
			e.put(file(gone))
			e.scan()
			check("back")
			if !e.isPlayed(user, of[gone]) {
				t.Errorf("the file of episode %s is back, and not played", gone)
			}
		})
	}
}
