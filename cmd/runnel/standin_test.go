// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/meta/tmdb/standin"
)

// A build that is not linked with a stand-in has none: releases are built
// so (docs/02-architecture.md, section 12).
func TestNoStandInUnlessLinked(t *testing.T) {
	if providerStandIn != "" {
		t.Fatalf("providerStandIn is %q in an ordinary build", providerStandIn)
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
