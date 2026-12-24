// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"testing"
)

// plainKey is a key as it was made before keys had a secret, and as
// anyone who knows what an image is made from can make it.
func plainKey(from string) string {
	sum := sha256.Sum256([]byte(from))
	return hex.EncodeToString(sum[:16])
}

// TestImageKeys: an image's key cannot be worked out from what it is made
// from, is each database's own, and stays the same from start to start
// (D83).
func TestImageKeys(t *testing.T) {
	ctx := context.Background()
	d, path := openTemp(t)
	const from = "tmdb:/p.jpg"
	key, err := d.ImageKey(ctx, from)
	if err != nil || len(key) != 32 || key == plainKey(from) {
		t.Fatalf("the key %q: %v", key, err)
	}
	other, _ := openTemp(t)
	if k, err := other.ImageKey(ctx, from); err != nil || k == key {
		t.Errorf("another server's key: %q, %v", k, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if k, err := d.ImageKey(ctx, from); err != nil || k != key {
		t.Errorf("after a restart: %q, want %q: %v", k, key, err)
	}
	// A database that never held an image asks for nothing to be done.
	if keys, err := d.ImageRekey(ctx); err != nil || keys != nil {
		t.Errorf("a new database: %v, %v", keys, err)
	}
}

// TestImageRekey: a database from before keys had a secret asks for its
// keys to be made anew, once; each becomes what the image's source gives
// now, and every item is stamped.
func TestImageRekey(t *testing.T) {
	ctx := context.Background()
	path := oldDatabase(t, 13)
	poster, photo := plainKey("tmdb:/p.jpg"), plainKey("tmdb:/ilse.jpg")
	old, err := sql.Open("sqlite3", path+"?"+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE images SET key = '` + poster + `'`,
		`INSERT INTO people (id, provider, provider_id, name, image_key, image_ref) VALUES (1, 'tmdb', '811', 'Ilse Varga', '` + photo + `', '/ilse.jpg')`,
	} {
		if _, err := old.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	before, err := d.Seq(ctx)
	if err != nil {
		t.Fatal(err)
	}

	keys, err := d.ImageRekey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantPoster, _ := d.ImageKey(ctx, "tmdb:/p.jpg")
	wantPhoto, _ := d.ImageKey(ctx, "tmdb:/ilse.jpg")
	if len(keys) != 2 || keys[poster] != wantPoster || keys[photo] != wantPhoto {
		t.Fatalf("the new keys: %v, want %s and %s", keys, wantPoster, wantPhoto)
	}
	if err := d.SetImageKeys(ctx, keys, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ImageByKey(ctx, wantPoster); err != nil {
		t.Errorf("the poster: %v", err)
	}
	if _, err := d.PhotoOf(ctx, wantPhoto); err != nil {
		t.Errorf("the photo: %v", err)
	}
	var stale int
	if err := d.r.QueryRowContext(ctx, `SELECT count(*) FROM items WHERE updated_seq <= ? AND gone_since IS NULL`, before).Scan(&stale); err != nil || stale != 0 {
		t.Errorf("%d items were not stamped: %v", stale, err)
	}
	if again, err := d.ImageRekey(ctx); err != nil || again != nil {
		t.Errorf("asked a second time: %v, %v", again, err)
	}
}
