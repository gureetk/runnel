// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTheSweepFollowsTheDrops: the cleanup of a start, as of a night,
// deletes the file of an image that the same cleanup has just dropped, and
// does not leave it for the next (docs/06-library-and-metadata.md, section
// 8).
func TestTheSweepFollowsTheDrops(t *testing.T) {
	srv := startServer(t)
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	// A person whom no item credits, with a photo, and a film whose details
	// were read over 180 days ago, with a poster.
	const person, poster = "7e8a2b9d0f1e3c5a7b5b1c0e9a3f6d4c", "1b8a2b9d0f1e3c5a7b5b1c0e9a3f6d4c"
	raw, err := sql.Open("sqlite3", filepath.Join(srv.data, "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-181 * 24 * time.Hour).UnixMilli()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO libraries (id, name, kind, created_at) VALUES (1, 'Films', 'movies', 1)`, nil},
		{`INSERT INTO items (id, library_id, type, title, sort_title, added_at, match_state, refreshed_at, updated_seq)
			VALUES (1, 1, 'movie', 'Paper Comets', 'paper comets', 1, 'matched', ?, 1)`, []any{old}},
		{`INSERT INTO images (item_id, kind, source, source_ref, key, widths) VALUES (1, 'poster', 'tmdb', '/p.jpg', ?, '[240]')`, []any{poster}},
		{`INSERT INTO people (id, provider, provider_id, name, image_key, image_ref) VALUES (1, 'tmdb', '811', 'Ilse Varga', ?, '/i.jpg')`, []any{person}},
	} {
		if _, err := raw.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	raw.Close()
	var files []string
	for _, key := range []string{person, poster} {
		f := filepath.Join(srv.data, "images", key[:2], key+"_240.jpg")
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("a picture"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Older than the hour a new file is left alone for.
		if err := os.Chtimes(f, time.Now(), time.Now().Add(-2*time.Hour)); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}

	again := startServerIn(t, srv.data)
	again.waitFor(t, `msg="dropped metadata not refreshed for 180 days" items=1`)
	again.waitFor(t, `msg="dropped people without credits" people=1`)
	again.waitFor(t, `msg="deleted unused image files" files=2`)
	for _, f := range files {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s is still there", f)
		}
	}
}
