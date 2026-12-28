// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"
)

func (ts *testServer) getPick(t *testing.T, token, query string) (*httptest.ResponseRecorder, homePickBody) {
	t.Helper()
	var body homePickBody
	rec := ts.call(t, "GET", Prefix+"/home/pick"+query, token, "", nil, &body)
	return rec, body
}

// TestHomePickAccessAndCrossLibraryFiles checks that a limited person never
// sees a hidden item at any skip, count covers visible items only, and a
// series or film in a visible library whose files lie in a hidden library is
// not picked (D99, D103).
func TestHomePickAccessAndCrossLibraryFiles(t *testing.T) {
	f := newAccessFixture(t)

	// Admin sees all 4 films/series across visible and hidden libraries (not
	// home videos, episodes or collections).
	_, adminPick := f.getPick(t, f.adaToken, "")
	if adminPick.Count != 4 || adminPick.Pick == nil {
		t.Fatalf("admin count=%d pick=%+v, want 4", adminPick.Count, adminPick.Pick)
	}

	// Limited user (noor) sees only visMovie and visSeries (count = 2).
	noorIDs := map[int64]bool{}
	for skip := 0; skip < 6; skip++ {
		rec, got := f.getPick(t, f.noorToken, "?skip="+strconv.Itoa(skip))
		if rec.Code != http.StatusOK {
			t.Fatalf("skip=%d: %d %s", skip, rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, "pick", rec)
		if got.Count != 2 || got.Pick == nil {
			t.Fatalf("skip=%d: count=%d pick=%+v, want 2", skip, got.Count, got.Pick)
		}
		noorIDs[got.Pick.Item.ID] = true
	}
	if !noorIDs[f.visMovie] || !noorIDs[f.visSeries] || len(noorIDs) != 2 {
		t.Fatalf("noor picks %v, want {%d, %d}", noorIDs, f.visMovie, f.visSeries)
	}

	// A hidden item having a backdrop must not exclude visible items without backdrops.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO images (item_id, kind, key, widths, aspect, color, source, rank)
			VALUES (?, 'backdrop', 'aaaa1111aaaa1111aaaa1111aaaa1111', '[1280]', 1.778, '#112233', 'tmdb', 0)`, f.hidMovie)
		return err
	})
	_, gotAfterHidArt := f.getPick(t, f.noorToken, "")
	if gotAfterHidArt.Count != 2 || gotAfterHidArt.Pick == nil {
		t.Fatalf("hidden backdrop affected limited user: count=%d pick=%+v", gotAfterHidArt.Count, gotAfterHidArt.Pick)
	}
	// Admin sees only the 1 item with a backdrop now.
	_, adminArt := f.getPick(t, f.adaToken, "")
	if adminArt.Count != 1 || adminArt.Pick == nil || adminArt.Pick.Item.ID != f.hidMovie {
		t.Fatalf("admin backdrop rule: count=%d pick=%+v, want hidMovie", adminArt.Count, adminArt.Pick)
	}

	// Move visSeries' episodes' files into the hidden library's root (77111):
	// visSeries itself still has library_id = visLib, simulating a build that
	// has not caught up. Noor must not pick visSeries.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE files SET root_id = 77111 WHERE id IN (202, 203)`)
		return err
	})
	for skip := 0; skip < 3; skip++ {
		rec, got := f.getPick(t, f.noorToken, "?skip="+strconv.Itoa(skip))
		if rec.Code != http.StatusOK || got.Count != 1 || got.Pick == nil || got.Pick.Item.ID != f.visMovie {
			t.Fatalf("series with hidden-library files: skip=%d got count=%d pick=%+v, want only visMovie %d", skip, got.Count, got.Pick, f.visMovie)
		}
		f.assertNoLeak(t, "cross-lib series", rec)
	}

	// Move only ep2's file back to visible root 11 while ep1's file stays in
	// hidden root 77111. Noor's resume episode for visSeries is ep2 (since ep1
	// is played), which is playable; mark ep2 played so ResumeOf picks ep1
	// (hidden file) — play_item must fall back to ep2 (the first playable
	// episode whose file noor can reach).
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE files SET root_id = 11 WHERE id = 203`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq)
			VALUES (?, ?, 0, 1, 1, 9999999999999, 999)`, f.noor.ID, f.visEp2); err != nil {
			return err
		}
		return nil
	})
	foundSeries := false
	for skip := 0; skip < 2; skip++ {
		_, got := f.getPick(t, f.noorToken, "?skip="+strconv.Itoa(skip))
		if got.Count != 2 || got.Pick == nil {
			t.Fatalf("expected count=2, got %d", got.Count)
		}
		if got.Pick.Item.ID == f.visSeries {
			foundSeries = true
			if got.Pick.PlayItem != f.visEp2 || got.Pick.PlayPositionMS != 0 {
				t.Fatalf("series fallback play_item=%d pos=%d, want ep2 (%d) pos 0", got.Pick.PlayItem, got.Pick.PlayPositionMS, f.visEp2)
			}
		}
	}
	if !foundSeries {
		t.Fatal("visSeries was not picked after ep2 returned to visible root")
	}

	// A person with no shared libraries gets count=0 and pick=null.
	emptyUser := f.person(t, "empty", false)
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE users SET all_libraries = 0 WHERE id = ?`, emptyUser.ID)
		return err
	})
	emptyToken := f.token(t, emptyUser, "empty-web", "full")
	rec, emptyPick := f.getPick(t, emptyToken, "")
	if rec.Code != http.StatusOK || emptyPick.Count != 0 || emptyPick.Pick != nil {
		t.Fatalf("empty user: %d count=%d pick=%+v", rec.Code, emptyPick.Count, emptyPick.Pick)
	}
}

// TestHomePickTypesWatchStateAndNewOnHome checks that home videos, episodes
// and collections are never picked; played, started and untouched films and
// series all are; playing or marking never changes the day's pick; and
// new_on_home=0 libraries are still eligible.
func TestHomePickTypesWatchStateAndNewOnHome(t *testing.T) {
	f := newAccessFixture(t)

	// Turn new_on_home off on visLib: Home pick must ignore new_on_home (D56).
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE libraries SET new_on_home = 0 WHERE id = ?`, f.visLib)
		return err
	})

	// Add overview, genres, and list entry so we also verify full card fields.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE items SET overview = 'Charting a drifting harbor.' WHERE id = ?`, f.visMovie); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE items SET overview = 'Bearings across calm seas.' WHERE id = ?`, f.visSeries); err != nil {
			return err
		}
		return nil
	})

	// Noor has visMovie started (pos 300000), visSeries partially watched,
	// visVideo (video), visColl (collection), visEp1/visEp2 (episodes).
	_, before0 := f.getPick(t, f.noorToken, "?skip=0")
	_, before1 := f.getPick(t, f.noorToken, "?skip=1")
	if before0.Count != 2 || before0.Pick == nil || before1.Pick == nil {
		t.Fatalf("count=%d before0=%+v before1=%+v", before0.Count, before0.Pick, before1.Pick)
	}
	gotTypes := map[string]bool{before0.Pick.Item.Type: true, before1.Pick.Item.Type: true}
	if !gotTypes["movie"] || !gotTypes["series"] || len(gotTypes) != 2 {
		t.Fatalf("picked types %v, want movie and series only", gotTypes)
	}
	for _, p := range []*homePickEntry{before0.Pick, before1.Pick} {
		if p.Item.Overview == "" {
			t.Errorf("card %d missing overview", p.Item.ID)
		}
		if p.Item.ID == f.visMovie {
			if len(p.Item.Genres) == 0 || p.Item.ListedAt == nil {
				t.Errorf("movie card missing genres (%v) or listed_at (%v)", p.Item.Genres, p.Item.ListedAt)
			}
		}
		if p.Item.ID == f.visSeries && p.Item.Counts == nil {
			t.Errorf("series card missing counts")
		}
	}

	// Mark both visMovie and visSeries played, then unplayed: the day's pick
	// and order must stay identical.
	if rec := f.call(t, "PUT", Prefix+"/items/"+idStr(f.visMovie)+"/played", f.noorToken, "", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("mark movie played: %d", rec.Code)
	}
	if rec := f.call(t, "PUT", Prefix+"/items/"+idStr(f.visSeries)+"/played", f.noorToken, "", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("mark series played: %d", rec.Code)
	}
	_, afterPlayed0 := f.getPick(t, f.noorToken, "?skip=0")
	_, afterPlayed1 := f.getPick(t, f.noorToken, "?skip=1")
	if afterPlayed0.Count != 2 || afterPlayed0.Pick.Item.ID != before0.Pick.Item.ID || afterPlayed1.Pick.Item.ID != before1.Pick.Item.ID {
		t.Fatalf("marking played changed pick order: before (%d,%d), after (%d,%d)",
			before0.Pick.Item.ID, before1.Pick.Item.ID, afterPlayed0.Pick.Item.ID, afterPlayed1.Pick.Item.ID)
	}

	// Mark unplayed: order still identical.
	if rec := f.call(t, "DELETE", Prefix+"/items/"+idStr(f.visMovie)+"/played", f.noorToken, "", nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("mark movie unplayed: %d", rec.Code)
	}
	_, afterUnplayed0 := f.getPick(t, f.noorToken, "?skip=0")
	if afterUnplayed0.Pick.Item.ID != before0.Pick.Item.ID {
		t.Fatalf("marking unplayed changed pick: before %d, after %d", before0.Pick.Item.ID, afterUnplayed0.Pick.Item.ID)
	}
}

// TestHomePickPlayItemAndPosition checks play_item and play_position_ms for an
// untouched, half-watched and finished series, and for a started and finished
// film, and confirms another person's watch state has no effect on them.
func TestHomePickPlayItemAndPosition(t *testing.T) {
	f := newAccessFixture(t)

	pickOf := func(token string, targetID int64) homePickEntry {
		t.Helper()
		_, first := f.getPick(t, token, "?skip=0")
		for skip := 0; skip < first.Count; skip++ {
			_, got := f.getPick(t, token, "?skip="+strconv.Itoa(skip))
			if got.Pick != nil && got.Pick.Item.ID == targetID {
				return *got.Pick
			}
		}
		t.Fatalf("item %d not found among %d picks", targetID, first.Count)
		return homePickEntry{}
	}

	// Clear noor's pre-seeded state so we control each transition explicitly.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM user_state`)
		return err
	})

	// Give ada watch state on visMovie and visSeries so we confirm it never
	// affects noor.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq)
			VALUES (?, ?, 777000, 0, 0, 1000, 100)`, f.ada.ID, f.visMovie); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq)
			VALUES (?, ?, 888000, 0, 0, 1000, 100)`, f.ada.ID, f.visEp2); err != nil {
			return err
		}
		return nil
	})

	// 1. Untouched series -> ep1, pos 0; untouched film -> film, pos 0.
	if p := pickOf(f.noorToken, f.visSeries); p.PlayItem != f.visEp1 || p.PlayPositionMS != 0 {
		t.Errorf("untouched series: play_item=%d pos=%d, want %d 0", p.PlayItem, p.PlayPositionMS, f.visEp1)
	}
	if p := pickOf(f.noorToken, f.visMovie); p.PlayItem != f.visMovie || p.PlayPositionMS != 0 {
		t.Errorf("untouched film: play_item=%d pos=%d, want %d 0", p.PlayItem, p.PlayPositionMS, f.visMovie)
	}

	// 2. Half-watched series: ep1 played -> next unplayed is ep2 with pos 0.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq)
			VALUES (?, ?, 0, 1, 1, 2000, 101)`, f.noor.ID, f.visEp1)
		return err
	})
	if p := pickOf(f.noorToken, f.visSeries); p.PlayItem != f.visEp2 || p.PlayPositionMS != 0 {
		t.Errorf("series with ep1 played: play_item=%d pos=%d, want %d 0", p.PlayItem, p.PlayPositionMS, f.visEp2)
	}

	// 3. Half-watched series: ep2 in progress -> ep2 with its position_ms.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq)
			VALUES (?, ?, 450000, 0, 0, 3000, 102)`, f.noor.ID, f.visEp2)
		return err
	})
	if p := pickOf(f.noorToken, f.visSeries); p.PlayItem != f.visEp2 || p.PlayPositionMS != 450000 {
		t.Errorf("series with ep2 in progress: play_item=%d pos=%d, want %d 450000", p.PlayItem, p.PlayPositionMS, f.visEp2)
	}

	// 4. Finished series: both ep1 and ep2 played -> falls back to first episode (ep1), pos 0.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE user_state SET played = 1, position_ms = 0, play_count = 1 WHERE user_id = ? AND item_id = ?`, f.noor.ID, f.visEp2)
		return err
	})
	if p := pickOf(f.noorToken, f.visSeries); p.PlayItem != f.visEp1 || p.PlayPositionMS != 0 {
		t.Errorf("finished series: play_item=%d pos=%d, want %d 0", p.PlayItem, p.PlayPositionMS, f.visEp1)
	}

	// 5. Started film -> film, its position_ms.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq)
			VALUES (?, ?, 612000, 0, 0, 4000, 103)`, f.noor.ID, f.visMovie)
		return err
	})
	if p := pickOf(f.noorToken, f.visMovie); p.PlayItem != f.visMovie || p.PlayPositionMS != 612000 {
		t.Errorf("started film: play_item=%d pos=%d, want %d 612000", p.PlayItem, p.PlayPositionMS, f.visMovie)
	}

	// 6. Finished film -> film, pos 0.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE user_state SET played = 1, position_ms = 0, play_count = 1 WHERE user_id = ? AND item_id = ?`, f.noor.ID, f.visMovie)
		return err
	})
	if p := pickOf(f.noorToken, f.visMovie); p.PlayItem != f.visMovie || p.PlayPositionMS != 0 {
		t.Errorf("finished film: play_item=%d pos=%d, want %d 0", p.PlayItem, p.PlayPositionMS, f.visMovie)
	}

	// 7. Ada's own picks still reflect ada's in-progress positions, unaffected by noor.
	if p := pickOf(f.adaToken, f.visMovie); p.PlayItem != f.visMovie || p.PlayPositionMS != 777000 {
		t.Errorf("ada started film: play_item=%d pos=%d, want %d 777000", p.PlayItem, p.PlayPositionMS, f.visMovie)
	}
	if p := pickOf(f.adaToken, f.visSeries); p.PlayItem != f.visEp2 || p.PlayPositionMS != 888000 {
		t.Errorf("ada in-progress series: play_item=%d pos=%d, want %d 888000", p.PlayItem, p.PlayPositionMS, f.visEp2)
	}
}

// TestHomePickAvailabilityAndBackdrop checks away roots, missing files, gone
// items, and the backdrop preference rule in both directions.
func TestHomePickAvailabilityAndBackdrop(t *testing.T) {
	f := newAccessFixture(t)

	// Start: no backdrops, both visMovie and visSeries eligible for noor.
	_, got := f.getPick(t, f.noorToken, "")
	if got.Count != 2 {
		t.Fatalf("no backdrops: count=%d, want 2", got.Count)
	}

	// Give visMovie a backdrop -> only visMovie counts now.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO images (item_id, kind, key, widths, aspect, color, source, rank)
			VALUES (?, 'backdrop', 'bbbb2222bbbb2222bbbb2222bbbb2222', '[1280]', 1.778, '#223344', 'tmdb', 0)`, f.visMovie)
		return err
	})
	_, got = f.getPick(t, f.noorToken, "")
	if got.Count != 1 || got.Pick == nil || got.Pick.Item.ID != f.visMovie {
		t.Fatalf("one backdrop: count=%d pick=%+v, want only visMovie", got.Count, got.Pick)
	}

	// Mark visMovie's file missing -> visMovie is ineligible, so visSeries
	// (without a backdrop) becomes the one eligible item.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE files SET missing_since = 1000 WHERE id = ?`, f.visFile)
		return err
	})
	_, got = f.getPick(t, f.noorToken, "")
	if got.Count != 1 || got.Pick == nil || got.Pick.Item.ID != f.visSeries {
		t.Fatalf("backdrop movie missing: count=%d pick=%+v, want visSeries", got.Count, got.Pick)
	}

	// Mark visEp1 missing too -> visSeries still has visEp2, so play_item must be visEp2.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM user_state`); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE files SET missing_since = 1000 WHERE id = 202`)
		return err
	})
	_, got = f.getPick(t, f.noorToken, "")
	if got.Count != 1 || got.Pick == nil || got.Pick.Item.ID != f.visSeries || got.Pick.PlayItem != f.visEp2 {
		t.Fatalf("ep1 missing fallback: count=%d pick=%+v, want visSeries play_item=%d", got.Count, got.Pick, f.visEp2)
	}

	// Mark root 11 away -> nothing eligible for noor -> count=0, pick=null.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE roots SET available = 0 WHERE id = 11`)
		return err
	})
	_, got = f.getPick(t, f.noorToken, "")
	if got.Count != 0 || got.Pick != nil {
		t.Fatalf("root away: count=%d pick=%+v, want 0 and null", got.Count, got.Pick)
	}

	// Restore root 11 and visFile, mark visMovie gone -> only visSeries eligible.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE roots SET available = 1 WHERE id = 11`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE files SET missing_since = NULL WHERE id = ?`, f.visFile); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE items SET gone_since = 1000 WHERE id = ?`, f.visMovie)
		return err
	})
	_, got = f.getPick(t, f.noorToken, "")
	if got.Count != 1 || got.Pick == nil || got.Pick.Item.ID != f.visSeries {
		t.Fatalf("movie gone: count=%d pick=%+v, want visSeries", got.Count, got.Pick)
	}
}

// TestHomePickOrderWrappingParamsAndETag checks determinism per person and day,
// unrelated orders across days and people (not a constant rotation), skip
// wrapping, 400 on bad parameters, and ETag/304 behaviour.
func TestHomePickOrderWrappingParamsAndETag(t *testing.T) {
	ts := newTestServer(t)
	ada := ts.person(t, "ada", true)
	noor := ts.person(t, "noor", false)
	adaToken := ts.token(t, ada, "ada-web", "full")
	noorToken := ts.token(t, noor, "noor-web", "full")

	const nItems = 15
	execSQL(t, ts.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO libraries (id, name, kind, profile, new_on_home, created_at, updated_seq) VALUES (1, 'Films', 'movies', 'default', 1, 1, 1)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO roots (id, library_id, path, available) VALUES (1, 1, '/films', 1)`); err != nil {
			return err
		}
		for i := 1; i <= nItems; i++ {
			id := int64(100 + i)
			title := "Invented Film " + strconv.Itoa(i)
			if _, err := tx.Exec(`INSERT INTO items (id, library_id, root_id, type, title, sort_title, added_at, updated_seq)
				VALUES (?, 1, 1, 'movie', ?, ?, 1, 1)`, id, title, "invented film "+strconv.Itoa(i)); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO files (id, root_id, rel_path, kind, size, mtime_ns, first_seen_at)
				VALUES (?, 1, ?, 'video', 100, 1, 1)`, id, title+".mkv"); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO item_files (item_id, file_id) VALUES (?, ?)`, id, id); err != nil {
				return err
			}
		}
		return nil
	})

	setDay := func(y int, m time.Month, d int) {
		ts.clockMu.Lock()
		ts.clock = time.Date(y, m, d, 10, 0, 0, 0, time.UTC)
		ts.clockMu.Unlock()
	}

	allOrder := func(token string) ([]int64, string) {
		t.Helper()
		out := make([]int64, nItems)
		var day string
		for i := 0; i < nItems; i++ {
			rec, body := ts.getPick(t, token, "?skip="+strconv.Itoa(i))
			if rec.Code != http.StatusOK || body.Count != nItems || body.Pick == nil {
				t.Fatalf("skip=%d: %d count=%d pick=%+v", i, rec.Code, body.Count, body.Pick)
			}
			day = body.Day
			out[i] = body.Pick.Item.ID
		}
		return out, day
	}

	isRotation := func(a, b []int64) bool {
		if len(a) != len(b) {
			return false
		}
		for off := 0; off < len(a); off++ {
			match := true
			for i := range a {
				if a[i] != b[(i+off)%len(b)] {
					match = false
					break
				}
			}
			if match {
				return true
			}
		}
		return false
	}

	setDay(2026, 12, 28)
	adaDay1, day1 := allOrder(adaToken)
	adaDay1Again, _ := allOrder(adaToken)
	noorDay1, _ := allOrder(noorToken)
	if day1 != "2026-12-28" {
		t.Fatalf("day=%q, want 2026-12-28", day1)
	}
	if !slices.Equal(adaDay1, adaDay1Again) {
		t.Fatalf("same person and day changed order: %v vs %v", adaDay1, adaDay1Again)
	}
	// Every eligible item appears once in a full cycle.
	sorted := slices.Clone(adaDay1)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	if len(sorted) != nItems {
		t.Fatalf("order has duplicates or missing items: %v", adaDay1)
	}
	// skip wraps modulo count.
	_, wrap0 := ts.getPick(t, adaToken, "?skip="+strconv.Itoa(nItems))
	_, wrap3 := ts.getPick(t, adaToken, "?skip="+strconv.Itoa(2*nItems+3))
	if wrap0.Pick.Item.ID != adaDay1[0] || wrap3.Pick.Item.ID != adaDay1[3] {
		t.Fatalf("skip wrapping failed: skip=%d got %d (want %d), skip=%d got %d (want %d)",
			nItems, wrap0.Pick.Item.ID, adaDay1[0], 2*nItems+3, wrap3.Pick.Item.ID, adaDay1[3])
	}
	// Another person gets an unrelated order (not a rotation).
	if isRotation(adaDay1, noorDay1) {
		t.Fatalf("another person got a rotation of the same order:\nada:  %v\nnoor: %v", adaDay1, noorDay1)
	}
	// Another day gets an unrelated order (not a rotation).
	setDay(2026, 12, 29)
	adaDay2, day2 := allOrder(adaToken)
	if day2 != "2026-12-29" {
		t.Fatalf("day=%q, want 2026-12-29", day2)
	}
	if isRotation(adaDay1, adaDay2) {
		t.Fatalf("another day got a rotation of the same order:\nday1: %v\nday2: %v", adaDay1, adaDay2)
	}

	// Bad parameters -> 400.
	for _, bad := range []string{"?skip=-1", "?skip=abc", "?skip=", "?skip=1.5", "?skip=+1", "?skip=0&skip=1", "?limit=5", "?library=1", "?foo=bar"} {
		rec := ts.call(t, "GET", Prefix+"/home/pick"+bad, adaToken, "", nil, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", bad, rec.Code)
		}
	}

	// ETag: 304 on match, changes with skip and day.
	setDay(2026, 12, 28)
	req := httptest.NewRequest("GET", Prefix+"/home/pick?skip=0", nil)
	req.Header.Set("Authorization", "Bearer "+adaToken)
	rec := httptest.NewRecorder()
	ts.Handler().ServeHTTP(rec, req)
	tag0 := rec.Header().Get("ETag")
	if rec.Code != http.StatusOK || tag0 == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("first pick: %d etag=%q cc=%q", rec.Code, tag0, rec.Header().Get("Cache-Control"))
	}
	// Same day and skip -> 304.
	req304 := httptest.NewRequest("GET", Prefix+"/home/pick", nil)
	req304.Header.Set("Authorization", "Bearer "+adaToken)
	req304.Header.Set("If-None-Match", tag0)
	rec304 := httptest.NewRecorder()
	ts.Handler().ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("matching ETag: got %d, want 304", rec304.Code)
	}
	// Different skip -> 200 and different ETag.
	reqSkip1 := httptest.NewRequest("GET", Prefix+"/home/pick?skip=1", nil)
	reqSkip1.Header.Set("Authorization", "Bearer "+adaToken)
	reqSkip1.Header.Set("If-None-Match", tag0)
	recSkip1 := httptest.NewRecorder()
	ts.Handler().ServeHTTP(recSkip1, reqSkip1)
	tag1 := recSkip1.Header().Get("ETag")
	if recSkip1.Code != http.StatusOK || tag1 == "" || tag1 == tag0 {
		t.Fatalf("different skip: %d tag1=%q tag0=%q", recSkip1.Code, tag1, tag0)
	}
	// Different day -> 200 and different ETag.
	setDay(2026, 12, 29)
	reqDay2 := httptest.NewRequest("GET", Prefix+"/home/pick?skip=0", nil)
	reqDay2.Header.Set("Authorization", "Bearer "+adaToken)
	reqDay2.Header.Set("If-None-Match", tag0)
	recDay2 := httptest.NewRecorder()
	ts.Handler().ServeHTTP(recDay2, reqDay2)
	tagDay2 := recDay2.Header().Get("ETag")
	if recDay2.Code != http.StatusOK || tagDay2 == "" || tagDay2 == tag0 {
		t.Fatalf("different day: %d tagDay2=%q tag0=%q", recDay2.Code, tagDay2, tag0)
	}
}
