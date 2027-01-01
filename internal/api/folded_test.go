// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
)

// A library of 20,000 items whose titles a server before the folding kept,
// all of them with an accent: the folding stamps them, a client's copy
// from before takes them with its next sync and is then the one made from
// zero, and a search answers in little time (docs/08-decisions.md, D120).
func TestFoldingTwentyThousandTitles(t *testing.T) {
	if testing.Short() {
		t.Skip("builds 20,000 items")
	}
	ctx := context.Background()
	ts := newTestServer(t)
	bigLibraries(t, ts)
	raw, err := sql.Open("sqlite3", ts.path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`UPDATE items SET title = 'Ö' || title, sort_title = 'ö' || sort_title, original_title = 'Łódź ' || title`); err != nil {
		t.Fatal(err)
	}
	b := &browse{testServer: ts}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	b.token = a.Token
	c := newCopy()
	b.sync(t, b.token, 2000, c)

	start := time.Now()
	f, err := ts.db.FoldTitles(ctx, func(context.Context, string) ([]string, bool, error) { return nil, false, nil }, 0)
	if err != nil || f != (db.Folded{Items: 20_000, Resorted: 20_000}) {
		t.Fatalf("folded %+v (%v)", f, err)
	}
	took := time.Since(start)
	pages := b.sync(t, b.token, 2000, c)
	fresh := newCopy()
	b.sync(t, b.token, 2000, fresh)
	if d := c.diff(fresh); d != "" {
		t.Fatalf("a copy from before the folding differs from a new one: %s", d)
	}
	if pages != 10 {
		t.Errorf("%d pages of 2,000 for 20,000 cards", pages)
	}
	for id, item := range c.items {
		var card struct{ Title, Sort string }
		var m map[string]any
		json.Unmarshal(item, &m)
		card.Title, card.Sort = m["title"].(string), m["sort_title"].(string)
		if !strings.HasPrefix(card.Title, "Ö") || !strings.HasPrefix(card.Sort, "o") {
			t.Fatalf("item %d: %s", id, item)
		}
	}
	slowest := time.Duration(0)
	for _, q := range []string{"o", "ö", "lo", "zz", "ofilm", "łódź", "episode"} {
		start := time.Now()
		cards, err := ts.db.Search(ctx, q, []string{"movie", "series", "episode"}, 30, db.AllAccess())
		if want := map[bool]int{true: 0, false: 30}[q == "zz"]; err != nil || len(cards) != want {
			t.Errorf("search %q: %d cards (%v), want %d", q, len(cards), err, want)
		}
		slowest = max(slowest, time.Since(start))
	}
	t.Logf("folded in %v, the slowest search %v", took, slowest)
}

// What a person types and what a title holds are folded alike, by a long
// search and by a short one, and a list goes by the folded title; the
// titles that are answered are as they were.
func TestSearchWithoutAccents(t *testing.T) {
	ts := newTestServer(t)
	lib, err := ts.db.CreateLibrary(context.Background(), "Films", "movies", "default", []string{"/f"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	var f []db.SeenFile
	for i, n := range []string{"Zebra Crossing", "Ångström Road", "Smørrebrød", "Anchor Bay", "Straße der Nacht", "Łódka", "The Éclat", "Йогурт"} {
		f = append(f, db.SeenFile{RelPath: n + " (2001)/" + n + " (2001).mkv", Kind: "video", Size: int64(i + 1), MtimeNS: 1})
	}
	b := &browse{testServer: ts}
	b.applyAndBuild(t, lib, db.ScanChanges{New: f}, 0)
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	titles := func(target string) []string {
		t.Helper()
		var page struct {
			Items []struct{ Title string } `json:"items"`
		}
		if rec := ts.call(t, "GET", "/api/v1"+target, a.Token, "", nil, &page); rec.Code != 200 {
			t.Fatalf("%s: %d %s", target, rec.Code, rec.Body.String())
		}
		out := []string{}
		for _, i := range page.Items {
			out = append(out, i.Title)
		}
		return out
	}
	want := []string{"Anchor Bay", "Ångström Road", "The Éclat", "Łódka", "Smørrebrød", "Straße der Nacht", "Zebra Crossing", "Йогурт"}
	if got := titles("/items?library=1"); !slices.Equal(got, want) {
		t.Errorf("the list: %q, want %q", got, want)
	}
	for q, want := range map[string]string{"angstrom": "Ångström Road", "ÅNGSTRÖM": "Ångström Road", "smorre": "Smørrebrød", "strasse": "Straße der Nacht",
		"stra%C3%9Fe": "Straße der Nacht", "lodka": "Łódka", "%C5%82": "Łódka", "lo": "Łódka", "ec": "The Éclat", "th": "The Éclat",
		"%C3%A9clat": "The Éclat", "%D0%B9%D0%BE": "Йогурт"} {
		if got := titles("/search?q=" + q); !slices.Equal(got, []string{want}) {
			t.Errorf("search %s: %q, want %q", q, got, want)
		}
	}
}
