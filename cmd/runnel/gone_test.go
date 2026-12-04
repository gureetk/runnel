// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/db"
)

// TestTheSweepWaitsForTheStartsWalk: a server that starts after a long
// stop walks its libraries before it removes the items that have been
// gone for 30 days, so that a folder put right while it was stopped has
// its item back, with its id, and only what is still gone is removed
// (D59; docs/06-library-and-metadata.md, section 5). Before, the sweep ran
// first, and the folder made a new item.
func TestTheSweepWaitsForTheStartsWalk(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "films")
	for _, rel := range []string{"Paper Comets (2019)/Paper Comets (2019).mkv", "Harbor Lantern (2021)/Harbor Lantern (2021).mkv"} {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
		// A file modified in the last 10 seconds is left as one still
		// being written.
		then := time.Now().Add(-time.Hour)
		os.Chtimes(p, then, then)
	}
	srv := startServer(t)
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	if err := libraryAdd(ctx, client, "Films", "movies", "", []string{root}, os.Stderr); err != nil {
		t.Fatal(err)
	}
	srv.waitFor(t, `msg="items built" library=1 ms=\d+ added=2`)
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}

	// Both films went 31 days ago. One's files were read as something
	// else, and its folder has been put right since. The other's folder
	// was deleted, and its file's row went with it.
	raw, err := sql.Open("sqlite3", filepath.Join(srv.data, "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	rows, err := raw.Query(`SELECT title, id FROM items WHERE type = 'movie'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var title string
		var id int64
		if err := rows.Scan(&title, &id); err != nil {
			t.Fatal(err)
		}
		ids[title] = id
	}
	rows.Close()
	if len(ids) != 2 {
		t.Fatalf("the films: %v", ids)
	}
	went := time.Now().Add(-db.KeptFor - 24*time.Hour).UnixMilli()
	for _, q := range []string{
		`INSERT INTO gone_files (item_id, file_id) SELECT item_id, file_id FROM item_files`,
		`DELETE FROM item_files`,
		`UPDATE items SET gone_since = ` + strconv.FormatInt(went, 10),
		`INSERT INTO tombstones (seq, item_id, at) SELECT 9000 + id, id, ` + strconv.FormatInt(went, 10) + ` FROM items`,
		`DELETE FROM gone_files WHERE file_id IN (SELECT id FROM files WHERE rel_path LIKE 'Harbor Lantern%')`,
		`DELETE FROM files WHERE rel_path LIKE 'Harbor Lantern%'`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	raw.Close()
	if err := os.RemoveAll(filepath.Join(root, "Harbor Lantern (2021)")); err != nil {
		t.Fatal(err)
	}

	again := startServer(t, func(c *config.Config) { c.DataDir = srv.data })
	again.waitFor(t, `msg="items built" library=1 ms=\d+ added=1 changed=0 removed=0`)
	// The film whose folder is no more is removed after the walk.
	again.waitFor(t, `msg="removed the items gone for 30 days" items=1`)
	if err := again.stop(); err != nil {
		t.Fatal(err)
	}
	raw, err = sql.Open("sqlite3", filepath.Join(srv.data, "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var id int64
	var gone sql.NullInt64
	if err := raw.QueryRow(`SELECT id, gone_since FROM items WHERE type = 'movie'`).Scan(&id, &gone); err != nil {
		t.Fatal(err)
	}
	if id != ids["Paper Comets"] || gone.Valid {
		t.Errorf("the film whose folder was put right: id %d, gone since %v; want its own id, %d, and there", id, gone, ids["Paper Comets"])
	}
	var n int
	if err := raw.QueryRow(`SELECT count(*) FROM items WHERE type = 'movie'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d films (%v), want the one whose folder is there", n, err)
	}
}
