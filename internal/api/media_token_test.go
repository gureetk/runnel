// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/model"
)

// TestAnAddressTakesAMediaTokenOnly: on a real file, a media token in the
// address reads it, a device's token in the address is refused, and the
// media token is good for nothing but reading media. It ends when its
// device signs out (D62; docs/04-api.md, sections 1 and 3.5).
func TestAnAddressTakesAMediaTokenOnly(t *testing.T) {
	b := newBrowse(t)
	f := b.fileOf(t, "Paper Comets")
	want, err := os.ReadFile(filepath.Join(b.films, "Paper Comets (2019)/Paper Comets (2019).mkv"))
	if err != nil {
		t.Fatal(err)
	}
	file := "/api/v1/files/" + strconv.FormatInt(f.ID, 10)
	raw := file + "/raw"
	get := func(method, target, header string, more ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		if header != "" {
			req.Header.Set("Authorization", "Bearer "+header)
		}
		for i := 0; i+1 < len(more); i += 2 {
			req.Header.Set(more[i], more[i+1])
		}
		rec := httptest.NewRecorder()
		b.Handler().ServeHTTP(rec, req)
		return rec
	}

	// The device asks for a media token, with its own token in the header.
	var answer struct {
		MediaToken string `json:"media_token"`
		ExpiresIn  int    `json:"expires_in_ms"`
	}
	if rec := b.call(t, "POST", "/api/v1/auth/media-token", b.token, "", nil, &answer); rec.Code != 200 ||
		!strings.HasPrefix(answer.MediaToken, "rm_") || answer.ExpiresIn != 12*60*60*1000 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("POST /auth/media-token: %d %+v %v", rec.Code, answer, rec.Header())
	}
	media := answer.MediaToken

	// It reads the file from an address, whole and by range.
	if rec := get("GET", raw+"?t="+media, ""); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), want) {
		t.Fatalf("the file with a media token in the address: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if rec := get("GET", raw+"?t="+media, "", "Range", "bytes=100-199"); rec.Code != 206 || !bytes.Equal(rec.Body.Bytes(), want[100:200]) {
		t.Fatalf("a range with a media token in the address: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	// A client that can send the header goes on sending it, and needs none.
	if rec := get("GET", raw, b.token); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), want) {
		t.Fatalf("the file with the device's token in the header: %d", rec.Code)
	}

	// A device's token in an address is refused: alone, with a good header
	// beside it, under the media token's prefix, and as a second t beside
	// a media token. An address takes one t, so a media token given twice
	// is refused too.
	for what, rec := range map[string]*httptest.ResponseRecorder{
		"the device's token as ?t=":                      get("GET", raw+"?t="+b.token, ""),
		"the device's token as ?t=, with a good header":  get("GET", raw+"?t="+b.token, b.token),
		"the device's token as ?t=, under rm_":           get("GET", raw+"?t=rm_"+b.token[3:], ""),
		"an empty ?t=, with a good header":               get("GET", raw+"?t=", b.token),
		"an empty ?t=":                                   get("GET", raw+"?t=", ""),
		"two of ?t=, the device's token first":           get("GET", raw+"?t="+b.token+"&t="+media, ""),
		"two of ?t=, the device's token second":          get("GET", raw+"?t="+media+"&t="+b.token, ""),
		"two of ?t=, the second with a good header":      get("GET", raw+"?t="+media+"&t="+b.token, b.token),
		"two of ?t=, the second under %74":               get("GET", raw+"?t="+media+"&%74="+b.token, ""),
		"two of ?t=, the media token twice":              get("GET", raw+"?t="+media+"&t="+media, ""),
		"two of ?t=, the second empty":                   get("GET", raw+"?t="+media+"&t=", ""),
		"two of ?t=, the second with no value":           get("GET", raw+"?t="+media+"&t", ""),
		"two of ?t=, split by a semicolon":               get("GET", raw+"?t="+media+";t="+b.token, ""),
		"the media token under another name":             get("GET", raw+"?token="+media, ""),
		"the device's token under another name":          get("GET", raw+"?token="+b.token, ""),
		"the media token in the header":                  get("GET", raw, media),
		"the media token as a password in the address":   get("GET", raw, "", "Authorization", "Basic "+media),
		"the media token in a cookie":                    get("GET", raw, "", "Cookie", "t="+media),
		"the media token in upper case as ?T=":           get("GET", raw+"?T="+media, ""),
		"the media token with a space after it":          get("GET", raw+"?t="+media+"%20", ""),
		"the media token with a line end inside":         get("GET", raw+"?t="+media[:20]+"%0A"+media[20:], ""),
		"the media token, one character changed":         get("GET", raw+"?t="+media[:len(media)-1]+otherChar(media[len(media)-1]), ""),
		"the media token, cut short":                     get("GET", raw+"?t="+media[:len(media)-4], ""),
		"no token at all":                                get("GET", raw, ""),
		"the JSON about the file, with ?t=":              get("GET", file+"?t="+media, ""),
		"the library, with ?t=":                          get("GET", "/api/v1/items?library=1&t="+media, ""),
		"the person, with ?t=":                           get("GET", "/api/v1/auth/me?t="+media, ""),
		"a hint of a playback, with ?t=":                 get("POST", file+"/prepare?t="+media, ""),
		"another media token, asked for with ?t=":        get("POST", "/api/v1/auth/media-token?t="+media, ""),
		"another media token, asked for with the header": get("POST", "/api/v1/auth/media-token", media),
		"signing the device out, with ?t=":               get("POST", "/api/v1/auth/logout?t="+media, ""),
		"signing the device out, with the header":        get("POST", "/api/v1/auth/logout", media),
		"a call of administration, with ?t=":             get("GET", "/api/v1/admin/users?t="+media, ""),
		"a call of administration, with the header":      get("GET", "/api/v1/admin/users", media),
		"writing to a media route":                       get("POST", raw+"?t="+media, ""),
		"deleting on a media route":                      get("DELETE", raw+"?t="+media, ""),
	} {
		// A method that a media route does not take is not found, or not
		// allowed: either way nothing is done with the token.
		if strings.HasSuffix(what, "a media route") {
			if rec.Code != 404 && rec.Code != 405 {
				t.Errorf("%s: %d %s", what, rec.Code, rec.Body.String())
			}
			continue
		}
		if got := refusal(rec); got != "unauthorized" {
			t.Errorf("%s: %d %s, want 401 unauthorized", what, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
	// The media token under ?t= and a good header: the address decides, and
	// the media token is good.
	if rec := get("GET", raw+"?t="+media, b.token); rec.Code != 200 {
		t.Errorf("a media token as ?t= with a good header: %d", rec.Code)
	}
	// HEAD reads too.
	if rec := get("HEAD", raw+"?t="+media, ""); rec.Code != 200 {
		t.Errorf("HEAD with a media token: %d", rec.Code)
	}
	// Neither token is in the log.
	if logs := b.log.String(); strings.Contains(logs, media) || strings.Contains(logs, b.token) || strings.Contains(logs, media[3:20]) {
		t.Error("a token is in the log")
	}

	// It ends when its device signs out.
	if rec := b.call(t, "POST", "/api/v1/auth/logout", b.token, "", nil, nil); rec.Code != 204 {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := get("GET", raw+"?t="+media, ""); refusal(rec) != "unauthorized" {
		t.Fatalf("the media token after its device signed out: %d %s", rec.Code, rec.Body.String())
	}
}

// otherChar is a character of a media token's alphabet that is not c.
func otherChar(c byte) string {
	if c == 'A' {
		return "B"
	}
	return "A"
}

// TestAMediaTokenEndsWithItsDevice: a media token is one person's on one
// device. It is taken as that device, lasts twelve hours, and ends every
// way its device's sign-in ends.
func TestAMediaTokenEndsWithItsDevice(t *testing.T) {
	type who struct {
		User  string `json:"user"`
		Scope string `json:"scope"`
		Token int64  `json:"token"`
	}
	// Each case starts with ada on a phone and on a TV, and noor on a
	// tablet, and a media token of ada's TV.
	type fixture struct {
		*testServer
		ada, noor         model.User
		phone, tv, tablet string
		tvID              int64
		media             string
	}
	set := func(t *testing.T) *fixture {
		ts := newTestServer(t)
		ts.withProbeRoutes()
		f := &fixture{testServer: ts}
		f.ada = ts.addUser(t, "ada", "correct horse", true)
		f.noor = ts.person(t, "noor", false)
		f.phone = ts.token(t, f.ada, "phone", model.ScopeFull)
		f.tv = ts.token(t, f.ada, "tv", model.ScopePlayback)
		f.tablet = ts.token(t, f.noor, "tablet", model.ScopeFull)
		var w who
		ts.call(t, "GET", "/api/v1/test/json", f.tv, "", nil, &w)
		f.tvID = w.Token
		f.media = ts.mediaToken(t, f.tv)
		return f
	}
	asked := func(f *fixture, media string) (*httptest.ResponseRecorder, who) {
		var w who
		rec := f.call(t, "GET", "/api/v1/test/media?t="+media, "", "", nil, nil)
		if rec.Code == 200 {
			f.call(t, "GET", "/api/v1/test/media?t="+media, "", "", nil, &w)
		}
		return rec, w
	}
	good := func(t *testing.T, f *fixture, what string) {
		t.Helper()
		if rec, w := asked(f, f.media); rec.Code != 200 || w.User != "ada" || w.Scope != "playback" || w.Token != f.tvID {
			t.Fatalf("%s: %d %s, taken as %+v, want ada's TV", what, rec.Code, rec.Body.String(), w)
		}
	}
	ended := func(t *testing.T, f *fixture, what string) {
		t.Helper()
		if rec, _ := asked(f, f.media); refusal(rec) != "unauthorized" {
			t.Fatalf("%s: %d %s, want 401 unauthorized", what, rec.Code, rec.Body.String())
		}
	}

	t.Run("it is its device, and no other", func(t *testing.T) {
		f := set(t)
		good(t, f, "ada's TV")
		// The phone's and noor's are their own.
		if rec, w := asked(f, f.mediaToken(t, f.phone)); rec.Code != 200 || w.User != "ada" || w.Scope != "full" || w.Token == f.tvID {
			t.Errorf("the phone's media token: %d, taken as %+v", rec.Code, w)
		}
		if rec, w := asked(f, f.mediaToken(t, f.tablet)); rec.Code != 200 || w.User != "noor" {
			t.Errorf("noor's media token: %d, taken as %+v", rec.Code, w)
		}
		// One asked for a second later is another token, and both work.
		f.advance(time.Second)
		if again := f.mediaToken(t, f.tv); again == f.media {
			t.Error("a media token asked for later is the same")
		} else if rec, w := asked(f, again); rec.Code != 200 || w.Token != f.tvID {
			t.Errorf("the second media token: %d %+v", rec.Code, w)
		}
		good(t, f, "the first, after a second was asked for")
	})

	t.Run("twelve hours", func(t *testing.T) {
		f := set(t)
		f.advance(12*time.Hour - time.Millisecond)
		good(t, f, "a millisecond before twelve hours")
		f.advance(time.Millisecond)
		ended(t, f, "at twelve hours")
		f.advance(-13 * time.Hour)
		good(t, f, "with the clock back")
		// The device is still signed in, and asks for another.
		f.advance(13 * time.Hour)
		f.media = f.mediaToken(t, f.tv)
		good(t, f, "a new one")
	})

	t.Run("the device signs out", func(t *testing.T) {
		f := set(t)
		if rec := f.call(t, "POST", "/api/v1/auth/logout", f.tv, "", nil, nil); rec.Code != 204 {
			t.Fatalf("logout: %d", rec.Code)
		}
		ended(t, f, "after the TV signed out")
	})

	t.Run("its person signs it out from another device", func(t *testing.T) {
		f := set(t)
		if rec := f.call(t, "DELETE", "/api/v1/auth/me/devices/"+idStr(f.tvID), f.phone, "", nil, nil); rec.Code != 204 {
			t.Fatalf("sign the TV out: %d", rec.Code)
		}
		ended(t, f, "after the TV was signed out from the phone")
	})

	t.Run("an admin signs it out", func(t *testing.T) {
		f := set(t)
		if rec := f.call(t, "DELETE", "/api/v1/admin/tokens/"+idStr(f.tvID), f.phone, "", nil, nil); rec.Code != 204 {
			t.Fatalf("sign the TV out: %d", rec.Code)
		}
		ended(t, f, "after an admin signed the TV out")
	})

	t.Run("the device signs in again", func(t *testing.T) {
		f := set(t)
		again := f.token(t, f.ada, "tv", model.ScopePlayback)
		ended(t, f, "after the TV signed in again")
		f.media = f.mediaToken(t, again)
		var w who
		f.call(t, "GET", "/api/v1/test/json", again, "", nil, &w)
		f.tvID = w.Token
		good(t, f, "the media token of the new sign-in")
	})

	t.Run("a change of password that signs the other devices out", func(t *testing.T) {
		f := set(t)
		if rec := f.call(t, "PUT", "/api/v1/auth/me/password", f.phone, "",
			map[string]any{"current": "correct horse", "new": "a new long horse", "sign_out_others": true}, nil); rec.Code != 204 {
			t.Fatalf("the change: %d %s", rec.Code, rec.Body.String())
		}
		ended(t, f, "after the change")
	})

	t.Run("its person is removed", func(t *testing.T) {
		f := set(t)
		boss := f.token(t, f.person(t, "bo", true), "desk", model.ScopeFull)
		if rec := f.call(t, "DELETE", "/api/v1/admin/users/"+idStr(f.ada.ID), boss, "", nil, nil); rec.Code != 204 {
			t.Fatalf("remove ada: %d %s", rec.Code, rec.Body.String())
		}
		ended(t, f, "after ada was removed")
	})

	t.Run("another key", func(t *testing.T) {
		// As when media.key is deleted and the server started again.
		f := set(t)
		f.mediaKey = auth.NewMediaKey()
		ended(t, f, "with another key")
		f.media = f.mediaToken(t, f.tv)
		good(t, f, "one made with the new key")
	})

	t.Run("its device's id, given to another token", func(t *testing.T) {
		// As after an older copy of the database is put back: ids given
		// since are given again, to other tokens. Here the same key meets
		// another database, in which the id of ada's TV is noor's phone.
		// The media token is signed over its own device's token, as
		// stored, so it is not the phone's.
		f := set(t)
		back := newTestServer(t)
		back.withProbeRoutes()
		back.mediaKey = f.mediaKey
		noor := back.person(t, "noor", false)
		var phone string
		var w who
		for w.Token < f.tvID {
			phone = back.token(t, noor, "device "+idStr(w.Token), model.ScopeFull)
			back.call(t, "GET", "/api/v1/test/json", phone, "", nil, &w)
		}
		if w.Token != f.tvID {
			t.Fatalf("the other database gave the id %d, not %d", w.Token, f.tvID)
		}
		if rec := back.call(t, "GET", "/api/v1/test/media?t="+f.media, "", "", nil, nil); refusal(rec) != "unauthorized" {
			t.Fatalf("ada's media token where its id is noor's: %d %s", rec.Code, rec.Body.String())
		}
		// The phone's own is good there, so the key is the one in use.
		if rec := back.call(t, "GET", "/api/v1/test/media?t="+back.mediaToken(t, phone), "", "", nil, &w); rec.Code != 200 || w.User != "noor" {
			t.Fatalf("the phone's own media token: %d %+v", rec.Code, w)
		}
		good(t, f, "ada's, on its own server")
	})

	t.Run("made by someone else", func(t *testing.T) {
		f := set(t)
		// With the right id and end, and the stored hash, which a copy of
		// the database holds, and without the server's key.
		for name, forged := range map[string]string{
			"another key":            auth.NewMediaToken(auth.NewMediaKey(), f.tvID, auth.HashToken(f.tv), f.now().Add(time.Hour)),
			"no key":                 auth.NewMediaToken(nil, f.tvID, auth.HashToken(f.tv), f.now().Add(time.Hour)),
			"the stored hash as key": auth.NewMediaToken(auth.HashToken(f.tv), f.tvID, auth.HashToken(f.tv), f.now().Add(time.Hour)),
			"the device's own token": auth.NewMediaToken([]byte(f.tv), f.tvID, auth.HashToken(f.tv), f.now().Add(time.Hour)),
			// The server's own key, an id that is signed in, and another
			// token's stored hash: what a media token would be whose
			// device's id had been given to another token since, as after
			// an older copy of the database is put back.
			"the phone's, for the TV": auth.NewMediaToken(f.mediaKey, f.tvID, auth.HashToken(f.phone), f.now().Add(time.Hour)),
		} {
			if rec, _ := asked(f, forged); refusal(rec) != "unauthorized" {
				t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
			}
		}
		// The server's own, for a device that is not there.
		if rec, _ := asked(f, auth.NewMediaToken(f.mediaKey, 9999, auth.HashToken(f.tv), f.now().Add(time.Hour))); refusal(rec) != "unauthorized" {
			t.Errorf("a device that is not there: %d", rec.Code)
		}
		good(t, f, "the server's own")
	})
}
