// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/meta"
	"github.com/gureetk/runnel/internal/meta/tmdb"
)

type reviewPage struct {
	Items  []reviewItemBody `json:"items"`
	Counts map[string]int   `json:"counts"`
	Next   *string          `json:"next"`
}

type matchAnswer struct {
	Match       matchBody         `json:"match"`
	ExternalIDs map[string]string `json:"external_ids"`
}

// fakeMatches answers every search with the same candidates, and keeps
// what it was asked.
type fakeMatches struct {
	asked []string
	cands []meta.Candidate
	// What the provider answers in place of an answer: it cannot be asked.
	down error
	// The provider does not answer before the time it is given runs out.
	slow bool
}

func (f *fakeMatches) wait(ctx context.Context) error {
	if !f.slow {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeMatches) QueueAnime(ctx context.Context, libraryID int64) (int, error) {
	f.asked = append(f.asked, "anime "+idStr(libraryID))
	return 1, nil
}

// Known: TMDB has every id but 999999.
func (f *fakeMatches) Known(ctx context.Context, typ, tmdbID string) (bool, error) {
	f.asked = append(f.asked, "known "+typ+" "+tmdbID)
	return tmdbID != "999999", f.down
}

func (f *fakeMatches) Search(ctx context.Context, typ, title string, year int, age time.Duration) ([]meta.Candidate, error) {
	f.asked = append(f.asked, typ+" "+title+" "+idStr(int64(year)))
	return f.cands, f.wait(ctx)
}

// SeasonCounts: series 700 has four seasons of 26, 26, 30 and 30
// episodes; every other id is unknown.
func (f *fakeMatches) SeasonCounts(ctx context.Context, tmdbID string, age time.Duration) (db.SeasonCounts, bool, error) {
	f.asked = append(f.asked, "counts "+tmdbID)
	if err := f.wait(ctx); err != nil {
		return nil, false, err
	}
	if tmdbID != "700" {
		return nil, false, nil
	}
	return db.SeasonCounts{{1, 26}, {2, 26}, {3, 30}, {4, 30}}, true, nil
}

func (f *fakeMatches) EpisodeTitles(ctx context.Context, tmdbID string, season int, age time.Duration) (map[int]string, error) {
	f.asked = append(f.asked, "season "+idStr(int64(season)))
	out := map[int]string{}
	for e := 1; e <= 30; e++ {
		out[e] = "Invented S" + idStr(int64(season)) + "E" + idStr(int64(e))
	}
	return out, nil
}

func (b *browse) review(t *testing.T, query string) reviewPage {
	t.Helper()
	var p reviewPage
	if rec := b.call(t, "GET", "/api/v1/admin/review"+query, b.token, "", nil, &p); rec.Code != 200 {
		t.Fatalf("review%s: %d %s", query, rec.Code, rec.Body.String())
	}
	return p
}

func onList(p reviewPage, id int64) *reviewItemBody {
	for i := range p.Items {
		if p.Items[i].ID == id {
			return &p.Items[i]
		}
	}
	return nil
}

// TestReviewAndMatch: everything without a match is on the review list
// with why, an episode without a number too (D51), in pages with counts;
// a match by hand, leaving an item unmatched and forgetting a match take
// it off the list and put it back, keep it by its folder, and never change
// an item's id (docs/04-api.md, section 8.4; 01 §6, criterion 5).
func TestReviewAndMatch(t *testing.T) {
	b := newBrowseWith(t,
		"Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E01.mkv",
		"Harbor Lantern (2021)/Season 01/Harbor Lantern - The Lighthouse.mkv")
	f := &fakeFetches{}
	b.fetches = f
	ctx := context.Background()
	film, other, series := b.film(t, "Paper Comets"), b.film(t, "The Salt Road"), b.series(t)
	if _, err := b.db.ApplySearch(ctx, other.ID, "The Salt Road", 2005, db.SearchOutcome{Score: 0.9, Candidates: 2,
		Note: `{"reason":"too_close","candidates":2,"best":0.9,"second":0.9,"title":"The Salt Road","year":2005,"at":1}`}); err != nil {
		t.Fatal(err)
	}

	p := b.review(t, "")
	var unnumbered *reviewItemBody
	for i := range p.Items {
		if p.Items[i].Type == "episode" {
			unnumbered = &p.Items[i]
		}
	}
	if unnumbered == nil || unnumbered.State != "review" || string(unnumbered.Why) != `{"reason":"unnumbered"}` ||
		unnumbered.SeriesID != series.ID || unnumbered.Season == nil || *unnumbered.Season != 1 ||
		!strings.HasSuffix(unnumbered.Path, "/Harbor Lantern (2021)/Season 01/Harbor Lantern - The Lighthouse.mkv") {
		t.Fatalf("the episode without a number: %+v", unnumbered)
	}
	it := onList(p, film.ID)
	if it == nil || it.State != "unmatched" || string(it.Why) != `{"reason":"not_searched"}` || it.Year == nil || *it.Year != 2019 ||
		it.Library != "Films" || !strings.HasSuffix(it.Path, "/Paper Comets (2019)") {
		t.Fatalf("a film never searched for: %+v", it)
	}
	if it := onList(p, other.ID); it == nil || it.State != "review" || string(it.Why) != `{"best":0.9,"candidates":2,"reason":"too_close","second":0.9}` {
		t.Fatalf("a film on review: %+v", it)
	}
	if onList(p, series.ID) == nil || p.Counts["unmatched"] != 4 || p.Counts["review"] != 2 || len(p.Items) != 6 || p.Next != nil {
		t.Fatalf("the list: %+v", p)
	}
	if p := b.review(t, "?state=review"); len(p.Items) != 2 {
		t.Errorf("state=review: %+v", p.Items)
	}
	// Pages of two.
	seen := map[int64]bool{}
	q := "?limit=2"
	for range 4 {
		p := b.review(t, q)
		for _, it := range p.Items {
			seen[it.ID] = true
		}
		if p.Next == nil {
			break
		}
		q = "?limit=2&cursor=" + *p.Next
	}
	if len(seen) != 6 {
		t.Errorf("paging saw %d of 6", len(seen))
	}
	for _, bad := range []string{"?state=other", "?limit=0", "?cursor=nonsense"} {
		if rec := b.call(t, "GET", "/api/v1/admin/review"+bad, b.token, "", nil, nil); rec.Code != 400 {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}

	// What is on the list still plays: unmatched and on review.
	for _, title := range []string{"Paper Comets", "The Salt Road"} {
		req := httptest.NewRequest("GET", "/api/v1/files/"+idStr(b.fileOf(t, title).ID)+"/raw?t="+b.mediaToken(t, b.token), nil)
		rec := httptest.NewRecorder()
		if b.Handler().ServeHTTP(rec, req); rec.Code != 200 || rec.Body.Len() == 0 {
			t.Errorf("%s, on the list, does not play: %d, %d bytes", title, rec.Code, rec.Body.Len())
		}
	}

	// A match by hand.
	path := func(id int64) string { return "/api/v1/admin/items/" + idStr(id) + "/match" }
	var m matchAnswer
	if rec := b.call(t, "PUT", path(film.ID), b.token, "", json.RawMessage(`{"provider":"tmdb","value":"101"}`), &m); rec.Code != 200 ||
		m.Match.State != "manual" || m.ExternalIDs["tmdb"] != "101" {
		t.Fatalf("a match by hand: %d %+v", rec.Code, m)
	}
	// Nothing is fetched before a build has read the item (06 §6.1).
	if got := b.claimed(t, "fetch"); len(got) != 0 || len(f.refreshed) != 0 {
		t.Errorf("fetched before the build: %v, refreshed %v", got, f.refreshed)
	}
	// Left unmatched on purpose.
	m = matchAnswer{}
	if rec := b.call(t, "PUT", path(other.ID), b.token, "", json.RawMessage(`{"provider":"none"}`), &m); rec.Code != 200 ||
		m.Match.State != "ignored" || len(m.ExternalIDs) != 0 {
		t.Fatalf("left unmatched: %d %+v", rec.Code, m)
	}
	// The episode without a number, left as it is.
	m = matchAnswer{}
	if rec := b.call(t, "PUT", path(unnumbered.ID), b.token, "", json.RawMessage(`{"provider":"none"}`), &m); rec.Code != 200 ||
		m.Match.State != "ignored" {
		t.Fatalf("an episode left as it is: %d %+v", rec.Code, m)
	}
	p = b.review(t, "")
	if onList(p, film.ID) != nil || onList(p, other.ID) != nil || onList(p, unnumbered.ID) != nil || p.Counts["unmatched"] != 3 || p.Counts["review"] != 0 {
		t.Fatalf("after matching: %+v", p)
	}

	// A build keeps what the folders' overrides say, and the ids.
	for _, lib := range []int64{1, 2} {
		if _, err := library.BuildIn(ctx, b.db, lib, nil, 2); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.film(t, "Paper Comets"); got.ID != film.ID {
		t.Fatalf("a build gave the film id %d, was %d", got.ID, film.ID)
	}
	if mm, _ := b.db.MatchOf(ctx, film.ID, db.AllAccess()); mm.State != "manual" || mm.ExternalIDs["tmdb"] != "101" {
		t.Errorf("after a build: %+v", mm)
	}
	if mm, _ := b.db.MatchOf(ctx, other.ID, db.AllAccess()); mm.State != "ignored" {
		t.Errorf("left unmatched, after a build: %+v", mm)
	}
	// The build asks for the film's fetch, and for nothing of the one left
	// unmatched.
	if got := b.claimed(t, "fetch"); !slices.Equal(got, []string{db.ItemKey(film.ID)}) {
		t.Errorf("fetches after the build: %v, want the film's", got)
	}

	// Forgetting a match puts the item back, searched for again.
	f.refreshed = nil
	for _, id := range []int64{film.ID, other.ID, unnumbered.ID} {
		m = matchAnswer{}
		if rec := b.call(t, "DELETE", path(id), b.token, "", nil, &m); rec.Code != 200 || m.Match.State != "unmatched" || len(m.ExternalIDs) != 0 {
			t.Fatalf("forget %d: %d %+v", id, rec.Code, m)
		}
	}
	if p := b.review(t, ""); len(p.Items) != 6 {
		t.Errorf("after forgetting: %+v", p.Items)
	}
	// The search waits for the build too: before it, the film is still
	// titled as the match that was forgotten.
	if got := b.claimed(t, "match"); len(got) != 0 || len(f.refreshed) != 0 {
		t.Errorf("searched before the build: %v, refreshed %v", got, f.refreshed)
	}
	for _, lib := range []int64{1, 2} {
		if _, err := library.BuildIn(ctx, b.db, lib, nil, 3); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.claimed(t, "match"); !slices.Equal(got, []string{db.ItemKey(film.ID), db.ItemKey(other.ID)}) {
		t.Errorf("searches after the build: %v, want the two films'", got)
	}
	if got := b.film(t, "Paper Comets"); got.ID != film.ID {
		t.Errorf("forgetting gave the film id %d", got.ID)
	}

	// What takes no match, and what is malformed.
	var season itemsPage
	b.call(t, "GET", "/api/v1/items?parent="+idStr(series.ID), b.token, "", nil, &season)
	var numbered itemsPage
	b.call(t, "GET", "/api/v1/items?parent="+idStr(season.Items[0].ID), b.token, "", nil, &numbered)
	for _, c := range []struct {
		id   int64
		body string
		code int
	}{
		{season.Items[0].ID, `{"provider":"none"}`, 400},
		{numbered.Items[0].ID, `{"provider":"none"}`, 400},
		{unnumbered.ID, `{"provider":"tmdb","value":"5"}`, 400},
		{film.ID, `{"provider":"imdb","value":"tt1"}`, 400},
		{film.ID, `{"provider":"tmdb","value":"0101"}`, 400},
		{film.ID, `{"provider":"tmdb","value":"abc"}`, 400},
		{film.ID, `{"provider":"tmdb","value":"5","season_offset":1}`, 400},
		{series.ID, `{"provider":"tmdb","value":"5","season_offset":-1,"numbering":"absolute"}`, 400},
		{series.ID, `{"provider":"tmdb","value":"5","numbering":"other"}`, 400},
		{99999, `{"provider":"none"}`, 404},
	} {
		if rec := b.call(t, "PUT", path(c.id), b.token, "", json.RawMessage(c.body), nil); rec.Code != c.code {
			t.Errorf("PUT %d %s: %d, want %d", c.id, c.body, rec.Code, c.code)
		}
	}
	m = matchAnswer{}
	if rec := b.call(t, "PUT", path(series.ID), b.token, "", json.RawMessage(`{"provider":"tmdb","value":"5","season_offset":1,"numbering":"absolute"}`), &m); rec.Code != 200 ||
		m.Match.State != "manual" {
		t.Errorf("a series with an offset: %d %+v", rec.Code, m)
	}
}

// TestCandidates: GET /admin/items/{id}/candidates searches for a film or
// a series by its own title and year, or by q and year, and answers the
// scored candidates with a link to each poster; without a key it is 409.
func TestCandidates(t *testing.T) {
	b := newBrowse(t)
	b.fetches = &fakeFetches{}
	fm := &fakeMatches{cands: []meta.Candidate{
		{Provider: "tmdb", ID: "402", Title: "Paper Comets", OriginalTitle: "Paper Comets", Year: 2019, PosterPath: "/p402.jpg", Score: 1},
		{Provider: "tmdb", ID: "403", Title: "Paper Comet", Year: 0, Score: 0.72},
	}}
	b.matches = fm
	film := b.film(t, "Paper Comets")
	path := "/api/v1/admin/items/" + idStr(film.ID) + "/candidates"
	var e apiError
	if rec := b.call(t, "GET", path, b.token, "", nil, &e); rec.Code != 409 || e.Error.Code != "no_key" {
		t.Fatalf("without a key: %d %+v", rec.Code, e)
	}
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
		t.Fatal(err)
	}
	raw := b.call(t, "GET", path, b.token, "", nil, nil).Body.String()
	want := `{"query":"Paper Comets","year":2019,"candidates":[` +
		`{"provider":"tmdb","id":"402","title":"Paper Comets","original_title":"Paper Comets","year":2019,"poster":"https://image.tmdb.org/t/p/w154/p402.jpg","score":1},` +
		`{"provider":"tmdb","id":"403","title":"Paper Comet","original_title":"","year":null,"poster":null,"score":0.72}]}`
	if strings.TrimSpace(raw) != want {
		t.Errorf("candidates:\n%s\nwant\n%s", raw, want)
	}
	// A development build's stand-in for TMDB has the posters.
	b.posters = "http://127.0.0.1:18900/t/p/"
	if raw := b.call(t, "GET", path, b.token, "", nil, nil).Body.String(); !strings.Contains(raw, `"poster":"http://127.0.0.1:18900/t/p/w154/p402.jpg"`) {
		t.Errorf("the stand-in's posters: %s", raw)
	}
	b.call(t, "GET", path+"?q=Paper+Comet&year=", b.token, "", nil, nil)
	b.call(t, "GET", path+"?q=Paper+Comet&year=2018", b.token, "", nil, nil)
	if strings.Join(fm.asked, "|") != "movie Paper Comets 2019|movie Paper Comets 2019|movie Paper Comet 0|movie Paper Comet 2018" {
		t.Errorf("asked %v", fm.asked)
	}
	var season itemsPage
	b.call(t, "GET", "/api/v1/items?parent="+idStr(b.series(t).ID), b.token, "", nil, &season)
	for _, bad := range []string{path + "?year=19", path + "?provider=imdb", "/api/v1/admin/items/" + idStr(season.Items[0].ID) + "/candidates"} {
		if rec := b.call(t, "GET", bad, b.token, "", nil, nil); rec.Code != 400 {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
}

// TestMatchPreview: PUT /admin/items/{id}/match?dry_run=true says how a
// series' files would map with the match given, its offsets and its
// numbering, and writes nothing: the first file, the first of each later
// season, and the last, with the provider's titles (docs/04-api.md,
// section 8.4; 06 §6.7).
func TestMatchPreview(t *testing.T) {
	b := newBrowseWith(t,
		"Salt Road (2010)/[Grp] Salt Road - 001 [1080p].mkv", "Salt Road (2010)/[Grp] Salt Road - 002 [1080p].mkv",
		"Salt Road (2010)/[Grp] Salt Road - 027 [1080p].mkv", "Salt Road (2010)/[Grp] Salt Road - 053 [1080p].mkv",
		"Salt Road (2010)/[Grp] Salt Road - 112 [1080p].mkv", "Salt Road (2010)/[Grp] Salt Road - 113 [1080p].mkv")
	b.fetches = &fakeFetches{}
	fm := &fakeMatches{}
	b.matches = fm
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
		t.Fatal(err)
	}
	series := b.series(t)
	path := "/api/v1/admin/items/" + idStr(series.ID) + "/match?dry_run=true"
	raw := b.call(t, "PUT", path, b.token, "", json.RawMessage(`{"provider":"tmdb","value":"700"}`), nil).Body.String()
	want := `{"files":6,"mapped":5,"unmapped":1,"samples":[` +
		`{"n":1,"file":"[Grp] Salt Road - 001 [1080p].mkv","season":1,"episode":1,"title":"Invented S1E1"},` +
		`{"n":27,"file":"[Grp] Salt Road - 027 [1080p].mkv","season":2,"episode":1,"title":"Invented S2E1"},` +
		`{"n":53,"file":"[Grp] Salt Road - 053 [1080p].mkv","season":3,"episode":1,"title":"Invented S3E1"},` +
		`{"n":112,"file":"[Grp] Salt Road - 112 [1080p].mkv","season":4,"episode":30,"title":"Invented S4E30"},` +
		`{"n":113,"file":"[Grp] Salt Road - 113 [1080p].mkv","season":null,"episode":null,"title":null}]}`
	if strings.TrimSpace(raw) != want {
		t.Errorf("the preview:\n%s\nwant\n%s", raw, want)
	}
	var p struct {
		Mapped  int             `json:"mapped"`
		Samples []previewSample `json:"samples"`
	}
	b.call(t, "PUT", path, b.token, "", json.RawMessage(`{"provider":"tmdb","value":"700","episode_offset":1}`), &p)
	if p.Mapped != 4 || *p.Samples[0].Episode != 2 || *p.Samples[1].Season != 2 || *p.Samples[1].Episode != 2 {
		t.Errorf("with an episode offset: %+v", p)
	}
	if m, _ := b.db.MatchOf(context.Background(), series.ID, db.AllAccess()); m.State != "unmatched" || len(m.ExternalIDs) != 0 {
		t.Errorf("a preview wrote the match: %+v", m)
	}
	for _, c := range []struct {
		body string
		code int
	}{
		{`{"provider":"tmdb","value":"999"}`, 400},
		{`{"provider":"none"}`, 400},
	} {
		if rec := b.call(t, "PUT", path, b.token, "", json.RawMessage(c.body), nil); rec.Code != c.code {
			t.Errorf("%s: %d, want %d", c.body, rec.Code, c.code)
		}
	}
	film := b.film(t, "Paper Comets")
	if rec := b.call(t, "PUT", "/api/v1/admin/items/"+idStr(film.ID)+"/match?dry_run=true", b.token, "",
		json.RawMessage(`{"provider":"tmdb","value":"700"}`), nil); rec.Code != 400 {
		t.Errorf("a film's preview: %d", rec.Code)
	}
}

// TestMatchPreviewContinuedNumbers: when a provider continues episode
// numbers across seasons (season 2 starts at 62 after season 1's 61
// episodes), the preview shows the title the running-count episode will
// actually get (docs/04-api.md, section 8.4; 06 §6.5, §6.7).
func TestMatchPreviewContinuedNumbers(t *testing.T) {
	b := newBrowseWith(t,
		"Salt Road (2010)/[Grp] Salt Road - 0001.mkv",
		"Salt Road (2010)/[Grp] Salt Road - 0062.mkv",
		"Salt Road (2010)/[Grp] Salt Road - 0071.mkv")
	b.fetches = &fakeFetches{}
	b.matches = &continuedMatches{}
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
		t.Fatal(err)
	}
	series := b.series(t)
	path := "/api/v1/admin/items/" + idStr(series.ID) + "/match?dry_run=true"
	raw := b.call(t, "PUT", path, b.token, "", json.RawMessage(`{"provider":"tmdb","value":"710","numbering":"absolute"}`), nil).Body.String()
	want := `{"files":3,"mapped":3,"unmapped":0,"samples":[` +
		`{"n":1,"file":"[Grp] Salt Road - 0001.mkv","season":1,"episode":1,"title":"Invented S1E1"},` +
		`{"n":62,"file":"[Grp] Salt Road - 0062.mkv","season":2,"episode":1,"title":"Invented S2E62"},` +
		`{"n":71,"file":"[Grp] Salt Road - 0071.mkv","season":2,"episode":10,"title":"Invented S2E71"}]}`
	if strings.TrimSpace(raw) != want {
		t.Errorf("the preview:\n%s\nwant\n%s", raw, want)
	}
}

type continuedMatches struct{ fakeMatches }

func (f *continuedMatches) SeasonCounts(ctx context.Context, tmdbID string, age time.Duration) (db.SeasonCounts, bool, error) {
	if tmdbID != "710" {
		return nil, false, nil
	}
	return db.SeasonCounts{{1, 61}, {2, 26}}, true, nil
}

func (f *continuedMatches) EpisodeTitles(ctx context.Context, tmdbID string, season int, age time.Duration) (map[int]string, error) {
	out := map[int]string{}
	start, count := 1, 61
	if season == 2 {
		start, count = 62, 26
	}
	for i := range count {
		num := start + i
		out[num] = "Invented S" + idStr(int64(season)) + "E" + idStr(int64(num))
	}
	return out, nil
}

// grownMatches are a series whose kept answers are days old, and lack an
// episode that the provider has by now: season 2's thirteenth, of 12 and
// 12, or its season 3.
type grownMatches struct {
	fakeMatches
	season3, down bool
	again         []string
}

func (f *grownMatches) now(what string, age time.Duration) (bool, error) {
	if age == meta.Every {
		return false, nil
	}
	if f.again = append(f.again, what); f.down {
		return false, &tmdb.UpstreamError{Msg: "down"}
	}
	return true, nil
}

func (f *grownMatches) SeasonCounts(ctx context.Context, tmdbID string, age time.Duration) (db.SeasonCounts, bool, error) {
	fresh, err := f.now("counts", age)
	switch {
	case fresh && f.season3:
		return db.SeasonCounts{{1, 12}, {2, 12}, {3, 1}}, true, err
	case fresh:
		return db.SeasonCounts{{1, 12}, {2, 13}}, true, err
	}
	return db.SeasonCounts{{1, 12}, {2, 12}}, err == nil, err
}

func (f *grownMatches) EpisodeTitles(ctx context.Context, tmdbID string, season int, age time.Duration) (map[int]string, error) {
	fresh, err := f.now("season "+idStr(int64(season)), age)
	if err != nil {
		return nil, err
	}
	n := 12
	if season == 2 && fresh && !f.season3 {
		n = 13
	}
	out := map[int]string{}
	for e := 1; e <= n; e++ {
		out[e] = "Invented S" + idStr(int64(season)) + "E" + idStr(int64(e))
	}
	return out, nil
}

// TestMatchPreviewAsksAgain: the preview of another match asks again for an
// old answer that lacks an episode of the files, as the fetch does once the
// match is saved, so it does not warn of files that saving would map. Where
// it cannot ask, or the match is the one the series has, it goes by what it
// has (docs/04-api.md, section 8.4).
func TestMatchPreviewAsksAgain(t *testing.T) {
	season := func(n ...[2]int) (out []string) {
		for _, e := range n {
			out = append(out, fmt.Sprintf("Salt Road (2010)/Season %02d/Salt Road - S%02dE%02d.mkv", e[0], e[0], e[1]))
		}
		return out
	}
	count := func(n ...int) (out []string) {
		for _, e := range n {
			out = append(out, fmt.Sprintf("Salt Road (2010)/[Grp] Salt Road - %03d.mkv", e))
		}
		return out
	}
	for _, c := range []struct {
		name     string
		files    []string
		m        grownMatches
		saved    bool
		unmapped int
		title    string
		again    []string
	}{
		{"by season", season([2]int{1, 1}, [2]int{2, 13}), grownMatches{}, false, 0, "Invented S2E13", []string{"season 2"}},
		{"a season of its own", season([2]int{1, 1}, [2]int{3, 1}), grownMatches{season3: true}, false, 0, "Invented S3E1", []string{"counts"}},
		{"a running count", count(1, 25), grownMatches{}, false, 0, "Invented S2E13", []string{"counts", "season 2"}},
		{"nothing missing", season([2]int{1, 1}, [2]int{2, 12}), grownMatches{}, false, 0, "Invented S2E12", nil},
		{"while the provider is down", season([2]int{1, 1}, [2]int{2, 13}), grownMatches{down: true}, false, 1, "", []string{"season 2"}},
		{"a count while it is down", count(1, 25), grownMatches{down: true}, false, 1, "", []string{"counts"}},
		{"the match it has", season([2]int{1, 1}, [2]int{2, 13}), grownMatches{}, true, 1, "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBrowseWith(t, c.files...)
			b.fetches, b.matches = &fakeFetches{}, &c.m
			key := "0000invented0000key0000"
			if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
				t.Fatal(err)
			}
			path := "/api/v1/admin/items/" + idStr(b.series(t).ID) + "/match"
			match := json.RawMessage(`{"provider":"tmdb","value":"720"}`)
			if c.saved {
				if rec := b.call(t, "PUT", path, b.token, "", match, nil); rec.Code != 200 {
					t.Fatalf("the match: %d %s", rec.Code, rec.Body.String())
				}
			}
			var got struct {
				Files, Unmapped int
				Samples         []struct{ Title *string }
			}
			if rec := b.call(t, "PUT", path+"?dry_run=true", b.token, "", match, &got); rec.Code != 200 {
				t.Fatalf("the preview: %d %s", rec.Code, rec.Body.String())
			}
			if got.Files != 2 || got.Unmapped != c.unmapped || len(got.Samples) != 2 {
				t.Fatalf("the preview: %+v, want %d unmapped of 2", got, c.unmapped)
			}
			title := ""
			if last := got.Samples[1].Title; last != nil {
				title = *last
			}
			if title != c.title {
				t.Errorf("the last file's title: %q, want %q", title, c.title)
			}
			if !slices.Equal(c.m.again, c.again) {
				t.Errorf("asked again for %v, want %v", c.m.again, c.again)
			}
		})
	}
}

// hangingMatches gives what is kept at once, and nothing that is asked for
// again until the time for it is over, as a provider does that takes a
// connection and does not answer.
type hangingMatches struct {
	fakeMatches
	counts db.SeasonCounts
	kept   map[int][2]int // a season's first and last number, as kept
}

func (f *hangingMatches) hang(ctx context.Context, age time.Duration) error {
	if age != meta.Every {
		<-ctx.Done()
	}
	return ctx.Err()
}

func (f *hangingMatches) SeasonCounts(ctx context.Context, tmdbID string, age time.Duration) (db.SeasonCounts, bool, error) {
	err := f.hang(ctx, age)
	return f.counts, err == nil, err
}

func (f *hangingMatches) EpisodeTitles(ctx context.Context, tmdbID string, season int, age time.Duration) (map[int]string, error) {
	out := map[int]string{}
	for n := f.kept[season][0]; n > 0 && n <= f.kept[season][1]; n++ {
		out[n] = "Invented"
	}
	return out, f.hang(ctx, age)
}

// TestMatchPreviewWhileTheProviderHangs: time lost on asking again leaves
// enough to read what is kept, so the preview still answers, and by what
// the seasons kept hold.
func TestMatchPreviewWhileTheProviderHangs(t *testing.T) {
	for _, c := range []struct {
		name     string
		files    []string
		m        hangingMatches
		unmapped int
	}{
		{"a count past its kept season", []string{"[Grp] Salt Road - 013", "[Grp] Salt Road - 014", "[Grp] Salt Road - 015"},
			hangingMatches{counts: db.SeasonCounts{{1, 13}, {2, 12}}, kept: map[int][2]int{1: {1, 12}, 2: {1, 12}}}, 0},
		{"numbers that run on", []string{"Season 01/Salt Road - S01E01", "Season 02/Salt Road - S02E14", "Season 02/Salt Road - S02E15", "Season 03/Salt Road - S03E01"},
			hangingMatches{counts: db.SeasonCounts{{1, 12}, {2, 12}}, kept: map[int][2]int{1: {1, 12}, 2: {13, 24}}}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			var files []string
			for _, f := range c.files {
				files = append(files, "Salt Road (2010)/"+f+".mkv")
			}
			b := newBrowseWith(t, files...)
			b.fetches, b.matches = &fakeFetches{}, &c.m
			key := "0000invented0000key0000"
			if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
				t.Fatal(err)
			}
			id := idStr(b.series(t).ID)
			b.deadline = 6 * time.Second
			var got struct{ Files, Unmapped int }
			body := `{"provider":"tmdb","value":"720","numbering":"seasons"}`
			if c.unmapped == 0 {
				body = `{"provider":"tmdb","value":"720","numbering":"absolute"}`
			}
			rec := b.call(t, "PUT", "/api/v1/admin/items/"+id+"/match?dry_run=true", b.token, "", json.RawMessage(body), &got)
			if rec.Code != 200 || got.Files != len(c.files) || got.Unmapped != c.unmapped {
				t.Errorf("%d %s, want %d unmapped", rec.Code, rec.Body.String(), c.unmapped)
			}
		})
	}
}

// claimed takes every task of a kind that may run off the queue, as done,
// and returns their keys in order.
func (b *browse) claimed(t *testing.T, kind string) []string {
	t.Helper()
	ctx := context.Background()
	var keys []string
	for {
		task, ok, err := b.db.ClaimTask(ctx, kind, time.Now().Add(time.Hour).UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			slices.Sort(keys)
			return keys
		}
		keys = append(keys, task.Key)
		if err := b.db.FinishTask(ctx, task, db.Done, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
}

// TestMatchByHandAsksForABuild: a match by hand says how a series' files
// are numbered and takes a film out of its collection, which a build
// does, so the title's folder is built again at once, for a TMDB id as
// for none (docs/04-api.md, section 8.4). Without it the numbering and the
// offsets wait for the next scan, after the preview has shown them
// applied.
func TestMatchByHandAsksForABuild(t *testing.T) {
	b := newBrowse(t)
	b.fetches = &fakeFetches{}
	film, other, series := b.film(t, "Paper Comets"), b.film(t, "The Salt Road"), b.series(t)
	for _, c := range []struct {
		id   int64
		body string
	}{
		{series.ID, `{"provider":"tmdb","value":"700","season_offset":1,"numbering":"absolute"}`},
		{film.ID, `{"provider":"tmdb","value":"101"}`},
		{other.ID, `{"provider":"none"}`},
	} {
		root, folder, err := b.db.ItemFolder(context.Background(), c.id)
		if err != nil || root == 0 || folder == "" {
			t.Fatalf("the folder of %d: %d %q %v", c.id, root, folder, err)
		}
		scans := &scansAsked{}
		b.scans = scans
		if rec := b.call(t, "PUT", "/api/v1/admin/items/"+idStr(c.id)+"/match", b.token, "", json.RawMessage(c.body), nil); rec.Code != 200 {
			t.Fatalf("%s: %d %s", c.body, rec.Code, rec.Body.String())
		}
		if got, want := scans.gotFolders(), []string{idStr(root) + ":" + folder}; !slices.Equal(got, want) || len(scans.got()) != 0 {
			t.Errorf("%s: folders asked for %v and libraries %v, want %v alone", c.body, got, scans.got(), want)
		}
	}
	// A preview writes nothing, and builds nothing.
	scans := &scansAsked{}
	b.scans, b.matches = scans, &fakeMatches{}
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
		t.Fatal(err)
	}
	if rec := b.call(t, "PUT", "/api/v1/admin/items/"+idStr(series.ID)+"/match?dry_run=true", b.token, "", json.RawMessage(`{"provider":"tmdb","value":"700"}`), nil); rec.Code != 200 || len(scans.got())+len(scans.gotFolders()) != 0 {
		t.Errorf("a preview: %d, scans asked for %v %v", rec.Code, scans.got(), scans.gotFolders())
	}
}

// TestMatchByHandChecksTheID: an id that TMDB says it does not have is
// not saved, since the item would leave the review list with what it had
// before; when TMDB cannot be asked, the id is saved as it is given
// (docs/04-api.md, section 8.4).
func TestMatchByHandChecksTheID(t *testing.T) {
	b := newBrowse(t)
	b.fetches = &fakeFetches{}
	fm := &fakeMatches{}
	b.matches = fm
	film, series := b.film(t, "Paper Comets"), b.series(t)
	path := func(id int64) string { return "/api/v1/admin/items/" + idStr(id) + "/match" }
	for id, want := range map[int64]string{film.ID: "TMDB has no film of that id", series.ID: "TMDB has no series of that id"} {
		var e apiError
		rec := b.call(t, "PUT", path(id), b.token, "", json.RawMessage(`{"provider":"tmdb","value":"999999"}`), &e)
		if rec.Code != 400 || e.Error.Code != "bad_request" || e.Error.Message != want {
			t.Errorf("an id TMDB has not: %d %+v", rec.Code, e)
		}
		if m, err := b.db.MatchOf(context.Background(), id, db.AllAccess()); err != nil || m.State != "unmatched" || len(m.ExternalIDs) != 0 {
			t.Errorf("after a refused id: %+v %v", m, err)
		}
	}
	if got := strings.Join(fm.asked, "|"); !strings.Contains(got, "known movie 999999") || !strings.Contains(got, "known series 999999") {
		t.Errorf("asked %v", fm.asked)
	}
	var m matchAnswer
	if rec := b.call(t, "PUT", path(film.ID), b.token, "", json.RawMessage(`{"provider":"tmdb","value":"101"}`), &m); rec.Code != 200 || m.Match.State != "manual" {
		t.Errorf("an id TMDB has: %d %+v", rec.Code, m)
	}
	// Without a key, or while TMDB does not answer, the id is taken as given.
	for _, down := range []error{tmdb.ErrNoKey, &tmdb.UpstreamError{Msg: "no answer"}, context.DeadlineExceeded} {
		fm.down = down
		m = matchAnswer{}
		if rec := b.call(t, "PUT", path(series.ID), b.token, "", json.RawMessage(`{"provider":"tmdb","value":"999999"}`), &m); rec.Code != 200 || m.Match.State != "manual" {
			t.Errorf("with TMDB not to be asked (%v): %d %+v", down, rec.Code, m)
		}
	}
	// Leaving a title unmatched names no id.
	fm.asked, fm.down = nil, nil
	if rec := b.call(t, "PUT", path(film.ID), b.token, "", json.RawMessage(`{"provider":"none"}`), nil); rec.Code != 200 || len(fm.asked) != 0 {
		t.Errorf("leaving unmatched: %d, asked %v", rec.Code, fm.asked)
	}
}

// TestASlowProvider: the search for candidates and the preview answer 502
// when the provider does not answer in time, within the route's own
// deadline, past which nothing can be answered (docs/04-api.md, section
// 8.4).
func TestASlowProvider(t *testing.T) {
	b := newBrowse(t)
	b.fetches = &fakeFetches{}
	b.matches = &fakeMatches{slow: true}
	key := "0000invented0000key0000"
	if err := b.db.SetMetadataKey(context.Background(), &key, 1); err != nil {
		t.Fatal(err)
	}
	film, series := b.film(t, "Paper Comets"), b.series(t)
	b.deadline = 3 * time.Second
	for _, c := range []struct {
		method, path, body string
	}{
		{"GET", "/api/v1/admin/items/" + idStr(film.ID) + "/candidates", ""},
		{"PUT", "/api/v1/admin/items/" + idStr(series.ID) + "/match?dry_run=true", `{"provider":"tmdb","value":"700"}`},
	} {
		var body any
		if c.body != "" {
			body = json.RawMessage(c.body)
		}
		var e apiError
		start := time.Now()
		rec := b.call(t, c.method, c.path, b.token, "", body, &e)
		if rec.Code != 502 || e.Error.Code != "upstream" || e.Error.Message != "TMDB did not answer in time" {
			t.Errorf("%s: %d %s", c.path, rec.Code, rec.Body.String())
		}
		if took := time.Since(start); took >= b.deadline {
			t.Errorf("%s: answered after %v, past the route's %v", c.path, took, b.deadline)
		}
	}
}

// TestProfileChange: a library whose profile changes is built again, and
// one that becomes anime, with the anime files held, has what has no match
// searched for again at once (docs/04-api.md, section 8.2).
func TestProfileChange(t *testing.T) {
	b := newBrowse(t)
	ctx := context.Background()
	change := func(profile string) (scanned []int64, asked []string) {
		t.Helper()
		scans, fm := &scansAsked{}, &fakeMatches{}
		b.scans, b.matches = scans, fm
		if rec := b.call(t, "PATCH", "/api/v1/admin/libraries/1", b.token, "", map[string]string{"profile": profile}, nil); rec.Code != 200 {
			t.Fatalf("%s: %d %s", profile, rec.Code, rec.Body.String())
		}
		return scans.got(), fm.asked
	}
	// Before the files are held, their download searches.
	if scanned, asked := change("anime"); !slices.Equal(scanned, []int64{1}) || len(asked) != 0 {
		t.Errorf("without the anime files: scanned %v, asked %v", scanned, asked)
	}
	if scanned, asked := change("default"); !slices.Equal(scanned, []int64{1}) || len(asked) != 0 {
		t.Errorf("back to the default profile: scanned %v, asked %v", scanned, asked)
	}
	for name, table := range map[string]string{"anime-offline-database.jsonl": "titles", "anime-list-master.xml": "map"} {
		gen, err := b.db.BeginAnimeImport(ctx, name, table)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.db.FinishAnimeImport(ctx, name, table, gen, "v", 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	if scanned, asked := change("anime"); !slices.Equal(scanned, []int64{1}) || !slices.Equal(asked, []string{"anime 1"}) {
		t.Errorf("with the anime files: scanned %v, asked %v", scanned, asked)
	}
	// The profile it has already is no change.
	if scanned, asked := change("anime"); len(scanned) != 0 || len(asked) != 0 {
		t.Errorf("the same profile: scanned %v, asked %v", scanned, asked)
	}
}
