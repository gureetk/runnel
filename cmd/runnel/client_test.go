// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/api"
	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/config"
)

// waits is a server that answers at once, and keeps how long each call
// would have waited for it.
type waits map[string]time.Duration

func (w waits) RoundTrip(r *http.Request) (*http.Response, error) {
	until, _ := r.Context().Deadline()
	w[r.Method+" "+strings.TrimPrefix(r.URL.Path, api.Prefix)] = time.Until(until)
	body := `{"libraries": [{"id": 1, "name": "Films", "roots": [{"id": 1}]}], "id": 1, "state": "done"}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// TestAddressesThatFitNoURL: an address that the server can listen on is one
// that runnel health and the subcommands reach it at, a port's name and an
// address with a zone among them.
func TestAddressesThatFitNoURL(t *testing.T) {
	var asked []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		io.WriteString(w, "{}")
	})
	reach := func(listen string) {
		t.Helper()
		asked = nil
		if err := health(localAddress(listen)); err != nil {
			t.Errorf("%s: runnel health: %v", listen, err)
		}
		dir := t.TempDir()
		if _, err := auth.WriteAdminToken(dir); err != nil {
			t.Fatal(err)
		}
		c, err := newAdminClient(config.Config{Listen: listen, DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.do(context.Background(), "GET", "/admin/users", nil, nil); err != nil {
			t.Errorf("%s: a subcommand: %v", listen, err)
		}
		if want := []string{"/healthz", api.Prefix + "/admin/users"}; !slices.Equal(asked, want) {
			t.Errorf("%s: asked for %q", listen, asked)
		}
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	// Go takes a port with a sign, and a URL does not. This runs everywhere,
	// where the two below need a free port and IPv6.
	reach(":+" + port)
	for _, listen := range []string{"127.0.0.1:http-alt", "[::1%lo]:0"} {
		l, err := net.Listen("tcp", listen)
		if err != nil {
			t.Logf("%s cannot be listened on here: %v", listen, err)
			continue
		}
		go http.Serve(l, h)
		if strings.HasSuffix(listen, ":0") {
			_, port, _ := net.SplitHostPort(l.Addr().String())
			listen = strings.TrimSuffix(listen, "0") + port
		}
		reach(listen)
		l.Close()
	}
}

// TestTheSubcommandsWaitAsLongAsTheServerWorks: a call that the server has
// longer for is waited for past that time, and any other for 30 seconds.
func TestTheSubcommandsWaitAsLongAsTheServerWorks(t *testing.T) {
	w := waits{}
	c := &adminClient{at: "127.0.0.1:1", token: "invented", http: &http.Client{Transport: w}}
	ctx := context.Background()
	for _, err := range []error{
		backup(ctx, c, io.Discard),
		report(ctx, c, 0, "", false, io.Discard),
		jellyfinUsers(ctx, c, "http://192.0.2.7:8096", "key", io.Discard),
		importJellyfin(ctx, c, map[string]any{}, io.Discard),
		libraryAdd(ctx, c, "Films", "movies", "default", []string{"/srv/films"}, io.Discard),
		libraryMoveRoot(ctx, c, 1, "/mnt/films", io.Discard),
		libraryRemove(ctx, c, 1, true, nil, io.Discard, io.Discard),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for call, limit := range map[string]time.Duration{
		"POST /admin/backup":                api.BackupLimit,
		"GET /admin/parse-report":           api.ReportLimit,
		"POST /admin/import/jellyfin/users": api.JellyfinLimit,
		"POST /admin/import/jellyfin":       api.JellyfinLimit,
		"GET /admin/import/jellyfin":        0,
		"POST /admin/libraries":             api.LibraryLimit,
		"GET /admin/libraries":              0,
		"PATCH /admin/libraries/1":          api.LibraryLimit,
		"DELETE /admin/libraries/1":         api.LibraryLimit,
	} {
		if got := w[call]; got < limit+25*time.Second || got > limit+30*time.Second {
			t.Errorf("%s: waited for %v, want 30 s more than the server's %v", call, got, limit)
		}
	}
}
