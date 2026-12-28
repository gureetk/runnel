// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
)

type changesPageBody struct {
	InstanceID string               `json:"instance_id"`
	Epoch      string               `json:"epoch"`
	Since      int64                `json:"since"`
	Upto       int64                `json:"upto"`
	Latest     int64                `json:"latest"`
	Reset      bool                 `json:"reset"`
	Total      *struct{ Items int } `json:"total"`
	Items      []cardBody           `json:"items"`
	State      []changedStateBody   `json:"state"`
	Prefs      []changedPrefsBody   `json:"prefs"`
	List       []changedListBody    `json:"list"`
	Deleted    []int64              `json:"deleted"`
	Libraries  []changedLibraryBody `json:"libraries"`
	LibraryIDs []int64              `json:"library_ids"`
}

func (f *accessFixture) changes(t *testing.T, token string, since int64, epoch string, limit int) changesPageBody {
	t.Helper()
	u := Prefix + "/changes?since=" + strconv.FormatInt(since, 10)
	if epoch != "" {
		u += "&epoch=" + epoch
	}
	if limit > 0 {
		u += "&limit=" + strconv.Itoa(limit)
	}
	var out changesPageBody
	rec := f.call(t, "GET", u, token, "", nil, &out)
	if rec.Code != 200 {
		t.Fatalf("GET %s: %d %s", u, rec.Code, rec.Body.String())
	}
	return out
}

// TestChangesFilteredAndHiddenDontCountTowardLimit verifies that GET /changes
// filters items, state, prefs, list, libraries, library_ids and total, that
// hidden rows do not count toward limit, and that deleted stays unfiltered.
func TestChangesFilteredAndHiddenDontCountTowardLimit(t *testing.T) {
	f := newAccessFixture(t)

	// Add a tombstone for a hidden item id and confirm deleted stays unfiltered (bare id).
	var hiddenTombstoneID int64 = 77999
	execSQL(t, f.path, func(tx *sql.Tx) error {
		seq, err := nextSeqSQL(tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO tombstones (seq, item_id, at) VALUES (?, ?, ?)`, seq, hiddenTombstoneID, f.now().UnixMilli())
		return err
	})

	// Sync as noor from 0 with a tiny limit=2 to ensure hidden items (which sit
	// at their own sequence values) do not consume page budget and never appear.
	var gotItems []int64
	var gotStates []int64
	var gotPrefs []int64
	var gotList []int64
	var gotDeleted []int64
	var gotLibs []int64

	var since int64
	epoch := ""
	pages := 0
	var firstTotal int
	for {
		pages++
		if pages > 50 {
			t.Fatal("too many pages syncing from 0")
		}
		p := f.changes(t, f.noorToken, since, epoch, 2)
		if p.Reset {
			t.Fatalf("page %d (since=%d epoch=%q) unexpectedly reset", pages, since, epoch)
		}
		if pages == 1 {
			if p.Total == nil {
				t.Fatal("first page missing total")
			}
			firstTotal = p.Total.Items
		}
		if p.Epoch != testEpoch {
			t.Errorf("page %d epoch = %q, want plain %q while access_gen == 0", pages, p.Epoch, testEpoch)
		}
		if !slices.Equal(p.LibraryIDs, []int64{f.visLib, f.visVideosLib}) {
			t.Errorf("page %d library_ids = %v, want [%d %d]", pages, p.LibraryIDs, f.visLib, f.visVideosLib)
		}
		for _, it := range p.Items {
			if it.LibraryID == f.hidLib || it.LibraryID == f.hidVideosLib {
				t.Errorf("leaked hidden item %d (%s) from lib %d", it.ID, it.Title, it.LibraryID)
			}
			gotItems = append(gotItems, it.ID)
		}
		for _, s := range p.State {
			if s.ItemID >= 77000 {
				t.Errorf("leaked hidden state for item %d", s.ItemID)
			}
			gotStates = append(gotStates, s.ItemID)
		}
		for _, pr := range p.Prefs {
			if pr.SeriesID >= 77000 {
				t.Errorf("leaked hidden prefs for series %d", pr.SeriesID)
			}
			gotPrefs = append(gotPrefs, pr.SeriesID)
		}
		for _, l := range p.List {
			if l.ItemID >= 77000 {
				t.Errorf("leaked hidden list entry for item %d", l.ItemID)
			}
			gotList = append(gotList, l.ItemID)
		}
		for _, lib := range p.Libraries {
			if lib.ID == f.hidLib || lib.ID == f.hidVideosLib {
				t.Errorf("leaked hidden library %d", lib.ID)
			}
			gotLibs = append(gotLibs, lib.ID)
		}
		gotDeleted = append(gotDeleted, p.Deleted...)

		epoch = p.Epoch
		since = p.Upto
		if p.Upto == p.Latest {
			break
		}
	}

	// Deduplicate items (ancestors may be sent early and again at their own seq).
	slices.Sort(gotItems)
	gotItems = slices.Compact(gotItems)
	if firstTotal != 7 || len(gotItems) != 7 {
		t.Errorf("total=%d unique items=%d (%v), want 7", firstTotal, len(gotItems), gotItems)
	}
	if !slices.Contains(gotStates, f.visMovie) || !slices.Contains(gotStates, f.visEp1) {
		t.Errorf("missing visible states: %v", gotStates)
	}
	if !slices.Equal(gotPrefs, []int64{f.visSeries}) {
		t.Errorf("prefs = %v, want [%d]", gotPrefs, f.visSeries)
	}
	if !slices.Equal(gotList, []int64{f.visMovie}) {
		t.Errorf("list = %v, want [%d]", gotList, f.visMovie)
	}
	if !slices.Contains(gotDeleted, hiddenTombstoneID) {
		t.Errorf("deleted = %v, want bare tombstone id %d", gotDeleted, hiddenTombstoneID)
	}
	slices.Sort(gotLibs)
	if !slices.Equal(gotLibs, []int64{f.visLib, f.visVideosLib}) {
		t.Errorf("libraries = %v, want [%d %d]", gotLibs, f.visLib, f.visVideosLib)
	}

	// Verify hidden items do not count toward limit: add 10 hidden items at
	// distinct sequence values, then 1 visible item; a single page with limit=2
	// from the current seq must cover ALL of them in one request.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		for i := 1; i <= 10; i++ {
			seq, err := nextSeqSQL(tx)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(
				`INSERT INTO items (id, library_id, type, title, sort_title, year, added_at, updated_seq)
				 VALUES (?, ?, 'movie', ?, ?, 2020, 1, ?)`,
				77800+int64(i), f.hidLib, "Hidden Extra "+strconv.Itoa(i), "hidden extra "+strconv.Itoa(i), seq); err != nil {
				return err
			}
		}
		seq, err := nextSeqSQL(tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(
			`INSERT INTO items (id, library_id, type, title, sort_title, year, added_at, updated_seq)
			 VALUES (650, ?, 'movie', 'Visible Tail', 'visible tail', 2020, 1, ?)`,
			f.visLib, seq)
		return err
	})

	tail := f.changes(t, f.noorToken, since, epoch, 2)
	if tail.Reset || tail.Upto != tail.Latest || len(tail.Items) != 1 || tail.Items[0].ID != 650 {
		t.Fatalf("tail page with 10 hidden + 1 visible at limit=2: reset=%v upto=%d latest=%d items=%+v",
			tail.Reset, tail.Upto, tail.Latest, tail.Items)
	}
}

// TestChangesLosingGainingRestartAndSmallPages exercises:
//   - plain epoch when access_gen == 0 (upgrade resets nobody)
//   - losing a library -> reset + library_ids drops it
//   - gaining a library -> reset + new .gen epoch
//   - fresh multi-page sync in small pages after a reset (does not reset forever)
//   - clean server restart preserving .gen suffix via CarriesOn
func TestChangesLosingGainingRestartAndSmallPages(t *testing.T) {
	f := newAccessFixture(t)
	e1 := f.start(t)

	// Initial full sync for noor (access_gen == 0): plain epoch, no suffix.
	p := f.changes(t, f.noorToken, 0, "", 500)
	if p.Reset || p.Epoch != e1.ID || strings.Contains(p.Epoch, ".") {
		t.Fatalf("initial sync: reset=%v epoch=%q want %q", p.Reset, p.Epoch, e1.ID)
	}
	if !slices.Equal(p.LibraryIDs, []int64{f.visLib, f.visVideosLib}) {
		t.Fatalf("initial library_ids = %v", p.LibraryIDs)
	}
	lastSeq, lastEpoch := p.Upto, p.Epoch

	// Catch-up with plain epoch carries on with no reset.
	p = f.changes(t, f.noorToken, lastSeq, lastEpoch, 500)
	if p.Reset || p.Epoch != e1.ID {
		t.Fatalf("steady sync: reset=%v epoch=%q", p.Reset, p.Epoch)
	}

	// 1. Losing a library: drop visVideosLib and raise access_gen -> 1.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM user_libraries WHERE user_id = ? AND library_id = ?`, f.noor.ID, f.visVideosLib); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE users SET access_gen = access_gen + 1 WHERE id = ?`, f.noor.ID); err != nil {
			return err
		}
		_, err := nextSeqSQL(tx)
		return err
	})

	p = f.changes(t, f.noorToken, lastSeq, lastEpoch, 500)
	if !p.Reset || p.Epoch != e1.ID+".1" {
		t.Fatalf("after losing library: reset=%v epoch=%q want true, %q", p.Reset, p.Epoch, e1.ID+".1")
	}
	if !slices.Equal(p.LibraryIDs, []int64{f.visLib}) {
		t.Fatalf("after losing library library_ids = %v, want [%d]", p.LibraryIDs, f.visLib)
	}

	// Re-sync from 0 after losing the library.
	p = f.changes(t, f.noorToken, 0, "", 500)
	if p.Reset || p.Epoch != e1.ID+".1" || p.Total == nil || p.Total.Items != 6 {
		t.Fatalf("resync after loss: reset=%v epoch=%q total=%+v", p.Reset, p.Epoch, p.Total)
	}
	lastSeq, lastEpoch = p.Upto, p.Epoch

	// 2. Gaining a library: grant hidLib and raise access_gen -> 2.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO user_libraries (user_id, library_id) VALUES (?, ?)`, f.noor.ID, f.hidLib); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE users SET access_gen = access_gen + 1 WHERE id = ?`, f.noor.ID); err != nil {
			return err
		}
		_, err := nextSeqSQL(tx)
		return err
	})

	// Old epoch (.1) triggers reset and announces .2.
	p = f.changes(t, f.noorToken, lastSeq, lastEpoch, 500)
	if !p.Reset || p.Epoch != e1.ID+".2" {
		t.Fatalf("after gaining library: reset=%v epoch=%q want true, %q", p.Reset, p.Epoch, e1.ID+".2")
	}
	if !slices.Equal(p.LibraryIDs, []int64{f.visLib, f.hidLib}) {
		t.Fatalf("after gaining library library_ids = %v", p.LibraryIDs)
	}

	// 3. Fresh download in several small pages (limit=2) after reset:
	// must walk through old sequence numbers without resetting!
	var synced []int64
	since := int64(0)
	curEpoch := ""
	pages := 0
	for {
		pages++
		if pages > 50 {
			t.Fatal("fresh download looped forever")
		}
		pg := f.changes(t, f.noorToken, since, curEpoch, 2)
		if pg.Reset {
			t.Fatalf("fresh download page %d (since=%d epoch=%q) unexpectedly reset", pages, since, curEpoch)
		}
		if pg.Epoch != e1.ID+".2" {
			t.Fatalf("fresh download page %d epoch=%q want %q", pages, pg.Epoch, e1.ID+".2")
		}
		for _, it := range pg.Items {
			synced = append(synced, it.ID)
		}
		curEpoch = pg.Epoch
		since = pg.Upto
		if pg.Upto == pg.Latest {
			break
		}
	}
	if pages < 3 {
		t.Errorf("expected several small pages, got only %d", pages)
	}
	slices.Sort(synced)
	synced = slices.Compact(synced)
	if len(synced) != 12 || !slices.Contains(synced, f.hidMovie) || !slices.Contains(synced, f.visMovie) {
		t.Fatalf("fresh download after gaining hidLib: got %d items (%v), want 12 including %d and %d",
			len(synced), synced, f.visMovie, f.hidMovie)
	}

	// 4. Clean restart between syncs: CarriesOn must still work with the ".2" suffix!
	e2 := f.restart(t, nil)
	if e2.Why != db.EpochCarriesOn || e2.ID == e1.ID {
		t.Fatalf("restart did not carry on: %+v", e2)
	}
	// Sending old epoch with matching .2 suffix carries on and upgrades to new epoch .2!
	afterRestart := f.changes(t, f.noorToken, since, e1.ID+".2", 500)
	if afterRestart.Reset || afterRestart.Epoch != e2.ID+".2" {
		t.Fatalf("after clean restart with .2: reset=%v epoch=%q want false, %q", afterRestart.Reset, afterRestart.Epoch, e2.ID+".2")
	}
	// Sending old epoch with wrong suffix (.1 or bare) resets!
	for _, bad := range []string{e1.ID, e1.ID + ".1", e2.ID, e2.ID + ".0", e2.ID + ".2.extra"} {
		r := f.changes(t, f.noorToken, since, bad, 500)
		if !r.Reset || r.Epoch != e2.ID+".2" {
			t.Errorf("bad epoch %q: reset=%v epoch=%q want true, %q", bad, r.Reset, r.Epoch, e2.ID+".2")
		}
	}
}

// TestChangesItemMovesBetweenLibraries verifies that when a build moves a film
// or series from library A to library B, access_gen rises ONLY for limited
// users who can see A and cannot see B, resetting their feed so they do not
// keep a stale card, while other users carry on unbroken.
func TestChangesItemMovesBetweenLibraries(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	e1 := ts.start(t)

	rootA := filepath.Join(t.TempDir(), "libA")
	rootB := filepath.Join(t.TempDir(), "libB")
	libA, err := ts.db.CreateLibrary(ctx, "Shelf A", "movies", "default", []string{rootA}, 1)
	if err != nil {
		t.Fatal(err)
	}
	libB, err := ts.db.CreateLibrary(ctx, "Shelf B", "movies", "default", []string{rootB}, 1)
	if err != nil {
		t.Fatal(err)
	}

	// Create an admin first (the first user is always an admin), then 4 non-admin
	// users: seesA ([A]), seesB ([B]), seesBoth ([A,B]), allUser (all_libraries=1).
	_ = ts.person(t, "admin", true)
	uA := ts.person(t, "userA", false)
	uB := ts.person(t, "userB", false)
	uBoth := ts.person(t, "userBoth", false)
	uAll := ts.person(t, "userAll", false)

	execSQL(t, ts.path, func(tx *sql.Tx) error {
		for _, pair := range []struct {
			uid  int64
			libs []int64
		}{
			{uA.ID, []int64{libA.ID}},
			{uB.ID, []int64{libB.ID}},
			{uBoth.ID, []int64{libA.ID, libB.ID}},
		} {
			if _, err := tx.Exec(`UPDATE users SET all_libraries = 0 WHERE id = ?`, pair.uid); err != nil {
				return err
			}
			for _, lid := range pair.libs {
				if _, err := tx.Exec(`INSERT INTO user_libraries (user_id, library_id) VALUES (?, ?)`, pair.uid, lid); err != nil {
					return err
				}
			}
		}
		// Insert a file in rootA and build it into libA.
		_, err := tx.Exec(
			`INSERT INTO files (id, root_id, rel_path, kind, size, mtime_ns, fingerprint, first_seen_at)
			 VALUES (501, ?, 'Driftwood (2020)/Driftwood (2020).mkv', 'video', 100, 1, 'fp-501', 1000)`,
			libA.Roots[0].ID)
		return err
	})

	filmA := []db.DesiredFilm{{
		RootID: libA.Roots[0].ID, Key: "Driftwood (2020)", Title: "Driftwood", Year: 2020,
		Files: []db.DesiredFile{{ID: 501}},
	}}
	if _, err := ts.db.BuildItems(ctx, libA.ID, filmA, nil, strings.ToLower, 1000); err != nil {
		t.Fatal(err)
	}

	tokA := ts.token(t, uA, "devA", model.ScopeFull)
	tokB := ts.token(t, uB, "devB", model.ScopeFull)
	tokBoth := ts.token(t, uBoth, "devBoth", model.ScopeFull)
	tokAll := ts.token(t, uAll, "devAll", model.ScopeFull)

	f := &accessFixture{testServer: ts}
	// Everyone does initial sync at access_gen == 0.
	pA := f.changes(t, tokA, 0, "", 500)
	pB := f.changes(t, tokB, 0, "", 500)
	pBoth := f.changes(t, tokBoth, 0, "", 500)
	pAll := f.changes(t, tokAll, 0, "", 500)
	if len(pA.Items) != 1 || pA.Items[0].Title != "Driftwood" || len(pB.Items) != 0 {
		t.Fatalf("before move: A=%+v B=%+v", pA.Items, pB.Items)
	}
	origItemID := pA.Items[0].ID

	// Move file 501 from rootA to rootB, then build libB (which pulls the item across libraries, keeping its ID!).
	execSQL(t, ts.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE files SET root_id = ? WHERE id = 501`, libB.Roots[0].ID)
		return err
	})
	filmB := []db.DesiredFilm{{
		RootID: libB.Roots[0].ID, Key: "Driftwood (2020)", Title: "Driftwood", Year: 2020,
		Files: []db.DesiredFile{{ID: 501}},
	}}
	if _, err := ts.db.BuildItems(ctx, libB.ID, filmB, nil, strings.ToLower, 2000); err != nil {
		t.Fatal(err)
	}

	// userA (saw A, does not see B) MUST get reset: true with epoch.1!
	nextA := f.changes(t, tokA, pA.Upto, pA.Epoch, 500)
	if !nextA.Reset || nextA.Epoch != e1.ID+".1" {
		t.Fatalf("userA after item left libA -> libB: reset=%v epoch=%q want true, %q", nextA.Reset, nextA.Epoch, e1.ID+".1")
	}
	resyncA := f.changes(t, tokA, 0, "", 500)
	if resyncA.Reset || len(resyncA.Items) != 0 || resyncA.Total.Items != 0 {
		t.Fatalf("userA resync after move: reset=%v items=%+v total=%+v", resyncA.Reset, resyncA.Items, resyncA.Total)
	}

	// userB (sees B, did not see A) MUST NOT reset and receives the moved item with its preserved ID!
	nextB := f.changes(t, tokB, pB.Upto, pB.Epoch, 500)
	if nextB.Reset || nextB.Epoch != e1.ID || len(nextB.Items) != 1 || nextB.Items[0].ID != origItemID || nextB.Items[0].LibraryID != libB.ID {
		t.Fatalf("userB after move: reset=%v epoch=%q items=%+v", nextB.Reset, nextB.Epoch, nextB.Items)
	}

	// userBoth (sees both) MUST NOT reset and receives the item with updated library_id = libB!
	nextBoth := f.changes(t, tokBoth, pBoth.Upto, pBoth.Epoch, 500)
	if nextBoth.Reset || nextBoth.Epoch != e1.ID || len(nextBoth.Items) != 1 || nextBoth.Items[0].ID != origItemID || nextBoth.Items[0].LibraryID != libB.ID {
		t.Fatalf("userBoth after move: reset=%v epoch=%q items=%+v", nextBoth.Reset, nextBoth.Epoch, nextBoth.Items)
	}

	// userAll (all libraries) MUST NOT reset!
	nextAll := f.changes(t, tokAll, pAll.Upto, pAll.Epoch, 500)
	if nextAll.Reset || nextAll.Epoch != e1.ID || len(nextAll.Items) != 1 || nextAll.Items[0].LibraryID != libB.ID {
		t.Fatalf("userAll after move: reset=%v epoch=%q items=%+v", nextAll.Reset, nextAll.Epoch, nextAll.Items)
	}
}
