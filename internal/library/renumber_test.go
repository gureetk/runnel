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
