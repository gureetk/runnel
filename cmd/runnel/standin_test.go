// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/meta/tmdb/standin"
	"github.com/gureetk/runnel/internal/update"
)

// A build that is not linked with a stand-in has none: releases are built
// so (docs/02-architecture.md, section 12).
func TestNoStandInUnlessLinked(t *testing.T) {
	if providerStandIn != "" {
		t.Fatalf("providerStandIn is %q in an ordinary build", providerStandIn)
	}
	if releasesStandIn != "" {
		t.Fatalf("releasesStandIn is %q in an ordinary build", releasesStandIn)
	}
}

func TestParseStandIn(t *testing.T) {
	for in, want := range map[string]standIn{
		"http://127.0.0.1:18900":  {api: "http://127.0.0.1:18900/3", images: "http://127.0.0.1:18900/t/p/", origin: "http://127.0.0.1:18900"},
		"http://127.0.0.1:18900/": {api: "http://127.0.0.1:18900/3", images: "http://127.0.0.1:18900/t/p/", origin: "http://127.0.0.1:18900"},
		"https://tmdb.test":       {api: "https://tmdb.test/3", images: "https://tmdb.test/t/p/", origin: "https://tmdb.test"},
		"http://[::1]:18900":      {api: "http://[::1]:18900/3", images: "http://[::1]:18900/t/p/", origin: "http://[::1]:18900"},
	} {
		if got, err := parseStandIn(in); err != nil || got != want {
			t.Errorf("%q: %+v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "127.0.0.1:18900", "ftp://tmdb.test", "http://", "http://:80", "http://tmdb.test/3",
		"http://tmdb.test?x=1", "http://tmdb.test#a", "http://u:p@tmdb.test", "http:tmdb.test", "http://tmdb.test:80:90"} {
		if got, err := parseStandIn(bad); err == nil {
			t.Errorf("%q: %+v, no error", bad, got)
		}
	}
}

// TestADevelopmentBuild: a server whose build names a stand-in for TMDB
// checks a new key there, says in its log that it is a development build,
// and lets the web interface load pictures from the stand-in.
func TestADevelopmentBuild(t *testing.T) {
	si := &standin.Server{APIKey: "0000invented0000key0000"}
	ts := si.Start(t)
	providerStandIn = ts.URL
	t.Cleanup(func() { providerStandIn = "" })
	srv := startServer(t)
	srv.waitFor(t, `level=WARN msg="this is a development build: it talks to a stand-in for TMDB, not to TMDB" address=`+ts.URL)

	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var refused *apiError
	if err := client.do(ctx, "PATCH", "/admin/settings", map[string]any{"tmdb_key": "1111refused1111key1111"}, nil); !errors.As(err, &refused) || refused.Code != "bad_key" {
		t.Errorf("a key the stand-in refuses: %v", err)
	}
	var settings struct {
		TMDBKey struct {
			Set bool  `json:"set"`
			OK  *bool `json:"ok"`
		} `json:"tmdb_key"`
	}
	if err := client.do(ctx, "PATCH", "/admin/settings", map[string]any{"tmdb_key": si.APIKey}, &settings); err != nil ||
		!settings.TMDBKey.Set || settings.TMDBKey.OK == nil || !*settings.TMDBKey.OK {
		t.Fatalf("a key the stand-in takes: %+v, %v", settings, err)
	}
	asked := si.Requests()
	if len(asked) != 2 || asked[0].URL.Path != "/3/configuration" || asked[1].URL.Path != "/3/configuration" {
		t.Errorf("the stand-in was asked %d times: %v", len(asked), asked)
	}

	resp, err := http.Get("http://" + srv.addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' "+ts.URL+";") || strings.Contains(csp, "image.tmdb.org") {
		t.Errorf("the page's policy: %q", csp)
	}
}

// TestTheUpdateCheck: a development build that names a stand-in for
// GitHub asks it for the releases once the first wait is over, with the
// three headers and nothing of the server's, and GET /admin/update says
// what it found. With the check off, nothing is asked.
func TestTheUpdateCheck(t *testing.T) {
	var mu sync.Mutex
	var asked []*http.Request
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"tag_name": "v9.0.0-rc.1", "draft": false, "prerelease": true}, {"tag_name": "v8.1.0", "draft": false, "prerelease": false}]`)
	}))
	t.Cleanup(gh.Close)
	releasesStandIn = gh.URL
	updateFirst = 10 * time.Millisecond
	t.Cleanup(func() { releasesStandIn, updateFirst = "", update.First })
	var said bytes.Buffer
	if code := run([]string{"version"}, os.Stdin, &said, io.Discard); code != 0 || !strings.Contains(said.String(), "GitHub's releases are a stand-in at "+gh.URL) {
		t.Errorf("version of a build with a stand-in: %d %q", code, said.String())
	}

	type state struct {
		Check   bool    `json:"check"`
		Current string  `json:"current"`
		Newest  *string `json:"newest"`
		Newer   *bool   `json:"newer"`
		Install string  `json:"install"`
	}
	read := func(srv *running) state {
		t.Helper()
		client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
		if err != nil {
			t.Fatal(err)
		}
		var st state
		if err := client.do(context.Background(), "GET", "/admin/update", nil, &st); err != nil {
			t.Fatal(err)
		}
		return st
	}

	off := startServer(t)
	time.Sleep(100 * time.Millisecond)
	if st := read(off); st.Check || st.Current != version || st.Newest != nil || st.Install != "service" {
		t.Errorf("off: %+v", st)
	}
	off.stop()
	mu.Lock()
	n := len(asked)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("with the check off, %d requests", n)
	}

	// Runnel's image sets RUNNEL_INSTALL=container.
	on := startServer(t, func(c *config.Config) { c.UpdateCheck, c.Install = true, config.InstallContainer })
	on.waitFor(t, `level=WARN msg="this is a development build: it asks a stand-in for GitHub for releases, not GitHub" address=`+gh.URL)
	on.waitFor(t, `msg="checked for a newer release"`)
	st := read(on)
	// A build that is not a release counts pre-releases, and has no order.
	if !st.Check || st.Current != "dev" || st.Newest == nil || *st.Newest != "v9.0.0-rc.1" || st.Newer != nil || st.Install != "container" {
		t.Errorf("on: %+v", st)
	}
	mu.Lock()
	r := asked[0]
	mu.Unlock()
	if r.URL.Path != "/repos/gureetk/runnel/releases" || r.Header.Get("User-Agent") != "runnel" || r.Header.Get("X-Github-Api-Version") != "2026-03-10" ||
		r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		t.Errorf("the request: %s %v", r.URL, r.Header)
	}
}
