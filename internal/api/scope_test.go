// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/model"
)

// token signs a user in on a device, straight in the database, with a
// token of the scope given, and returns the token.
func (ts *testServer) token(t *testing.T, u model.User, device string, scope model.Scope) string {
	t.Helper()
	token, hash := auth.NewToken()
	if err := ts.db.ReplaceToken(context.Background(), u.ID, model.Device{ID: device, Name: device, Client: "runnel-test/0"},
		hash, scope, ts.now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	return token
}

// person makes a user straight in the database, with a password that no
// sign-in matches and that costs nothing to check, for tests that make
// many people and never sign in with a password.
func (ts *testServer) person(t *testing.T, name string, admin bool) model.User {
	t.Helper()
	u, err := ts.db.CreateUser(context.Background(), name, &model.Password{Hash: []byte("none"), Salt: []byte("salt"), Iter: 1}, admin, ts.now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// who a route takes: one of the wrappers of auth.go, or none.
type access int

const (
	anyone          access = iota // no token is asked for
	signedIn                      // a device's token of either scope, in the header
	signedInOrLocal               // the same, or the local admin token
	mediaAddress                  // a device's token of either scope in the header, or a media token as ?t=
	fullAdmin                     // an admin's full token, or the local admin token
	localAdminOnly                // the local admin token alone
)

// routeAccess says who each route takes that is not one of administration
// (docs/04-api.md, sections 1 and 3 to 7; D62). A route under /admin/ needs
// no line: it takes an admin's full token or the local admin token, and
// may be listed only to say that it takes the local one alone. Every
// other route needs a line, so that a route added later is not served to
// a playback token, or to a media token, before someone has said that it
// should be.
var routeAccess = map[string]access{
	"GET /server":           anyone,
	"POST /auth/login":      anyone,
	"POST /setup":           anyone,
	"POST /auth/pair/start": anyone,
	"POST /auth/pair/poll":  anyone,
	"GET /img/{key}/{w}":    anyone,
	"GET /healthz":          anyone,

	// Letting a device in: a playback token lets one in as its own person,
	// for playback, and the handler refuses it more (TestPairingGivesPlayback).
	"GET /auth/pair/{code}":   signedInOrLocal,
	"POST /auth/pair/approve": signedInOrLocal,

	// A person's own account and settings.
	"GET /auth/me":                           signedIn,
	"POST /auth/logout":                      signedIn,
	"POST /auth/media-token":                 signedIn,
	"PUT /auth/me/password":                  signedIn,
	"GET /auth/me/devices":                   signedIn,
	"DELETE /auth/me/devices/{id}":           signedIn,
	"GET /auth/me/prefs":                     signedIn,
	"PUT /auth/me/prefs":                     signedIn,
	"PUT /items/{id}/prefs":                  signedIn,
	"DELETE /items/{id}/prefs":               signedIn,
	"PUT /libraries/{id}/prefs":              signedIn,
	"DELETE /libraries/{id}/prefs":           signedIn,
	"GET /libraries":                         signedIn,
	"GET /items":                             signedIn,
	"GET /items/letters":                     signedIn,
	"GET /items/folders":                     signedIn,
	"GET /home":                              signedIn,
	"GET /home/pick":                         signedIn,
	"GET /search":                            signedIn,
	"GET /genres":                            signedIn,
	"GET /changes":                           signedIn,
	"GET /items/{id}":                        signedIn,
	"GET /people/{id}":                       signedIn,
	"GET /files/{id}":                        signedIn,
	"POST /files/{id}/prepare":               signedIn,
	"POST /progress":                         signedIn,
	"PUT /items/{id}/played":                 signedIn,
	"DELETE /items/{id}/played":              signedIn,
	"PUT /items/played":                      signedIn,
	"PUT /items/state":                       signedIn,
	"PUT /items/{id}/list":                   signedIn,
	"DELETE /items/{id}/list":                signedIn,
	"GET /files/{id}/raw":                    mediaAddress,
	"GET /files/{id}/transcode.mkv":          mediaAddress,
	"GET /files/{id}/external/{external_id}": mediaAddress,
	"GET /files/{id}/attachments/{idx}":      mediaAddress,
	"GET /files/{id}/subs/{name}":            mediaAddress,

	// What a later stage builds, behind the token as it will be.
	"GET /files/{id}/video.mp4":   mediaAddress,
	"GET /files/{id}/audio.mp4":   mediaAddress,
	"GET /files/{id}/sidecar.mkv": mediaAddress,

	"GET /admin/setup-code": localAdminOnly,
}

// refusal is why an answer refused its caller, as far as the token goes:
// "unauthorized" (no token, or one that is not taken here), "playback_only"
// (a playback token where a full one is needed), "forbidden" (not an
// admin, or not the local admin token), or "" for an answer that got past
// all three, whatever the handler then said.
func refusal(rec *httptest.ResponseRecorder) string {
	var e apiError
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	switch {
	case rec.Code == 401 && e.Error.Code == "unauthorized":
		return "unauthorized"
	case rec.Code == 403 && e.Error.Code == "playback_only":
		return "playback_only"
	case rec.Code == 403 && e.Error.Code == "forbidden":
		return "forbidden"
	case rec.Code == 401 && e.Error.Code == "":
		return "401 without a code"
	}
	return ""
}

// TestWhatEachTokenMayDo walks every route of the server, the ones a later
// stage builds among them, with each kind of token, and holds each answer
// to who the route takes (D62):
//
//   - a playback token is refused on every route of administration, with
//     playback_only, though its person is an admin;
//   - a device's token in an address is refused on every route, and so is
//     the local admin token there, and any token in a cookie;
//   - a media token works as ?t= on the GET routes under /files/{id}/, and
//     nowhere else, never in the header, never beside a second t, and not
//     once its device is signed out;
//   - the local admin token is taken from the server's own host only, and
//     not through a proxy.
//
// A route that has no line in routeAccess fails it.
func TestWhatEachTokenMayDo(t *testing.T) {
	first := newTestServer(t)
	patterns := append(slices.Clone(first.patterns), unbuilt...)
	if len(patterns) < 80 {
		t.Fatalf("only %d routes: is the route table still read?", len(patterns))
	}
	wildcard := regexp.MustCompile(`\{[^}/]+\}`)
	walked := map[string]bool{}
	for _, pattern := range patterns {
		method, path, _ := strings.Cut(pattern, " ")
		short := strings.TrimPrefix(path, Prefix)
		name := method + " " + short
		walked[name] = true
		who, listed := routeAccess[name]
		switch admin := strings.HasPrefix(short, "/admin/"); {
		case admin && !listed:
			who = fullAdmin
		case admin && who != localAdminOnly:
			t.Errorf("%s: a route of administration takes an admin's full token, and is listed only for the local admin token alone", name)
			continue
		case !listed:
			t.Errorf("%s: a route with no line in routeAccess. Say who it takes, and whether a playback token may call it (D62; docs/04-api.md, section 3.2)", name)
			continue
		}
		// A media token is good for the GET calls under /files/{id}/, and
		// those are the routes that take one.
		if under := method == "GET" && strings.HasPrefix(short, "/files/{id}/"); under != (who == mediaAddress) {
			t.Errorf("%s: a GET under /files/{id}/ is %v, and it takes a media token is %v", name, under, who == mediaAddress)
		}
		target := wildcard.ReplaceAllString(path, "1")
		t.Run(name, func(t *testing.T) { walkRoute(t, method, target, who) })
	}
	var gone []string
	for name := range routeAccess {
		if !walked[name] {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	for _, name := range gone {
		t.Errorf("%s: listed in routeAccess, and not a route any more", name)
	}
}

// walkRoute calls one route with each kind of token, on a server of its
// own, since a call that is served may change what the next would find.
func walkRoute(t *testing.T, method, target string, who access) {
	ts := newTestServer(t)
	// The first person and their device take the ids that the target
	// names, so that a call that is served acts on neither ada nor noor.
	other := ts.person(t, "first", true)
	ts.token(t, other, "first", model.ScopeFull)
	ada := ts.person(t, "ada", true)
	noor := ts.person(t, "noor", false)
	var (
		playback   = ts.token(t, ada, "tv", model.ScopePlayback)
		forMedia   = ts.token(t, ada, "player", model.ScopeFull)
		inAddress  = ts.token(t, ada, "address", model.ScopeFull)
		withHeader = ts.token(t, ada, "both", model.ScopeFull)
		notAdmin   = ts.token(t, noor, "phone", model.ScopeFull)
		notAdminTV = ts.token(t, noor, "noor's tv", model.ScopePlayback)
		full       = ts.token(t, ada, "laptop", model.ScopeFull)
		media      = ts.mediaToken(t, forMedia)
		signedOut  = ts.token(t, ada, "signed out", model.ScopeFull)
		ended      = ts.mediaToken(t, signedOut)
	)
	if rec := ts.call(t, "POST", "/api/v1/auth/logout", signedOut, "", nil, nil); rec.Code != 204 {
		t.Fatalf("sign a device out: %d", rec.Code)
	}
	const local = "127.0.0.1:40000"
	var body any
	if method != "GET" && method != "DELETE" {
		body = map[string]any{}
	}
	with := func(query string) string {
		if strings.Contains(target, "?") {
			return target + "&" + query
		}
		return target + "?" + query
	}
	check := func(what string, rec *httptest.ResponseRecorder, want ...string) {
		t.Helper()
		if got := refusal(rec); !slices.Contains(want, got) {
			t.Errorf("%s: %d %s, read as %q, want %q", what, rec.Code, strings.TrimSpace(rec.Body.String()), got, want)
		}
	}
	// sent is a call with more headers than ts.call sends.
	sent := func(method, target, token, from string, headers ...string) *httptest.ResponseRecorder {
		var payload io.Reader
		if body != nil {
			payload = strings.NewReader("{}")
		}
		req := httptest.NewRequest(method, target, payload)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if from != "" {
			req.RemoteAddr = from
		}
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		ts.Handler().ServeHTTP(rec, req)
		return rec
	}
	served, unauthorized := []string{""}, []string{"unauthorized"}
	pick := func(yes bool, a, b []string) []string {
		if yes {
			return a
		}
		return b
	}
	admin := who == fullAdmin || who == localAdminOnly

	check("without a token", ts.call(t, method, target, "", "", body, nil), pick(who == anyone, served, unauthorized)...)

	// A playback token, of an admin: everything a person does to browse
	// and to watch, and no call of administration.
	check("an admin's playback token", ts.call(t, method, target, playback, "", body, nil),
		pick(admin, []string{"playback_only"}, served)...)

	// A device's token in an address: refused wherever a token is asked
	// for, and with a good header too where an address is read at all.
	check("a device's token as ?t=", ts.call(t, method, with("t="+inAddress), "", "", body, nil),
		pick(who == anyone, served, unauthorized)...)
	if who == mediaAddress {
		check("a device's token as ?t=, with a good header", ts.call(t, method, with("t="+withHeader), withHeader, "", body, nil), unauthorized...)
	}

	// Nor the local admin token there, from the server's own host, and no
	// token in a cookie.
	check("the local admin token as ?t=", ts.call(t, method, with("t="+ts.adminToken), "", local, body, nil),
		pick(who == anyone, served, unauthorized)...)
	for name, cookie := range map[string]string{"a device's token": "t=" + inAddress, "a media token": "t=" + media,
		"a device's token under the header's name": "Authorization=Bearer%20" + inAddress} {
		check(name+" in a cookie", sent(method, target, "", "", "Cookie", cookie), pick(who == anyone, served, unauthorized)...)
	}

	// A media token: as ?t= on a media route, and nothing anywhere else.
	check("a media token as ?t=", ts.call(t, method, with("t="+media), "", "", body, nil),
		pick(who == anyone || who == mediaAddress, served, unauthorized)...)
	check("a media token in the header", ts.call(t, method, target, media, "", body, nil),
		pick(who == anyone, served, unauthorized)...)
	// One whose device is signed out is none, and an address takes one t:
	// a device's token is not served as a second.
	check("a media token of a device that is signed out", ts.call(t, method, with("t="+ended), "", "", body, nil),
		pick(who == anyone, served, unauthorized)...)
	check("a media token as ?t=, and a device's token as a second", ts.call(t, method, with("t="+media+"&t="+inAddress), "", "", body, nil),
		pick(who == anyone, served, unauthorized)...)
	if who == mediaAddress {
		check("a media token as ?t=, a device's token as a second, and a good header",
			ts.call(t, method, with("t="+media+"&t="+withHeader), withHeader, "", body, nil), unauthorized...)
		check("an empty ?t=, with a good header", ts.call(t, method, with("t="), withHeader, "", body, nil), unauthorized...)
		// A player asks with HEAD too. Its answer has no body to read a
		// code from, so only its status is held.
		if rec := sent("HEAD", with("t="+media), "", ""); rec.Code == 401 || rec.Code == 403 {
			t.Errorf("HEAD with a media token as ?t=: %d", rec.Code)
		}
		if rec := sent("HEAD", with("t="+inAddress), "", ""); rec.Code != 401 {
			t.Errorf("HEAD with a device's token as ?t=: %d, want 401", rec.Code)
		}
	}

	// The local admin token from another host, or passed on by a proxy.
	check("the local admin token from another host", ts.call(t, method, target, ts.adminToken, "192.0.2.50:40000", body, nil),
		pick(who == anyone, served, unauthorized)...)
	for _, header := range []string{"X-Forwarded-For", "Forwarded"} {
		check("the local admin token with "+header, sent(method, target, ts.adminToken, local, header, "for=192.0.2.1"),
			pick(who == anyone, served, unauthorized)...)
	}

	// A token of someone who is not an admin, of either scope: not an
	// admin comes first, whatever the token holds.
	check("a playback token, not an admin's", ts.call(t, method, target, notAdminTV, "", body, nil),
		pick(admin, []string{"forbidden"}, served)...)
	check("a full token, not an admin's", ts.call(t, method, target, notAdmin, "", body, nil),
		pick(admin, []string{"forbidden"}, served)...)

	// The two that every route of administration takes, last: a call that
	// is served may remove what the others stood on.
	check("an admin's full token", ts.call(t, method, target, full, "", body, nil),
		pick(who == localAdminOnly, []string{"forbidden"}, served)...)
	check("the local admin token", ts.call(t, method, target, ts.adminToken, local, body, nil),
		pick(who == signedIn || who == mediaAddress, unauthorized, served)...)
}

// pair starts a pairing for a device, has the approver approve it with the
// body's extra fields, and collects the token. It returns the approval's
// answer, and the sign-in when the approval was taken.
func (ts *testServer) pair(t *testing.T, device, approver, from string, extra map[string]any) (*httptest.ResponseRecorder, signedInBody) {
	t.Helper()
	// Three minutes on, so that the limits on pairings started, on codes
	// approved and on those that wait, as a refused one does for ten
	// minutes (docs/04-api.md, section 3.3), are not what a test meets.
	ts.advance(3 * time.Minute)
	p, code := ts.startPairing(t, "192.0.2.7:4000", device)
	if code != 200 {
		t.Fatalf("start a pairing for %s: %d", device, code)
	}
	body := map[string]any{"code": p.Code}
	for k, v := range extra {
		body[k] = v
	}
	rec := ts.call(t, "POST", "/api/v1/auth/pair/approve", approver, from, body, nil)
	var signed signedInBody
	poll := map[string]string{"code": p.Code, "secret": p.Secret}
	if rec.Code != 204 {
		// Refused: the device still waits, and nothing was given.
		if polled := ts.call(t, "POST", "/api/v1/auth/pair/poll", "", "", poll, nil); polled.Code != 202 {
			t.Errorf("%s after a refused approval: %d, want 202", device, polled.Code)
		}
		return rec, signed
	}
	if polled := ts.call(t, "POST", "/api/v1/auth/pair/poll", "", "", poll, &signed); polled.Code != 200 || signed.Token == "" {
		t.Fatalf("%s collects its token: %d %s", device, polled.Code, polled.Body.String())
	}
	return rec, signed
}

// TestPairingGivesPlayback: a paired device gets a playback token, unless
// the approver, from a full token, asks for a full one. No token gives out
// more than it holds: a playback token lets a device in as its own person,
// for playback, and nothing else (D62; docs/04-api.md, section 3.3).
func TestPairingGivesPlayback(t *testing.T) {
	ts := newTestServer(t)
	ada, noor := ts.person(t, "ada", true), ts.person(t, "noor", false)
	adaFull := ts.token(t, ada, "ada's laptop", model.ScopeFull)
	noorFull := ts.token(t, noor, "noor's phone", model.ScopeFull)

	type me struct {
		User struct {
			Name    string `json:"name"`
			IsAdmin bool   `json:"is_admin"`
		} `json:"user"`
		Device myDeviceBody `json:"device"`
	}
	holds := func(what, token, user string, scope model.Scope) {
		t.Helper()
		var m me
		if rec := ts.call(t, "GET", "/api/v1/auth/me", token, "", nil, &m); rec.Code != 200 || m.User.Name != user || m.Device.Scope != scope {
			t.Fatalf("%s: GET /auth/me %d %+v, want %s with a %s token", what, rec.Code, m, user, scope)
		}
		// What a playback token keeps: the library, and a media token.
		if rec := ts.call(t, "GET", "/api/v1/home", token, "", nil, nil); rec.Code != 200 {
			t.Errorf("%s: GET /home %d", what, rec.Code)
		}
		ts.mediaToken(t, token)
		// And what it does not: any call of administration.
		rec := ts.call(t, "GET", "/api/v1/admin/users", token, "", nil, nil)
		want := ""
		switch {
		case !m.User.IsAdmin:
			want = "forbidden"
		case scope == model.ScopePlayback:
			want = "playback_only"
		}
		if got := refusal(rec); got != want {
			t.Errorf("%s: GET /admin/users %d %s, want %q", what, rec.Code, strings.TrimSpace(rec.Body.String()), want)
		}
	}

	// An admin approves the living-room TV as themselves: it browses and
	// plays as ada, and does not hold what an admin may do.
	rec, tv := ts.pair(t, "tv", adaFull, "", nil)
	if rec.Code != 204 || tv.Scope != model.ScopePlayback || tv.User.Name != "ada" || !tv.User.IsAdmin {
		t.Fatalf("a pairing approved without a scope: %d %+v", rec.Code, tv)
	}
	holds("the TV", tv.Token, "ada", model.ScopePlayback)

	// Asked for by name, either scope.
	if rec, d := ts.pair(t, "tv2", adaFull, "", map[string]any{"scope": "playback"}); rec.Code != 204 || d.Scope != model.ScopePlayback {
		t.Errorf("scope playback: %d %+v", rec.Code, d)
	}
	rec, desk := ts.pair(t, "desk", adaFull, "", map[string]any{"scope": "full"})
	if rec.Code != 204 || desk.Scope != model.ScopeFull {
		t.Fatalf("scope full, from a full token: %d %+v", rec.Code, desk)
	}
	holds("the desk", desk.Token, "ada", model.ScopeFull)
	for _, bad := range []any{"", "owner", "FULL", "full ", 1, true, []string{"full"}} {
		if rec, _ := ts.pair(t, "bad", adaFull, "", map[string]any{"scope": bad}); rec.Code != 400 {
			t.Errorf("scope %#v: %d, want 400", bad, rec.Code)
		}
	}
	// "scope": null is no scope asked for.
	if rec, d := ts.pair(t, "null", adaFull, "", map[string]any{"scope": nil}); rec.Code != 204 || d.Scope != model.ScopePlayback {
		t.Errorf("scope null: %d %+v", rec.Code, d)
	}

	// An admin signs a device in as someone else, for playback or in full.
	if rec, d := ts.pair(t, "noor's tv", adaFull, "", map[string]any{"user_id": noor.ID}); rec.Code != 204 || d.Scope != model.ScopePlayback || d.User.Name != "noor" {
		t.Errorf("ada for noor: %d %+v", rec.Code, d)
	}
	if rec, d := ts.pair(t, "noor's desk", adaFull, "", map[string]any{"user_id": noor.ID, "scope": "full"}); rec.Code != 204 || d.Scope != model.ScopeFull || d.User.Name != "noor" {
		t.Errorf("ada for noor, in full: %d %+v", rec.Code, d)
	}

	// From the TV's playback token: another device as ada, for playback,
	// and no more. It can look the code up, as anyone signed in can.
	ts.advance(61 * time.Second)
	p, _ := ts.startPairing(t, "192.0.2.7:4000", "looked up")
	if rec := ts.call(t, "GET", "/api/v1/auth/pair/"+p.Code, tv.Token, "", nil, nil); rec.Code != 200 {
		t.Errorf("a playback token looks a code up: %d", rec.Code)
	}
	rec, bedroom := ts.pair(t, "bedroom", tv.Token, "", nil)
	if rec.Code != 204 || bedroom.Scope != model.ScopePlayback || bedroom.User.Name != "ada" {
		t.Fatalf("a device approved from a playback token: %d %+v", rec.Code, bedroom)
	}
	holds("the bedroom TV", bedroom.Token, "ada", model.ScopePlayback)
	if rec, d := ts.pair(t, "own", tv.Token, "", map[string]any{"user_id": ada.ID, "scope": "playback"}); rec.Code != 204 || d.Scope != model.ScopePlayback {
		t.Errorf("a playback token for its own person by id: %d %+v", rec.Code, d)
	}
	for what, extra := range map[string]map[string]any{
		"a full token":                    {"scope": "full"},
		"a full token, for itself by id":  {"scope": "full", "user_id": ada.ID},
		"someone else":                    {"user_id": noor.ID},
		"someone else, with a full token": {"user_id": noor.ID, "scope": "full"},
		"someone else, for playback":      {"user_id": noor.ID, "scope": "playback"},
	} {
		if rec, d := ts.pair(t, "more", tv.Token, "", extra); refusal(rec) != "playback_only" || d.Token != "" {
			t.Errorf("an admin's playback token asks for %s: %d %s", what, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}

	// Someone who is not an admin: a full token for themselves, as far as
	// their own token goes, and nobody else.
	rec, own := ts.pair(t, "noor's laptop", noorFull, "", map[string]any{"scope": "full"})
	if rec.Code != 204 || own.Scope != model.ScopeFull || own.User.Name != "noor" {
		t.Fatalf("noor asks for a full token of her own: %d %+v", rec.Code, own)
	}
	holds("noor's laptop", own.Token, "noor", model.ScopeFull)
	rec, noorTV := ts.pair(t, "noor's second tv", noorFull, "", nil)
	if rec.Code != 204 || noorTV.Scope != model.ScopePlayback {
		t.Fatalf("noor approves her TV: %d %+v", rec.Code, noorTV)
	}
	if rec, _ := ts.pair(t, "x", noorFull, "", map[string]any{"user_id": ada.ID}); refusal(rec) != "forbidden" {
		t.Errorf("noor for ada: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ := ts.pair(t, "x", noorTV.Token, "", map[string]any{"user_id": ada.ID}); refusal(rec) != "forbidden" {
		t.Errorf("noor's TV for ada: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ := ts.pair(t, "x", noorTV.Token, "", map[string]any{"scope": "full"}); refusal(rec) != "playback_only" {
		t.Errorf("noor's TV asks for a full token: %d %s", rec.Code, rec.Body.String())
	}

	// The server's own shell: playback, unless it asks.
	local := "127.0.0.1:40000"
	if rec, d := ts.pair(t, "shell", ts.adminToken, local, map[string]any{"user_id": ada.ID}); rec.Code != 204 || d.Scope != model.ScopePlayback || d.User.Name != "ada" {
		t.Errorf("the local admin token: %d %+v", rec.Code, d)
	}
	if rec, d := ts.pair(t, "shell, full", ts.adminToken, local, map[string]any{"user_id": ada.ID, "scope": "full"}); rec.Code != 204 || d.Scope != model.ScopeFull {
		t.Errorf("the local admin token, in full: %d %+v", rec.Code, d)
	}

	// A device that pairs again is what its new approval says: the desk,
	// full before, is let in for playback.
	rec, desk2 := ts.pair(t, "desk", adaFull, "", nil)
	if rec.Code != 204 || desk2.Scope != model.ScopePlayback {
		t.Fatalf("the desk paired again: %d %+v", rec.Code, desk2)
	}
	if rec := ts.call(t, "GET", "/api/v1/auth/me", desk.Token, "", nil, nil); rec.Code != 401 {
		t.Errorf("the desk's earlier full token: %d, want 401", rec.Code)
	}

	// The lists of devices say what each may do.
	var mine struct {
		Devices []myDeviceBody `json:"devices"`
	}
	ts.call(t, "GET", "/api/v1/auth/me/devices", adaFull, "", nil, &mine)
	scopes := map[string]model.Scope{}
	for _, d := range mine.Devices {
		scopes[d.Name] = d.Scope
	}
	// Devices paired here all carry the name the test's pairing gives.
	if scopes["ada's laptop"] != model.ScopeFull || scopes["Bedroom TV"] == "" {
		t.Errorf("ada's devices: %+v", mine.Devices)
	}
	var all struct {
		Devices []struct {
			myDeviceBody
			User struct {
				Name string `json:"name"`
			} `json:"user"`
		} `json:"devices"`
	}
	ts.call(t, "GET", "/api/v1/admin/tokens", adaFull, "", nil, &all)
	full, playback := 0, 0
	for _, d := range all.Devices {
		switch d.Scope {
		case model.ScopeFull:
			full++
		case model.ScopePlayback:
			playback++
		default:
			t.Errorf("device %d of %s has the scope %q", d.ID, d.User.Name, d.Scope)
		}
	}
	// Full: ada's laptop, noor's phone, noor's desk, noor's laptop, and the
	// one the shell let in full.
	if full != 5 || playback < 5 {
		t.Errorf("%d full and %d playback devices: %+v", full, playback, all.Devices)
	}
}

// TestSignInsSayTheirScope: a sign-in with a password, and the first
// person's, give a full token, and say so.
func TestSignInsSayTheirScope(t *testing.T) {
	ts := newTestServer(t)
	code, err := ts.db.SetupCode(context.Background(), auth.NewSetupCode)
	if err != nil {
		t.Fatal(err)
	}
	var first signedInBody
	if rec := ts.call(t, "POST", "/api/v1/setup", "", "", map[string]any{"code": code, "name": "ada", "password": "correct horse",
		"device": map[string]string{"id": "browser", "name": "Browser", "client": "runnel-web/0.1.0"}}, &first); rec.Code != 200 || first.Scope != model.ScopeFull {
		t.Fatalf("POST /setup: %d %+v", rec.Code, first)
	}
	var again signedInBody
	if rec := ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "phone"), &again); rec.Code != 200 || again.Scope != model.ScopeFull {
		t.Fatalf("POST /auth/login: %d %+v", rec.Code, again)
	}
	for _, token := range []string{first.Token, again.Token} {
		if rec := ts.call(t, "GET", "/api/v1/admin/users", token, "", nil, nil); rec.Code != 200 {
			t.Errorf("GET /admin/users with a password's token: %d", rec.Code)
		}
	}
	// A device let in for playback that signs in with the password is
	// full: the password is what a full token is given for.
	_, tv := ts.pair(t, "phone", first.Token, "", nil)
	if tv.Scope != model.ScopePlayback {
		t.Fatalf("the phone, paired: %+v", tv)
	}
	if rec := ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "phone"), &again); rec.Code != 200 || again.Scope != model.ScopeFull {
		t.Fatalf("the phone signs in with the password: %d %+v", rec.Code, again)
	}
	if rec := ts.call(t, "GET", "/api/v1/auth/me", tv.Token, "", nil, nil); rec.Code != 401 {
		t.Errorf("the phone's earlier token: %d", rec.Code)
	}
}

// TestAPasswordChangeSignsOtherDevicesOut: with sign_out_others, a change
// of password signs the person's other devices out, and their media tokens
// with them; without it every device stays (D62; docs/04-api.md, section
// 3.5).
func TestAPasswordChangeSignsOtherDevicesOut(t *testing.T) {
	ts := newTestServer(t)
	ts.withProbeRoutes()
	ada := ts.addUser(t, "ada", "correct horse", true)
	noor := ts.person(t, "noor", false)
	laptop := ts.token(t, ada, "laptop", model.ScopeFull)
	phone := ts.token(t, ada, "phone", model.ScopeFull)
	tv := ts.token(t, ada, "tv", model.ScopePlayback)
	tablet := ts.token(t, noor, "tablet", model.ScopeFull)
	tvMedia := ts.mediaToken(t, tv)
	laptopMedia := ts.mediaToken(t, laptop)

	signedIn := func(what string, tokens map[string]bool) {
		t.Helper()
		for name, token := range map[string]string{"laptop": laptop, "phone": phone, "tv": tv, "tablet": tablet} {
			want := 401
			if tokens[name] {
				want = 200
			}
			if rec := ts.call(t, "GET", "/api/v1/auth/me", token, "", nil, nil); rec.Code != want {
				t.Fatalf("%s: the %s answers %d, want %d", what, name, rec.Code, want)
			}
		}
	}
	change := func(token string, body map[string]any) *httptest.ResponseRecorder {
		return ts.call(t, "PUT", "/api/v1/auth/me/password", token, "", body, nil)
	}
	everyone := map[string]bool{"laptop": true, "phone": true, "tv": true, "tablet": true}

	// Without the switch, and with it off, every device stays signed in.
	if rec := change(laptop, map[string]any{"current": "correct horse", "new": "a second horse"}); rec.Code != 204 {
		t.Fatalf("a change: %d %s", rec.Code, rec.Body.String())
	}
	signedIn("after a change without the switch", everyone)
	if rec := change(laptop, map[string]any{"current": "a second horse", "new": "a third horse", "sign_out_others": false}); rec.Code != 204 {
		t.Fatalf("a change with the switch off: %d", rec.Code)
	}
	signedIn("after a change with the switch off", everyone)

	// A change that is refused signs nobody out.
	if rec := change(laptop, map[string]any{"current": "a wrong horse", "new": "a fourth horse", "sign_out_others": true}); rec.Code != 401 {
		t.Fatalf("a wrong current password: %d", rec.Code)
	}
	if rec := change(laptop, map[string]any{"current": "a third horse", "new": "short", "sign_out_others": true}); rec.Code != 400 {
		t.Fatalf("a short new password: %d", rec.Code)
	}
	signedIn("after two changes that were refused", everyone)

	// With the switch on: the device that changed it stays, the person's
	// others go, and nobody else's.
	if rec := change(laptop, map[string]any{"current": "a third horse", "new": "a fourth horse", "sign_out_others": true}); rec.Code != 204 {
		t.Fatalf("a change with the switch on: %d %s", rec.Code, rec.Body.String())
	}
	signedIn("after a change with the switch on", map[string]bool{"laptop": true, "tablet": true})
	var mine struct {
		Devices []myDeviceBody `json:"devices"`
	}
	ts.call(t, "GET", "/api/v1/auth/me/devices", laptop, "", nil, &mine)
	if len(mine.Devices) != 1 || !mine.Devices[0].Current {
		t.Errorf("ada's devices after it: %+v", mine.Devices)
	}
	// A media token goes with its device, and stays with the one that stayed.
	if rec := ts.call(t, "GET", "/api/v1/test/media?t="+tvMedia, "", "", nil, nil); refusal(rec) != "unauthorized" {
		t.Errorf("the TV's media token after it: %d", rec.Code)
	}
	if rec := ts.call(t, "GET", "/api/v1/test/media?t="+laptopMedia, "", "", nil, nil); rec.Code != 200 {
		t.Errorf("the laptop's media token after it: %d", rec.Code)
	}
	// The new password signs in, and the old ones do not.
	if rec := ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "a third horse", "phone"), nil); rec.Code != 401 {
		t.Errorf("the password before: %d", rec.Code)
	}
	if rec := ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "a fourth horse", "phone"), nil); rec.Code != 200 {
		t.Errorf("the new password: %d", rec.Code)
	}
	if !strings.Contains(ts.log.String(), "signed the person's other devices out") {
		t.Error("the sign-outs are not in the log")
	}
	// The switch is true or false, and nothing else.
	if rec := change(laptop, map[string]any{"current": "a fourth horse", "new": "a fifth horse", "sign_out_others": "yes"}); rec.Code != 400 {
		t.Errorf("sign_out_others as a string: %d, want 400", rec.Code)
	}
}

// TestAPasswordChangeWithdrawsApprovals: a pairing that was approved as a
// person and that no device has collected goes with a change of password
// that signs the person's other devices out. Without that, whoever holds
// a token that is about to be signed out approves a code for a device of
// their own, leaves it waiting, and collects a new token after the
// sign-out (D62; docs/04-api.md, section 3.5).
func TestAPasswordChangeWithdrawsApprovals(t *testing.T) {
	for _, scope := range []model.Scope{model.ScopePlayback, model.ScopeFull} {
		t.Run(string(scope), func(t *testing.T) {
			ts := newTestServer(t)
			ada := ts.addUser(t, "ada", "correct horse", true)
			noor := ts.person(t, "noor", false)
			phone := ts.token(t, ada, "phone", model.ScopeFull)
			lost := ts.token(t, ada, "lost", scope)
			noorPhone := ts.token(t, noor, "noor's phone", model.ScopeFull)

			approved := func(device, approver string, extra map[string]any) pairStart {
				t.Helper()
				ts.advance(61 * time.Second)
				p, code := ts.startPairing(t, "192.0.2.9:4000", device)
				if code != 200 {
					t.Fatalf("start a pairing for %s: %d", device, code)
				}
				body := map[string]any{"code": p.Code}
				for k, v := range extra {
					body[k] = v
				}
				if rec := ts.call(t, "POST", "/api/v1/auth/pair/approve", approver, "", body, nil); rec.Code != 204 {
					t.Fatalf("approve %s: %d %s", device, rec.Code, rec.Body.String())
				}
				return p
			}
			poll := func(p pairStart) (int, signedInBody) {
				t.Helper()
				rec := ts.call(t, "POST", "/api/v1/auth/pair/poll", "", "", map[string]string{"code": p.Code, "secret": p.Secret}, nil)
				var s signedInBody
				if rec.Code == 200 {
					if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
						t.Fatal(err)
					}
				}
				return rec.Code, s
			}
			change := func(current, next string, others bool) {
				t.Helper()
				body := map[string]any{"current": current, "new": next, "sign_out_others": others}
				if rec := ts.call(t, "PUT", "/api/v1/auth/me/password", phone, "", body, nil); rec.Code != 204 {
					t.Fatalf("the change of password: %d %s", rec.Code, rec.Body.String())
				}
			}

			// A change that signs nothing out leaves an approval as it is:
			// the device collects its token afterwards.
			kept := approved("kept", lost, map[string]any{"scope": string(scope)})
			change("correct horse", "a second horse", false)
			if code, s := poll(kept); code != 200 || s.Scope != scope {
				t.Fatalf("an approval after a change that signs nothing out: %d %+v", code, s)
			}

			// The token that is about to be signed out approves a device
			// of its holder's, which waits. The person's own phone has
			// approved one too, an admin's as someone else, and so has
			// someone else, and one device waits with no approval.
			spare := approved("spare", lost, map[string]any{"scope": string(scope)})
			own := approved("own", phone, nil)
			forNoor := approved("for noor", phone, map[string]any{"user_id": noor.ID})
			noors := approved("noor's", noorPhone, nil)
			ts.advance(61 * time.Second)
			waits, code := ts.startPairing(t, "192.0.2.9:4000", "waits")
			if code != 200 {
				t.Fatalf("start a pairing: %d", code)
			}

			change("a second horse", "a third horse", true)
			if rec := ts.call(t, "GET", "/api/v1/auth/me", lost, "", nil, nil); rec.Code != 401 {
				t.Fatalf("the token that was signed out: %d", rec.Code)
			}
			// Its approval gives nothing, now and for as long as the code
			// would have lasted, and neither does the phone's own.
			for _, after := range []time.Duration{0, 5 * time.Minute} {
				ts.advance(after)
				for what, p := range map[string]pairStart{"the signed-out token's": spare, "the phone's own": own} {
					if code, s := poll(p); code != 404 || s.Token != "" {
						t.Fatalf("%s approval, %s after the change: %d, a token %v, want 404", what, after, code, s.Token != "")
					}
					if rec := ts.call(t, "GET", "/api/v1/auth/pair/"+p.Code, phone, "", nil, nil); rec.Code != 404 {
						t.Errorf("%s code looked up after the change: %d, want 404", what, rec.Code)
					}
				}
				ts.advance(61 * time.Second) // a token looks up ten codes a minute
			}
			var mine struct {
				Devices []myDeviceBody `json:"devices"`
			}
			ts.call(t, "GET", "/api/v1/auth/me/devices", phone, "", nil, &mine)
			if len(mine.Devices) != 1 || !mine.Devices[0].Current {
				t.Errorf("ada's devices after the change: %+v", mine.Devices)
			}
			if !strings.Contains(ts.log.String(), "approvals=2") {
				t.Errorf("the log does not say that two approvals went: %s", ts.log.String())
			}

			// Other people's sign-ins are theirs: the one ada approved as
			// noor, and noor's own.
			for what, p := range map[string]pairStart{"approved as noor by ada": forNoor, "approved by noor": noors} {
				if code, s := poll(p); code != 200 || s.User.Name != "noor" || s.Scope != model.ScopePlayback {
					t.Errorf("the pairing %s: %d %+v", what, code, s)
				}
			}
			// A device that waited with no approval still waits, and is let
			// in by an approval given after the change.
			if code, _ := poll(waits); code != 202 {
				t.Errorf("the device that waits: %d, want 202", code)
			}
			ts.advance(61 * time.Second)
			if rec := ts.call(t, "POST", "/api/v1/auth/pair/approve", phone, "", map[string]any{"code": waits.Code}, nil); rec.Code != 204 {
				t.Fatalf("an approval after the change: %d %s", rec.Code, rec.Body.String())
			}
			if code, s := poll(waits); code != 200 || s.User.Name != "ada" {
				t.Errorf("a device approved after the change: %d %+v", code, s)
			}
		})
	}
}

// TestAPlaybackTokenSignsOutNoFullDevice: from the list of a person's
// devices, a playback token signs out itself and the person's other
// playback devices, and no full one. A token ends no sign-in that holds
// more than it does: that takes a full token, or the password (D62;
// docs/04-api.md, sections 3.2 and 3.5).
func TestAPlaybackTokenSignsOutNoFullDevice(t *testing.T) {
	ts := newTestServer(t)
	ada := ts.addUser(t, "ada", "correct horse", true)
	noor := ts.person(t, "noor", false)
	laptop := ts.token(t, ada, "laptop", model.ScopeFull)
	desk := ts.token(t, ada, "desk", model.ScopeFull)
	tv := ts.token(t, ada, "tv", model.ScopePlayback)
	bedroom := ts.token(t, ada, "bedroom", model.ScopePlayback)
	kitchen := ts.token(t, ada, "kitchen", model.ScopePlayback)
	noorPhone := ts.token(t, noor, "noor's phone", model.ScopeFull)
	noorTV := ts.token(t, noor, "noor's tv", model.ScopePlayback)

	id := func(token string) string {
		t.Helper()
		var m struct {
			Device myDeviceBody `json:"device"`
		}
		if rec := ts.call(t, "GET", "/api/v1/auth/me", token, "", nil, &m); rec.Code != 200 {
			t.Fatalf("GET /auth/me: %d", rec.Code)
		}
		return strconv.FormatInt(m.Device.ID, 10)
	}
	ids := map[string]string{}
	for name, token := range map[string]string{"laptop": laptop, "desk": desk, "tv": tv, "bedroom": bedroom, "kitchen": kitchen,
		"noor's phone": noorPhone, "noor's tv": noorTV} {
		ids[name] = id(token)
	}
	signOut := func(by, device string) *httptest.ResponseRecorder {
		return ts.call(t, "DELETE", "/api/v1/auth/me/devices/"+ids[device], by, "", nil, nil)
	}
	signedIn := func(token string) bool {
		return ts.call(t, "GET", "/api/v1/auth/me", token, "", nil, nil).Code == 200
	}

	// The living-room TV signs out neither of ada's full devices, and
	// they stay signed in. An admin's playback token and anyone else's
	// are held to the same.
	for _, device := range []string{"laptop", "desk"} {
		if rec := signOut(tv, device); refusal(rec) != "playback_only" {
			t.Errorf("the TV signs the %s out: %d %s, want 403 playback_only", device, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
	if rec := signOut(noorTV, "noor's phone"); refusal(rec) != "playback_only" {
		t.Errorf("noor's TV signs her phone out: %d %s, want 403 playback_only", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	if !signedIn(laptop) || !signedIn(desk) || !signedIn(noorPhone) {
		t.Fatal("a full device was signed out by a playback token")
	}
	// Someone else's device is not found, whatever it holds: the answer
	// does not say that it is there.
	for _, device := range []string{"noor's phone", "noor's tv"} {
		if rec := signOut(tv, device); rec.Code != 404 {
			t.Errorf("ada's TV signs %s out: %d, want 404", device, rec.Code)
		}
	}
	if rec := ts.call(t, "DELETE", "/api/v1/auth/me/devices/9999", tv, "", nil, nil); rec.Code != 404 {
		t.Errorf("a device that is not there: %d, want 404", rec.Code)
	}

	// It signs out another playback device of its person, and itself: by
	// its id, and by POST /auth/logout.
	if rec := signOut(tv, "bedroom"); rec.Code != 204 || signedIn(bedroom) {
		t.Errorf("the TV signs the bedroom TV out: %d, still signed in %v", rec.Code, signedIn(bedroom))
	}
	if rec := signOut(kitchen, "kitchen"); rec.Code != 204 || signedIn(kitchen) {
		t.Errorf("the kitchen's device signs itself out: %d", rec.Code)
	}
	if rec := ts.call(t, "POST", "/api/v1/auth/logout", noorTV, "", nil, nil); rec.Code != 204 || signedIn(noorTV) {
		t.Errorf("noor's TV signs itself out: %d", rec.Code)
	}

	// A full token signs out either kind.
	if rec := signOut(laptop, "desk"); rec.Code != 204 || signedIn(desk) {
		t.Errorf("the laptop signs the desk out: %d", rec.Code)
	}
	// With the password, a playback token signs the full ones out too:
	// the password is what a full token is given for.
	if rec := ts.call(t, "PUT", "/api/v1/auth/me/password", tv, "",
		map[string]any{"current": "correct horse", "new": "a second horse", "sign_out_others": true}, nil); rec.Code != 204 {
		t.Fatalf("the TV changes the password: %d %s", rec.Code, rec.Body.String())
	}
	if signedIn(laptop) || !signedIn(tv) {
		t.Errorf("after the TV's change of password: the laptop signed in %v, the TV %v", signedIn(laptop), signedIn(tv))
	}
	// And a full token signs a playback one out.
	fresh := ts.token(t, ada, "phone", model.ScopeFull)
	if rec := signOut(fresh, "tv"); rec.Code != 204 || signedIn(tv) {
		t.Errorf("a full token signs the TV out: %d", rec.Code)
	}
}
