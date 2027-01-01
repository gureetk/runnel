// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/jellyfin"
	"github.com/gureetk/runnel/internal/meta/jellyfin/standin"
	"github.com/gureetk/runnel/internal/tasks"
)

func TestJellyfinUsers(t *testing.T) {
	ts := newTestServer(t)
	jf := &standin.Server{Key: "0123456789abcdef0123456789abcdef", Version: "12.4.0",
		Users: []standin.User{{ID: "5b4d20b7e5df4f2a8a2d3e4f5a6b7c8d", Name: "noor"}, {ID: "4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c", Name: "Ada"}}}
	url := jf.Start(t).URL

	var body struct {
		Version string `json:"version"`
		Users   []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"users"`
	}
	if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin/users", ts.adminToken, local,
		map[string]string{"url": url, "api_key": jf.Key}, &body); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	if body.Version != "12.4.0" || len(body.Users) != 2 || body.Users[0].Name != "Ada" || body.Users[0].ID != "4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c" {
		t.Fatalf("%+v", body)
	}

	gone := httptest.NewServer(nil)
	gone.Close()
	var e apiError
	for _, c := range []struct {
		body   map[string]string
		status int
		code   string
	}{
		{map[string]string{"url": url, "api_key": "another-key"}, 400, "bad_key"},
		{map[string]string{"url": gone.URL, "api_key": jf.Key}, 502, "upstream"},
		{map[string]string{"url": "jellyfin.lan", "api_key": jf.Key}, 400, "bad_request"},
		{map[string]string{"url": url, "api_key": "a,b"}, 400, "bad_request"},
		{map[string]string{"url": url}, 400, "bad_request"},
	} {
		e = apiError{}
		if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin/users", ts.adminToken, local, c.body, &e); rec.Code != c.status || e.Error.Code != c.code {
			t.Errorf("%v: %d %+v, want %d %s", c.body, rec.Code, e, c.status, c.code)
		}
	}
	// A redirect is not followed: its server is named, and nothing else of
	// where it points.
	jf.Redirect = "https://sign-in.invalid/hush?for=" + jf.Key
	e = apiError{}
	if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin/users", ts.adminToken, local,
		map[string]string{"url": url, "api_key": jf.Key}, &e); rec.Code != 502 || e.Error.Code != "upstream" ||
		!strings.Contains(e.Error.Message, "a redirect to https://sign-in.invalid, which is not followed") || strings.Contains(e.Error.Message, "hush") {
		t.Errorf("a redirect: %d %+v", rec.Code, e)
	}
	ts.addUser(t, "ada", "correct horse", true)
	noor := ts.signIn(t, "noor", false, "tv")
	if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin/users", noor, "", map[string]string{"url": url, "api_key": jf.Key}, nil); rec.Code != 403 {
		t.Fatalf("someone who is no admin: %d", rec.Code)
	}
}

func TestImportAPI(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	ada := ts.signIn(t, "ada", true, "tv")
	gate := tasks.NewGate()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	im := jellyfin.NewImporter(ts.db, t.TempDir(), gate, log)
	q := tasks.New(ts.db, gate, log)
	q.Register(im.Kind())
	ts.imports = im
	drain := func() {
		t.Helper()
		if err := q.Drain(ctx); err != nil {
			t.Fatal(err)
		}
	}
	films, _ := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{"/srv/films"}, 1)
	b := &browse{testServer: ts}
	b.applyAndBuild(t, films, db.ScanChanges{New: filmFiles("Low Water (2001)")}, 0)
	jf := &standin.Server{Key: "0123456789abcdef0123456789abcdef", Version: "12.4.0",
		Users: []standin.User{{ID: "4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c", Name: "Ada"}},
		Items: []standin.Item{{ID: "a1", Type: "Movie", Path: "/films/Low Water (2001)/Low Water (2001).mkv",
			ProviderIDs: map[string]string{"Tmdb": "101"},
			DateCreated: "2020-03-01T00:00:00.0000000Z",
			UserData:    map[string]standin.UserData{"4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c": {Played: true, PlayCount: 1, LastPlayedDate: "2026-10-01T20:00:00Z", IsFavorite: true}}},
			{ID: "a2", Type: "Movie", Path: "/films/Gone (2000)/Gone (2000).mkv"}},
		People: map[string]int{"4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c": 2}}
	url := jf.Start(t).URL
	body := map[string]any{"url": url, "api_key": jf.Key, "users": map[string]string{"ada": "ada"},
		"paths": []map[string]string{{"from": "/films", "to": "/srv/films"}}}

	var e apiError
	if rec := ts.call(t, "GET", "/api/v1/admin/import/jellyfin", ts.adminToken, local, nil, &e); rec.Code != 404 {
		t.Fatalf("before any import: %d", rec.Code)
	}
	if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin", ts.adminToken, local, body, nil); rec.Code != 202 {
		t.Fatalf("start: %d", rec.Code)
	}
	drain()
	var rep jellyfin.Report
	if rec := ts.call(t, "GET", "/api/v1/admin/import/jellyfin", ts.adminToken, local, nil, &rep); rec.Code != 200 ||
		rep.State != "done" || !rep.DryRun || rep.Joined != 1 || rep.NotJoined != 1 || rep.Matches != 1 || rep.States["ada"] != 1 ||
		len(rep.Missing) != 1 || rep.Missing[0].Reason != "no file at that path here" {
		t.Fatalf("a dry run, unless asked otherwise: %d %+v", rec.Code, rep)
	}
	// The fields by their names, as a client reads them.
	var raw map[string]any
	ts.call(t, "GET", "/api/v1/admin/import/jellyfin", ts.adminToken, local, nil, &raw)
	if listed, _ := raw["listed"].(map[string]any); raw["added"] != 1.0 || listed["ada"] != 1.0 || raw["favorites_left_out"] != 2.0 {
		t.Fatalf("the days added and the favourites: %v", raw)
	}
	body["dry_run"] = false
	release := gate.Hold()
	if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin", ts.adminToken, local, body, nil); rec.Code != 202 {
		t.Fatalf("start the import: %d", rec.Code)
	}
	if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin", ts.adminToken, local, body, &e); rec.Code != 409 || e.Error.Code != "conflict" {
		t.Fatalf("while one runs: %d %+v", rec.Code, e)
	}
	ts.call(t, "GET", "/api/v1/admin/import/jellyfin", ts.adminToken, local, nil, &rep)
	if rep.State != "running" {
		t.Fatalf("held at the gate: %+v", rep)
	}
	release()
	// A count that Jellyfin fails to give is null, and the import is done.
	jf.FailCounts = 500
	drain()
	ts.call(t, "GET", "/api/v1/admin/import/jellyfin?full=true", ts.adminToken, local, nil, &rep)
	clear(raw)
	ts.call(t, "GET", "/api/v1/admin/import/jellyfin", ts.adminToken, local, nil, &raw)
	if v, there := raw["favorites_left_out"]; !there || v != nil {
		t.Fatalf("a count that is not known: %v", raw)
	}
	if rep.State != "done" || rep.DryRun || rep.States["ada"] != 1 || rep.Added != 1 || rep.Listed["ada"] != 1 || rep.LeftOut != nil {
		t.Fatalf("the import: %+v", rep)
	}
	var list struct {
		Items []struct {
			Title   string `json:"title"`
			AddedAt int64  `json:"added_at"`
		} `json:"items"`
	}
	if rec := ts.call(t, "GET", "/api/v1/items?list=true", ada, "", nil, &list); rec.Code != 200 || len(list.Items) != 1 ||
		list.Items[0].Title != "Low Water" || list.Items[0].AddedAt != 1583020800000 {
		t.Fatalf("Ada's My list: %d %+v", rec.Code, list)
	}

	for _, c := range []struct {
		body   map[string]any
		status int
		code   string
	}{
		{map[string]any{"url": url, "api_key": jf.Key, "users": map[string]string{"kim": "ada"}}, 400, "bad_request"},
		{map[string]any{"url": url, "api_key": "wrong-key"}, 400, "bad_key"},
		{map[string]any{"url": "jellyfin.lan", "api_key": jf.Key}, 400, "bad_request"},
	} {
		e = apiError{}
		if rec := ts.call(t, "POST", "/api/v1/admin/import/jellyfin", ts.adminToken, local, c.body, &e); rec.Code != c.status || e.Error.Code != c.code {
			t.Errorf("%v: %d %+v, want %d %s", c.body, rec.Code, e, c.status, c.code)
		}
	}
	if rec := ts.call(t, "GET", "/api/v1/admin/import/jellyfin?full=yes", ts.adminToken, local, nil, &e); rec.Code != 400 {
		t.Fatalf("full=yes: %d", rec.Code)
	}
}
