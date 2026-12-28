// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/play"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// TestAdminUsersLibraryAccess covers GET/POST/PATCH /admin/users with the
// "libraries" field: defaults, picked lists, empty list, validation, atomic
// rollback on bad library id, stored-list retention across admin toggles,
// access_gen increments and ETag invalidation.
func TestAdminUsersLibraryAccess(t *testing.T) {
	f := newAccessFixture(t)
	e1 := f.start(t)
	s64 := strconv.FormatInt

	// 1. GET /admin/users reports null for all-libraries users and sorted ids for picked-list users.
	var usersResp struct {
		Users []adminUserBody `json:"users"`
	}
	if rec := f.call(t, "GET", Prefix+"/admin/users", f.adaToken, "", nil, &usersResp); rec.Code != 200 {
		t.Fatalf("GET /admin/users: %d %s", rec.Code, rec.Body.String())
	}
	byName := map[string]adminUserBody{}
	for _, u := range usersResp.Users {
		byName[u.Name] = u
	}
	if byName["ada"].Libraries != nil {
		t.Errorf("ada libraries = %v, want nil", byName["ada"].Libraries)
	}
	if !slices.Equal(byName["noor"].Libraries, []int64{f.visLib, f.visVideosLib}) {
		t.Errorf("noor libraries = %v, want [%d %d]", byName["noor"].Libraries, f.visLib, f.visVideosLib)
	}

	// 2. POST /admin/users: omitted -> null, null -> null, [ids] -> limited from first moment, [] -> none.
	type createdUser struct {
		ID        int64   `json:"id"`
		Name      string  `json:"name"`
		IsAdmin   bool    `json:"is_admin"`
		Libraries []int64 `json:"libraries"`
	}
	var uOmitted, uNull, uPicked, uEmpty createdUser
	if rec := f.call(t, "POST", Prefix+"/admin/users", f.adaToken, "", map[string]any{"name": "omitted"}, &uOmitted); rec.Code != 201 || uOmitted.Libraries != nil {
		t.Fatalf("POST omitted: %d %+v", rec.Code, uOmitted)
	}
	if rec := f.call(t, "POST", Prefix+"/admin/users", f.adaToken, "", map[string]any{"name": "allnull", "libraries": nil}, &uNull); rec.Code != 201 || uNull.Libraries != nil {
		t.Fatalf("POST null: %d %+v", rec.Code, uNull)
	}
	if rec := f.call(t, "POST", Prefix+"/admin/users", f.adaToken, "", map[string]any{"name": "picked", "libraries": []int64{f.visLib, f.visLib}}, &uPicked); rec.Code != 201 || !slices.Equal(uPicked.Libraries, []int64{f.visLib}) {
		t.Fatalf("POST picked: %d %+v", rec.Code, uPicked)
	}
	if rec := f.call(t, "POST", Prefix+"/admin/users", f.adaToken, "", map[string]any{"name": "empty", "libraries": []int64{}}, &uEmpty); rec.Code != 201 || uEmpty.Libraries == nil || len(uEmpty.Libraries) != 0 {
		t.Fatalf("POST empty: %d %+v (nil=%v)", rec.Code, uEmpty, uEmpty.Libraries == nil)
	}

	// Verify picked user is limited from the very first moment and empty user sees 0 libraries.
	pickedTok := f.token(t, model.User{ID: uPicked.ID, Name: uPicked.Name}, "picked-dev", model.ScopeFull)
	emptyTok := f.token(t, model.User{ID: uEmpty.ID, Name: uEmpty.Name}, "empty-dev", model.ScopeFull)
	var libsOut struct {
		Libraries []libraryBody `json:"libraries"`
	}
	if rec := f.call(t, "GET", Prefix+"/libraries", pickedTok, "", nil, &libsOut); rec.Code != 200 || len(libsOut.Libraries) != 1 || libsOut.Libraries[0].ID != f.visLib {
		t.Fatalf("picked GET /libraries: %d %+v", rec.Code, libsOut.Libraries)
	}
	if rec := f.call(t, "GET", Prefix+"/libraries", emptyTok, "", nil, &libsOut); rec.Code != 200 || len(libsOut.Libraries) != 0 {
		t.Fatalf("empty GET /libraries: %d %+v", rec.Code, libsOut.Libraries)
	}

	// POST invalid libraries -> 400 and user is not created.
	for _, bad := range []any{[]int64{999999}, []int64{0}, []int64{-5}, []any{nil}, "all", 123, true, map[string]any{}} {
		var e apiError
		rec := f.call(t, "POST", Prefix+"/admin/users", f.adaToken, "", map[string]any{"name": "baduser", "libraries": bad}, &e)
		if rec.Code != 400 || e.Error.Code != "bad_request" {
			t.Errorf("POST libraries=%#v: got %d %+v, want 400 bad_request", bad, rec.Code, e)
		}
	}

	// 3. PATCH /admin/users/{id}: atomic rollback when libraries has a nonexistent id.
	var e apiError
	rec := f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{
		"name":      "noor-renamed",
		"is_admin":  true,
		"libraries": []int64{f.visLib, 999999},
	}, &e)
	if rec.Code != 400 || e.Error.Code != "bad_request" {
		t.Fatalf("PATCH bad library id: %d %+v", rec.Code, e)
	}
	// Confirm nothing changed (name, is_admin, libraries all unchanged).
	f.call(t, "GET", Prefix+"/admin/users", f.adaToken, "", nil, &usersResp)
	for _, u := range usersResp.Users {
		if u.ID == f.noor.ID {
			if u.Name != "noor" || u.IsAdmin || !slices.Equal(u.Libraries, []int64{f.visLib, f.visVideosLib}) {
				t.Fatalf("PATCH bad library was not atomic: %+v", u)
			}
		}
	}

	// 4. Capture ETag and change-feed epoch for noor before changing access.
	itemRec := f.call(t, "GET", Prefix+"/items/"+s64(f.visMovie, 10), f.noorToken, "", nil, nil)
	if itemRec.Code != 200 {
		t.Fatalf("GET visible item: %d", itemRec.Code)
	}
	etagBefore := itemRec.Header().Get("ETag")
	req304 := httptest.NewRequest("GET", Prefix+"/items/"+s64(f.visMovie, 10), nil)
	req304.Header.Set("Authorization", "Bearer "+f.noorToken)
	req304.Header.Set("If-None-Match", etagBefore)
	rec304 := httptest.NewRecorder()
	f.Handler().ServeHTTP(rec304, req304)
	if rec304.Code != 304 {
		t.Fatalf("expected 304 before access change, got %d", rec304.Code)
	}

	p0 := f.changes(t, f.noorToken, 0, "", 500)
	if p0.Epoch != e1.ID {
		t.Fatalf("initial epoch = %q, want %q", p0.Epoch, e1.ID)
	}

	// PATCH with same effective set in reverse order -> NO access_gen bump!
	var patched adminUserBody
	rec = f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{
		"libraries": []int64{f.visVideosLib, f.visLib},
	}, &patched)
	if rec.Code != 200 || !slices.Equal(patched.Libraries, []int64{f.visLib, f.visVideosLib}) {
		t.Fatalf("PATCH same set: %d %+v", rec.Code, patched)
	}
	if pSame := f.changes(t, f.noorToken, p0.Upto, p0.Epoch, 500); pSame.Reset || pSame.Epoch != e1.ID {
		t.Errorf("same set unexpectedly bumped access_gen: reset=%v epoch=%q", pSame.Reset, pSame.Epoch)
	}

	// PATCH omitting libraries (just rename) -> leaves libraries and access_gen untouched.
	rec = f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{"name": "Noor"}, &patched)
	if rec.Code != 200 || patched.Name != "Noor" || !slices.Equal(patched.Libraries, []int64{f.visLib, f.visVideosLib}) {
		t.Fatalf("PATCH rename: %d %+v", rec.Code, patched)
	}
	if pRen := f.changes(t, f.noorToken, p0.Upto, p0.Epoch, 500); pRen.Reset || pRen.Epoch != e1.ID {
		t.Errorf("rename unexpectedly bumped access_gen: reset=%v epoch=%q", pRen.Reset, pRen.Epoch)
	}

	// 5. PATCH expanding libraries -> bumps access_gen AND expires cached ETag!
	rec = f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{
		"libraries": []int64{f.visLib, f.hidLib},
	}, &patched)
	if rec.Code != 200 || !slices.Equal(patched.Libraries, []int64{f.visLib, f.hidLib}) {
		t.Fatalf("PATCH expand: %d %+v", rec.Code, patched)
	}
	recAfter := httptest.NewRecorder()
	f.Handler().ServeHTTP(recAfter, req304)
	if recAfter.Code != 200 || recAfter.Header().Get("ETag") == etagBefore {
		t.Errorf("ETag did not expire after access change: code=%d old=%q new=%q", recAfter.Code, etagBefore, recAfter.Header().Get("ETag"))
	}
	p1 := f.changes(t, f.noorToken, p0.Upto, p0.Epoch, 500)
	if !p1.Reset || p1.Epoch != e1.ID+".1" {
		t.Fatalf("after PATCH expand: reset=%v epoch=%q want true, %q", p1.Reset, p1.Epoch, e1.ID+".1")
	}

	// 6. Stored list is kept while a person is an admin and has no effect then.
	// Promote limited person (libraries=[visLib, hidLib]) to admin -> sees ALL libraries, access_gen -> 2, stored list kept.
	rec = f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{"is_admin": true}, &patched)
	if rec.Code != 200 || !patched.IsAdmin || !slices.Equal(patched.Libraries, []int64{f.visLib, f.hidLib}) {
		t.Fatalf("promote limited user: %d %+v", rec.Code, patched)
	}
	// As admin, noor now sees all 4 libraries including hidVideosLib!
	if rec := f.call(t, "GET", Prefix+"/libraries", f.noorToken, "", nil, &libsOut); rec.Code != 200 || len(libsOut.Libraries) != 4 {
		t.Fatalf("promoted admin GET /libraries: %d len=%d, want 4", rec.Code, len(libsOut.Libraries))
	}
	p2 := f.changes(t, f.noorToken, 0, "", 500)
	if p2.Epoch != e1.ID+".2" {
		t.Fatalf("after promote: epoch=%q want %q", p2.Epoch, e1.ID+".2")
	}

	// Demote back to non-admin -> stored list [visLib, hidLib] takes effect again, access_gen -> 3!
	rec = f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{"is_admin": false}, &patched)
	if rec.Code != 200 || patched.IsAdmin || !slices.Equal(patched.Libraries, []int64{f.visLib, f.hidLib}) {
		t.Fatalf("demote back: %d %+v", rec.Code, patched)
	}
	if rec := f.call(t, "GET", Prefix+"/libraries", f.noorToken, "", nil, &libsOut); rec.Code != 200 || len(libsOut.Libraries) != 2 {
		t.Fatalf("demoted user GET /libraries: %d len=%d, want 2", rec.Code, len(libsOut.Libraries))
	}
	p3 := f.changes(t, f.noorToken, p2.Upto, p2.Epoch, 500)
	if !p3.Reset || p3.Epoch != e1.ID+".3" {
		t.Fatalf("after demote: reset=%v epoch=%q want true, %q", p3.Reset, p3.Epoch, e1.ID+".3")
	}

	// 7. PATCH libraries: [] -> none (access_gen -> 4), then libraries: null -> all (access_gen -> 5).
	rec = f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{"libraries": []int64{}}, &patched)
	if rec.Code != 200 || patched.Libraries == nil || len(patched.Libraries) != 0 {
		t.Fatalf("PATCH empty: %d %+v", rec.Code, patched)
	}
	if rec := f.call(t, "GET", Prefix+"/libraries", f.noorToken, "", nil, &libsOut); rec.Code != 200 || len(libsOut.Libraries) != 0 {
		t.Fatalf("empty GET /libraries: %d len=%d, want 0", rec.Code, len(libsOut.Libraries))
	}
	rec = f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{"libraries": nil}, &patched)
	if rec.Code != 200 || patched.Libraries != nil {
		t.Fatalf("PATCH null: %d %+v", rec.Code, patched)
	}
	if rec := f.call(t, "GET", Prefix+"/libraries", f.noorToken, "", nil, &libsOut); rec.Code != 200 || len(libsOut.Libraries) != 4 {
		t.Fatalf("all GET /libraries: %d len=%d, want 4", rec.Code, len(libsOut.Libraries))
	}
}

// TestRemovingAccessStopsDirectWarmup checks (without needing ffmpeg) that
// revoking library access via PATCH /admin/users/{id} immediately stops a
// direct-play warm-up held for a file in the removed library while leaving a
// warm-up for a still-visible library untouched.
func TestRemovingAccessStopsDirectWarmup(t *testing.T) {
	f := newAccessFixture(t)
	g := &countGate{}
	f.Server.gate = g
	f.Server.prepareHold = 30 * time.Second
	s64 := strconv.FormatInt

	// Prepare a direct-play warm-up on visFile (in visLib) as noor.
	if rec := f.call(t, "POST", Prefix+"/files/"+s64(f.visFile, 10)+"/prepare", f.noorToken, "", map[string]any{"mode": "direct"}, nil); rec.Code != 204 {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body.String())
	}
	if g.held() != 1 {
		t.Fatalf("gate held %d times, want 1", g.held())
	}

	// Removing visVideosLib (NOT visLib) leaves the warm-up running.
	if rec := f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{"libraries": []int64{f.visLib}}, nil); rec.Code != 200 {
		t.Fatalf("PATCH keeping visLib: %d", rec.Code)
	}
	if g.held() != 1 {
		t.Fatalf("warm-up for still-visible library was stopped! gate held %d", g.held())
	}

	// Removing visLib immediately stops the warm-up and releases the gate.
	if rec := f.call(t, "PATCH", Prefix+"/admin/users/"+s64(f.noor.ID, 10), f.adaToken, "", map[string]any{"libraries": []int64{}}, nil); rec.Code != 200 {
		t.Fatalf("PATCH removing visLib: %d", rec.Code)
	}
	if g.held() != 0 {
		t.Fatalf("warm-up for removed library was not stopped! gate held %d", g.held())
	}
}

// TestRemovingAccessStopsRunningStreamsAndWarmups uses real ffmpeg to verify
// that revoking library access via PATCH /admin/users/{id} immediately stops:
//   - a running transcode (/transcode.mkv)
//   - a running stream copy (/video.mp4?v=copy)
//   - a held transcode warm-up (POST /files/{id}/prepare)
//
// while leaving streams of another person (and streams of a still-visible
// library) running untouched.
func TestRemovingAccessStopsRunningStreamsAndWarmups(t *testing.T) {
	ffmpeg, _ := tm.Tools(t)
	b := newBrowse(t)
	// Make a longer film (60s) so streams stay running while we revoke access.
	longPath := filepath.Join(b.films, "Long Horizon (2024)", "Long Horizon (2024).mkv")
	os.MkdirAll(filepath.Dir(longPath), 0o755)
	tm.Make(t, longPath, tm.Join(
		[]string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=60"},
		tm.Tone("440", "60"),
		[]string{"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-pix_fmt", "yuv420p", "-c:a", "aac"})...)
	b.scanFilms(t)

	film := b.fileOf(t, "Long Horizon")

	res := play.Result{CheckedAt: time.Now(), Rows: []play.Row{{V: "h264", Depth: 8, How: "software", Works: true}}}
	enc := &fakeEncoders{res: res}
	tr := play.NewTranscoder(play.TranscoderConfig{FFmpeg: ffmpeg, Slots: 4, Log: b.logger}, enc)
	t.Cleanup(tr.Close)
	b.Server.encoders = enc
	b.Server.transcodes = tr
	b.Server.slots = 4

	// Create limited user noor with access to both Films (1) and Shows (2).
	noor := b.person(t, "noor", false)
	noorTok1 := b.testServer.token(t, noor, "tv-1", model.ScopeFull)
	noorTok2 := b.testServer.token(t, noor, "tv-2", model.ScopeFull)
	noorTok3 := b.testServer.token(t, noor, "tv-3", model.ScopeFull)
	if rec := b.call(t, "PATCH", Prefix+"/admin/users/"+idStr(noor.ID), b.token, "", map[string]any{"libraries": []int64{1, 2}}, nil); rec.Code != 200 {
		t.Fatalf("set initial libraries: %d %s", rec.Code, rec.Body.String())
	}

	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)

	openStream := func(tok, target string) (*http.Response, chan error) {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Fatalf("GET %s: %d %s", target, resp.StatusCode, body)
		}
		// Read first chunk to ensure stream is actively flowing.
		buf := make([]byte, 512)
		if _, err := io.ReadFull(resp.Body, buf); err != nil {
			resp.Body.Close()
			t.Fatalf("read first bytes of %s: %v", target, err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			done <- err
		}()
		return resp, done
	}

	// Start: (1) noor's transcode on Films, (2) noor's page stream copy on Films,
	// (3) noor's transcode warm-up on Films, and (4) ada's transcode on Films.
	_, transDone := openStream(noorTok1, Prefix+"/files/"+idStr(film.ID)+"/transcode.mkv?v=h264&max_h=180&session=t1")
	_, copyDone := openStream(noorTok2, Prefix+"/files/"+idStr(film.ID)+"/video.mp4?v=copy&session=c1")
	adaResp, adaDone := openStream(b.token, Prefix+"/files/"+idStr(film.ID)+"/transcode.mkv?v=h264&max_h=180&session=ada1")
	defer adaResp.Body.Close()

	var warmOut struct {
		Ticket string `json:"ticket"`
	}
	if rec := b.call(t, "POST", Prefix+"/files/"+idStr(film.ID)+"/prepare", noorTok3, "",
		map[string]any{"mode": "transcode", "v": "h264", "max_h": 180}, &warmOut); rec.Code != 200 || warmOut.Ticket == "" {
		t.Fatalf("prepare transcode: %d %s", rec.Code, rec.Body.String())
	}

	// Before revocation: 3 transcode slots used (noor transcode + ada transcode + noor warm-up), plus noor's page copy.
	if got := tr.Running(); got != 3 {
		t.Fatalf("running transcodes before revoke = %d, want 3", got)
	}

	// Revoke Films (1) from noor, keeping Shows (2).
	if rec := b.call(t, "PATCH", Prefix+"/admin/users/"+idStr(noor.ID), b.token, "", map[string]any{"libraries": []int64{2}}, nil); rec.Code != 200 {
		t.Fatalf("revoke Films: %d %s", rec.Code, rec.Body.String())
	}

	// Noor's transcode and page stream copy must stop promptly.
	var wg sync.WaitGroup
	wg.Add(2)
	for name, ch := range map[string]chan error{"transcode": transDone, "page copy": copyDone} {
		go func(name string, ch chan error) {
			defer wg.Done()
			select {
			case <-ch:
			case <-time.After(5 * time.Second):
				t.Errorf("noor's %s was not stopped after library access was revoked", name)
			}
		}(name, ch)
	}
	wg.Wait()

	// Wait for slots to settle: only ada's transcode (1 slot) should remain running!
	waitUntil(t, "noor's transcode and warm-up slots are freed", func() bool {
		return tr.Running() == 1
	})

	// Confirm ada's transcode is still running (did not terminate).
	select {
	case err := <-adaDone:
		t.Fatalf("ada's transcode unexpectedly ended: %v", err)
	default:
	}
	// Cleanly close ada's stream before returning.
	adaResp.Body.Close()
	<-adaDone
}
