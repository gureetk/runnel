// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
)

const german = tmdb.Locale("de-DE")

// speak sets the language as a start of the server does.
func (e *fetchEnv) speak(m *Matcher, l tmdb.Locale) {
	e.t.Helper()
	e.f.Locale, m.Locale = l, l
	if err := e.f.SetLanguage(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.f.Queue(context.Background(), 0, true); err != nil {
		e.t.Fatal(err)
	}
	e.drain()
}

func TestLocaleQueries(t *testing.T) {
	for l, want := range map[tmdb.Locale][3]string{
		"":      {"en-US", "en,null", "US"},
		"en-US": {"en-US", "en,null", "US"},
		"en-GB": {"en-GB", "en,null", "GB"},
		german:  {"de-DE", "de,en,null", "DE"},
	} {
		q := l.Of(tmdb.MovieQuery())
		if got := [3]string{q.Get("language"), q.Get("include_image_language"), l.Country()}; got != want {
			t.Errorf("%q: %v, want %v", l, got, want)
		}
		if q.Get("append_to_response") != tmdb.MovieQuery().Get("append_to_response") || l.Of(tmdb.SeasonQuery()).Has("include_image_language") {
			t.Errorf("%q: %v", l, q)
		}
	}
	// What is asked as shipped is asked as it was: the cached answers of a
	// server that is upgraded are read.
	if k := tmdb.CacheKey("/movie/101", tmdb.Locale("en-US").Of(tmdb.MovieQuery())); k !=
		"/movie/101?append_to_response=credits%2Cexternal_ids%2Cimages%2Crelease_dates&include_image_language=en%2Cnull&language=en-US" {
		t.Errorf("the default request is another: %s", k)
	}
}

func TestPlaceholder(t *testing.T) {
	for name, want := range map[string]bool{"Folge 5": true, "Épisode 5": true, "第 5 集": true, "第5集": true, "5. Bölüm": true, "5": true,
		"Folge 6": false, "Die fünfte Folge": false, "5 Tage bis Mitternacht": false, "5 von 5": false, "": false} {
		if got := placeholder(name, 5); got != want {
			t.Errorf("%q: %v", name, got)
		}
	}
}

// The language set is asked for, with the ratings of its country; what it
// lacks is taken from the English answer, which is asked for only then. A
// change of the language fetches everything again and a change back reads
// it from the cache, without a request.
func TestLanguage(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "movies")
	m := e.withMatcher()
	film := func(id int, title, original, lang, overview, poster string) string {
		var b map[string]any
		json.Unmarshal([]byte(movieJSON(id, title, overview, "2019-03-08")), &b)
		b["original_title"], b["original_language"], b["poster_path"] = original, lang, poster
		b["images"] = map[string]any{"logos": []any{
			map[string]any{"file_path": "/en.png", "iso_639_1": "en", "vote_average": 9},
			map[string]any{"file_path": "/none.png", "iso_639_1": nil, "vote_average": 9},
			map[string]any{"file_path": "/de.png", "iso_639_1": "de", "vote_average": 1}}}
		out, _ := json.Marshal(b)
		return string(out)
	}
	var images []string
	e.f.Images = wanted(func(kind, ref string) { images = append(images, kind+" "+ref) })
	e.put("Paper Comets (2019) [tmdbid-101]/Paper Comets (2019).mkv")
	e.put("Glass Harbor (2019) [tmdbid-102]/Glass Harbor (2019).mkv")
	e.put("Cafe Lumen (2019) [tmdbid-103]/Cafe Lumen (2019).mkv")
	en, de := tmdb.MovieQuery(), german.Of(tmdb.MovieQuery())
	e.page("/movie/101", en, film(101, "Paper Comets", "Paper Comets", "en", "Two sisters chart a comet.", "/101.jpg"))
	e.page("/movie/101", de, film(101, "Papierkometen", "Paper Comets", "en", "Zwei Schwestern.", "/101de.jpg"))
	e.page("/movie/102", en, film(102, "Glass Harbor", "ガラスの港", "ja", "A harbor of glass.", "/102.jpg"))
	e.page("/movie/102", de, film(102, "ガラスの港", "ガラスの港", "ja", "", "/102.jpg")) // no German text at all
	e.page("/movie/103", en, film(103, "Cafe of Light", "Café Lumen", "fr", "A café.", "/103.jpg"))
	e.page("/movie/103", de, film(103, "Café Lumen", "Café Lumen", "fr", "Ein Café.", "/103.jpg"))
	e.scan()
	if c := e.item("movie", "Paper Comets"); c.ContentRating != "PG-13" {
		t.Fatalf("in English: %+v", c)
	}
	e.speak(m, "en-US")
	if n := e.requests(); n != 3 {
		t.Fatalf("%d requests in English, want 3", n)
	}

	images = nil
	e.speak(m, german)
	paper := e.item("movie", "Papierkometen")
	if paper.Overview != "Zwei Schwestern." || paper.ContentRating != "12" || paper.SortTitle != "papierkometen" {
		t.Errorf("in German: %+v", paper)
	}
	if glass := e.item("movie", "Glass Harbor"); glass.Overview != "A harbor of glass." || glass.ContentRating != "12" {
		t.Errorf("a film without German text: %+v", glass)
	}
	if cafe := e.item("movie", "Café Lumen"); cafe.Overview != "Ein Café." {
		t.Errorf("a film whose German title is its original one: %+v", cafe)
	}
	if got := strings.Join(images, ", "); !strings.Contains(got, "poster /101de.jpg") || !strings.Contains(got, "logo /de.png") || strings.Contains(got, "/en.png") {
		t.Errorf("the images asked for: %s", got)
	}
	// Three in German. The English answer of the second is in the cache.
	if n := e.requests(); n != 6 {
		t.Errorf("%d requests after the change, want 6", n)
	}
	// The same language at the next start: nothing.
	e.speak(m, german)
	if n := e.requests(); n != 6 {
		t.Errorf("%d requests after a start in the same language, want 6", n)
	}
	// And back, from the cache.
	e.speak(m, "")
	if c := e.item("movie", "Paper Comets"); c.Overview != "Two sisters chart a comet." || c.ContentRating != "PG-13" || e.requests() != 6 {
		t.Errorf("back in English: %+v, %d requests", c, e.requests())
	}
	if found, _ := e.db.Search(ctx, "papier", []string{"movie"}, 5, db.AllAccess()); len(found) != 0 {
		t.Errorf("found by its German title, back in English: %+v", found)
	}
}

// wanted is an Images that records what it is asked for.
type wanted func(kind, ref string)

func (w wanted) Want(_ context.Context, _, _ int64, kind, ref string, _ ...db.Title) error {
	w(kind, ref)
	return nil
}

// A series, its season and its episodes: each text that the language lacks
// is the English one, and no other.
func TestLanguageOfSeries(t *testing.T) {
	e := newFetchEnv(t, "shows")
	m := e.withMatcher()
	e.f.Locale, m.Locale = german, german
	for _, n := range []string{"1", "2", "3"} {
		e.put("Harbor Lantern (2021) [tmdbid-500]/Season 01/Harbor Lantern - S01E0" + n + ".mkv")
	}
	series := func(name, overview string) string {
		return `{"id":500,"name":"` + name + `","original_name":"Harbor Lantern","original_language":"en","overview":"` + overview + `",
		"seasons":[{"season_number":1,"episode_count":3}],"aggregate_credits":{"cast":[],"crew":[]},
		"content_ratings":{"results":[{"iso_3166_1":"US","rating":"TV-14"},{"iso_3166_1":"DE","rating":"12"}]}}`
	}
	e.page("/tv/500", german.Of(tmdb.SeriesQuery()), series("Hafenlaterne", ""))
	e.page("/tv/500", tmdb.SeriesQuery(), series("Harbor Lantern", "A harbor town."))
	e.page("/tv/500/season/1", german.Of(tmdb.SeasonQuery()), `{"season_number":1,"name":"Staffel 1","overview":"","episodes":[
		{"episode_number":1,"name":"Der stille Morgen","overview":"Ein Sturm."},
		{"episode_number":2,"name":"Folge 2","overview":""},{"episode_number":3,"name":"Folge 3","overview":""}]}`)
	e.page("/tv/500/season/1", tmdb.SeasonQuery(), `{"season_number":1,"name":"Season 1","overview":"The first.","episodes":[
		{"episode_number":1,"name":"The Quiet Morning","overview":"A storm."},
		{"episode_number":2,"name":"Low Tide","overview":"The ferry does not come."},{"episode_number":3,"name":"Episode 3","overview":""}]}`)
	e.scan()
	if s := e.item("series", "Hafenlaterne"); s.Overview != "A harbor town." || s.ContentRating != "12" {
		t.Errorf("the series: %+v", s)
	}
	if s := e.item("season", "Staffel 1"); s.Overview != "The first." {
		t.Errorf("the season: %+v", s)
	}
	for title, overview := range map[string]string{"Der stille Morgen": "Ein Sturm.", "Low Tide": "The ferry does not come.", "Folge 3": ""} {
		if c := e.item("episode", title); c.Overview != overview {
			t.Errorf("%s: %q, want %q", title, c.Overview, overview)
		}
	}
	titles, err := m.EpisodeTitles(context.Background(), "500", 1, Every)
	if err != nil || titles[1] != "Der stille Morgen" || titles[2] != "Low Tide" {
		t.Errorf("the preview's titles: %v (%v)", titles, err)
	}
}

// A season whose request fails after the language changed is asked for
// again in the nights that follow, though the series itself was fetched;
// one that always fails is for a week, and then with the series.
func TestLanguageOfASeasonThatFails(t *testing.T) {
	e := newFetchEnv(t, "shows")
	m := e.withMatcher()
	e.put("Harbor Lantern (2021) [tmdbid-500]/Season 01/Harbor Lantern - S01E01.mkv")
	e.put("Harbor Lantern (2021) [tmdbid-500]/Season 02/Harbor Lantern - S02E01.mkv")
	e.put("Harbor Lantern (2021) [tmdbid-500]/Season 03/Harbor Lantern - S03E01.mkv")
	for l, name := range map[tmdb.Locale][2]string{"en-US": {"Harbor Lantern", "The Quiet Morning"}, german: {"Hafenlaterne", "Der stille Morgen"}} {
		e.page("/tv/500", l.Of(tmdb.SeriesQuery()), `{"id":500,"name":"`+name[0]+`","original_name":"Harbor Lantern","original_language":"en",
			"overview":"One.","seasons":[{"season_number":1,"episode_count":1},{"season_number":2,"episode_count":1},{"season_number":3,"episode_count":1}],"aggregate_credits":{"cast":[],"crew":[]}}`)
		for _, n := range []string{"2", "3"} {
			e.page("/tv/500/season/"+n, l.Of(tmdb.SeasonQuery()), `{"season_number":`+n+`,"name":"`+n+`","overview":"More.","episodes":[
				{"episode_number":1,"name":"`+n+`: `+name[1]+`","overview":"One."}]}`)
		}
		e.page("/tv/500/season/1", l.Of(tmdb.SeasonQuery()), `{"season_number":1,"name":"One","overview":"One.","episodes":[
			{"episode_number":1,"name":"`+name[1]+`","overview":"One."}]}`)
	}
	e.scan()
	path, q := "/tv/500/season/1", german.Of(tmdb.SeasonQuery())
	works := e.tmdb.Pages[tmdb.CacheKey(path, q)]
	e.page(path, q, "not an answer")
	second := e.tmdb.Pages[tmdb.CacheKey("/tv/500/season/2", q)]
	e.page("/tv/500/season/2", q, "not an answer")
	e.speak(m, german)
	e.item("series", "Hafenlaterne")
	e.item("episode", "The Quiet Morning")
	e.item("episode", "3: Der stille Morgen") // two that fail do not hold up the one after them
	start := time.Now()
	night := func(n int) int {
		t.Helper()
		e.f.now = func() time.Time { return start.Add(time.Duration(n) * 24 * time.Hour) }
		queued, err := e.f.Queue(context.Background(), 0, true)
		if err != nil {
			t.Fatal(err)
		}
		e.drain()
		return queued
	}
	asked := 0
	for n := 1; n < 30; n++ {
		asked += night(n)
	}
	if asked < 6 || asked > 7 {
		t.Errorf("a season that always fails was asked for in %d of 29 nights, want a week's", asked)
	}

	// The same, and it works again the night after.
	e.speak(m, "")
	e.f.now = time.Now
	e.speak(m, german)
	e.page(path, q, works)
	e.page("/tv/500/season/2", q, second)
	night(1)
	e.item("episode", "Der stille Morgen")
	if n := night(2); n != 0 {
		t.Errorf("%d queued once every season was fetched", n)
	}
}

// What counts as untranslated, in a set language that is not written in
// Latin letters as in one that is: a title that the person can read stays.
func TestUntranslated(t *testing.T) {
	for _, c := range []struct {
		set, original, title string
		want                 bool
	}{
		{"de-DE", "ja", "ガラスの港", true}, {"de-DE", "ru", "Стеклянная гавань", true}, {"de-DE", "fr", "Café Lumen", false}, {"de-DE", "ja", "", true},
		{"zh-HK", "cn", "玻璃港", false}, {"zh-HK", "cn", "玻璃の港", false}, {"zh-TW", "ja", "硝子港", false}, {"zh-TW", "ja", "ガラスの港", true},
		{"zh-CN", "ko", "유리 항구", true}, {"ja-JP", "zh", "玻璃港", false}, {"ja-JP", "ko", "유리 항구", true}, {"ko-KR", "zh", "玻璃港", true},
		{"uk-UA", "ru", "Стеклянная гавань", false}, {"uk-UA", "ja", "ガラスの港", true}, {"uk-UA", "en", "Glass Harbor", false},
		{"el-GR", "ru", "Стеклянная гавань", true}, {"ar-EG", "fa", "بندر شیشه‌ای", false}, {"he-IL", "ar", "ميناء الزجاج", true},
	} {
		if got := untranslated(tmdb.Locale(c.set), c.title, c.title, c.original); got != c.want {
			t.Errorf("%s, of %s, in %s: %v", c.title, c.original, c.set, got)
		}
	}
	if untranslated("uk-UA", "Скляна гавань", "ガラスの港", "ja") {
		t.Error("a translated title is taken for none")
	}
}

// Whatever the language, a folder named in English, in the language or in
// the original one is matched, and a search that found nothing in one
// language is made again in another.
func TestMatchInALanguage(t *testing.T) {
	e := newFetchEnv(t, "movies")
	m := e.withMatcher()
	e.put("Glass Harbor (2016)/Glass Harbor (2016).mkv")
	e.put("Der gläserne Hafen (2017)/Der gläserne Hafen (2017).mkv")
	e.put("ガラスの町 (2018)/ガラスの町 (2018).mkv")
	search := func(l tmdb.Locale, title string, year int, hits ...hit) {
		e.searched(false, title, year, hits...)
		k := tmdb.CacheKey(tmdb.MovieSearchPath, tmdb.MovieSearchQuery(title, year))
		e.page(tmdb.MovieSearchPath, l.Of(tmdb.MovieSearchQuery(title, year)), e.tmdb.Pages[k])
	}
	// The same search answers in the language that it is asked in.
	search(german, "Glass Harbor", 2016, hit{402, "Der Hafen aus Glas", "ガラスの港", "2016-02-01"})
	e.searched(false, "Glass Harbor", 2016, hit{402, "Glass Harbor", "ガラスの港", "2016-02-01"})
	search(german, "Der gläserne Hafen", 2017, hit{403, "Der gläserne Hafen", "ガラスの湾", "2017-02-01"})
	e.searched(false, "Der gläserne Hafen", 2017, hit{403, "The Glass Bay", "ガラスの湾", "2017-02-01"})
	search(german, "ガラスの町", 2018, hit{404, "Die Stadt aus Glas", "ガラスの町", "2018-02-01"})
	e.searched(false, "ガラスの町", 2018, hit{404, "Glass Town", "ガラスの町", "2018-02-01"})
	e.scan()
	if got := e.match(e.item("movie", "Der gläserne Hafen").ID); got.State == "matched" {
		t.Fatalf("a German name in English: %+v", got)
	}
	e.speak(m, german)
	for name, id := range map[string]string{"Glass Harbor": "402", "Der gläserne Hafen": "403", "ガラスの町": "404"} {
		if got := e.match(e.item("movie", name).ID); got.ExternalIDs["tmdb"] != id {
			t.Errorf("%s: %+v, want TMDB's %s", name, got, id)
		}
	}
	cands, err := m.Search(context.Background(), "movie", "Glass Harbor", 2016, Every)
	if err != nil || len(cands) != 1 || cands[0].Title != "Der Hafen aus Glas" || cands[0].Score != 1 {
		t.Errorf("the candidates: %+v (%v)", cands, err)
	}
}
