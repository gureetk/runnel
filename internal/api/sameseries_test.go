// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
)

// Series of one library that share a provider's id are on the review list,
// each named as the same as the other, until an admin has matched them by
// hand; a third one comes on by itself. Series of two libraries, and
// different entries of the anime files that TMDB has as one series, are
// not the same (docs/04-api.md, section 8.4; D121).
func TestTheSameSeriesTwice(t *testing.T) {
	ctx := context.Background()
	ts := newTestServer(t)
	b := &browse{testServer: ts}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	b.token = a.Token
	raw, err := sql.Open("sqlite3", ts.path+"?_busy_timeout=5000&_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	size := int64(0)
	add := func(library int64, folders ...string) {
		t.Helper()
		lib, err := ts.db.Library(ctx, library, db.AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		var f []db.SeenFile
		for _, n := range folders {
			size++
			f = append(f, db.SeenFile{RelPath: n + "/Season 01/Episode S01E01.mkv", Kind: "video", Size: size, MtimeNS: 1})
		}
		b.applyAndBuild(t, lib, db.ScanChanges{New: f}, 0)
	}
	for _, l := range [][2]string{{"Shows", "default"}, {"More shows", "default"}, {"Anime", "anime"}} {
		if _, err := ts.db.CreateLibrary(ctx, l[0], "shows", l[1], []string{"/" + l[0]}, 1); err != nil {
			t.Fatal(err)
		}
	}
	add(1, "Harbor Lantern (2021) [tmdbid-500]", "Harbour Lantern [tmdbid-500]", "Salt Road (2010) [tmdbid-501]", "Salt Road Again [tvdbid-9]", "Copper Tower [tvdbid-9]")
	add(2, "Harbor Lantern (2021) [tmdbid-500]")
	add(3, "Glass Sea [tmdbid-700]", "Glass Sea II [tmdbid-700]", "Ice Bay [tmdbid-701]", "Ice Bay II [tmdbid-701]", "Fog Line [tmdbid-702]", "Fog Line Copy [tmdbid-702]")
	ids := map[string]int64{}
	rows, err := raw.Query(`SELECT library_id || ' ' || title, id FROM items WHERE type = 'series'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k string
		var id int64
		if err := rows.Scan(&k, &id); err != nil {
			t.Fatal(err)
		}
		ids[k] = id
	}
	rows.Close()
	// The anime files gave the two Glass Seas an entry each, one of the two
	// Ice Bays one, and the two Fog Lines the same.
	for title, anidb := range map[string]string{"3 Glass Sea": "1", "3 Glass Sea II": "2", "3 Ice Bay": "3", "3 Fog Line": "4", "3 Fog Line Copy": "4"} {
		if _, err := raw.Exec(`INSERT INTO external_ids (item_id, provider, value) VALUES (?, 'anidb', ?)`, ids[title], anidb); err != nil {
			t.Fatal(err)
		}
	}
	// listed is each series on the list that is the same as another, with
	// the other.
	listed := func() map[int64]int64 {
		t.Helper()
		p := b.review(t, "")
		out := map[int64]int64{}
		for _, it := range p.Items {
			var w struct {
				Reason string `json:"reason"`
				SameAs *struct {
					ID          int64
					Title, Path string
				} `json:"same_as"`
			}
			if err := json.Unmarshal(it.Why, &w); err != nil {
				t.Fatal(err)
			}
			if w.Reason != "same_series" || w.SameAs == nil || it.State != "review" || w.SameAs.Title == "" || w.SameAs.Path == "" {
				t.Errorf("%s is on the list as %s, in state %s", it.Title, it.Why, it.State)
				continue
			}
			out[it.ID] = w.SameAs.ID
		}
		if p.Counts["review"] != len(p.Items) || p.Counts["unmatched"] != 0 {
			t.Errorf("%d on the list and the counts %v", len(p.Items), p.Counts)
		}
		return out
	}
	expect := func(when string, pairs ...string) {
		t.Helper()
		want := map[int64]int64{}
		for i := 0; i < len(pairs); i += 2 {
			if ids[pairs[i]] == 0 || ids[pairs[i+1]] == 0 {
				t.Fatalf("no %q or %q in %v", pairs[i], pairs[i+1], ids)
			}
			want[ids[pairs[i]]] = ids[pairs[i+1]]
		}
		if got := listed(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	expect("at first", "1 Harbor Lantern", "1 Harbour Lantern", "1 Harbour Lantern", "1 Harbor Lantern",
		"1 Salt Road Again", "1 Copper Tower", "1 Copper Tower", "1 Salt Road Again",
		"3 Ice Bay II", "3 Ice Bay", "3 Fog Line", "3 Fog Line Copy", "3 Fog Line Copy", "3 Fog Line")

	// The admin says that one is right: it is off, and stays off through a
	// build; the other waits for a word of its own.
	match := func(libraryID int64, title, id, more string) {
		t.Helper()
		if rec := b.call(t, "PUT", "/api/v1/admin/items/"+idStr(ids[title])+"/match", b.token, "", json.RawMessage(`{"provider":"tmdb","value":"`+id+`"`+more+`}`), nil); rec.Code != 200 {
			t.Fatalf("match %s: %d %s", title, rec.Code, rec.Body.String())
		}
		if _, err := library.Build(ctx, ts.db, libraryID, 5); err != nil {
			t.Fatal(err)
		}
	}
	rest := []string{"1 Salt Road Again", "1 Copper Tower", "1 Copper Tower", "1 Salt Road Again", "3 Ice Bay II", "3 Ice Bay", "3 Fog Line", "3 Fog Line Copy", "3 Fog Line Copy", "3 Fog Line"}
	match(1, "1 Harbor Lantern", "500", "")
	expect("one confirmed", append(rest, "1 Harbour Lantern", "1 Harbor Lantern")...)
	match(1, "1 Harbour Lantern", "500", "")
	expect("both confirmed", rest...)
	// One matched to another title takes its twin off with it.
	match(1, "1 Copper Tower", "777", "")
	expect("one corrected", rest[4:]...)

	// A match by hand takes the AniDB id off the series it is made for. Its
	// sibling is still the entry it was, and is not put on the list: matched
	// by hand too, it would lose its own. It is on no list, so it is made by
	// hand with something that changes.
	match(3, "3 Glass Sea", "700", `,"numbering":"seasons"`)
	var left string
	if err := raw.QueryRow(`SELECT group_concat(item_id) FROM external_ids WHERE provider = 'anidb' AND item_id IN (?, ?)`,
		ids["3 Glass Sea"], ids["3 Glass Sea II"]).Scan(&left); err != nil || left != idStr(ids["3 Glass Sea II"]) {
		t.Fatalf("the AniDB ids left are of %q (%v)", left, err)
	}
	expect("one entry matched by hand", rest[4:]...)
	// Nor is the other folder of one entry, once one is matched by hand.
	match(3, "3 Fog Line", "702", "")
	rest = rest[:6]
	expect("one folder of an entry matched by hand", rest[4:]...)

	// Something changed: a third folder of the series.
	add(1, "Harbor Lantern Extended [tmdbid-500]")
	var third int64
	if err := raw.QueryRow(`SELECT id FROM items WHERE type = 'series' AND title = 'Harbor Lantern Extended'`).Scan(&third); err != nil {
		t.Fatal(err)
	}
	ids["1 Harbor Lantern Extended"] = third
	expect("a third one", append(rest[4:], "1 Harbor Lantern Extended", "1 Harbor Lantern")...)
	// One whose files are gone is no series of the library.
	if _, err := raw.Exec(`UPDATE items SET gone_since = 1 WHERE id = ?`, ids["3 Ice Bay"]); err != nil {
		t.Fatal(err)
	}
	expect("the other gone", "1 Harbor Lantern Extended", "1 Harbor Lantern")
}
