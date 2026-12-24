// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/scan"
)

// TestRekey: an image kept from before keys had a secret is given its new
// key once, its files with it, so that nothing is made again (D83). The
// files stay under the old key too for a week, so that a copy of the
// database from before, put back, still has its pictures.
func TestRekey(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	e.clip("Paper Comets (2019)/Paper Comets (2019).mkv", 320, 180, "1")
	e.image("Paper Comets (2019)/poster.jpg", 600, 900)
	e.scan()
	now := e.images()["Paper Comets/poster"]
	fp, err := scan.Fingerprint(e.root + "/Paper Comets (2019)/poster.jpg")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("local:" + fp))
	plain := hex.EncodeToString(sum[:16])
	if now.Key == plain || now.Key == "" {
		t.Fatalf("the key %q can be made without the secret", now.Key)
	}

	// As an earlier server left it: the plain key, in the row and in the
	// files' names, and the migration's request.
	for _, w := range now.W {
		os.MkdirAll(e.art.dir+"/"+plain[:2], 0o755)
		if err := os.Rename(e.art.Path(now.Key, "poster", w), e.art.Path(plain, "poster", w)); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := sql.Open("sqlite3", e.path+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, q := range []string{`UPDATE images SET key = '` + plain + `'`, `INSERT INTO meta (key, value) VALUES ('image_rekey', '1')`} {
		if _, err := raw.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	for range 2 {
		if err := e.art.Rekey(ctx); err != nil {
			t.Fatal(err)
		}
		got := e.images()["Paper Comets/poster"]
		if got.Key != now.Key || !slices.Equal(got.W, now.W) {
			t.Fatalf("after: %+v, want %+v", got, now)
		}
		for _, w := range now.W {
			if _, err := os.Stat(e.art.Path(now.Key, "poster", w)); err != nil {
				t.Errorf("the file of width %d: %v", w, err)
			}
			if _, err := os.Stat(e.art.Path(plain, "poster", w)); err != nil {
				t.Errorf("the file of width %d is gone from under the old key: %v", w, err)
			}
		}
	}

	// The sweep leaves them for a week, and deletes them after it.
	start := time.Now()
	for _, day := range []int{1, 6, 8} {
		e.art.now = func() time.Time { return start.AddDate(0, 0, day) }
		if _, err := e.art.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		for _, w := range now.W {
			_, err := os.Stat(e.art.Path(plain, "poster", w))
			if kept := day < 7; (err == nil) != kept {
				t.Errorf("day %d: the file of width %d under the old key: %v", day, w, err)
			}
			if _, err := os.Stat(e.art.Path(now.Key, "poster", w)); err != nil {
				t.Errorf("day %d: the file of width %d: %v", day, w, err)
			}
		}
	}
}
