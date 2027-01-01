// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"testing"
)

// TestNosniff: every answer says that its type is not to be guessed: each
// route's refusal, an answer, an address that is no route, a file's bytes and
// a handler that failed.
func TestNosniff(t *testing.T) {
	b := newBrowse(t)
	ts := b.testServer
	ts.mux.HandleFunc("GET /api/v1/test/panic", func(http.ResponseWriter, *http.Request) { panic("a bug") })
	check := func(method, target, token string, want int) {
		t.Helper()
		rec := ts.call(t, method, target, token, "", nil, nil)
		if got := rec.Header().Values("X-Content-Type-Options"); len(got) != 1 || got[0] != "nosniff" {
			t.Errorf("%s %s: %d with X-Content-Type-Options %q", method, target, rec.Code, got)
		}
		if want != 0 && rec.Code != want {
			t.Errorf("%s %s: %d, want %d", method, target, rec.Code, want)
		}
	}
	for _, p := range ts.patterns {
		method, target, _ := strings.Cut(p, " ")
		check(method, target, "", 0)
	}
	check("GET", "/api/v1/server", "", 200)
	check("GET", "/api/v1/files/"+idStr(b.fileOf(t, "Paper Comets").ID)+"/raw", b.token, 200)
	check("GET", "/api/v1/nothing", "", 404)
	check("GET", "/img/nothing", "", 404)
	check("GET", "/api/v1/test/panic", "", 500)
}
