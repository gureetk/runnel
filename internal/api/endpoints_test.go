// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// laterStages are the endpoints of docs/04-api.md that later stages build
// (docs/01-roadmap.md, section 4, exit criterion 1), with the stage, and
// the one call of Jellyfin's that the document names.
var laterStages = map[string]string{
	"GET /files/{id}/video.mp4":                  "7: playing in a browser",
	"GET /files/{id}/audio.mp4":                  "7: playing in a browser",
	"GET /files/{id}/subs/{idx}.ass":             "7: playing in a browser",
	"GET /files/{id}/external/{external_id}.ass": "7: playing in a browser",
	"GET /files/{id}/attachments/{idx}":          "7: playing in a browser",
	"GET /files/{id}/sidecar.mkv":                "10: the sidecar",
	"GET /System/Info/Public":                    "Jellyfin's, not this server's",
}

// TestACallNotBuiltYetIsNoRoute: a call that docs/04-api.md describes and a
// later stage builds answers 404 with the code no_route, behind the token as
// the call will be. A thing that is not there is still not_found, and an
// address that no document describes answers as before (D61).
func TestACallNotBuiltYetIsNoRoute(t *testing.T) {
	ts := newTestServer(t)
	token := ts.signIn(t, "ada", false, "d")
	// What laterStages lists, each with a number for its wildcards, and the
	// one with .ass in the name that a pattern cannot say.
	var calls []string
	wildcard := regexp.MustCompile(`\{[^}/]+\}`)
	for endpoint := range laterStages {
		method, path, _ := strings.Cut(endpoint, " ")
		if !strings.HasPrefix(path, "/files/") {
			continue // Jellyfin's, not this server's
		}
		calls = append(calls, method+" "+Prefix+wildcard.ReplaceAllString(path, "1"))
	}
	if len(calls) != len(unbuilt)+1 {
		t.Errorf("%d calls of later stages, and %d routes for them, and the .ass subtitles of a track's file", len(calls), len(unbuilt))
	}
	sort.Strings(calls)
	for _, call := range calls {
		method, target, _ := strings.Cut(call, " ")
		for _, withToken := range []bool{true, false} {
			var e apiError
			tok := ""
			if withToken {
				tok = token
			}
			rec := ts.call(t, method, target, tok, "", nil, &e)
			switch {
			case withToken && (rec.Code != 404 || e.Error.Code != "no_route"):
				t.Errorf("%s: %d %+v, want 404 no_route", call, rec.Code, e)
			case !withToken && (rec.Code != 401 || e.Error.Code != "unauthorized"):
				t.Errorf("%s without a token: %d %+v, want 401", call, rec.Code, e)
			}
		}
	}
	// A route that is built, with nothing there: not_found.
	for _, c := range []struct{ method, target, code string }{
		{"GET", "/api/v1/files/99999/raw", "not_found"},
		{"GET", "/api/v1/files/1/external/3", "not_found"},
		{"GET", "/api/v1/files/1/transcode.mkv?v=h264", "not_found"},
		{"GET", "/api/v1/files/1/nothing", "not_found"}, // no document describes it
		{"GET", "/api/v1/nothing", "not_found"},
	} {
		var e apiError
		if rec := ts.call(t, c.method, c.target, token, "", nil, &e); rec.Code != 404 || e.Error.Code != c.code {
			t.Errorf("%s %s: %d %+v, want 404 %s", c.method, c.target, rec.Code, e, c.code)
		}
	}
	// A route of an unbuilt call is not one of the routes that the document
	// is held to, and it is not a route of the web interface.
	for _, p := range ts.patterns {
		if strings.Contains(p, "sidecar") {
			t.Errorf("%s is among the routes", p)
		}
	}
}

// TestTheRoutesAreTheDocumentsEndpoints: every endpoint that docs/04-api.md
// names, in its sections or its examples, has a route, unless a later stage
// builds it, and every route is one that the document names.
func TestTheRoutesAreTheDocumentsEndpoints(t *testing.T) {
	doc, err := os.ReadFile("../../docs/04-api.md")
	if err != nil {
		t.Fatal(err)
	}
	ts := newTestServer(t)
	named := map[string]bool{} // the routes that the document's endpoints reach
	seen := map[string]bool{}
	wildcard := regexp.MustCompile(`\{[^}/]+\}`)
	for _, m := range regexp.MustCompile("`((?:GET|POST|PUT|PATCH|DELETE) /[^`\\s?]*)").FindAllStringSubmatch(string(doc), -1) {
		endpoint := m[1]
		if seen[endpoint] {
			continue
		}
		seen[endpoint] = true
		if _, ok := laterStages[endpoint]; ok {
			continue
		}
		method, path, _ := strings.Cut(endpoint, " ")
		if path != healthPath {
			path = Prefix + path
		}
		req := httptest.NewRequest(method, wildcard.ReplaceAllString(path, "1"), nil)
		_, pattern := ts.mux.Handler(req)
		if pattern == "" {
			t.Errorf("%s: in docs/04-api.md, with no route and no later stage", endpoint)
			continue
		}
		named[pattern] = true
	}
	for endpoint := range laterStages {
		if !seen[endpoint] {
			t.Errorf("%s: listed for a later stage, and not in docs/04-api.md any more", endpoint)
		}
	}
	var unnamed []string
	for _, pattern := range ts.patterns {
		if !named[pattern] {
			unnamed = append(unnamed, pattern)
		}
	}
	sort.Strings(unnamed)
	for _, pattern := range unnamed {
		t.Errorf("%s: a route that docs/04-api.md does not name", pattern)
	}
	if len(named) < 60 {
		t.Fatalf("only %d routes reached: is the document still read?", len(named))
	}
}
