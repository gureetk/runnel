// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/parse"
)

// TestUnlisted: the review list says how many episodes of a matched
// series the provider does not list, GET /admin/items/{id}/unlisted which
// they are, with their files, and PUT there leaves them as they are and
// names those it changed, so that an Undo puts back those
// (docs/04-api.md, section 8.4; 06 §6.8).
func TestUnlisted(t *testing.T) {
	ctx := context.Background()
	b := newBrowseWith(t, "Salt Road (2010)/Season 01/Salt Road - S01E01.mkv", "Salt Road (2010)/Season 01/Salt Road - S01E02.mkv",
		"Salt Road (2010)/Season 01/Salt Road - S01E03-E04.mkv")
	series := b.series(t)
	if _, err := b.db.ApplySearch(ctx, series.ID, "Salt Road", 2010, db.SearchOutcome{Provider: "tmdb", Value: "700", Score: 0.97, Candidates: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := library.BuildIn(ctx, b.db, 2, nil, 2); err != nil {
		t.Fatal(err)
	}
	if onList(b.review(t, ""), series.ID) != nil {
		t.Fatal("the series is on the list before it is fetched")
	}
	if _, err := b.db.ApplySeason(ctx, series.ID, db.SeasonMetadata{Number: 1, Episodes: []db.EpisodeMetadata{{Number: 1, Title: "Invented"}}}, parse.SortTitle, 3); err != nil {
		t.Fatal(err)
	}
	onReview := func(what, why string) {
		t.Helper()
		it := onList(b.review(t, "?state=review"), series.ID)
		if it == nil {
			if why != "" {
				t.Errorf("%s: not on the list", what)
			}
			return
		}
		if string(it.Why) != why || it.State != "review" {
			t.Errorf("%s: %s, %s, want %s", what, it.State, it.Why, why)
		}
	}
	onReview("fetched", `{"episodes":2,"reason":"unlisted"}`)

	path := "/api/v1/admin/items/" + idStr(series.ID) + "/unlisted"
	var list struct {
		Episodes []unlistedBody `json:"episodes"`
	}
	raw := b.call(t, "GET", path, b.token, "", nil, &list).Body.String()
	if len(list.Episodes) != 2 || list.Episodes[0].Left ||
		!strings.Contains(raw, `"season":1,"episode":2,"episode_end":null,"absolute":null,"title":"Episode 2","path":"`) ||
		!strings.HasSuffix(list.Episodes[0].Path, "/Salt Road (2010)/Season 01/Salt Road - S01E02.mkv") ||
		!strings.Contains(raw, `"season":1,"episode":3,"episode_end":4,`) {
		t.Fatalf("the episodes: %s", raw)
	}
	second, third := list.Episodes[0].ID, list.Episodes[1].ID

	put := func(what, body, want string) {
		t.Helper()
		before, _ := b.db.Seq(ctx)
		rec := b.call(t, "PUT", path, b.token, "", json.RawMessage(body), nil)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != want {
			t.Errorf("%s: %d %s, want %s", what, rec.Code, got, want)
		}
		if after, _ := b.db.Seq(ctx); after != before {
			t.Errorf("%s: stamped an item", what)
		}
	}
	put("one", `{"left":true,"episodes":[`+idStr(second)+`]}`, `{"episodes":[`+idStr(second)+`]}`)
	onReview("one left", `{"episodes":1,"reason":"unlisted"}`)
	put("the rest", `{"left":true}`, `{"episodes":[`+idStr(third)+`]}`)
	onReview("all left", "")
	put("again", `{"left":true}`, `{"episodes":[]}`)
	put("none", `{"left":false,"episodes":[]}`, `{"episodes":[]}`)
	put("undone", `{"left":false,"episodes":[`+idStr(third)+`]}`, `{"episodes":[`+idStr(third)+`]}`)
	onReview("undone", `{"episodes":1,"reason":"unlisted"}`)

	if rec := b.call(t, "PUT", path, b.token, "", json.RawMessage(`{}`), nil); rec.Code != 400 {
		t.Errorf("without left: %d", rec.Code)
	}
	for _, method := range []string{"GET", "PUT"} {
		for target, code := range map[string]int{idStr(second): 400, "99999": 404} {
			if rec := b.call(t, method, "/api/v1/admin/items/"+target+"/unlisted", b.token, "", json.RawMessage(`{"left":true}`), nil); rec.Code != code {
				t.Errorf("%s of item %s: %d, want %d", method, target, rec.Code, code)
			}
		}
	}
}

// TestWhyUnlisted: what the review list says of a matched series, from
// what the build and the fetch found.
func TestWhyUnlisted(t *testing.T) {
	const note = `{"reason":"unmapped","files":3}`
	for _, c := range []struct {
		name string
		it   db.ReviewItem
		want string
	}{
		{"by season", db.ReviewItem{Matched: true, Unlisted: 2}, `{"episodes":2,"reason":"unlisted"}`},
		{"a running count, not fetched yet", db.ReviewItem{Matched: true, Note: note}, `{"files":3,"reason":"unmapped"}`},
		{"a running count, one left", db.ReviewItem{Matched: true, Note: note, Unlisted: 2, Running: 2, Left: 1}, `{"files":2,"reason":"unmapped"}`},
		{"both", db.ReviewItem{Matched: true, Note: note, Unlisted: 4, Running: 3}, `{"episodes":4,"reason":"unlisted"}`},
		{"in a folder that fits no rule", db.ReviewItem{Matched: true, Unlisted: 1, Stray: true}, `{"episodes":1,"reason":"unlisted","stray":true}`},
		{"for that alone, the rest left", db.ReviewItem{Matched: true, Note: note, Left: 3, Stray: true}, `{"reason":"stray","stray":true}`},
		{"an id the provider does not have", db.ReviewItem{Note: `{"reason":"id_not_found"}`, Unlisted: 2}, `{"reason":"id_not_found"}`},
	} {
		c.it.Type = "series"
		if got := string(why(c.it)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// TestPreviewByTheSeasonsOwnNumbers: for files numbered by season the
// preview counts what the provider lists by the season's own numbers,
// which may run on from the season before, as a fetch does; where they
// cannot be read it goes by how many there are.
func TestPreviewByTheSeasonsOwnNumbers(t *testing.T) {
	b := newBrowseWith(t, "Salt Road (2010)/Season 01/Salt Road - S01E01.mkv", "Salt Road (2010)/Season 02/Salt Road - S02E01.mkv",
		"Salt Road (2010)/Season 02/Salt Road - S02E62.mkv", "Salt Road (2010)/Season 02/Salt Road - S02E87-E88.mkv")
	b.fetches, b.matches = &fakeFetches{}, &continuedMatches{}
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
		t.Fatal(err)
	}
	var p struct{ Mapped, Unmapped int }
	body := json.RawMessage(`{"provider":"tmdb","value":"710","numbering":"seasons"}`)
	path := "/api/v1/admin/items/" + idStr(b.series(t).ID) + "/match?dry_run=true"
	if rec := b.call(t, "PUT", path, b.token, "", body, &p); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if p.Mapped != 3 || p.Unmapped != 1 {
		t.Errorf("the preview: %+v", p)
	}
}
