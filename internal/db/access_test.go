// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/model"
)

func TestAccessZeroFailsClosedAndLoadsFromTokens(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()

	var zero Access
	if zero.All() || !zero.None() || zero.Allows(1) || len(zero.Libraries()) != 0 {
		t.Fatalf("zero Access must fail closed: %+v", zero)
	}
	if all := AllAccess(); !all.All() || all.None() || !all.Allows(999) || all.Libraries() != nil {
		t.Fatalf("AllAccess: %+v", all)
	}
	picked := OnlyLibraries([]int64{5, 2, 5})
	if picked.All() || picked.None() || !picked.Allows(2) || !picked.Allows(5) || picked.Allows(3) {
		t.Fatalf("OnlyLibraries: %+v", picked)
	}
	if got := picked.Libraries(); len(got) != 2 || got[0] != 2 || got[1] != 5 {
		t.Fatalf("Libraries() = %v, want [2 5]", got)
	}

	admin, err := d.CreateUser(ctx, "ada", nil, true, 1)
	if err != nil {
		t.Fatal(err)
	}
	allUser, err := d.CreateUser(ctx, "noor", nil, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	limUser, err := d.CreateUser(ctx, "sami", nil, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	noneUser, err := d.CreateUser(ctx, "tara", nil, false, 1)
	if err != nil {
		t.Fatal(err)
	}

	lib1, err := d.CreateLibrary(ctx, "Visible", "mixed", "default", []string{"/srv/vis"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	lib2, err := d.CreateLibrary(ctx, "Hidden", "mixed", "default", []string{"/srv/hid"}, 1)
	if err != nil {
		t.Fatal(err)
	}

	// Put admin, limUser and noneUser on picked lists directly to verify token loading.
	if err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		for _, q := range []string{
			`UPDATE users SET all_libraries = 0 WHERE id IN (?, ?, ?)`,
		} {
			if _, err := tx.tx.ExecContext(ctx, q, admin.ID, limUser.ID, noneUser.ID); err != nil {
				return err
			}
		}
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO user_libraries (user_id, library_id) VALUES (?, ?), (?, ?)`,
			admin.ID, lib1.ID, limUser.ID, lib1.ID); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	checkToken := func(u model.User, wantAll bool, wantLib1, wantLib2 bool) {
		t.Helper()
		hash := []byte("tok-" + u.Name)
		if err := d.ReplaceToken(ctx, u.ID, model.Device{ID: "d1"}, hash, model.ScopeFull, 10); err != nil {
			t.Fatal(err)
		}
		tu, err := d.UserByToken(ctx, hash)
		if err != nil {
			t.Fatal(err)
		}
		byID, _, err := d.UserByTokenID(ctx, tu.TokenID)
		if err != nil {
			t.Fatal(err)
		}
		for _, got := range []Access{tu.Access, byID.Access} {
			if got.All() != wantAll || got.Allows(lib1.ID) != wantLib1 || got.Allows(lib2.ID) != wantLib2 {
				t.Errorf("%s: got %+v (all=%v lib1=%v lib2=%v), want all=%v lib1=%v lib2=%v",
					u.Name, got, got.All(), got.Allows(lib1.ID), got.Allows(lib2.ID), wantAll, wantLib1, wantLib2)
			}
		}
	}

	// Admin ignores stored list and always sees all libraries.
	checkToken(admin, true, true, true)
	// Non-admin with all_libraries = 1 sees all libraries.
	checkToken(allUser, true, true, true)
	// Limited user sees only lib1.
	checkToken(limUser, false, true, false)
	// Limited user with empty list sees nothing.
	checkToken(noneUser, false, false, false)

	// New library added later is visible to allUser and admin, hidden from limUser and noneUser.
	lib3, err := d.CreateLibrary(ctx, "Later", "movies", "default", []string{"/srv/later"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	tuAll, _ := d.UserByToken(ctx, []byte("tok-"+allUser.Name))
	tuLim, _ := d.UserByToken(ctx, []byte("tok-"+limUser.Name))
	if !tuAll.Access.Allows(lib3.ID) {
		t.Errorf("allUser should see new library %d", lib3.ID)
	}
	if tuLim.Access.Allows(lib3.ID) {
		t.Errorf("limUser must not see new library %d", lib3.ID)
	}
}

func TestCrossLibraryForeignFileIsHidden(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	rootVis := filepath.Join(t.TempDir(), "vis")
	rootHid := filepath.Join(t.TempDir(), "hid")
	libVis, err := d.CreateLibrary(ctx, "Visible", "movies", "default", []string{rootVis}, 1)
	if err != nil {
		t.Fatal(err)
	}
	libHid, err := d.CreateLibrary(ctx, "Hidden", "movies", "default", []string{rootHid}, 1)
	if err != nil {
		t.Fatal(err)
	}
	u, err := d.CreateUser(ctx, "noor", nil, false, 1)
	if err != nil {
		t.Fatal(err)
	}

	// Item 100 is in libVis, but plays two files:
	// - file 1001 in libHid (higher resolution label '2160p' so it would be picked first if unfiltered)
	// - file 1002 in libVis (label '1080p')
	// Item 101 is in libVis, and its ONLY file (1003) sits in libHid (as when a file moved and a build is held).
	if err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		for _, q := range []string{
			`INSERT INTO files (id, root_id, rel_path, size, mtime_ns, first_seen_at, kind, container, duration_ms, probe_version, fingerprint) VALUES
			   (1001, ` + itoa(libHid.Roots[0].ID) + `, 'Amber Atlas/Amber Atlas 2160p.mkv', 500, 1, 1, 'video', 'matroska', 100000, 1, 'fp1001'),
			   (1002, ` + itoa(libVis.Roots[0].ID) + `, 'Amber Atlas/Amber Atlas 1080p.mkv', 400, 1, 1, 'video', 'matroska', 100000, 1, 'fp1002'),
			   (1003, ` + itoa(libHid.Roots[0].ID) + `, 'Copper Tower/Copper Tower.mkv', 300, 1, 1, 'video', 'matroska', 100000, 1, 'fp1003')`,
			`INSERT INTO streams (file_id, idx, kind, codec, profile, bit_depth, width, height) VALUES
			   (1001, 0, 'video', 'av1', 'Main', 10, 3840, 2160),
			   (1002, 0, 'video', 'hevc', 'Main 10', 10, 1920, 1080),
			   (1003, 0, 'video', 'h264', 'High', 8, 1920, 1080)`,
			`INSERT INTO external_tracks (id, file_id, rel_path, kind, codec, lang, size, mtime_ns) VALUES
			   (2001, 1001, 'Amber Atlas/Amber Atlas 2160p.en.srt', 'subtitle', 'subrip', 'eng', 10, 1),
			   (2002, 1002, 'Amber Atlas/Amber Atlas 1080p.en.srt', 'subtitle', 'subrip', 'eng', 10, 1)`,
			`INSERT INTO items (id, library_id, type, root_id, path_key, title, sort_title, added_at, updated_seq) VALUES
			   (100, ` + itoa(libVis.ID) + `, 'movie', ` + itoa(libVis.Roots[0].ID) + `, 'Amber Atlas', 'Amber Atlas', 'amber atlas', 10, 1),
			   (101, ` + itoa(libVis.ID) + `, 'movie', ` + itoa(libVis.Roots[0].ID) + `, 'Copper Tower', 'Copper Tower', 'copper tower', 11, 2)`,
			`INSERT INTO item_files (item_id, file_id, label, part) VALUES
			   (100, 1001, '2160p', 0),
			   (100, 1002, '1080p', 0),
			   (101, 1003, NULL, 0)`,
		} {
			if _, err := tx.tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	visAcc := OnlyLibraries([]int64{libVis.ID})

	// Item 100: card play must point to 1002 (not 1001) and report 1 version.
	c100, err := d.Item(ctx, 100, visAcc)
	if err != nil {
		t.Fatal(err)
	}
	if !c100.Available || c100.Play == nil || c100.Play.FileID != 1002 || c100.Play.Versions != 1 {
		t.Fatalf("limited item 100 card: available=%v play=%+v, want file 1002 versions 1", c100.Available, c100.Play)
	}
	files100, err := d.ItemFiles(ctx, 100, visAcc)
	if err != nil || len(files100) != 1 || files100[0].ID != 1002 {
		t.Fatalf("limited ItemFiles(100) = %+v (%v), want only 1002", files100, err)
	}

	// Item 101: its only file is in libHid, so play is nil, available is false, ItemFiles is empty.
	c101, err := d.Item(ctx, 101, visAcc)
	if err != nil {
		t.Fatal(err)
	}
	if c101.Available || c101.Play != nil {
		t.Fatalf("limited item 101 card: available=%v play=%+v, want unavailable and nil play", c101.Available, c101.Play)
	}
	files101, err := d.ItemFiles(ctx, 101, visAcc)
	if err != nil || len(files101) != 0 {
		t.Fatalf("limited ItemFiles(101) = %+v (%v), want empty", files101, err)
	}

	// Direct file and track lookups must hide files in libHid.
	if _, err := d.RawFileOf(ctx, 1001, visAcc); !errors.Is(err, ErrNotFound) {
		t.Errorf("RawFileOf(1001) = %v, want ErrNotFound", err)
	}
	if _, err := d.FileDetailOf(ctx, 1001, visAcc); !errors.Is(err, ErrNotFound) {
		t.Errorf("FileDetailOf(1001) = %v, want ErrNotFound", err)
	}
	if _, err := d.TrackFileOf(ctx, 1001, 2001, visAcc); !errors.Is(err, ErrNotFound) {
		t.Errorf("TrackFileOf(1001, 2001) = %v, want ErrNotFound", err)
	}
	// Progress on item 100 using hidden file 1001 is refused.
	if _, err := d.SaveProgress(ctx, u.ID, Progress{ItemID: 100, FileID: 1001, PositionMS: 50_000, At: 100}, visAcc); !errors.Is(err, ErrWrongFile) {
		t.Errorf("SaveProgress on foreign hidden file = %v, want ErrWrongFile", err)
	}
	// Unrestricted caller still sees both files and picks 1001 (2160p) first.
	c100All, err := d.Item(ctx, 100, AllAccess())
	if err != nil || c100All.Play == nil || c100All.Play.FileID != 1001 || c100All.Play.Versions != 2 {
		t.Fatalf("all-access item 100 card: play=%+v (%v), want file 1001 versions 2", c100All.Play, err)
	}
}

func TestAccessQueryPlans(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()

	planOf := func(query string, args ...any) string {
		t.Helper()
		rows, err := d.r.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatalf("plan %s: %v", query, err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			out = append(out, detail)
		}
		return strings.Join(out, " | ")
	}

	// AllAccess must produce empty predicate, so query strings and plans are unchanged.
	if got := AllAccess().and("i.library_id"); got != "" {
		t.Fatalf("AllAccess.and = %q, want empty", got)
	}
	if got := AllAccess().where("l.id"); got != "" {
		t.Fatalf("AllAccess.where = %q, want empty", got)
	}

	// Limited list query for one library must use items_list index without a temp sort.
	acc1 := OnlyLibraries([]int64{1})
	q := ListQuery{Types: []string{"movie"}, Played: -1, Sort: "title"}
	from, args := q.from(acc1)
	plan := planOf("SELECT i.id"+from+" ORDER BY i.sort_title, i.id LIMIT 50", args...)
	if !strings.Contains(plan, "items_list") || strings.Contains(plan, "TEMP B-TREE") {
		t.Errorf("single-library list plan should use items_list without temp sort: %s", plan)
	}

	// Multi-library list query must use an index on (library_id, type) rather than a full scan.
	acc2 := OnlyLibraries([]int64{1, 2})
	from2, args2 := q.from(acc2)
	plan2 := planOf("SELECT i.id"+from2+" ORDER BY i.sort_title, i.id LIMIT 50", args2...)
	if !strings.Contains(plan2, "SEARCH i USING INDEX") || strings.Contains(plan2, "SCAN i") {
		t.Errorf("multi-library list plan should search by index: %s", plan2)
	}

	// Recently added with limited access must use items_added index via libs CTE.
	planRecent := planOf(`WITH libs(id) AS (SELECT id FROM libraries WHERE ((?2 = 0 AND new_on_home = 1) OR id = ?2)`+acc2.and("id")+`)
		SELECT id, added_at FROM items WHERE type IN ('movie', 'video') AND added_at > ?1 AND library_id IN (SELECT id FROM libs) AND gone_since IS NULL`,
		int64(0), int64(0))
	if !strings.Contains(planRecent, "items_added") {
		t.Errorf("limited recent plan should use items_added: %s", planRecent)
	}
}

func TestUpgradeFrom16KeepsAllLibrariesAndCarriesOnEpoch(t *testing.T) {
	d, path := openTemp(t)
	ctx := context.Background()

	u, err := d.CreateUser(ctx, "ada", nil, true, 1)
	if err != nil {
		t.Fatal(err)
	}
	u2, err := d.CreateUser(ctx, "noor", nil, false, 2)
	if err != nil {
		t.Fatal(err)
	}
	hash := []byte("noor-token")
	if err := d.ReplaceToken(ctx, u2.ID, model.Device{ID: "tv"}, hash, model.ScopeFull, 3); err != nil {
		t.Fatal(err)
	}
	ep1, err := d.StartEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Roll back migrations 0017 and later without changing seq, then close cleanly so
	// epoch_stopped is recorded as schema 16 left it.
	if err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		for _, q := range []string{
			`DROP INDEX user_state_file`,
			`DROP INDEX items_split_from`, `ALTER TABLE items DROP COLUMN split_from`,
			`ALTER TABLE items DROP COLUMN listed`,
			`DROP TABLE item_names`, `DROP TABLE season_prefs`, `DROP TABLE library_prefs`,
			`DROP TABLE user_libraries`,
			`ALTER TABLE users DROP COLUMN all_libraries`,
			`ALTER TABLE users DROP COLUMN access_gen`,
			`UPDATE meta SET value = '16' WHERE key = 'schema_version'`,
		} {
			if _, err := tx.tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d2, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()

	// Upgrade did not touch seq, so StartEpoch carries on from ep1 and resets nobody.
	ep2, err := d2.StartEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ep2.CarriesOn()[ep1.ID]; !ok {
		t.Fatalf("upgrade broke epoch continuity: carriesOn=%v, want %q", ep2.CarriesOn(), ep1.ID)
	}

	// Everyone has all_libraries = 1 and access_gen = 0.
	for _, id := range []int64{u.ID, u2.ID} {
		var all bool
		var gen int64
		if err := d2.r.QueryRowContext(ctx, `SELECT all_libraries, access_gen FROM users WHERE id = ?`, id).Scan(&all, &gen); err != nil {
			t.Fatal(err)
		}
		if !all || gen != 0 {
			t.Errorf("user %d after upgrade: all_libraries=%v access_gen=%d, want true, 0", id, all, gen)
		}
	}
	tu, err := d2.UserByToken(ctx, hash)
	if err != nil || !tu.Access.All() {
		t.Fatalf("noor token after upgrade: %+v (%v), want AllAccess", tu, err)
	}
	_ = sql.ErrNoRows
}

func itoa(n int64) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = digits[n%10]
		n /= 10
	}
	return string(buf[i:])
}
