// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/scan"
)

func execSQL(t *testing.T, dbPath string, fn func(tx *sql.Tx) error) {
	t.Helper()
	raw, err := sql.Open("sqlite3", dbPath+"?_busy_timeout=5000&_foreign_keys=on")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	tx, err := raw.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func nextSeqSQL(tx *sql.Tx) (int64, error) {
	var seq int64
	err := tx.QueryRow(`UPDATE meta SET value = CAST(value AS INTEGER) + 1 WHERE key = 'seq' RETURNING CAST(value AS INTEGER)`).Scan(&seq)
	return seq, err
}

// accessFixture holds a server with one visible and one hidden mixed library,
// plus one visible and one hidden home-videos library, populated with
// invented titles and distinctive IDs for every hidden row so that any leak
// in any response body is caught immediately.
type accessFixture struct {
	*testServer
	ada       model.User
	noor      model.User
	adaToken  string
	noorToken string
	noorMedia string

	visLib       int64
	hidLib       int64
	visVideosLib int64
	hidVideosLib int64

	visMovie      int64
	visColl       int64
	visSeries     int64
	visSeason     int64
	visEp1        int64
	visEp2        int64
	visVideo      int64
	visFile       int64
	visExtTrack   int64
	sharedPerson  int64
	visOnlyPerson int64

	hidMovie      int64
	hidColl       int64
	hidSeries     int64
	hidSeason     int64
	hidEp1        int64
	hidEp2        int64
	hidVideo      int64
	hidFile       int64
	hidEp1File    int64
	hidEp2File    int64
	hidVideoFile  int64
	hidExtTrack   int64
	hidOnlyPerson int64

	visFP string
	hidFP string

	hidTokens []string // strings that must never appear in a response to noor
}

func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	ts := newTestServer(t)

	f := &accessFixture{
		testServer:    ts,
		visLib:        1,
		visVideosLib:  2,
		hidLib:        77101,
		hidVideosLib:  77102,
		visColl:       101,
		visMovie:      102,
		visSeries:     103,
		visSeason:     104,
		visEp1:        105,
		visEp2:        106,
		visVideo:      107,
		visFile:       201,
		visExtTrack:   301,
		sharedPerson:  401,
		visOnlyPerson: 402,

		hidColl:       77201,
		hidMovie:      77202,
		hidSeries:     77203,
		hidSeason:     77204,
		hidEp1:        77205,
		hidEp2:        77206,
		hidVideo:      77207,
		hidFile:       77301,
		hidEp1File:    77302,
		hidEp2File:    77303,
		hidVideoFile:  77304,
		hidExtTrack:   77401,
		hidOnlyPerson: 77501,
	}

	dir := t.TempDir()
	visRootPath := filepath.Join(dir, "vis")
	visVidPath := filepath.Join(dir, "visvid")
	hidRootPath := filepath.Join(dir, "hid")
	hidVidPath := filepath.Join(dir, "hidvid")
	for _, p := range []string{visRootPath, visVidPath, hidRootPath, hidVidPath} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	writeFile := func(root, rel string, content []byte) (int64, string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
		fp, err := scan.Fingerprint(p)
		if err != nil {
			t.Fatal(err)
		}
		return int64(len(content)), fp
	}

	visBody := []byte("visible media payload bytes for amber atlas")
	hidBody := []byte("hidden secret media payload bytes for iron harbor")
	srtVis := []byte("1\n00:00:01,000 --> 00:00:02,000\nVisible line\n")
	srtHid := []byte("1\n00:00:01,000 --> 00:00:02,000\nIron Harbor secret subtitle\n")

	visSize, visFP := writeFile(visRootPath, "Amber Atlas (2020).mkv", visBody)
	f.visFP = visFP
	_, _ = writeFile(visRootPath, "Amber Atlas (2020).en.srt", srtVis)
	visEp1Size, visEp1FP := writeFile(visRootPath, "Velvet Compass S01E01.mkv", visBody)
	visEp2Size, visEp2FP := writeFile(visRootPath, "Velvet Compass S01E02.mkv", visBody)
	visVidSize, visVidFP := writeFile(visVidPath, "Trips/Sunny Walk.mp4", visBody)

	hidSize, hidFP := writeFile(hidRootPath, "Iron Harbor (2021).mkv", hidBody)
	f.hidFP = hidFP
	_, _ = writeFile(hidRootPath, "Iron Harbor (2021).en.srt", srtHid)
	hidEp1Size, hidEp1FP := writeFile(hidRootPath, "Cobalt Dusk S01E01.mkv", hidBody)
	hidEp2Size, hidEp2FP := writeFile(hidRootPath, "Cobalt Dusk S01E02.mkv", hidBody)
	hidVidSize, hidVidFP := writeFile(hidVidPath, "Vault/Secret Reel.mp4", hidBody)

	nowMS := ts.now().UnixMilli()
	f.ada = ts.person(t, "ada", true)
	f.noor = ts.person(t, "noor", false)

	execSQL(t, ts.path, func(tx *sql.Tx) error {
		seq, err := nextSeqSQL(tx)
		if err != nil {
			return err
		}
		// Libraries and roots.
		for _, lib := range []struct {
			id, rootID       int64
			name, kind, path string
		}{
			{f.visLib, 11, "Public Shelf", "mixed", visRootPath},
			{f.visVideosLib, 12, "Public Reels", "videos", visVidPath},
			{f.hidLib, 77111, "Hidden Vault", "mixed", hidRootPath},
			{f.hidVideosLib, 77112, "Hidden Reels", "videos", hidVidPath},
		} {
			if _, err := tx.Exec(
				`INSERT INTO libraries (id, name, kind, profile, new_on_home, created_at, updated_seq) VALUES (?, ?, ?, 'default', 1, ?, ?)`,
				lib.id, lib.name, lib.kind, nowMS, seq); err != nil {
				return err
			}
			if _, err := tx.Exec(
				`INSERT INTO roots (id, library_id, path, available) VALUES (?, ?, ?, 1)`,
				lib.rootID, lib.id, lib.path); err != nil {
				return err
			}
		}

		// Limit noor to the visible libraries only.
		if _, err := tx.Exec(`UPDATE users SET all_libraries = 0 WHERE id = ?`, f.noor.ID); err != nil {
			return err
		}
		for _, libID := range []int64{f.visLib, f.visVideosLib} {
			if _, err := tx.Exec(`INSERT INTO user_libraries (user_id, library_id) VALUES (?, ?)`, f.noor.ID, libID); err != nil {
				return err
			}
		}

		// Visible items.
		insertItem := func(id, libID int64, typ, title, sortTitle string, year int, parentID, seriesID, collID *int64, season, ep *int, runtimeMS int64, addedAt int64) error {
			seq, err := nextSeqSQL(tx)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(
				`INSERT INTO items (id, library_id, type, title, sort_title, year, parent_id, series_id, collection_id, season_number, episode_number, runtime_ms, added_at, updated_seq)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, libID, typ, title, sortTitle, year, parentID, seriesID, collID, season, ep, runtimeMS, addedAt, seq); err != nil {
				return err
			}
			_, err = tx.Exec(`INSERT INTO items_fts (rowid, title, original_title, aliases) VALUES (?, ?, '', '')`, id, title)
			return err
		}
		iptr := func(v int) *int { return &v }
		p64 := func(v int64) *int64 { return &v }

		if err := insertItem(f.visColl, f.visLib, "collection", "Solar Drift Collection", "solar drift collection", 2020, nil, nil, nil, nil, nil, 0, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.visMovie, f.visLib, "movie", "Amber Atlas", "amber atlas", 2020, nil, nil, p64(f.visColl), nil, nil, 6000000, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.visSeries, f.visLib, "series", "Velvet Compass", "velvet compass", 2021, nil, nil, nil, nil, nil, 0, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.visSeason, f.visLib, "season", "Season 1", "season 0001", 2021, p64(f.visSeries), p64(f.visSeries), nil, iptr(1), nil, 0, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.visEp1, f.visLib, "episode", "First Bearing", "first bearing", 2021, p64(f.visSeason), p64(f.visSeries), nil, iptr(1), iptr(1), 2700000, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.visEp2, f.visLib, "episode", "Second Bearing", "second bearing", 2021, p64(f.visSeason), p64(f.visSeries), nil, iptr(1), iptr(2), 2700000, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.visVideo, f.visVideosLib, "video", "Sunny Walk", "sunny walk", 2022, nil, nil, nil, nil, nil, 120000, nowMS); err != nil {
			return err
		}

		// Hidden items.
		if err := insertItem(f.hidColl, f.hidLib, "collection", "Obsidian Gate Collection", "obsidian gate collection", 2021, nil, nil, nil, nil, nil, 0, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.hidMovie, f.hidLib, "movie", "Iron Harbor", "iron harbor", 2021, nil, nil, p64(f.hidColl), nil, nil, 6000000, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.hidSeries, f.hidLib, "series", "Cobalt Dusk", "cobalt dusk", 2022, nil, nil, nil, nil, nil, 0, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.hidSeason, f.hidLib, "season", "Season 1", "season 0001", 2022, p64(f.hidSeries), p64(f.hidSeries), nil, iptr(1), nil, 0, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.hidEp1, f.hidLib, "episode", "Hidden Signal", "hidden signal", 2022, p64(f.hidSeason), p64(f.hidSeries), nil, iptr(1), iptr(1), 2700000, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.hidEp2, f.hidLib, "episode", "Shadow Beacon", "shadow beacon", 2022, p64(f.hidSeason), p64(f.hidSeries), nil, iptr(1), iptr(2), 2700000, nowMS); err != nil {
			return err
		}
		if err := insertItem(f.hidVideo, f.hidVideosLib, "video", "Secret Reel", "secret reel", 2023, nil, nil, nil, nil, nil, 120000, nowMS); err != nil {
			return err
		}

		// Files and streams.
		insertFile := func(id, rootID, itemID int64, rel string, size int64, fp string, withExtras bool) error {
			if _, err := tx.Exec(
				`INSERT INTO files (id, root_id, rel_path, kind, size, mtime_ns, fingerprint, first_seen_at, container, duration_ms, bit_rate, probe_version, probed_at)
				 VALUES (?, ?, ?, 'video', ?, 1, ?, ?, 'matroska', 6000000, 1000000, 1, ?)`,
				id, rootID, rel, size, fp, nowMS, nowMS); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO item_files (item_id, file_id) VALUES (?, ?)`, itemID, id); err != nil {
				return err
			}
			if _, err := tx.Exec(
				`INSERT INTO streams (file_id, idx, kind, codec, width, height, bit_depth, pix_fmt)
				 VALUES (?, 0, 'video', 'h264', 1920, 1080, 8, 'yuv420p')`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(
				`INSERT INTO streams (file_id, idx, kind, codec, channels, lang, is_default)
				 VALUES (?, 1, 'audio', 'aac', 2, 'eng', 1)`, id); err != nil {
				return err
			}
			if withExtras {
				if _, err := tx.Exec(
					`INSERT INTO streams (file_id, idx, kind, codec, lang, is_default)
					 VALUES (?, 2, 'subtitle', 'ass', 'eng', 1)`, id); err != nil {
					return err
				}
				if _, err := tx.Exec(
					`INSERT INTO streams (file_id, idx, kind, codec, filename, mime, size)
					 VALUES (?, 3, 'attachment', 'ttf', 'Invented.ttf', 'font/ttf', 128)`, id); err != nil {
					return err
				}
			}
			return nil
		}

		if err := insertFile(f.visFile, 11, f.visMovie, "Amber Atlas (2020).mkv", visSize, visFP, true); err != nil {
			return err
		}
		if err := insertFile(202, 11, f.visEp1, "Velvet Compass S01E01.mkv", visEp1Size, visEp1FP, false); err != nil {
			return err
		}
		if err := insertFile(203, 11, f.visEp2, "Velvet Compass S01E02.mkv", visEp2Size, visEp2FP, false); err != nil {
			return err
		}
		if err := insertFile(204, 12, f.visVideo, "Trips/Sunny Walk.mp4", visVidSize, visVidFP, false); err != nil {
			return err
		}
		if err := insertFile(f.hidFile, 77111, f.hidMovie, "Iron Harbor (2021).mkv", hidSize, hidFP, true); err != nil {
			return err
		}
		if err := insertFile(f.hidEp1File, 77111, f.hidEp1, "Cobalt Dusk S01E01.mkv", hidEp1Size, hidEp1FP, false); err != nil {
			return err
		}
		if err := insertFile(f.hidEp2File, 77111, f.hidEp2, "Cobalt Dusk S01E02.mkv", hidEp2Size, hidEp2FP, false); err != nil {
			return err
		}
		if err := insertFile(f.hidVideoFile, 77112, f.hidVideo, "Vault/Secret Reel.mp4", hidVidSize, hidVidFP, false); err != nil {
			return err
		}

		// External subtitle tracks.
		if _, err := tx.Exec(
			`INSERT INTO external_tracks (id, file_id, rel_path, kind, codec, lang, size, mtime_ns)
			 VALUES (?, ?, 'Amber Atlas (2020).en.srt', 'subtitle', 'subrip', 'eng', ?, 1)`,
			f.visExtTrack, f.visFile, len(srtVis)); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT INTO external_tracks (id, file_id, rel_path, kind, codec, lang, size, mtime_ns)
			 VALUES (?, ?, 'Iron Harbor (2021).en.srt', 'subtitle', 'subrip', 'eng', ?, 1)`,
			f.hidExtTrack, f.hidFile, len(srtHid)); err != nil {
			return err
		}

		// Genres: Adventure (visible only), SharedGenre (both), SecretClockwork (hidden only).
		for _, g := range []struct {
			itemID int64
			genre  string
		}{
			{f.visMovie, "Adventure"},
			{f.visMovie, "SharedGenre"},
			{f.hidMovie, "SharedGenre"},
			{f.hidMovie, "SecretClockwork"},
		} {
			if _, err := tx.Exec(`INSERT INTO item_genres (item_id, genre) VALUES (?, ?)`, g.itemID, g.genre); err != nil {
				return err
			}
		}

		// People and credits.
		for _, p := range []struct {
			id   int64
			name string
		}{
			{f.sharedPerson, "Maren Solis"},
			{f.visOnlyPerson, "Tovin Reed"},
			{f.hidOnlyPerson, "Kaelen Vorn"},
		} {
			if _, err := tx.Exec(`INSERT INTO people (id, provider, provider_id, name) VALUES (?, 'tmdb', ?, ?)`,
				p.id, strconv.FormatInt(p.id, 10), p.name); err != nil {
				return err
			}
		}
		for _, c := range []struct {
			itemID, personID int64
			role             string
			ord              int
		}{
			{f.visMovie, f.sharedPerson, "Navigator", 0},
			{f.visMovie, f.visOnlyPerson, "Scout", 1},
			{f.hidMovie, f.sharedPerson, "Keeper", 0},
			{f.hidMovie, f.hidOnlyPerson, "Watchman", 1},
		} {
			if _, err := tx.Exec(
				`INSERT INTO credits (item_id, person_id, kind, role, ord) VALUES (?, ?, 'cast', ?, ?)`,
				c.itemID, c.personID, c.role, c.ord); err != nil {
				return err
			}
		}

		// Noor's watch state, My list, and track choices of every level on BOTH visible and hidden items
		// so that unfiltered /home, /items?list=true, /auth/me/prefs, or /changes leak them.
		stSeq, err := nextSeqSQL(tx)
		if err != nil {
			return err
		}
		for _, st := range []struct {
			itemID int64
			posMS  int64
			played int
		}{
			{f.visMovie, 300000, 0},
			{f.visEp1, 0, 1},
			{f.hidMovie, 300000, 0},
			{f.hidEp1, 0, 1},
		} {
			if _, err := tx.Exec(
				`INSERT INTO user_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_seq)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				f.noor.ID, st.itemID, st.posMS, st.played, st.played, nowMS, stSeq); err != nil {
				return err
			}
		}
		for _, itemID := range []int64{f.visMovie, f.hidMovie} {
			if _, err := tx.Exec(
				`INSERT INTO user_list (user_id, item_id, listed_at, updated_seq) VALUES (?, ?, ?, ?)`,
				f.noor.ID, itemID, nowMS, stSeq); err != nil {
				return err
			}
		}
		for _, seriesID := range []int64{f.visSeries, f.hidSeries} {
			if _, err := tx.Exec(
				`INSERT INTO series_prefs (user_id, series_id, audio_lang, sub_mode, updated_seq) VALUES (?, ?, 'eng', 'auto', ?)`,
				f.noor.ID, seriesID, stSeq); err != nil {
				return err
			}
		}
		for _, seasonID := range []int64{f.visSeason, f.hidSeason} {
			if _, err := tx.Exec(
				`INSERT INTO season_prefs (user_id, season_id, audio_lang, sub_mode, updated_seq) VALUES (?, ?, 'eng', 'auto', ?)`,
				f.noor.ID, seasonID, stSeq); err != nil {
				return err
			}
		}
		for _, libID := range []int64{f.visLib, f.hidLib} {
			if _, err := tx.Exec(
				`INSERT INTO library_prefs (user_id, library_id, audio_lang, sub_mode, updated_seq) VALUES (?, ?, 'eng', 'auto', ?)`,
				f.noor.ID, libID, stSeq); err != nil {
				return err
			}
		}
		return nil
	})

	f.adaToken = ts.token(t, f.ada, "ada-laptop", model.ScopeFull)
	f.noorToken = ts.token(t, f.noor, "noor-phone", model.ScopeFull)
	f.noorMedia = ts.mediaToken(t, f.noorToken)

	f.hidTokens = []string{
		"Hidden Vault",
		"Hidden Reels",
		"Obsidian Gate",
		"Iron Harbor",
		"Cobalt Dusk",
		"Hidden Signal",
		"Shadow Beacon",
		"Secret Reel",
		"Kaelen Vorn",
		"SecretClockwork",
		strconv.FormatInt(f.hidLib, 10),
		strconv.FormatInt(f.hidVideosLib, 10),
		strconv.FormatInt(f.hidColl, 10),
		strconv.FormatInt(f.hidMovie, 10),
		strconv.FormatInt(f.hidSeries, 10),
		strconv.FormatInt(f.hidSeason, 10),
		strconv.FormatInt(f.hidEp1, 10),
		strconv.FormatInt(f.hidEp2, 10),
		strconv.FormatInt(f.hidVideo, 10),
		strconv.FormatInt(f.hidFile, 10),
		strconv.FormatInt(f.hidEp1File, 10),
		strconv.FormatInt(f.hidEp2File, 10),
		strconv.FormatInt(f.hidVideoFile, 10),
		strconv.FormatInt(f.hidExtTrack, 10),
		strconv.FormatInt(f.hidOnlyPerson, 10),
	}

	return f
}

func (f *accessFixture) assertNoLeak(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	body := rec.Body.String()
	for _, tok := range f.hidTokens {
		if strings.Contains(body, tok) {
			t.Errorf("%s leaked hidden token %q in %d response: %s", label, tok, rec.Code, body)
		}
	}
}

func (f *accessFixture) assertNotFound(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var e apiError
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if rec.Code != http.StatusNotFound || e.Error.Code != "not_found" {
		t.Errorf("%s: got %d %s, want 404 not_found", label, rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	f.assertNoLeak(t, label, rec)
}

// routeLibraryPolicy classifies every non-admin route for library access
// enforcement. Every route in Server.patterns and unbuilt must have an entry
// (or be under /admin/, which is verified to return 403 forbidden for a
// non-admin limited person). Adding a route without updating this map fails
// TestLimitedPersonRoutes.
type routeLibraryPolicy string

const (
	policyPublicOrAccount routeLibraryPolicy = "public_or_account" // no library content
	policyFilteredRead    routeLibraryPolicy = "filtered_read"     // returns only visible libraries/items
	policyHidden404       routeLibraryPolicy = "hidden_404"        // hidden target returns 404 not_found
	policyHiddenWrite     routeLibraryPolicy = "hidden_write"      // hidden target returns 404 or skips without mutating
	policyUnbuilt         routeLibraryPolicy = "unbuilt"           // returns 404 no_route
)

var routeLibraryAccess = map[string]routeLibraryPolicy{
	// Public, auth, pairing, image keys (unguessable), and account-only routes.
	"GET /server":                  policyPublicOrAccount,
	"POST /auth/login":             policyPublicOrAccount,
	"POST /setup":                  policyPublicOrAccount,
	"POST /auth/pair/start":        policyPublicOrAccount,
	"GET /auth/pair/{code}":        policyPublicOrAccount,
	"POST /auth/pair/approve":      policyPublicOrAccount,
	"POST /auth/pair/poll":         policyPublicOrAccount,
	"GET /auth/me":                 policyPublicOrAccount,
	"POST /auth/logout":            policyPublicOrAccount,
	"POST /auth/media-token":       policyPublicOrAccount,
	"PUT /auth/me/password":        policyPublicOrAccount,
	"GET /auth/me/devices":         policyPublicOrAccount,
	"DELETE /auth/me/devices/{id}": policyPublicOrAccount,
	"PUT /auth/me/prefs":           policyPublicOrAccount,
	"GET /img/{key}/{w}":           policyPublicOrAccount,
	"GET /healthz":                 policyPublicOrAccount,

	// Content read routes that filter to allowed libraries.
	"GET /libraries":     policyFilteredRead,
	"GET /home":          policyFilteredRead,
	"GET /home/pick":     policyFilteredRead,
	"GET /items":         policyFilteredRead,
	"GET /items/letters": policyFilteredRead,
	"GET /items/folders": policyFilteredRead,
	"GET /search":        policyFilteredRead,
	"GET /genres":        policyFilteredRead,
	"GET /changes":       policyFilteredRead,
	"GET /auth/me/prefs": policyFilteredRead,

	// Content & media read routes addressed by id: hidden target -> 404 not_found.
	"GET /items/{id}":                        policyHidden404,
	"GET /people/{id}":                       policyHidden404,
	"GET /files/{id}":                        policyHidden404,
	"GET /files/{id}/raw":                    policyHidden404,
	"GET /files/{id}/external/{external_id}": policyHidden404,
	"GET /files/{id}/transcode.mkv":          policyHidden404,
	"GET /files/{id}/video.mp4":              policyHidden404,
	"GET /files/{id}/audio.mp4":              policyHidden404,
	"GET /files/{id}/attachments/{idx}":      policyHidden404,
	"GET /files/{id}/subs/{name}":            policyHidden404,
	"POST /files/{id}/prepare":               policyHidden404,

	// Unbuilt media route (stage 10).
	"GET /files/{id}/sidecar.mkv": policyUnbuilt,

	// Content write routes: hidden target refused (404) or skipped in batch.
	"POST /progress":               policyHiddenWrite,
	"PUT /items/{id}/played":       policyHiddenWrite,
	"DELETE /items/{id}/played":    policyHiddenWrite,
	"PUT /items/played":            policyHiddenWrite,
	"PUT /items/state":             policyHiddenWrite,
	"PUT /items/{id}/list":         policyHiddenWrite,
	"DELETE /items/{id}/list":      policyHiddenWrite,
	"PUT /items/{id}/prefs":        policyHiddenWrite,
	"DELETE /items/{id}/prefs":     policyHiddenWrite,
	"PUT /libraries/{id}/prefs":    policyHiddenWrite,
	"DELETE /libraries/{id}/prefs": policyHiddenWrite,
}

// TestLimitedPersonRoutes walks every route registered on the server as a
// limited person with one visible and one hidden library. It fails if any
// route is missing from routeLibraryAccess, verifies admin routes return 403,
// verifies hidden reads/writes/media return 404 (while admin can reach them),
// and checks that no response contains any hidden title or hidden id.
func TestLimitedPersonRoutes(t *testing.T) {
	f := newAccessFixture(t)
	patterns := append(slices.Clone(f.patterns), unbuilt...)
	if len(patterns) < 80 {
		t.Fatalf("only %d routes: is the route table still read?", len(patterns))
	}

	walked := map[string]bool{}
	for _, pattern := range patterns {
		method, path, _ := strings.Cut(pattern, " ")
		short := strings.TrimPrefix(path, Prefix)
		name := method + " " + short
		walked[name] = true

		if strings.HasPrefix(short, "/admin/") {
			if _, listed := routeLibraryAccess[name]; listed {
				t.Errorf("%s: admin routes need no line in routeLibraryAccess", name)
				continue
			}
			t.Run(name, func(t *testing.T) {
				target := strings.NewReplacer(
					"{id}", strconv.FormatInt(f.hidMovie, 10),
					"{session}", "s1",
				).Replace(path)
				var body any
				if method != "GET" && method != "DELETE" {
					body = map[string]any{}
				}
				rec := f.call(t, method, target, f.noorToken, "", body, nil)
				if got := refusal(rec); got != "forbidden" {
					t.Errorf("admin route %s as limited non-admin: %d %s, want forbidden", name, rec.Code, strings.TrimSpace(rec.Body.String()))
				}
				f.assertNoLeak(t, name, rec)
			})
			continue
		}

		policy, listed := routeLibraryAccess[name]
		if !listed {
			t.Errorf("%s: route has no line in routeLibraryAccess; specify its library access rule", name)
			continue
		}

		t.Run(name, func(t *testing.T) {
			f.checkLimitedRoute(t, method, short, policy)
		})
	}

	var gone []string
	for name := range routeLibraryAccess {
		if !walked[name] {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	for _, name := range gone {
		t.Errorf("%s: listed in routeLibraryAccess, and not a route any more", name)
	}
}

func (f *accessFixture) checkLimitedRoute(t *testing.T, method, short string, policy routeLibraryPolicy) {
	t.Helper()
	name := method + " " + short
	s64 := strconv.FormatInt

	switch name {
	// --- Filtered read routes ---
	case "GET /libraries":
		var out struct {
			Libraries []libraryBody `json:"libraries"`
		}
		rec := f.call(t, "GET", Prefix+"/libraries", f.noorToken, "", nil, &out)
		if rec.Code != 200 || len(out.Libraries) != 2 {
			t.Fatalf("GET /libraries: %d %s", rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)

	case "GET /home":
		rec := f.call(t, "GET", Prefix+"/home", f.noorToken, "", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /home: %d %s", rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)
		// Verify visible content actually appeared.
		if !strings.Contains(rec.Body.String(), "Amber Atlas") || !strings.Contains(rec.Body.String(), "Second Bearing") {
			t.Errorf("GET /home missing visible items: %s", rec.Body.String())
		}

	case "GET /home/pick":
		seen := map[int64]bool{}
		for skip := 0; skip < 4; skip++ {
			var out homePickBody
			rec := f.call(t, "GET", Prefix+"/home/pick?skip="+strconv.Itoa(skip), f.noorToken, "", nil, &out)
			if rec.Code != 200 {
				t.Fatalf("GET /home/pick?skip=%d: %d %s", skip, rec.Code, rec.Body.String())
			}
			f.assertNoLeak(t, name, rec)
			if out.Count != 2 || out.Pick == nil {
				t.Fatalf("GET /home/pick?skip=%d: count=%d pick=%+v, want count=2 and non-nil pick", skip, out.Count, out.Pick)
			}
			seen[out.Pick.Item.ID] = true
		}
		if !seen[f.visMovie] || !seen[f.visSeries] || len(seen) != 2 {
			t.Errorf("GET /home/pick returned %v, want only visible movie %d and series %d", seen, f.visMovie, f.visSeries)
		}

	case "GET /items":
		// Visible library, ids with hidden mixed in, list, genre, shared person -> 200, no leaks.
		for _, q := range []string{
			"?library=" + s64(f.visLib, 10),
			"?ids=" + s64(f.visMovie, 10) + "," + s64(f.hidMovie, 10),
			"?list=true",
			"?genre=SharedGenre",
			"?genre=SecretClockwork",
			"?person=" + s64(f.sharedPerson, 10),
			"?collection=" + s64(f.visColl, 10),
			"?series=" + s64(f.visSeries, 10) + "&type=episode",
			"?parent=" + s64(f.visSeries, 10),
			"?parent=" + s64(f.visSeason, 10),
		} {
			rec := f.call(t, "GET", Prefix+"/items"+q, f.noorToken, "", nil, nil)
			if rec.Code != 200 {
				t.Errorf("GET /items%s: %d %s", q, rec.Code, rec.Body.String())
			}
			f.assertNoLeak(t, "GET /items"+q, rec)
		}
		// Hidden library, series, parent, collection, hidden-only person -> 404.
		for _, q := range []string{
			"?library=" + s64(f.hidLib, 10),
			"?series=" + s64(f.hidSeries, 10) + "&type=episode",
			"?parent=" + s64(f.hidSeries, 10),
			"?parent=" + s64(f.hidSeason, 10),
			"?collection=" + s64(f.hidColl, 10),
			"?person=" + s64(f.hidOnlyPerson, 10),
		} {
			rec := f.call(t, "GET", Prefix+"/items"+q, f.noorToken, "", nil, nil)
			f.assertNotFound(t, "GET /items"+q, rec)
		}

	case "GET /items/letters":
		rec := f.call(t, "GET", Prefix+"/items/letters?library="+s64(f.visLib, 10), f.noorToken, "", nil, nil)
		if rec.Code != 200 {
			t.Errorf("GET /items/letters visible: %d %s", rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name+" visible", rec)
		rec = f.call(t, "GET", Prefix+"/items/letters?library="+s64(f.hidLib, 10), f.noorToken, "", nil, nil)
		f.assertNotFound(t, name+" hidden", rec)

	case "GET /items/folders":
		rec := f.call(t, "GET", Prefix+"/items/folders?library="+s64(f.visVideosLib, 10), f.noorToken, "", nil, nil)
		if rec.Code != 200 {
			t.Errorf("GET /items/folders visible: %d %s", rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name+" visible", rec)
		rec = f.call(t, "GET", Prefix+"/items/folders?library="+s64(f.hidVideosLib, 10), f.noorToken, "", nil, nil)
		f.assertNotFound(t, name+" hidden", rec)

	case "GET /search":
		for _, q := range []string{"Iron", "Cobalt", "Obsidian", "Kaelen", "Secret", "Amber", "Maren"} {
			rec := f.call(t, "GET", Prefix+"/search?q="+q, f.noorToken, "", nil, nil)
			if rec.Code != 200 {
				t.Errorf("GET /search?q=%s: %d %s", q, rec.Code, rec.Body.String())
			}
			f.assertNoLeak(t, "GET /search?q="+q, rec)
		}

	case "GET /genres":
		var out struct {
			Genres []struct {
				Name      string  `json:"name"`
				Items     int     `json:"items"`
				Libraries []int64 `json:"libraries"`
			} `json:"genres"`
		}
		rec := f.call(t, "GET", Prefix+"/genres", f.noorToken, "", nil, &out)
		if rec.Code != 200 {
			t.Fatalf("GET /genres: %d %s", rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)
		for _, g := range out.Genres {
			if g.Name == "SharedGenre" {
				if g.Items != 1 || !slices.Equal(g.Libraries, []int64{f.visLib}) {
					t.Errorf("SharedGenre = %+v, want items=1 libraries=[%d]", g, f.visLib)
				}
			}
		}

	case "GET /changes":
		var out struct {
			Epoch      string  `json:"epoch"`
			Reset      bool    `json:"reset"`
			LibraryIDs []int64 `json:"library_ids"`
			Total      *struct {
				Items int `json:"items"`
			} `json:"total"`
		}
		rec := f.call(t, "GET", Prefix+"/changes?since=0", f.noorToken, "", nil, &out)
		if rec.Code != 200 || out.Reset {
			t.Fatalf("GET /changes: %d %s", rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)
		if !slices.Equal(out.LibraryIDs, []int64{f.visLib, f.visVideosLib}) {
			t.Errorf("GET /changes library_ids = %v, want [%d %d]", out.LibraryIDs, f.visLib, f.visVideosLib)
		}
		for _, want := range []string{`"season_prefs":[{"season_id":` + s64(f.visSeason, 10) + `,`, `"library_prefs":[{"library_id":` + s64(f.visLib, 10) + `,`} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("GET /changes missing %s: %s", want, rec.Body.String())
			}
		}
		// Visible items: visColl, visMovie, visSeries, visSeason, visEp1, visEp2, visVideo = 7.
		if out.Total == nil || out.Total.Items != 7 {
			t.Errorf("GET /changes total = %+v, want 7", out.Total)
		}

	case "GET /auth/me/prefs":
		rec := f.call(t, "GET", Prefix+"/auth/me/prefs", f.noorToken, "", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /auth/me/prefs: %d %s", rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)
		for _, want := range []string{`"series_id":` + s64(f.visSeries, 10), `"season_id":` + s64(f.visSeason, 10), `"library_id":` + s64(f.visLib, 10) + `,"name":"Public Shelf"`} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("GET /auth/me/prefs missing %s: %s", want, rec.Body.String())
			}
		}

	// --- Hidden-404 read and media routes ---
	case "GET /items/{id}":
		for _, hid := range []int64{f.hidMovie, f.hidColl, f.hidSeries, f.hidSeason, f.hidEp1, f.hidEp2, f.hidVideo} {
			if adminRec := f.call(t, "GET", Prefix+"/items/"+s64(hid, 10), f.adaToken, "", nil, nil); adminRec.Code != 200 {
				t.Fatalf("admin GET /items/%d: %d", hid, adminRec.Code)
			}
			rec := f.call(t, "GET", Prefix+"/items/"+s64(hid, 10), f.noorToken, "", nil, nil)
			f.assertNotFound(t, "GET /items/"+s64(hid, 10), rec)
		}
		// Visible item detail succeeds and leaks nothing.
		rec := f.call(t, "GET", Prefix+"/items/"+s64(f.visMovie, 10), f.noorToken, "", nil, nil)
		if rec.Code != 200 {
			t.Errorf("GET /items/%d visible: %d", f.visMovie, rec.Code)
		}
		f.assertNoLeak(t, "GET /items visible", rec)

	case "GET /people/{id}":
		if adminRec := f.call(t, "GET", Prefix+"/people/"+s64(f.hidOnlyPerson, 10), f.adaToken, "", nil, nil); adminRec.Code != 200 {
			t.Fatalf("admin GET /people/%d: %d", f.hidOnlyPerson, adminRec.Code)
		}
		rec := f.call(t, "GET", Prefix+"/people/"+s64(f.hidOnlyPerson, 10), f.noorToken, "", nil, nil)
		f.assertNotFound(t, "GET /people hidden-only", rec)

		var shared struct {
			Name   string `json:"name"`
			Titles int    `json:"titles"`
		}
		rec = f.call(t, "GET", Prefix+"/people/"+s64(f.sharedPerson, 10), f.noorToken, "", nil, &shared)
		if rec.Code != 200 || shared.Titles != 1 {
			t.Errorf("GET /people shared: %d %+v, want titles=1", rec.Code, shared)
		}
		f.assertNoLeak(t, "GET /people shared", rec)

	case "GET /files/{id}":
		if adminRec := f.call(t, "GET", Prefix+"/files/"+s64(f.hidFile, 10), f.adaToken, "", nil, nil); adminRec.Code != 200 {
			t.Fatalf("admin GET /files/%d: %d", f.hidFile, adminRec.Code)
		}
		rec := f.call(t, "GET", Prefix+"/files/"+s64(f.hidFile, 10), f.noorToken, "", nil, nil)
		f.assertNotFound(t, name, rec)

	case "GET /files/{id}/raw":
		if adminRec := f.call(t, "GET", Prefix+"/files/"+s64(f.hidFile, 10)+"/raw", f.adaToken, "", nil, nil); adminRec.Code != 200 {
			t.Fatalf("admin GET /files/%d/raw: %d", f.hidFile, adminRec.Code)
		}
		f.assertNotFound(t, name+" bearer", f.call(t, "GET", Prefix+"/files/"+s64(f.hidFile, 10)+"/raw", f.noorToken, "", nil, nil))
		f.assertNotFound(t, name+" media", f.call(t, "GET", Prefix+"/files/"+s64(f.hidFile, 10)+"/raw?t="+f.noorMedia, "", "", nil, nil))

	case "GET /files/{id}/external/{external_id}":
		target := Prefix + "/files/" + s64(f.hidFile, 10) + "/external/" + s64(f.hidExtTrack, 10)
		if adminRec := f.call(t, "GET", target, f.adaToken, "", nil, nil); adminRec.Code != 200 {
			t.Fatalf("admin %s: %d", target, adminRec.Code)
		}
		f.assertNotFound(t, name+" bearer", f.call(t, "GET", target, f.noorToken, "", nil, nil))
		f.assertNotFound(t, name+" media", f.call(t, "GET", target+"?t="+f.noorMedia, "", "", nil, nil))

	case "GET /files/{id}/transcode.mkv":
		target := Prefix + "/files/" + s64(f.hidFile, 10) + "/transcode.mkv?v=h264&max_h=720"
		if adminRec := f.call(t, "GET", target, f.adaToken, "", nil, nil); adminRec.Code == 404 {
			t.Fatalf("admin %s unexpectedly 404: %s", target, adminRec.Body.String())
		}
		f.assertNotFound(t, name+" bearer", f.call(t, "GET", target, f.noorToken, "", nil, nil))
		f.assertNotFound(t, name+" media", f.call(t, "GET", target+"&t="+f.noorMedia, "", "", nil, nil))

	case "GET /files/{id}/video.mp4":
		target := Prefix + "/files/" + s64(f.hidFile, 10) + "/video.mp4?v=copy"
		if adminRec := f.call(t, "GET", target, f.adaToken, "", nil, nil); adminRec.Code == 404 {
			t.Fatalf("admin %s unexpectedly 404: %s", target, adminRec.Body.String())
		}
		f.assertNotFound(t, name+" bearer", f.call(t, "GET", target, f.noorToken, "", nil, nil))
		f.assertNotFound(t, name+" media", f.call(t, "GET", target+"&t="+f.noorMedia, "", "", nil, nil))

	case "GET /files/{id}/audio.mp4":
		target := Prefix + "/files/" + s64(f.hidFile, 10) + "/audio.mp4?track=1"
		if adminRec := f.call(t, "GET", target, f.adaToken, "", nil, nil); adminRec.Code == 404 {
			t.Fatalf("admin %s unexpectedly 404: %s", target, adminRec.Body.String())
		}
		f.assertNotFound(t, name+" bearer", f.call(t, "GET", target, f.noorToken, "", nil, nil))
		f.assertNotFound(t, name+" media", f.call(t, "GET", target+"&t="+f.noorMedia, "", "", nil, nil))

	case "GET /files/{id}/attachments/{idx}":
		target := Prefix + "/files/" + s64(f.hidFile, 10) + "/attachments/3?fp=" + f.hidFP
		if adminRec := f.call(t, "GET", target, f.adaToken, "", nil, nil); adminRec.Code == 404 {
			t.Fatalf("admin %s unexpectedly 404: %s", target, adminRec.Body.String())
		}
		f.assertNotFound(t, name+" bearer", f.call(t, "GET", target, f.noorToken, "", nil, nil))
		f.assertNotFound(t, name+" media", f.call(t, "GET", target+"&t="+f.noorMedia, "", "", nil, nil))

	case "GET /files/{id}/subs/{name}":
		target := Prefix + "/files/" + s64(f.hidFile, 10) + "/subs/2.ass?fp=" + f.hidFP
		if adminRec := f.call(t, "GET", target, f.adaToken, "", nil, nil); adminRec.Code == 404 {
			t.Fatalf("admin %s unexpectedly 404: %s", target, adminRec.Body.String())
		}
		f.assertNotFound(t, name+" bearer", f.call(t, "GET", target, f.noorToken, "", nil, nil))
		f.assertNotFound(t, name+" media", f.call(t, "GET", target+"&t="+f.noorMedia, "", "", nil, nil))

	case "POST /files/{id}/prepare":
		target := Prefix + "/files/" + s64(f.hidFile, 10) + "/prepare"
		body := map[string]any{"mode": "direct"}
		if adminRec := f.call(t, "POST", target, f.adaToken, "", body, nil); adminRec.Code != 204 {
			t.Fatalf("admin %s: %d %s", target, adminRec.Code, adminRec.Body.String())
		}
		f.assertNotFound(t, name, f.call(t, "POST", target, f.noorToken, "", body, nil))

	case "GET /files/{id}/sidecar.mkv":
		rec := f.call(t, "GET", Prefix+"/files/"+s64(f.hidFile, 10)+"/sidecar.mkv", f.noorToken, "", nil, nil)
		var e apiError
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if rec.Code != 404 || e.Error.Code != "no_route" {
			t.Errorf("%s: got %d %s, want 404 no_route", name, rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)

	// --- Hidden write routes ---
	case "POST /progress":
		rec := f.call(t, "POST", Prefix+"/progress", f.noorToken, "", map[string]any{
			"item_id": f.hidMovie, "file_id": f.hidFile, "session": "s1", "mode": "direct", "state": "playing", "position_ms": 60000,
		}, nil)
		f.assertNotFound(t, name, rec)

	case "PUT /items/{id}/played":
		f.assertNotFound(t, name, f.call(t, "PUT", Prefix+"/items/"+s64(f.hidMovie, 10)+"/played", f.noorToken, "", nil, nil))

	case "DELETE /items/{id}/played":
		f.assertNotFound(t, name, f.call(t, "DELETE", Prefix+"/items/"+s64(f.hidMovie, 10)+"/played", f.noorToken, "", nil, nil))

	case "PUT /items/played":
		rec := f.call(t, "PUT", Prefix+"/items/played", f.noorToken, "", map[string]any{
			"ids":    []int64{f.hidMovie, f.hidSeries, f.hidSeason, f.hidColl},
			"played": true,
		}, nil)
		if rec.Code != 204 {
			t.Errorf("%s: got %d %s, want 204", name, rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)

	case "PUT /items/state":
		rec := f.call(t, "PUT", Prefix+"/items/state", f.noorToken, "", map[string]any{
			"states": []map[string]any{{"item_id": f.hidMovie, "position_ms": 12345, "played": false}},
		}, nil)
		if rec.Code != 204 {
			t.Errorf("%s: got %d %s, want 204", name, rec.Code, rec.Body.String())
		}
		f.assertNoLeak(t, name, rec)

	case "PUT /items/{id}/list":
		f.assertNotFound(t, name, f.call(t, "PUT", Prefix+"/items/"+s64(f.hidMovie, 10)+"/list", f.noorToken, "", nil, nil))

	case "DELETE /items/{id}/list":
		f.assertNotFound(t, name, f.call(t, "DELETE", Prefix+"/items/"+s64(f.hidMovie, 10)+"/list", f.noorToken, "", nil, nil))

	case "PUT /items/{id}/prefs":
		for _, target := range []string{s64(f.hidSeries, 10) + "/prefs", s64(f.hidSeason, 10) + "/prefs", s64(f.hidSeason, 10) + "/prefs?season_only=true"} {
			f.assertNotFound(t, name+" "+target, f.call(t, "PUT", Prefix+"/items/"+target, f.noorToken, "", map[string]any{"audio_lang": "jpn", "sub_mode": "auto"}, nil))
		}

	case "DELETE /items/{id}/prefs":
		for _, hid := range []int64{f.hidSeries, f.hidSeason} {
			f.assertNotFound(t, name, f.call(t, "DELETE", Prefix+"/items/"+s64(hid, 10)+"/prefs", f.noorToken, "", nil, nil))
		}

	case "PUT /libraries/{id}/prefs":
		choice := map[string]any{"audio_lang": "jpn", "sub_mode": "auto"}
		f.assertNotFound(t, name, f.call(t, "PUT", Prefix+"/libraries/"+s64(f.hidLib, 10)+"/prefs", f.noorToken, "", choice, nil))
		// A hidden library answers as one that is not there, and an admin reaches it.
		hidden := f.call(t, "PUT", Prefix+"/libraries/"+s64(f.hidLib, 10)+"/prefs", f.noorToken, "", choice, nil)
		missing := f.call(t, "PUT", Prefix+"/libraries/99/prefs", f.noorToken, "", choice, nil)
		if hidden.Code != missing.Code || hidden.Body.String() != missing.Body.String() {
			t.Errorf("a hidden library answers %q and a missing one %q", hidden.Body.String(), missing.Body.String())
		}
		if rec := f.call(t, "PUT", Prefix+"/libraries/"+s64(f.hidLib, 10)+"/prefs", f.adaToken, "", choice, nil); rec.Code != 204 {
			t.Errorf("an admin's default for the library: %d", rec.Code)
		}
		if rec := f.call(t, "PUT", Prefix+"/libraries/"+s64(f.visLib, 10)+"/prefs", f.noorToken, "", choice, nil); rec.Code != 204 {
			t.Errorf("the default for a visible library: %d", rec.Code)
		}

	case "DELETE /libraries/{id}/prefs":
		f.assertNotFound(t, name, f.call(t, "DELETE", Prefix+"/libraries/"+s64(f.hidLib, 10)+"/prefs", f.noorToken, "", nil, nil))

	default:
		if policy != policyPublicOrAccount {
			t.Fatalf("route %s has policy %q but no explicit check in checkLimitedRoute", name, policy)
		}
		// Public/account routes: call non-destructive ones and confirm zero leaks.
		if name == "POST /auth/logout" || name == "DELETE /auth/me/devices/{id}" || name == "PUT /auth/me/password" || name == "PUT /auth/me/prefs" {
			return
		}
		target := Prefix + strings.NewReplacer("{code}", "AAAA-BBBB", "{key}", "nonexistent", "{w}", "300").Replace(short)
		if short == "/healthz" {
			target = healthPath
		}
		var body any
		if method != "GET" && method != "DELETE" {
			body = map[string]any{}
		}
		rec := f.call(t, method, target, f.noorToken, "", body, nil)
		f.assertNoLeak(t, name, rec)
	}
}

// TestLimitedPersonWritesRefused verifies that every write against a hidden
// item is refused and leaves the database untouched, including batch routes
// where a series, season or collection id expands to many items.
func TestLimitedPersonWritesRefused(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	s64 := strconv.FormatInt

	// Snapshot noor's hidden watch state, list entry, and track choices before any calls.
	beforeStates, err := f.db.StatesOf(ctx, f.noor.ID, []int64{f.hidMovie, f.hidEp1, f.hidEp2}, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	beforeListed, err := f.db.ListedOf(ctx, f.noor.ID, []int64{f.hidMovie}, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	beforePrefs, err := f.db.AllPrefs(ctx, f.noor.ID, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}

	// Progress (playing, paused, stopped, and steady report).
	for _, st := range []string{"playing", "paused", "stopped"} {
		rec := f.call(t, "POST", Prefix+"/progress", f.noorToken, "", map[string]any{
			"item_id": f.hidMovie, "file_id": f.hidFile, "session": "w1", "mode": "direct", "state": st, "position_ms": 999000,
		}, nil)
		f.assertNotFound(t, "POST /progress "+st, rec)
	}
	// Played/unplayed single.
	f.assertNotFound(t, "PUT played", f.call(t, "PUT", Prefix+"/items/"+s64(f.hidMovie, 10)+"/played", f.noorToken, "", nil, nil))
	f.assertNotFound(t, "DELETE played", f.call(t, "DELETE", Prefix+"/items/"+s64(f.hidEp1, 10)+"/played", f.noorToken, "", nil, nil))
	// Played batch expanding series, season, collection, movie.
	rec := f.call(t, "PUT", Prefix+"/items/played", f.noorToken, "", map[string]any{
		"ids":    []int64{f.hidMovie, f.hidSeries, f.hidSeason, f.hidColl, f.hidEp2},
		"played": true,
	}, nil)
	if rec.Code != 204 {
		t.Fatalf("PUT /items/played hidden batch: %d %s", rec.Code, rec.Body.String())
	}
	// Restore (undo) batch.
	rec = f.call(t, "PUT", Prefix+"/items/state", f.noorToken, "", map[string]any{
		"states": []map[string]any{
			{"item_id": f.hidMovie, "position_ms": 0, "played": true},
			{"item_id": f.hidEp1, "position_ms": 0, "played": false},
		},
	}, nil)
	if rec.Code != 204 {
		t.Fatalf("PUT /items/state hidden batch: %d %s", rec.Code, rec.Body.String())
	}
	// My list add/remove.
	f.assertNotFound(t, "PUT list", f.call(t, "PUT", Prefix+"/items/"+s64(f.hidSeries, 10)+"/list", f.noorToken, "", nil, nil))
	f.assertNotFound(t, "DELETE list", f.call(t, "DELETE", Prefix+"/items/"+s64(f.hidMovie, 10)+"/list", f.noorToken, "", nil, nil))
	// Track choices set and forgotten, at every level.
	for _, target := range []string{"/items/" + s64(f.hidSeason, 10), "/libraries/" + s64(f.hidLib, 10)} {
		f.assertNotFound(t, "PUT prefs", f.call(t, "PUT", Prefix+target+"/prefs", f.noorToken, "", map[string]any{"audio_lang": "fra", "sub_mode": "auto"}, nil))
		f.assertNotFound(t, "DELETE prefs", f.call(t, "DELETE", Prefix+target+"/prefs", f.noorToken, "", nil, nil))
	}
	f.assertNotFound(t, "PUT prefs", f.call(t, "PUT", Prefix+"/items/"+s64(f.hidSeries, 10)+"/prefs", f.noorToken, "", map[string]any{"audio_lang": "fra", "sub_mode": "auto"}, nil))
	f.assertNotFound(t, "DELETE prefs", f.call(t, "DELETE", Prefix+"/items/"+s64(f.hidSeries, 10)+"/prefs", f.noorToken, "", nil, nil))

	// Verify nothing in the database changed.
	afterStates, err := f.db.StatesOf(ctx, f.noor.ID, []int64{f.hidMovie, f.hidEp1, f.hidEp2}, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{f.hidMovie, f.hidEp1, f.hidEp2} {
		if beforeStates[id] != afterStates[id] {
			t.Errorf("state for hidden item %d changed: before=%+v after=%+v", id, beforeStates[id], afterStates[id])
		}
	}
	afterListed, err := f.db.ListedOf(ctx, f.noor.ID, []int64{f.hidMovie}, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if beforeListed[f.hidMovie] != afterListed[f.hidMovie] {
		t.Errorf("listed state changed: before=%v after=%v", beforeListed, afterListed)
	}
	afterPrefs, err := f.db.AllPrefs(ctx, f.noor.ID, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforePrefs, afterPrefs) {
		t.Errorf("track choices changed: before=%+v after=%+v", beforePrefs, afterPrefs)
	}
}

// TestMediaTokenRevokedByLibraryAccess checks that a media token minted while
// a person had access to a library stops reaching that file as soon as library
// access is taken away.
func TestMediaTokenRevokedByLibraryAccess(t *testing.T) {
	f := newAccessFixture(t)
	s64 := strconv.FormatInt

	// Mint a media token while noor can see visLib.
	mt := f.mediaToken(t, f.noorToken)
	rawURL := Prefix + "/files/" + s64(f.visFile, 10) + "/raw?t=" + mt
	extURL := Prefix + "/files/" + s64(f.visFile, 10) + "/external/" + s64(f.visExtTrack, 10) + "?t=" + mt
	if rec := f.call(t, "GET", rawURL, "", "", nil, nil); rec.Code != 200 {
		t.Fatalf("before removal raw: %d", rec.Code)
	}
	if rec := f.call(t, "GET", extURL, "", "", nil, nil); rec.Code != 200 {
		t.Fatalf("before removal external: %d", rec.Code)
	}

	// Remove visLib from noor's allowed libraries.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM user_libraries WHERE user_id = ? AND library_id = ?`, f.noor.ID, f.visLib)
		return err
	})

	// The previously issued media token can no longer reach any media route for that file.
	for _, target := range []string{
		rawURL,
		extURL,
		Prefix + "/files/" + s64(f.visFile, 10) + "/transcode.mkv?v=h264&max_h=720&t=" + mt,
		Prefix + "/files/" + s64(f.visFile, 10) + "/video.mp4?v=copy&t=" + mt,
		Prefix + "/files/" + s64(f.visFile, 10) + "/audio.mp4?track=1&t=" + mt,
		Prefix + "/files/" + s64(f.visFile, 10) + "/attachments/3?fp=" + f.visFP + "&t=" + mt,
		Prefix + "/files/" + s64(f.visFile, 10) + "/subs/2.ass?fp=" + f.visFP + "&t=" + mt,
	} {
		f.assertNotFound(t, "after removal "+target, f.call(t, "GET", target, "", "", nil, nil))
	}

	// Watch history and prefs are kept and come back when access is restored.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO user_libraries (user_id, library_id) VALUES (?, ?)`, f.noor.ID, f.visLib)
		return err
	})
	if rec := f.call(t, "GET", rawURL, "", "", nil, nil); rec.Code != 200 {
		t.Fatalf("after restore raw: %d", rec.Code)
	}
	var item struct {
		State *stateBody `json:"state"`
	}
	if rec := f.call(t, "GET", Prefix+"/items/"+s64(f.visMovie, 10), f.noorToken, "", nil, &item); rec.Code != 200 || item.State == nil || item.State.PositionMS != 300000 {
		t.Errorf("watch history after restore: %d %+v", rec.Code, item.State)
	}
}

// TestNewLibraryVisibility checks that a library added later is visible to a
// person on all libraries and hidden from one on a picked list.
func TestNewLibraryVisibility(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()

	allUser := f.person(t, "sam", false)
	allToken := f.token(t, allUser, "sam-phone", model.ScopeFull)

	added, err := f.db.CreateLibrary(ctx, "Fresh Shelf", "movies", "default", []string{filepath.Join(t.TempDir(), "fresh")}, 1)
	if err != nil {
		t.Fatal(err)
	}

	var samLibs, noorLibs struct {
		Libraries []libraryBody `json:"libraries"`
	}
	if rec := f.call(t, "GET", Prefix+"/libraries", allToken, "", nil, &samLibs); rec.Code != 200 {
		t.Fatalf("sam GET /libraries: %d", rec.Code)
	}
	foundSam := false
	for _, l := range samLibs.Libraries {
		if l.ID == added.ID {
			foundSam = true
		}
	}
	if !foundSam {
		t.Errorf("person on all libraries did not see newly created library %d: %+v", added.ID, samLibs.Libraries)
	}

	if rec := f.call(t, "GET", Prefix+"/libraries", f.noorToken, "", nil, &noorLibs); rec.Code != 200 {
		t.Fatalf("noor GET /libraries: %d", rec.Code)
	}
	for _, l := range noorLibs.Libraries {
		if l.ID == added.ID {
			t.Errorf("person on picked list saw newly created library %d", added.ID)
		}
	}
}

// TestCrossLibraryForeignFileAPI checks that when a visible item is linked to
// a file whose folder is in a hidden library, the item's card play and file
// list omit that file and direct file requests return 404.
func TestCrossLibraryForeignFileAPI(t *testing.T) {
	f := newAccessFixture(t)
	s64 := strconv.FormatInt

	// Link a second file whose root is in hidLib onto the visible movie visMovie.
	foreignFileID := int64(77399)
	execSQL(t, f.path, func(tx *sql.Tx) error {
		if _, err := tx.Exec(
			`INSERT INTO files (id, root_id, rel_path, kind, size, mtime_ns, fingerprint, first_seen_at, container, duration_ms, bit_rate, probe_version, probed_at)
			 VALUES (?, 77111, 'Foreign Move (2021).mkv', 'video', 49, 1, 'fp-foreign', 1, 'matroska', 6000000, 1000000, 1, 1)`,
			foreignFileID); err != nil {
			return err
		}
		// Replace visFile with foreignFileID on visMovie so card play would point at foreignFileID if unchecked.
		if _, err := tx.Exec(`DELETE FROM item_files WHERE item_id = ?`, f.visMovie); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO item_files (item_id, file_id) VALUES (?, ?)`, f.visMovie, foreignFileID); err != nil {
			return err
		}
		return nil
	})

	// Admin sees the foreign file on the item detail and card.
	var adminDetail struct {
		Play  *db.Play   `json:"play"`
		Files []fileBody `json:"files"`
	}
	if rec := f.call(t, "GET", Prefix+"/items/"+s64(f.visMovie, 10), f.adaToken, "", nil, &adminDetail); rec.Code != 200 || len(adminDetail.Files) != 1 || adminDetail.Play == nil || adminDetail.Play.FileID != foreignFileID {
		t.Fatalf("admin detail: %d play=%+v files=%+v", rec.Code, adminDetail.Play, adminDetail.Files)
	}

	// Noor sees the item, with no foreign file in play or files.
	var noorDetail struct {
		Play  *db.Play   `json:"play"`
		Files []fileBody `json:"files"`
	}
	rec := f.call(t, "GET", Prefix+"/items/"+s64(f.visMovie, 10), f.noorToken, "", nil, &noorDetail)
	if rec.Code != 200 {
		t.Fatalf("noor detail: %d %s", rec.Code, rec.Body.String())
	}
	if noorDetail.Play != nil || len(noorDetail.Files) != 0 {
		t.Errorf("noor saw foreign file: play=%+v files=%+v", noorDetail.Play, noorDetail.Files)
	}
	if strings.Contains(rec.Body.String(), s64(foreignFileID, 10)) {
		t.Errorf("noor detail body leaked foreign file id %d: %s", foreignFileID, rec.Body.String())
	}

	// Direct file and media requests for the foreign file return 404.
	f.assertNotFound(t, "foreign file detail", f.call(t, "GET", Prefix+"/files/"+s64(foreignFileID, 10), f.noorToken, "", nil, nil))
	f.assertNotFound(t, "foreign file raw", f.call(t, "GET", Prefix+"/files/"+s64(foreignFileID, 10)+"/raw", f.noorToken, "", nil, nil))
}

// TestSearchAndGenresFilteredBeforeLimit ensures /search applies library
// filtering before its limit so hidden matches do not crowd out visible ones.
func TestSearchAndGenresFilteredBeforeLimit(t *testing.T) {
	f := newAccessFixture(t)

	// Add 5 hidden movies matching "Beacon" (sorted before "Beacon Z Visible") and 1 visible movie.
	execSQL(t, f.path, func(tx *sql.Tx) error {
		seq, err := nextSeqSQL(tx)
		if err != nil {
			return err
		}
		for i := 1; i <= 5; i++ {
			id := 77600 + int64(i)
			title := "Beacon A" + strconv.Itoa(i)
			if _, err := tx.Exec(
				`INSERT INTO items (id, library_id, type, title, sort_title, year, added_at, updated_seq)
				 VALUES (?, ?, 'movie', ?, ?, 2020, 1, ?)`,
				id, f.hidLib, title, strings.ToLower(title), seq); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO items_fts (rowid, title, original_title, aliases) VALUES (?, ?, '', '')`, id, title); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(
			`INSERT INTO items (id, library_id, type, title, sort_title, year, added_at, updated_seq)
			 VALUES (601, ?, 'movie', 'Beacon Z Visible', 'beacon z visible', 2020, 1, ?)`,
			f.visLib, seq); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO items_fts (rowid, title, original_title, aliases) VALUES (601, 'Beacon Z Visible', '', '')`); err != nil {
			return err
		}
		return nil
	})

	var out struct {
		Items []cardBody `json:"items"`
	}
	rec := f.call(t, "GET", Prefix+"/search?q=Beacon&limit=1", f.noorToken, "", nil, &out)
	if rec.Code != 200 || len(out.Items) != 1 || out.Items[0].Title != "Beacon Z Visible" {
		t.Fatalf("GET /search?q=Beacon&limit=1: %d %+v", rec.Code, out.Items)
	}
}
