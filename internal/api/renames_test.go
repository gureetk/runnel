// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/parse"
	"github.com/gureetk/runnel/internal/play"
)

// callHeaders is call with request headers, and a body that is sent as it is.
func (ts *testServer) callHeaders(t *testing.T, method, target, token string, header http.Header, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var payload io.Reader
	if body != nil {
		payload = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, payload)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	ts.Handler().ServeHTTP(rec, req)
	return rec
}

// marked is what a mark with ?return=previous answers.
type markedAnswer struct {
	Previous []previousEntry `json:"previous"`
	Seq      int64           `json:"seq"`
}

// otherDevice signs the fixture's person in again on another device, as
// the person's phone beside the TV.
func (b *browse) otherDevice(t *testing.T, device string) string {
	t.Helper()
	var a loginAnswer
	if rec := b.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", device), &a); rec.Code != 200 {
		t.Fatalf("sign in on %s: %d", device, rec.Code)
	}
	return a.Token
}

// report sends a paused report of an episode's file at a position, from a
// device: what another device's playback does to the state meanwhile.
func (b *browse) report(t *testing.T, token string, item cardBody, position int64) {
	t.Helper()
	d := b.detail(t, token, item.ID)
	body := map[string]any{"session": "other", "item_id": item.ID, "file_id": (*d.Files)[0].ID, "position_ms": position,
		"state": "paused", "mode": "direct", "audio_idx": 1, "sub_idx": nil}
	if rec := b.call(t, "POST", "/api/v1/progress", token, "", body, nil); rec.Code != 204 {
		t.Fatalf("progress: %d %s", rec.Code, rec.Body.String())
	}
}

// TestUndoSkipsWhatChangedSince: Undo that names the sequence value of the
// mark puts back every item but those whose state was written since, such as
// by another device's report, and says which it left (docs/04-api.md,
// section 7.7).
func TestUndoSkipsWhatChangedSince(t *testing.T) {
	b := newBrowse(t)
	eps := b.episodes(t)
	season := (*b.detail(t, b.token, b.series(t).ID).Seasons)[0]
	phone := b.otherDevice(t, "phone")

	var m markedAnswer
	if rec := b.call(t, "PUT", "/api/v1/items/"+idStr(season.ID)+"/played?return=previous", b.token, "", nil, &m); rec.Code != 200 {
		t.Fatalf("mark a season: %d", rec.Code)
	}
	latest, err := b.db.Seq(context.Background())
	if err != nil || len(m.Previous) != 2 || m.Seq == 0 || m.Seq != latest {
		t.Fatalf("the mark answered seq %d with %d entries, the sequence is at %d (%v)", m.Seq, len(m.Previous), latest, err)
	}

	// The phone reports a position on the second episode meanwhile.
	b.advance(time.Minute)
	b.report(t, phone, eps[1], 40_000)
	theirs := b.state(t, b.token, eps[1].ID)
	if theirs.PositionMS != 40_000 {
		t.Fatalf("the phone's report: %+v", theirs)
	}

	var undone struct {
		Skipped []int64 `json:"skipped"`
	}
	body := map[string]any{"if_seq": m.Seq, "states": m.Previous}
	if rec := b.call(t, "PUT", "/api/v1/items/state", b.token, "", body, &undone); rec.Code != 200 {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body.String())
	}
	if !slices.Equal(undone.Skipped, []int64{eps[1].ID}) {
		t.Fatalf("skipped %v, want the second episode", undone.Skipped)
	}
	if s := b.state(t, b.token, eps[0].ID); s != (stateBody{}) {
		t.Errorf("the first episode, which nobody touched, is put back: %+v", s)
	}
	if s := b.state(t, b.token, eps[1].ID); !sameJSON(s, theirs) {
		t.Errorf("the second episode keeps what the phone wrote: %+v, want %+v", s, theirs)
	}

	// Asked again with nothing changed since, every item goes back.
	var again markedAnswer
	b.call(t, "PUT", "/api/v1/items/"+idStr(eps[0].ID)+"/played?return=previous", b.token, "", nil, &again)
	var clean struct {
		Skipped []int64 `json:"skipped"`
	}
	if rec := b.call(t, "PUT", "/api/v1/items/state", b.token, "", map[string]any{"if_seq": again.Seq, "states": again.Previous}, &clean); rec.Code != 200 ||
		clean.Skipped == nil || len(clean.Skipped) != 0 {
		t.Fatalf("an undo of a mark that nothing followed: %d %s", rec.Code, rec.Body.String())
	}
	if s := b.state(t, b.token, eps[0].ID); s != (stateBody{}) {
		t.Errorf("put back: %+v", s)
	}

	// Without if_seq it is as it was: every state is written, and the
	// phone's report is lost.
	if rec := b.call(t, "PUT", "/api/v1/items/state", b.token, "", map[string]any{"states": m.Previous}, nil); rec.Code != 204 {
		t.Fatalf("a blind undo: %d", rec.Code)
	}
	if s := b.state(t, b.token, eps[1].ID); s.PositionMS != 0 || s.Played {
		t.Errorf("without if_seq the second episode is overwritten: %+v", s)
	}

	// A mark that changed nothing says where the sequence stands.
	var none markedAnswer
	b.call(t, "DELETE", "/api/v1/items/"+idStr(eps[0].ID)+"/played?return=previous", b.token, "", nil, &none)
	latest, _ = b.db.Seq(context.Background())
	if len(none.Previous) != 0 || none.Seq != latest {
		t.Errorf("a mark that changed nothing: %+v, the sequence is at %d", none, latest)
	}

	if rec := b.call(t, "PUT", "/api/v1/items/state", b.token, "", map[string]any{"if_seq": -1, "states": []any{}}, nil); rec.Code != 400 {
		t.Errorf("a negative if_seq: %d", rec.Code)
	}
}

// TestAMarkTakesAnIdempotencyKey: a retry of a mark gets the first answer,
// Undo and all, and marks nothing again (docs/04-api.md, section 7.7).
func TestAMarkTakesAnIdempotencyKey(t *testing.T) {
	b := newBrowse(t)
	eps := b.episodes(t)
	season := (*b.detail(t, b.token, b.series(t).ID).Seasons)[0]
	target := "/api/v1/items/" + idStr(season.ID) + "/played?return=previous"
	keyed := func(token, key, method, target string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		return b.callHeaders(t, method, target, token, http.Header{"Idempotency-Key": {key}}, body)
	}

	first := keyed(b.token, "mark-1", "PUT", target, nil)
	var m markedAnswer
	if err := json.Unmarshal(first.Body.Bytes(), &m); first.Code != 200 || err != nil || len(m.Previous) != 2 || first.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("the first request: %d %s", first.Code, first.Body.String())
	}
	// The answer was lost, and the client sends it again: the same answer,
	// and nothing is written.
	before, _ := b.db.Seq(context.Background())
	again := keyed(b.token, "mark-1", "PUT", target, nil)
	if again.Code != 200 || again.Body.String() != first.Body.String() || again.Header().Get("Idempotent-Replayed") != "true" ||
		again.Header().Get("Content-Type") != first.Header().Get("Content-Type") {
		t.Fatalf("the retry: %d %s %v", again.Code, again.Body.String(), again.Header())
	}
	if after, _ := b.db.Seq(context.Background()); after != before {
		t.Errorf("the retry took a sequence value: %d, then %d", before, after)
	}
	// Without a key the retry finds nothing to change, and has no Undo.
	var bare markedAnswer
	b.call(t, "PUT", target, b.token, "", nil, &bare)
	if len(bare.Previous) != 0 {
		t.Errorf("a retry without a key replaced %+v", bare.Previous)
	}

	// The same key for another request is refused, and so is the same
	// request of another person's key: keys are a person's.
	var e apiError
	if rec := keyed(b.token, "mark-1", "PUT", "/api/v1/items/"+idStr(eps[2].ID)+"/played?return=previous", nil); rec.Code != 409 {
		t.Errorf("another request under the key: %d %s", rec.Code, rec.Body.String())
	} else if json.Unmarshal(rec.Body.Bytes(), &e); e.Error.Code != "conflict" {
		t.Errorf("another request under the key: %+v", e)
	}
	b.addUser(t, "bo", "battery staple", false)
	var bo loginAnswer
	b.call(t, "POST", "/api/v1/auth/login", "", "", login("bo", "battery staple", "d3"), &bo)
	if rec := keyed(bo.Token, "mark-1", "PUT", target, nil); rec.Code != 200 || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("another person's first request under the same key: %d %v", rec.Code, rec.Header())
	}

	// The batch call keeps its body in the print: another list of ids is
	// another request.
	ids := func(ids ...int64) []byte { return mustJSON(map[string]any{"ids": ids}) }
	one := keyed(b.token, "batch-1", "PUT", "/api/v1/items/played?return=previous", ids(eps[2].ID))
	if one.Code != 200 || keyed(b.token, "batch-1", "PUT", "/api/v1/items/played?return=previous", ids(eps[2].ID)).Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("the batch call and its retry: %d %s", one.Code, one.Body.String())
	}
	if rec := keyed(b.token, "batch-1", "PUT", "/api/v1/items/played?return=previous", ids(eps[3].ID)); rec.Code != 409 {
		t.Errorf("the same key for other ids: %d", rec.Code)
	}

	// An answer that was not a success is not kept: the key is free to be
	// tried again.
	if rec := keyed(b.token, "mark-2", "PUT", "/api/v1/items/99999/played", nil); rec.Code != 404 {
		t.Fatalf("a mark of nothing: %d", rec.Code)
	}
	if rec := keyed(b.token, "mark-2", "PUT", "/api/v1/items/"+idStr(eps[3].ID)+"/played", nil); rec.Code != 204 || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("the key after a failure: %d", rec.Code)
	}
	// A 204 is kept too.
	if rec := keyed(b.token, "mark-2", "PUT", "/api/v1/items/"+idStr(eps[3].ID)+"/played", nil); rec.Code != 204 || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("the retry of a 204: %d %v", rec.Code, rec.Header())
	}

	// A replayed 204 has no Content-Type, as the first had none.
	if rec := keyed(b.token, "mark-2", "PUT", "/api/v1/items/"+idStr(eps[3].ID)+"/played", nil); rec.Header()["Content-Type"] != nil {
		t.Errorf("a replayed 204 has a Content-Type: %q", rec.Header()["Content-Type"])
	}
	// A DELETE has no body, and one that is sent is not read: a retry with
	// another is the same request.
	del := "/api/v1/items/" + idStr(eps[3].ID) + "/played"
	if rec := keyed(b.token, "unmark-1", "DELETE", del, nil); rec.Code != 204 || rec.Header()["Content-Type"] != nil {
		t.Fatalf("the first DELETE: %d %v", rec.Code, rec.Header())
	}
	for _, body := range [][]byte{[]byte("{}"), []byte(strings.Repeat("x", bodyLimit+1))} {
		if rec := keyed(b.token, "unmark-1", "DELETE", del, body); rec.Code != 204 || rec.Header().Get("Idempotent-Replayed") != "true" ||
			rec.Header()["Content-Type"] != nil {
			t.Errorf("a DELETE retried with a body of %d bytes: %d %v", len(body), rec.Code, rec.Header())
		}
	}

	// Ten minutes later the key is forgotten.
	b.advance(idempotencyLife + time.Second)
	if rec := keyed(b.token, "mark-1", "PUT", target, nil); rec.Code != 200 || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("a key after its time: %d %v", rec.Code, rec.Header())
	}

	// A key is once, and 1 to 100 visible characters. A call that takes no
	// key does not look.
	for _, bad := range [][]string{{""}, {strings.Repeat("k", 101)}, {"two words"}, {"tab\tbed"}, {"one", "two"}, {"é"}} {
		if rec := b.callHeaders(t, "PUT", target, b.token, http.Header{"Idempotency-Key": bad}, nil); rec.Code != 400 {
			t.Errorf("Idempotency-Key %q: %d, want 400", bad, rec.Code)
		}
	}
	if rec := keyed(b.token, strings.Repeat("k", 100), "PUT", target, nil); rec.Code != 200 {
		t.Errorf("a key of 100 characters: %d", rec.Code)
	}
	if rec := b.callHeaders(t, "GET", "/api/v1/home", b.token, http.Header{"Idempotency-Key": {""}}, nil); rec.Code != 200 {
		t.Errorf("a call without keys ignores the header: %d", rec.Code)
	}
}

// TestIdempotencyKeepsLittle: the answers kept are few, small and short.
func TestIdempotencyKeepsLittle(t *testing.T) {
	var ik idempotency
	now := time.Unix(1_800_000_000, 0)
	answer := func(n int) *recorder {
		rec := &recorder{ResponseWriter: httptest.NewRecorder()}
		rec.WriteHeader(200)
		rec.Write(bytes.Repeat([]byte("x"), n))
		return rec
	}
	var print [32]byte

	// Many keys: no more than idempotencyEntries are kept.
	for i := range 3 * idempotencyEntries {
		e, first := ik.begin(idemKey{1, "k" + idStr(int64(i))}, print, now)
		if !first {
			t.Fatalf("key %d was kept already", i)
		}
		ik.finish(e, answer(10))
	}
	if len(ik.by) != idempotencyEntries || len(ik.order) != idempotencyEntries {
		t.Errorf("%d keys and %d in order, want %d", len(ik.by), len(ik.order), idempotencyEntries)
	}
	if _, first := ik.begin(idemKey{1, "k0"}, print, now); !first {
		t.Error("the oldest key is still kept")
	}

	// Large answers: the total stays under idempotencyTotal, and an answer
	// over idempotencyAnswer is not kept at all.
	ik = idempotency{}
	for i := range 20 {
		e, _ := ik.begin(idemKey{1, "big" + idStr(int64(i))}, print, now)
		ik.finish(e, answer(idempotencyAnswer))
		if ik.bytes > idempotencyTotal {
			t.Fatalf("%d bytes kept after %d answers", ik.bytes, i+1)
		}
	}
	if ik.bytes < idempotencyTotal/2 {
		t.Errorf("only %d bytes are kept", ik.bytes)
	}
	e, _ := ik.begin(idemKey{1, "huge"}, print, now)
	ik.finish(e, answer(idempotencyAnswer+1))
	if e.ok || ik.by[e.id] != nil {
		t.Error("an answer over the largest is kept")
	}

	// Time: an entry older than idempotencyLife goes at the next request.
	e, _ = ik.begin(idemKey{2, "old"}, print, now)
	ik.finish(e, answer(5))
	if _, first := ik.begin(idemKey{2, "old"}, print, now.Add(idempotencyLife)); first {
		t.Error("forgotten at exactly its life")
	}
	if _, first := ik.begin(idemKey{2, "old"}, print, now.Add(idempotencyLife+time.Second)); !first {
		t.Error("kept after its life")
	}

	// A request that waits on the first is let go when it finishes, and one
	// that failed leaves nothing for it.
	ik = idempotency{}
	e, first := ik.begin(idemKey{3, "w"}, print, now)
	second, secondFirst := ik.begin(idemKey{3, "w"}, print, now)
	if !first || secondFirst || second != e {
		t.Fatal("the second request does not wait on the first")
	}
	select {
	case <-e.done:
		t.Fatal("done before the first finished")
	default:
	}
	ik.finish(e, nil)
	<-e.done
	if e.ok || len(ik.by) != 0 {
		t.Errorf("a request that did not finish left %d keys, ok %v", len(ik.by), e.ok)
	}
}

// TestABodyHasALimit: a body over the limit of its call is 413 with the
// code too_large, whether it was announced or not, and the calls that need
// no token take only a few kilobytes (docs/04-api.md, section 1).
func TestABodyHasALimit(t *testing.T) {
	ts := newTestServer(t)
	token := ts.signIn(t, "ada", true, "d")
	filler := func(n int) []byte {
		return []byte(`{"name": "` + strings.Repeat("a", n) + `"}`)
	}
	send := func(method, target, token string, body []byte, announced bool) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, target, bytes.NewReader(body))
		if !announced {
			req.ContentLength = -1
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		ts.Handler().ServeHTTP(rec, req)
		var e apiError
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return rec.Code, e.Error.Code
	}

	for _, announced := range []bool{true, false} {
		for _, c := range []struct {
			method, target, token string
			over, within          int
		}{
			{"POST", "/api/v1/auth/login", "", bodyLimitSmall, 1000},
			{"POST", "/api/v1/setup", "", bodyLimitSmall, 1000},
			{"POST", "/api/v1/auth/pair/start", "", bodyLimitSmall, 1000},
			{"POST", "/api/v1/auth/pair/poll", "", bodyLimitSmall, 1000},
			{"PATCH", "/api/v1/admin/settings", token, bodyLimit, 1000},
			{"PUT", "/api/v1/items/played", token, bodyLimit, 1000},
			{"PUT", "/api/v1/items/state", token, bodyLimitUndo, 1000},
		} {
			if code, e := send(c.method, c.target, c.token, filler(c.over), announced); code != 413 || e != "too_large" {
				t.Errorf("%s %s with %d bytes, announced %v: %d %q, want 413 too_large", c.method, c.target, c.over, announced, code, e)
			}
			// A body of the call's size is read, and found wrong in the
			// call's own way.
			if code, e := send(c.method, c.target, c.token, filler(c.within), announced); code == 413 || e == "too_large" {
				t.Errorf("%s %s with %d bytes, announced %v: %d %q", c.method, c.target, c.within, announced, code, e)
			}
		}
	}
	// A password of a few kilobytes still signs in.
	good := login("ada", strings.Repeat("p", 3000), "d9")
	if code, _ := send("POST", "/api/v1/auth/login", "", mustJSON(good), true); code != 401 {
		t.Errorf("a long password: %d, want 401 wrong_login", code)
	}
	// A call without a body does not look at one.
	if code, _ := send("GET", "/api/v1/home", token, filler(bodyLimit*2), true); code != 200 {
		t.Errorf("GET with a body: %d", code)
	}
}

// TestABooleanIsTrueOrFalse: in a query, as in a body, a boolean is true or
// false and nothing else (docs/04-api.md, section 1).
func TestABooleanIsTrueOrFalse(t *testing.T) {
	b := newBrowse(t)
	ts := b.testServer
	get := func(target, token string) int {
		t.Helper()
		return b.call(t, "GET", target, token, "", nil, nil).Code
	}
	for _, c := range []struct {
		target string
		want   int
	}{
		{"/api/v1/items?list=true", 200},
		{"/api/v1/items?list=false&library=1", 200},
		{"/api/v1/items?list=false", 400}, // no library, no list: nothing to list
		{"/api/v1/items?list=1", 400},
		{"/api/v1/items?list=", 400},
		{"/api/v1/items?list=TRUE", 400},
		{"/api/v1/items?list=true&library=1", 400},
		{"/api/v1/items?library=1&played=true", 200},
		{"/api/v1/items?library=1&played=false", 200},
		{"/api/v1/items?library=1&played=0", 400},
		{"/api/v1/items?library=1&played=yes", 400},
		{"/api/v1/items/letters?list=true", 200},
		{"/api/v1/items/letters?list=1", 400},
	} {
		if got := get(c.target, b.token); got != c.want {
			t.Errorf("GET %s: %d, want %d", c.target, got, c.want)
		}
	}
	admin := ts.adminToken
	for _, c := range []struct {
		target string
		want   int
	}{
		{"/api/v1/admin/parse-report?library=1&noted=true", 200},
		{"/api/v1/admin/parse-report?library=1&noted=false", 200},
		{"/api/v1/admin/parse-report?library=1&noted=1", 400},
		{"/api/v1/admin/parse-report?class=unnumbered", 200},
		{"/api/v1/admin/parse-report?class=other", 400},
		{"/api/v1/admin/import/jellyfin?full=1", 400},
		{"/api/v1/admin/import/jellyfin?full=true", 404}, // no import has run
		{"/api/v1/admin/import/jellyfin?full=false", 404},
		{"/api/v1/admin/import/jellyfin?other=true", 400},
	} {
		if got := b.call(t, "GET", c.target, admin, local, nil, nil).Code; got != c.want {
			t.Errorf("GET %s: %d, want %d", c.target, got, c.want)
		}
	}
	// A preview, and a write that says so, in a query as in a body.
	for _, c := range []struct {
		query string
		want  int
	}{{"dry_run=1", 400}, {"dry_run=", 400}, {"dry_run=yes", 400}} {
		series := b.series(t)
		if got := b.call(t, "PUT", "/api/v1/admin/items/"+idStr(series.ID)+"/match?"+c.query, admin, local, map[string]any{"provider": "none"}, nil).Code; got != c.want {
			t.Errorf("PUT match?%s: %d, want %d", c.query, got, c.want)
		}
	}
	// A transcode's fonts, in its address and in a prepare's body.
	q := func(s string) url.Values { v, _ := url.ParseQuery(s); return v }
	for _, c := range []struct {
		query string
		fonts bool
		ok    bool
	}{
		{"v=h264", true, true}, {"v=h264&fonts=true", true, true}, {"v=h264&fonts=false", false, true},
		{"v=h264&fonts=0", false, false}, {"v=h264&fonts=1", false, false}, {"v=h264&fonts=", false, false},
	} {
		target, msg := transcodeTarget(q(c.query), play.Source{}, nil)
		if (msg == "") != c.ok || (c.ok && target.Fonts != c.fonts) {
			t.Errorf("%s: fonts %v, %q", c.query, target.Fonts, msg)
		}
	}
	file := b.fileOf(t, "Paper Comets")
	for _, c := range []struct {
		fonts any
		want  int
	}{{false, 200}, {true, 200}, {1, 400}, {0, 400}, {"false", 400}} {
		code := b.call(t, "POST", "/api/v1/files/"+idStr(file.ID)+"/prepare", b.token, "", map[string]any{"mode": "transcode", "v": "h264", "fonts": c.fonts}, nil).Code
		if (code == 400) != (c.want == 400) {
			t.Errorf("prepare with fonts %v: %d, want %d", c.fonts, code, c.want)
		}
		b.advance(4 * time.Second) // a token starts one warm-up in three seconds
	}
}

// TestRenamedCalls: the calls under their new names, and the old names gone
// (docs/04-api.md, sections 3.3, 7.5, 7.7 and 7.8).
func TestRenamedCalls(t *testing.T) {
	b := newBrowse(t)
	series, eps := b.series(t), b.episodes(t)
	prefs := map[string]any{"audio_lang": "jpn", "sub_mode": "off"}

	// The prefs of a series are under /items.
	if rec := b.call(t, "PUT", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", prefs, nil); rec.Code != 204 {
		t.Fatalf("PUT /items/{id}/prefs: %d", rec.Code)
	}
	if rec := b.call(t, "PUT", "/api/v1/items/"+idStr(eps[0].ID)+"/prefs", b.token, "", prefs, nil); rec.Code != 404 {
		t.Errorf("the prefs of an episode: %d, want 404 for an id that is not a series", rec.Code)
	}
	if rec := b.call(t, "DELETE", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", nil, nil); rec.Code != 204 {
		t.Fatalf("DELETE /items/{id}/prefs: %d", rec.Code)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		var e apiError
		if rec := b.call(t, method, "/api/v1/series/"+idStr(series.ID)+"/prefs", b.token, "", prefs, &e); rec.Code != 404 || e.Error.Code != "not_found" {
			t.Errorf("%s /series/{id}/prefs: %d %+v, the name is gone", method, rec.Code, e)
		}
	}

	// Many items marked unplayed in a PUT, since a DELETE has no body, and
	// the DELETE of many is gone. A DELETE of one reads no body.
	b.call(t, "PUT", "/api/v1/items/played", b.token, "", map[string]any{"ids": []int64{eps[0].ID, eps[1].ID}}, nil)
	if !b.state(t, b.token, eps[0].ID).Played {
		t.Fatal("PUT /items/played does not mark")
	}
	var m markedAnswer
	if rec := b.call(t, "PUT", "/api/v1/items/played?return=previous", b.token, "", map[string]any{"ids": []int64{eps[0].ID}, "played": false}, &m); rec.Code != 200 ||
		len(m.Previous) != 1 || b.state(t, b.token, eps[0].ID).Played || !b.state(t, b.token, eps[1].ID).Played {
		t.Errorf("PUT /items/played with played false: %d %+v", rec.Code, m)
	}
	if rec := b.call(t, "PUT", "/api/v1/items/played", b.token, "", map[string]any{"ids": []int64{eps[0].ID}, "played": "no"}, nil); rec.Code != 400 {
		t.Errorf("played that is not a boolean: %d", rec.Code)
	}
	if rec := b.call(t, "DELETE", "/api/v1/items/played", b.token, "", map[string]any{"ids": []int64{eps[1].ID}}, nil); rec.Code != 404 || !b.state(t, b.token, eps[1].ID).Played {
		t.Errorf("DELETE /items/played: %d, and the item changed", rec.Code)
	}
	if rec := b.call(t, "DELETE", "/api/v1/items/"+idStr(eps[1].ID)+"/played", b.token, "", map[string]any{"ids": []int64{eps[0].ID}}, nil); rec.Code != 204 || b.state(t, b.token, eps[1].ID).Played {
		t.Errorf("DELETE of one: %d", rec.Code)
	}
}

// TestAnEpisodeCardNamesItsSeason: season_id on an episode's card, in a
// list, in the detail and in the feed, and on no other kind (docs/04-api.md,
// section 2.1).
func TestAnEpisodeCardNamesItsSeason(t *testing.T) {
	b := newBrowse(t)
	series := b.detail(t, b.token, b.series(t).ID)
	seasonOf := map[int]int64{} // season number -> id
	for _, s := range *series.Seasons {
		seasonOf[s.Season] = s.ID
	}
	if len(seasonOf) != 3 {
		t.Fatalf("seasons %+v", *series.Seasons)
	}

	for _, ep := range b.episodes(t) {
		if ep.SeasonID == nil || *ep.SeasonID != seasonOf[*ep.Season] {
			t.Errorf("S%dE%d in a list: season_id %v, want %d", *ep.Season, ep.Episode.N, ep.SeasonID, seasonOf[*ep.Season])
		}
		if d := b.detail(t, b.token, ep.ID); d.SeasonID == nil || *d.SeasonID != seasonOf[*ep.Season] {
			t.Errorf("S%dE%d's detail: season_id %v", *ep.Season, ep.Episode.N, d.SeasonID)
		}
		// The episodes of a season are the cards that name it.
		var page itemsPage
		b.call(t, "GET", "/api/v1/items?parent="+idStr(*ep.SeasonID), b.token, "", nil, &page)
		if !slices.ContainsFunc(page.Items, func(c cardBody) bool { return c.ID == ep.ID }) {
			t.Errorf("S%dE%d is not in the list of the season it names", *ep.Season, ep.Episode.N)
		}
	}

	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	b.call(t, "GET", "/api/v1/changes?since=0&limit=100", b.token, "", nil, &raw)
	counts := map[string]int{}
	for _, it := range raw.Items {
		var typ string
		_ = json.Unmarshal(it["type"], &typ)
		if _, has := it["season_id"]; has {
			counts[typ]++
		}
	}
	if len(counts) != 1 || counts["episode"] != 4 {
		t.Errorf("cards of the feed with season_id, by type: %v, want the four episodes only", counts)
	}
}

// TestTheParseReportNamesEveryClass: the message for a class that is none
// names each one the report has, "unnumbered" too.
func TestTheParseReportNamesEveryClass(t *testing.T) {
	b := newBrowse(t)
	var e apiError
	if rec := b.call(t, "GET", "/api/v1/admin/parse-report?class=other", b.adminToken, local, nil, &e); rec.Code != 400 {
		t.Fatalf("%d", rec.Code)
	}
	for _, class := range parse.Classes {
		if !strings.Contains(e.Error.Message, class) {
			t.Errorf("%q does not name %q", e.Error.Message, class)
		}
	}
}
