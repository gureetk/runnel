// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// findAll is a search of every type, by title.
func findAll(t *testing.T, d *DB, q string) []string {
	t.Helper()
	cards, err := d.Search(context.Background(), q, []string{"movie", "series", "season", "episode", "video", "collection"}, 100, AllAccess())
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	out := []string{}
	for _, c := range cards {
		out = append(out, c.Title)
	}
	return out
}

// unfolded makes a database as a server before the folding left it: films
// and series with their titles in lower case as sort_title, and as they are
// in the search table, one of them with the alternative titles that only
// the search table held.
func unfolded(t *testing.T) *DB {
	t.Helper()
	d, _ := openTemp(t)
	exec(t, d, `INSERT INTO libraries (id, name, kind, created_at) VALUES (1, 'Mixed', 'mixed', 1)`)
	exec(t, d, `INSERT INTO items (id, library_id, type, title, sort_title, original_title, added_at, updated_seq, match_state, refreshed_at) VALUES
		(1, 1, 'movie', 'Ångström Road', 'ångström road', NULL, 1, 1, 'matched', 900),
		(2, 1, 'movie', 'Anchor Bay', 'anchor bay', 'Łódź nad morzem', 1, 1, 'matched', 900),
		(3, 1, 'movie', 'Zebra Crossing', 'zebra crossing', NULL, 1, 1, 'unmatched', NULL),
		(4, 1, 'series', 'The Éclat', 'éclat', NULL, 1, 1, 'matched', 900),
		(5, 1, 'series', 'Salt Road', 'salt road', NULL, 1, 1, 'matched', 900),
		(6, 1, 'movie', 'Йогурт', 'йогурт', NULL, 1, 1, 'unmatched', NULL)`)
	exec(t, d, `INSERT INTO external_ids (item_id, provider, value) VALUES (4, 'tmdb', '40'), (5, 'tmdb', '50')`)
	exec(t, d, `INSERT INTO items_fts (rowid, title, original_title, aliases) SELECT id, title, original_title, NULL FROM items`)
	exec(t, d, `INSERT INTO anime_sources (name, generation, fetched_at) VALUES ('anime-offline-database.jsonl', 1, 5)`)
	exec(t, d, `INSERT INTO anime_titles (generation, title, anidb_id) VALUES (1, 'tiếng vang', 7), (1, 'tieng vang', 8), (1, 'ガラス', 9)`)
	exec(t, d, `UPDATE meta SET value = '1' WHERE key = 'seq'`)
	return d
}

func TestFoldTitles(t *testing.T) {
	ctx := context.Background()
	d := unfolded(t)
	asked := []string{}
	aliases := func(_ context.Context, id string) ([]string, bool, error) {
		asked = append(asked, id)
		if id == "40" {
			return []string{"Ørsted og sønn", "The Glass Øre"}, true, nil
		}
		return nil, false, nil
	}
	f, err := d.FoldTitles(ctx, aliases, 100)
	if err != nil {
		t.Fatal(err)
	}
	if f != (Folded{Items: 6, Resorted: 2}) || !slices.Equal(asked, []string{"40", "50"}) {
		t.Errorf("folded %+v, asked for the titles of %v", f, asked)
	}
	// Only the cards that changed are stamped, all at one value.
	got := ""
	rows, err := d.r.QueryContext(ctx, `SELECT id, title, sort_title, updated_seq, COALESCE(refreshed_at, 0) FROM items ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, seq, at int64
		var title, sort string
		if err := rows.Scan(&id, &title, &sort, &seq, &at); err != nil {
			t.Fatal(err)
		}
		got += fmt.Sprintln(id, title, "|", sort, "|", seq, at)
	}
	// The fifth's alternative titles are in no cached answer any more, so
	// it is due for a fetch.
	want := `1 Ångström Road | angstrom road | 2 900
2 Anchor Bay | anchor bay | 1 900
3 Zebra Crossing | zebra crossing | 1 0
4 The Éclat | eclat | 2 900
5 Salt Road | salt road | 1 100
6 Йогурт | йогурт | 1 0
`
	if got != want {
		t.Errorf("after the folding:\n%swant\n%s", got, want)
	}
	for q, want := range map[string][]string{
		"angstrom": {"Ångström Road"}, "ÅNGSTRÖM": {"Ångström Road"}, "angström": {"Ångström Road"},
		"lodz": {"Anchor Bay"}, "ørsted": {"The Éclat"}, "orsted": {"The Éclat"}, "glass øre": {"The Éclat"},
		"йог": {"Йогурт"}, "иог": {}, "zebra": {"Zebra Crossing"},
	} {
		if got := findAll(t, d, q); !slices.Equal(got, want) {
			t.Errorf("search %q: %q, want %q", q, got, want)
		}
	}
	var titles string
	if err := d.r.QueryRowContext(ctx, `SELECT group_concat(anidb_id || ' ' || title, ', ' ORDER BY anidb_id) FROM anime_titles`).Scan(&titles); err != nil {
		t.Fatal(err)
	}
	if titles != "7 tieng vang, 8 tieng vang, 9 ガラス" {
		t.Errorf("the anime files' titles: %s", titles)
	}
	// Once.
	if f, err := d.FoldTitles(ctx, aliases, 100); err != nil || f != (Folded{}) || len(asked) != 2 {
		t.Errorf("a second time: %+v, %v, asked %v", f, err, asked)
	}
}

// What an earlier folding wrote is written again, though a title that the
// folding leaves as it is needs nothing the first time.
func TestFoldTitlesAgain(t *testing.T) {
	ctx := context.Background()
	d := unfolded(t)
	none := func(context.Context, string) ([]string, bool, error) { return nil, true, nil }
	if _, err := d.FoldTitles(ctx, none, 0); err != nil {
		t.Fatal(err)
	}
	// A folding that read a z as an s.
	exec(t, d, `UPDATE meta SET value = '0' WHERE key = 'titles_folded'`)
	exec(t, d, `UPDATE items SET sort_title = 'sebra crossing' WHERE id = 3`)
	exec(t, d, `DELETE FROM items_fts WHERE rowid = 3`)
	exec(t, d, `INSERT INTO items_fts (rowid, title) VALUES (3, 'sebra crossing')`)
	if f, err := d.FoldTitles(ctx, none, 0); err != nil || f != (Folded{Items: 6, Resorted: 1}) {
		t.Errorf("folded %+v, %v", f, err)
	}
	for q, want := range map[string][]string{"zebra": {"Zebra Crossing"}, "sebra": {}, "ze": {"Zebra Crossing"}, "se": {}} {
		if got := findAll(t, d, q); !slices.Equal(got, want) {
			t.Errorf("search %q: %q, want %q", q, got, want)
		}
	}
}

// A search of one or two letters finds the start of a title, with its
// article and without, of an original title and of an alternative one,
// folded as they are; those found by their own title come first.
func TestShortSearch(t *testing.T) {
	ctx := context.Background()
	d := unfolded(t)
	if _, err := d.FoldTitles(ctx, func(context.Context, string) ([]string, bool, error) { return nil, true, nil }, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyMetadata(ctx, 3, Metadata{Title: "Zebra Crossing", SortTitle: "zebra crossing", OriginalTitle: "Ænima"}, 5); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyMetadata(ctx, 4, Metadata{Title: "The Éclat", SortTitle: "eclat", Aliases: []string{"An Ørn flyr", "100% Øre", "_x"}}, 5); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string][]string{
		"a":  {"Anchor Bay", "Ångström Road", "The Éclat", "Zebra Crossing"}, // "An Ørn flyr" and "Ænima" last
		"å":  {"Anchor Bay", "Ångström Road", "The Éclat", "Zebra Crossing"},
		"æ":  {"Zebra Crossing"}, // two letters, once folded
		"ær": {},
		"or": {"The Éclat"}, "ør": {"The Éclat"}, "th": {"The Éclat"}, "É": {"The Éclat"},
		"lo": {"Anchor Bay"}, "ł": {"Anchor Bay"}, "ß": {}, "й": {"Йогурт"}, "и": {},
		"%": {}, "_": {"The Éclat"}, "10": {"The Éclat"}, "0%": {},
	} {
		if got := findAll(t, d, q); !slices.Equal(got, want) {
			t.Errorf("search %q: %q, want %q", q, got, want)
		}
	}
	// A title that loses its other names is not found by them.
	if err := d.ApplyMetadata(ctx, 4, Metadata{Title: "The Éclat", SortTitle: "eclat"}, 6); err != nil {
		t.Fatal(err)
	}
	if got := findAll(t, d, "ør"); len(got) != 0 {
		t.Errorf("found by a name it lost: %q", got)
	}
}
