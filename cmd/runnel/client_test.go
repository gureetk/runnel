// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/api"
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

// TestTheSubcommandsWaitAsLongAsTheServerWorks: a call that the server has
// longer for is waited for past that time, and any other for 30 seconds.
func TestTheSubcommandsWaitAsLongAsTheServerWorks(t *testing.T) {
	w := waits{}
	c := &adminClient{base: "http://127.0.0.1:1" + api.Prefix, token: "invented", http: &http.Client{Transport: w}}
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
