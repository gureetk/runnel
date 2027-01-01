// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
)

type changeAnswer struct {
	matchAnswer
	Changed *bool `json:"changed"`
}

// TestChangeAMatch: GET /admin/items/{id}/match gives the match of a title
// that is matched, with its numbering and its offsets, so that a dialog
// can begin from it. Saving what is there already writes nothing and
// builds nothing, for a match made by hand and for one that matching
// made, which stays one; anything else is saved (docs/04-api.md, section
// 8.4).
func TestChangeAMatch(t *testing.T) {
	ctx := context.Background()
	b := newBrowseWith(t, "Salt Road (2010)/Salt Road - 01.mkv", "Salt Road (2010)/Salt Road - 02.mkv")
	b.fetches, b.matches = &fakeFetches{}, &fakeMatches{}
	series := b.series(t)
	path := "/api/v1/admin/items/" + idStr(series.ID) + "/match"
	now := func() string {
		t.Helper()
		rec := b.call(t, "GET", path, b.token, "", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET match: %d %s", rec.Code, rec.Body.String())
		}
		return strings.TrimSpace(rec.Body.String())
	}
	if got, want := now(), `{"match":{"state":"unmatched","confidence":null},"external_ids":{},"title":"Salt Road","year":2010,"poster":null,`+
		`"provider":null,"value":null,"season_offset":0,"episode_offset":0,"numbering":null,"anime_lists":null}`; got != want {
		t.Errorf("without a match:\n%s\nwant\n%s", got, want)
	}

	if _, err := b.db.ApplySearch(ctx, series.ID, "Salt Road", 2010, db.SearchOutcome{Provider: "tmdb", Value: "700", Score: 0.97, Candidates: 1}); err != nil {
		t.Fatal(err)
	}
	if got, want := now(), `{"match":{"state":"matched","confidence":0.97},"external_ids":{"tmdb":"700"},"title":"Salt Road","year":2010,"poster":null,`+
		`"provider":"tmdb","value":"700","season_offset":0,"episode_offset":0,"numbering":null,"anime_lists":null}`; got != want {
		t.Errorf("matched by search:\n%s\nwant\n%s", got, want)
	}

	put := func(what, body, state string, changed bool) {
		t.Helper()
		scans := &scansAsked{}
		b.scans = scans
		before, _ := b.db.Seq(ctx)
		var a changeAnswer
		if rec := b.call(t, "PUT", path, b.token, "", json.RawMessage(body), &a); rec.Code != 200 || a.Match.State != state || a.ExternalIDs["tmdb"] == "" {
			t.Fatalf("%s: %d %s", what, rec.Code, rec.Body.String())
		}
		after, _ := b.db.Seq(ctx)
		if a.Changed == nil || *a.Changed != changed || (after != before) != changed || (len(scans.gotFolders()) != 0) != changed {
			t.Errorf("%s: changed %v, sequence %d to %d, scans %v; want changed %v", what, a.Changed, before, after, scans.gotFolders(), changed)
		}
		if changed {
			if _, err := library.BuildIn(ctx, b.db, 2, nil, 2); err != nil {
				t.Fatal(err)
			}
		}
	}
	put("what matching gave, saved", `{"provider":"tmdb","value":"700","season_offset":0,"episode_offset":0,"numbering":""}`, "matched", false)
	put("an offset", `{"provider":"tmdb","value":"700","season_offset":1,"episode_offset":-1,"numbering":"absolute"}`, "manual", true)
	if got := now(); !strings.Contains(got, `"state":"manual"`) ||
		!strings.Contains(got, `"provider":"tmdb","value":"700","season_offset":1,"episode_offset":-1,"numbering":"absolute","anime_lists":null`) {
		t.Errorf("matched by hand: %s", got)
	}
	put("the offset, saved again", `{"provider":"tmdb","value":"700","season_offset":1,"episode_offset":-1,"numbering":"absolute"}`, "manual", false)
	put("the numbering alone", `{"provider":"tmdb","value":"700","season_offset":1,"episode_offset":-1}`, "manual", true)
	put("another series", `{"provider":"tmdb","value":"701","season_offset":1,"episode_offset":-1}`, "manual", true)
	if got := b.series(t); got.ID != series.ID {
		t.Errorf("the series' id is %d, was %d", got.ID, series.ID)
	}
	b.call(t, "PUT", path, b.token, "", json.RawMessage(`{"provider":"none"}`), nil)
	if got := now(); !strings.Contains(got, `"state":"ignored"`) || !strings.Contains(got, `"provider":"none","value":null,"season_offset":0`) {
		t.Errorf("left unmatched: %s", got)
	}

	var eps itemsPage
	b.call(t, "GET", "/api/v1/items?parent="+idStr(series.ID), b.token, "", nil, &eps)
	if rec := b.call(t, "GET", "/api/v1/admin/items/"+idStr(eps.Items[0].ID)+"/match", b.token, "", nil, nil); rec.Code != 400 {
		t.Errorf("a season's match: %d", rec.Code)
	}
	if rec := b.call(t, "GET", "/api/v1/admin/items/99999/match", b.token, "", nil, nil); rec.Code != 404 {
		t.Errorf("no such item: %d", rec.Code)
	}
}

// TestPreviewBelowTheFirstEpisode: a file that an offset would number
// below 1 stays where it was, so the preview says that it does not map,
// though the provider has an episode of its old number.
func TestPreviewBelowTheFirstEpisode(t *testing.T) {
	b := newBrowseWith(t, "Salt Road (2010)/Season 01/Salt Road - S01E01.mkv", "Salt Road (2010)/Season 01/Salt Road - S01E02.mkv")
	b.fetches, b.matches = &fakeFetches{}, &fakeMatches{}
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
		t.Fatal(err)
	}
	var p struct {
		Mapped, Unmapped int
		Samples          []previewSample
	}
	if rec := b.call(t, "PUT", "/api/v1/admin/items/"+idStr(b.series(t).ID)+"/match?dry_run=true", b.token, "",
		json.RawMessage(`{"provider":"tmdb","value":"700","episode_offset":-1}`), &p); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if p.Mapped != 1 || p.Unmapped != 1 || p.Samples[0].Season != nil {
		t.Errorf("the preview: %+v", p)
	}
}

// TestChangeAMatchNumberedByAnimeLists: a series that Anime-Lists numbers
// says so, and the preview of what it has already is numbered by it, as
// saving that leaves it.
func TestChangeAMatchNumberedByAnimeLists(t *testing.T) {
	ctx := context.Background()
	b := newBrowseWith(t, "Salt Road (2010)/Salt Road - 01.mkv", "Salt Road (2010)/Salt Road - 02.mkv")
	b.fetches, b.matches = &fakeFetches{}, &fakeMatches{}
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(ctx, &key, 1); err != nil {
		t.Fatal(err)
	}
	anime := "anime"
	if _, err := b.db.ChangeLibrary(ctx, 2, db.LibraryChange{Profile: &anime}, 1); err != nil {
		t.Fatal(err)
	}
	gen, err := b.db.BeginAnimeImport(ctx, "anime-list-master.xml", "map")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.db.AddAnimeMaps(ctx, gen, []db.AnimeMap{{AniDB: 9101, TMDBTV: 700, TMDBSeason: 2, TMDBOffset: 12}}); err != nil {
		t.Fatal(err)
	}
	if err := b.db.FinishAnimeImport(ctx, "anime-list-master.xml", "map", gen, "test", 1, 1); err != nil {
		t.Fatal(err)
	}
	series := b.series(t)
	if _, err := b.db.ApplySearch(ctx, series.ID, "Salt Road", 2010, db.SearchOutcome{Provider: "tmdb", Value: "700", AniDB: "9101"}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/admin/items/" + idStr(series.ID) + "/match"
	if got := b.call(t, "GET", path, b.token, "", nil, nil).Body.String(); !strings.Contains(got, `"numbering":null,"anime_lists":{"season_offset":1,"episode_offset":12}`) {
		t.Errorf("the match: %s", got)
	}
	first := func(body string) previewSample {
		t.Helper()
		var p struct{ Samples []previewSample }
		if rec := b.call(t, "PUT", path+"?dry_run=true", b.token, "", json.RawMessage(body), &p); rec.Code != 200 || len(p.Samples) == 0 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
		return p.Samples[0]
	}
	if s := first(`{"provider":"tmdb","value":"700"}`); s.Season == nil || *s.Season != 2 || *s.Episode != 13 {
		t.Errorf("the preview of the match it has: %+v, want S2E13", s)
	}
	if s := first(`{"provider":"tmdb","value":"700","numbering":"seasons"}`); s.Season == nil || *s.Season != 1 || *s.Episode != 1 {
		t.Errorf("the preview by season: %+v, want S1E1", s)
	}
}
