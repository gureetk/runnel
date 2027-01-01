// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"fmt"
	"maps"
	"testing"
	"time"
)

// splitItems makes series in a library of its own, each with the title it
// was split from, or 0, and an episode that plays a file of the size given.
func splitItems(t *testing.T, from map[int64]int64, size map[int64]int64) *DB {
	t.Helper()
	d, _ := openTemp(t)
	lib, err := d.CreateLibrary(context.Background(), "Shows", "shows", "default", []string{t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	root := lib.Roots[0].ID
	for id, of := range from {
		exec(t, d, fmt.Sprintf(`INSERT INTO items (id, library_id, type, root_id, path_key, title, sort_title, added_at, updated_seq, split_from)
			VALUES (%d, %d, 'series', %d, 'Show %d', 'Show', 'show', 1, 1, NULLIF(%d, 0))`, id, lib.ID, root, id, of))
		exec(t, d, fmt.Sprintf(`INSERT INTO items (id, library_id, type, series_id, season_number, episode_number, title, sort_title, added_at, updated_seq)
			VALUES (%d, %d, 'episode', %d, 1, 1, 'Episode 1', 'episode 1', 1, 1)`, id+100, lib.ID, id))
		exec(t, d, fmt.Sprintf(`INSERT INTO files (id, root_id, rel_path, kind, size, mtime_ns, fingerprint, first_seen_at)
			VALUES (%d, %d, 'Show %d/Show S01E01.mkv', 'video', %d, 1, 'p%d', %d)`, id, root, id, size[id], size[id], id))
		exec(t, d, fmt.Sprintf(`INSERT INTO item_files (item_id, file_id) VALUES (%d, %d)`, id+100, id))
	}
	return d
}

func origins(t *testing.T, d *DB) map[int64]int64 {
	t.Helper()
	rows, err := d.r.Query(`SELECT id, COALESCE(split_from, 0) FROM items WHERE type = 'series'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, from int64
		if err := rows.Scan(&id, &from); err != nil {
			t.Fatal(err)
		}
		out[id] = from
	}
	return out
}

// TestJoinSplits: what was split from titles that go is split from the
// first that stays of those that they were split from. It ends also where
// the records say that titles were split from each other, which no build
// writes.
func TestJoinSplits(t *testing.T) {
	for _, c := range []struct {
		name       string
		from, want map[int64]int64
		going      string
	}{
		{"two in a row", map[int64]int64{1: 0, 2: 1, 3: 2, 4: 3}, map[int64]int64{1: 0, 2: 1, 3: 2, 4: 1}, `[2, 3]`},
		{"the first of them too", map[int64]int64{1: 0, 2: 1, 3: 2, 4: 1}, map[int64]int64{1: 0, 2: 1, 3: 1, 4: 1}, `[1, 2]`},
		{"split from each other", map[int64]int64{1: 2, 2: 1, 3: 2}, map[int64]int64{1: 2, 2: 1, 3: 0}, `[1, 2]`},
		{"one that stays among them", map[int64]int64{1: 2, 2: 3, 3: 1}, map[int64]int64{1: 3, 2: 3, 3: 1}, `[2]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := splitItems(t, c.from, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
				return tx.joinSplits(ctx, `SELECT value FROM json_each(?)`, c.going)
			}); err != nil {
				t.Fatal(err)
			}
			if got := origins(t, d); !maps.Equal(got, c.want) {
				t.Errorf("split from %v, want %v", got, c.want)
			}
		})
	}
}

// TestSplitByCopiesOfAPart: copies of a part's files do not make the title
// that it was split from a part of it, also by way of another.
func TestSplitByCopiesOfAPart(t *testing.T) {
	from := map[int64]int64{1: 0, 2: 1, 3: 2, 4: 0}
	d := splitItems(t, from, map[int64]int64{1: 7, 2: 8, 3: 7, 4: 7})
	for _, c := range []struct {
		id   int64
		want bool
	}{{1, false}, {4, true}} {
		if err := d.Write(context.Background(), func(ctx context.Context, tx *Tx) error {
			if got, err := tx.splitByCopies(ctx, 3, c.id); err != nil || got != c.want {
				t.Errorf("%d split from 3 by its copies: %v (%v), want %v", c.id, got, err, c.want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	from[4] = 3
	if got := origins(t, d); !maps.Equal(got, from) {
		t.Errorf("split from %v, want %v", got, from)
	}
}

// TestHadBefore: which files of a title were there before the copies came.
// The order of the ids alone does not say so, since one scan may find a new
// file before a copy that came with it; nor does when a file was added,
// which is its own time where its folder's first scan found it.
func TestHadBefore(t *testing.T) {
	of := []print{{id: 1, size: 7, fingerprint: "a", seen: 10, changed: 10}}
	copied := func(id, seen, changed int64) print {
		return print{id: id, size: 7, fingerprint: "a", seen: seen, changed: changed}
	}
	other := func(id, seen, changed int64) print {
		return print{id: id, size: 8, fingerprint: "b", seen: seen, changed: changed}
	}
	for _, c := range []struct {
		name  string
		files []print
		want  bool
	}{
		{"one that an earlier scan found", []print{other(2, 50, 20), copied(3, 90, 10)}, true},
		{"one that the same scan found first", []print{other(2, 90, 20), copied(3, 90, 10)}, false},
		{"one that came later", []print{copied(2, 90, 10), other(3, 95, 20)}, false},
		{"one that the folder's first scan found with it", []print{other(2, 20, 20), copied(3, 10, 10)}, false},
		{"one that was there on the folder's first scan", []print{other(2, 20, 20), copied(3, 90, 10)}, true},
		{"no copy at all", []print{other(2, 20, 20), other(3, 90, 10)}, false},
	} {
		if got := hadBefore(c.files, of); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
