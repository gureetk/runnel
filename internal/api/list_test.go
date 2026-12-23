// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"
)

func TestMyList(t *testing.T) {
	b := newBrowse(t)
	film := b.film(t, "Paper Comets")
	other := b.film(t, "The Salt Road")
	series := b.series(t)
	list := func(query string) itemsPage {
		t.Helper()
		var page itemsPage
		if rec := b.call(t, "GET", "/api/v1/items?list=true"+query, b.token, "", nil, &page); rec.Code != 200 {
			t.Fatalf("list%s: %d", query, rec.Code)
		}
		return page
	}
	titles := func(p itemsPage) string {
		var out []string
		for _, c := range p.Items {
			out = append(out, c.Title)
		}
		return string(mustJSON(out))
	}
	if p := list(""); len(p.Items) != 0 || *p.Total != 0 {
		t.Fatalf("an empty list %+v", p)
	}

	put := func(id int64) {
		t.Helper()
		if code := b.call(t, "PUT", "/api/v1/items/"+idStr(id)+"/list", b.token, "", nil, nil).Code; code != 204 {
			t.Fatalf("put %d: %d", id, code)
		}
		b.advance(time.Second)
	}
	put(film.ID)
	put(series.ID)
	put(other.ID)
	put(film.ID) // again: it keeps its time

	p := list("&limit=2")
	if titles(p) != `["The Salt Road","Harbor Lantern"]` || *p.Total != 3 || p.Next == nil || p.Items[0].ListedAt == nil {
		t.Fatalf("newest first %s %+v", titles(p), p)
	}
	p2 := list("&limit=2&cursor=" + *p.Next)
	if titles(p2) != `["Paper Comets"]` || p2.Next != nil || p2.Total != nil {
		t.Fatalf("second page %s", titles(p2))
	}
	if p := list("&sort=title"); titles(p) != `["Harbor Lantern","Paper Comets","The Salt Road"]` {
		t.Fatalf("by title %s", titles(p))
	}
	if p := list("&type=series"); titles(p) != `["Harbor Lantern"]` || *p.Total != 1 || p.Items[0].Counts == nil {
		t.Fatalf("series only %s", titles(p))
	}

	// A listed card says when, in every list it is in; others do not.
	var films itemsPage
	b.call(t, "GET", "/api/v1/items?library=1", b.token, "", nil, &films)
	listed := 0
	for _, c := range films.Items {
		if c.ListedAt != nil {
			listed++
		}
	}
	if listed != 2 || b.detail(t, b.token, film.ID).ListedAt == nil {
		t.Fatalf("%d listed films", listed)
	}

	// Taken off, and another user's list apart.
	if code := b.call(t, "DELETE", "/api/v1/items/"+idStr(other.ID)+"/list", b.token, "", nil, nil).Code; code != 204 {
		t.Fatalf("take off: %d", code)
	}
	if code := b.call(t, "DELETE", "/api/v1/items/"+idStr(other.ID)+"/list", b.token, "", nil, nil).Code; code != 204 {
		t.Fatalf("take off again: %d", code)
	}
	if p := list(""); titles(p) != `["Harbor Lantern","Paper Comets"]` {
		t.Fatalf("after taking off %s", titles(p))
	}
	b.addUser(t, "bo", "battery staple", false)
	var bo loginAnswer
	b.call(t, "POST", "/api/v1/auth/login", "", "", login("bo", "battery staple", "d2"), &bo)
	var theirs itemsPage
	b.call(t, "GET", "/api/v1/items?list=true", bo.Token, "", nil, &theirs)
	if len(theirs.Items) != 0 {
		t.Fatalf("another user's list %+v", theirs)
	}

	ep := b.episodes(t)[0]
	for _, c := range []struct {
		method, target string
		want           int
	}{
		{"PUT", "/api/v1/items/" + idStr(ep.ID) + "/list", 400},
		{"PUT", "/api/v1/items/99999/list", 404},
		{"DELETE", "/api/v1/items/abc/list", 404},
		{"GET", "/api/v1/items?list=2", 400},
		{"GET", "/api/v1/items?list=true&library=1", 400},
		{"GET", "/api/v1/items?list=true&type=episode", 400},
		{"GET", "/api/v1/items?list=true&sort=views", 400},
		{"GET", "/api/v1/items?list=true&cursor=junk", 400},
		{"GET", "/api/v1/items?library=1&sort=listed", 400},
		{"GET", "/api/v1/search?q=abc%00def", 400},
		{"GET", "/api/v1/search?q=%00", 400},
	} {
		var e apiError
		if rec := b.call(t, c.method, c.target, b.token, "", nil, &e); rec.Code != c.want {
			t.Errorf("%s %s: %d %+v, want %d", c.method, c.target, rec.Code, e, c.want)
		}
	}
}

// TestACursorOfAnotherShapeIsRefused: the last row's sort value in a cursor
// is a number or a text. An object or a list in its place is no cursor this
// server gave, and was a 500 on the sorts that compare it in SQL.
func TestACursorOfAnotherShapeIsRefused(t *testing.T) {
	b := newBrowse(t)
	for _, sort := range []string{"title", "added", "date", "rating"} {
		for value, want := range map[string]int{`{}`: 400, `[]`: 400, `true`: 400, `"x"`: 200, `5`: 200, `null`: 200} {
			raw := fmt.Sprintf(`{"s":%q,"v":%s,"t":"","i":1}`, sort, value)
			cursor := base64.RawURLEncoding.EncodeToString([]byte(raw))
			if rec := b.call(t, "GET", "/api/v1/items?library=1&limit=2&order=asc&sort="+sort+"&cursor="+cursor, b.token, "", nil, nil); rec.Code != want {
				t.Errorf("sort %s, v %s: %d, want %d", sort, value, rec.Code, want)
			}
		}
	}
}
