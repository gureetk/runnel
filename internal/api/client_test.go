// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestParseClient(t *testing.T) {
	for _, c := range []struct {
		header string
		app    string
		v      version
		ok     bool
	}{
		{"runnel-androidtv/1.0.0 (android-tv)", "runnel-androidtv", version{1, 0, 0}, true},
		{"runnel-web/v0.4.0 (web)", "runnel-web", version{0, 4, 0}, true},
		{"runnel-desktop/2.10.31", "runnel-desktop", version{2, 10, 31}, true},
		{"runnel-android/1.2.0-rc.1 (android)", "runnel-android", version{1, 2, 0}, true},
		{"runnel-ios/1.2.0+7 (ios)", "runnel-ios", version{1, 2, 0}, true},
		{"somebody-else/3.1.4", "somebody-else", version{3, 1, 4}, true},

		{"", "", version{}, false},
		{"runnel-web", "", version{}, false},
		{"runnel-web/", "runnel-web", version{}, false},
		{"/1.0.0", "", version{}, false},
		{"runnel-web/dev (web)", "runnel-web", version{}, false},
		{"runnel-web/1.0 (web)", "runnel-web", version{}, false},
		{"runnel-web/1.0.0.1", "runnel-web", version{}, false},
		{"runnel-web/1.0.x", "runnel-web", version{}, false},
		{"runnel-web/1.-2.0", "runnel-web", version{}, false},
		{"runnel-web/1234567890.0.0", "runnel-web", version{}, false},
		{"runnel-web/1.0.0 " + strings.Repeat("x", 300), "", version{}, false},
	} {
		app, v, ok := parseClient(c.header)
		if ok != c.ok || (ok && (app != c.app || v != c.v)) {
			t.Errorf("%q: %q %v %v, want %q %v %v", c.header, app, v, ok, c.app, c.v, c.ok)
		}
	}
}

func TestVersionOrder(t *testing.T) {
	order := []string{"0.0.0", "0.0.9", "0.1.0", "0.9.9", "1.0.0", "1.0.1", "1.2.0", "1.10.0", "2.0.0", "10.0.0"}
	for i, a := range order {
		for j, b := range order {
			va, _ := parseVersion(a)
			vb, _ := parseVersion(b)
			if va.less(vb) != (i < j) {
				t.Errorf("%s < %s is %v", a, b, va.less(vb))
			}
		}
	}
}

// TestMinClientsAreVersions: the table that GET /server gives is made of
// versions, for the names that docs/04-api.md, section 3.2, gives the
// official clients.
func TestMinClientsAreVersions(t *testing.T) {
	doc, err := os.ReadFile("../../docs/04-api.md")
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile("(?m)^- `client` is the app and its version: (.*)$").FindStringSubmatch(string(doc))
	if line == nil {
		t.Fatal("section 3.2 no longer says which names the clients have")
	}
	var named []string
	for _, m := range regexp.MustCompile("`(runnel-[a-z]+)`").FindAllStringSubmatch(line[1], -1) {
		named = append(named, m[1])
	}
	var listed []string
	for app, text := range minClients {
		listed = append(listed, app)
		if _, ok := parseVersion(text); !ok {
			t.Errorf("%s: %q is not a version", app, text)
		}
	}
	slices.Sort(named)
	slices.Sort(listed)
	if !slices.Equal(named, listed) {
		t.Errorf("the official clients are %v in the document and %v in minClients", named, listed)
	}
}

// withClient sends a request that names a client, and decodes an error.
func (ts *testServer) withClient(t *testing.T, method, target, header, token string) (*httptest.ResponseRecorder, apiError) {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if header != "" {
		req.Header.Set(clientHeader, header)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	ts.Handler().ServeHTTP(rec, req)
	var e apiError
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return rec, e
}

func TestAClientBelowTheMinimumIsRefused(t *testing.T) {
	ts := newTestServer(t)
	ts.setMinClient(map[string]string{"runnel-androidtv": "1.2.0", "runnel-web": "0.0.0"})
	token := ts.signIn(t, "ada", false, "d")

	// Below the minimum: 400, the code, and the version that is needed,
	// before the token is looked at and whatever the call.
	for _, c := range []struct{ method, target, token string }{
		{"GET", "/api/v1/home", token},
		{"GET", "/api/v1/home", ""},
		{"POST", "/api/v1/auth/pair/start", ""},
		{"GET", "/api/v1/files/1/sidecar.mkv", token},
		{"GET", "/api/v1/nothing", token},
	} {
		for _, header := range []string{"runnel-androidtv/1.1.9 (android-tv)", "runnel-androidtv/1.0.0", "runnel-androidtv/0.9.12-rc.1 (android-tv)"} {
			rec, e := ts.withClient(t, c.method, c.target, header, c.token)
			var body struct {
				MinClient map[string]string `json:"min_client"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != 400 || e.Error.Code != "client_too_old" || body.MinClient["runnel-androidtv"] != "1.2.0" || len(body.MinClient) != 1 {
				t.Errorf("%s %s with %q: %d %s", c.method, c.target, header, rec.Code, rec.Body)
			}
			if !strings.Contains(e.Error.Message, "update the app") {
				t.Errorf("the message does not say what to do: %q", e.Error.Message)
			}
		}
	}
	if logs := ts.log.String(); !strings.Contains(logs, "client refused as too old") || !strings.Contains(logs, "runnel-androidtv/1.1.9 (android-tv)") {
		t.Errorf("the refusal is not in the log:\n%s", logs)
	}

	// Served as before: at or above the minimum, a client with no minimum,
	// one that is not Runnel's, and a header that does not read.
	for _, header := range []string{
		"runnel-androidtv/1.2.0 (android-tv)", "runnel-androidtv/1.2.0-rc.1", "runnel-androidtv/v1.10.0", "runnel-androidtv/2.0.0",
		"runnel-web/0.0.1 (web)", "runnel-web/dev (web)", "runnel-android/0.0.1", "runnel-foo/0.0.1", "curl/8.5.0", "runnel-androidtv/dev",
		"runnel-androidtv", "runnel-androidtv/1.1", "garbage",
		"", // no header at all
	} {
		if rec, e := ts.withClient(t, "GET", "/api/v1/auth/me", header, token); rec.Code != 200 {
			t.Errorf("with %q: %d %+v", header, rec.Code, e)
		}
	}
	// Names are exact: another case is another client.
	if rec, _ := ts.withClient(t, "GET", "/api/v1/auth/me", "Runnel-AndroidTV/0.1.0", token); rec.Code != 200 {
		t.Errorf("another case: %d", rec.Code)
	}

	// GET /server and what is outside the API are never refused: a client
	// reads there what it needs, and the health check is a supervisor's.
	for _, target := range []string{"/api/v1/server", "/healthz"} {
		if rec, _ := ts.withClient(t, "GET", target, "runnel-androidtv/0.1.0", ""); rec.Code != 200 {
			t.Errorf("%s: %d", target, rec.Code)
		}
	}
	var got struct {
		API struct {
			MinClient map[string]string `json:"min_client"`
		} `json:"api"`
	}
	ts.do(t, "GET", "/api/v1/server", nil, &got)
	if got.API.MinClient["runnel-androidtv"] != "1.2.0" || got.API.MinClient["runnel-web"] != "0.0.0" || len(got.API.MinClient) != 2 {
		t.Errorf("api.min_client %v", got.API.MinClient)
	}
}

// TestTheOfficialClientsAreServedToday: nothing is refused until a release
// raises a minimum.
func TestTheOfficialClientsAreServedToday(t *testing.T) {
	ts := newTestServer(t)
	for app := range minClients {
		if rec, _ := ts.withClient(t, "GET", "/api/v1/home", app+"/0.0.0 (test)", ""); rec.Code != 401 {
			t.Errorf("%s: %d, want the answer of a call without a token", app, rec.Code)
		}
	}
}

// TestFeatureNames: one name for each addition, each named in the document,
// and a revision that rises with them.
func TestFeatureNames(t *testing.T) {
	// The first six are what version 1 was written with: a name is never
	// taken out, and an addition goes after them.
	first := []string{"changes", "collections", "credits", "list", "pairing", "prepare"}
	if len(features) <= len(first) || !slices.Equal(features[:len(first)], first) {
		t.Fatalf("features %v does not begin with %v", features, first)
	}
	seen := map[string]bool{}
	for _, f := range features {
		if f == "" || seen[f] || f != strings.ToLower(f) || strings.ContainsAny(f, " ,\"") {
			t.Errorf("feature %q is empty, repeated or not a plain name", f)
		}
		seen[f] = true
	}
	if revision() != len(features) {
		t.Errorf("revision %d, features %d", revision(), len(features))
	}

	// The example of section 3.1 is what this server says, so that it is
	// not a list of things that are not built.
	doc, err := os.ReadFile("../../docs/04-api.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`"revision": (\d+),\s*"features": \[([^\]]*)\]`).FindStringSubmatch(string(doc))
	if m == nil {
		t.Fatal("section 3.1 has no example of api.revision and api.features")
	}
	var inDoc []string
	for _, f := range regexp.MustCompile(`"([a-z0-9_]+)"`).FindAllStringSubmatch(m[2], -1) {
		inDoc = append(inDoc, f[1])
	}
	want := slices.Clone(features)
	slices.Sort(want)
	slices.Sort(inDoc)
	if !slices.Equal(want, inDoc) {
		t.Errorf("section 3.1 lists %v, the server %v", inDoc, want)
	}
	if m[1] != strconv.Itoa(revision()) {
		t.Errorf("section 3.1 says revision %s, the server %d", m[1], revision())
	}
	// Each name is explained in the document, in the list that follows.
	for _, f := range features {
		if !strings.Contains(string(doc), "- `"+f+"`") {
			t.Errorf("section 3.1 does not say what %q is", f)
		}
	}
}

// TestTheClientCheckAllocatesNothing: the check is on every request, so a
// request that is served, with the header or without, costs the memory
// collector nothing.
func TestTheClientCheckAllocatesNothing(t *testing.T) {
	ts := newTestServer(t)
	ts.setMinClient(map[string]string{"runnel-androidtv": "1.2.0"})
	for _, header := range []string{"", "runnel-androidtv/1.2.0 (android-tv)", "runnel-web/v0.4.0 (web)", "curl/8.5.0", "garbage"} {
		req := httptest.NewRequest("GET", "/api/v1/home", nil)
		if header != "" {
			req.Header.Set(clientHeader, header)
		}
		rec := httptest.NewRecorder()
		if n := testing.AllocsPerRun(100, func() {
			if ts.refuseOldClient(rec, req) {
				t.Fatal("refused")
			}
		}); n != 0 {
			t.Errorf("with %q the check allocates %v times a request", header, n)
		}
	}
}
