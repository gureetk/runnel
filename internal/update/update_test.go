// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// standIn is a stand-in for GitHub's API: it records each request and
// answers with what the test sets.
type standIn struct {
	mu       sync.Mutex
	requests []*http.Request
	status   int
	header   http.Header
	body     string
}

func (s *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r)
	for k, v := range s.header {
		w.Header()[k] = v
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(s.status)
	io.WriteString(w, s.body)
}

func (s *standIn) set(status int, header http.Header, body string) {
	s.mu.Lock()
	s.status, s.header, s.body = status, header, body
	s.mu.Unlock()
}

// The list in no order, with a draft, a pre-release by its tag, a release
// GitHub marks as a pre-release, and tags of another form.
const releases = `[
 {"tag_name": "v0.4.0-rc.2", "draft": false, "prerelease": true, "html_url": "https://example.invalid/elsewhere"},
 {"tag_name": "v0.3.0", "draft": false, "prerelease": false},
 {"tag_name": "v0.9.0", "draft": true, "prerelease": false},
 {"tag_name": "v0.4.0-rc.10", "draft": false, "prerelease": true},
 {"tag_name": "nightly", "draft": false, "prerelease": false},
 {"tag_name": "v0.3.1", "draft": false, "prerelease": true},
 {"tag_name": "0.8.0", "draft": false, "prerelease": false},
 {"tag_name": "v0.2.0", "draft": false, "prerelease": false}
]`

func newChecker(t *testing.T, current string) (*Checker, *standIn) {
	t.Helper()
	s := &standIn{status: 200, body: releases}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	c := New(srv.URL, current, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.Now = func() time.Time { return time.Unix(1_796_000_000, 0) }
	return c, s
}

func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// A release behind a whole page of pre-releases is found on the next, and a
// server on a pre-release asks for no further page than it needs.
func TestAReleaseBehindAPageOfPreReleases(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		var list []release
		if page == "1" {
			for i := range perPage {
				list = append(list, release{Tag: fmt.Sprintf("v0.8.0-rc.%d", i+1), Prerelease: true})
			}
		} else {
			list = append(list, release{Tag: "v0.7.0"})
		}
		json.NewEncoder(w).Encode(list)
	}))
	t.Cleanup(srv.Close)
	for _, tc := range []struct{ current, newest, pages string }{
		{"v0.6.0", "v0.7.0", "1 2"},
		{"v0.6.0-rc.1", "v0.8.0-rc.100", "1"},
	} {
		pages = nil
		c := New(srv.URL, tc.current, slog.New(slog.NewTextHandler(io.Discard, nil)))
		c.Check(context.Background())
		if got := str(c.State().Newest); got != tc.newest || strings.Join(pages, " ") != tc.pages {
			t.Errorf("on %s: newest %s after pages %q, want %s after %q", tc.current, got, pages, tc.newest, tc.pages)
		}
	}
}

func TestRequest(t *testing.T) {
	c, s := newChecker(t, "v0.3.0")
	if c.Check(context.Background()) != Every {
		t.Fatal("a good check waits a day for the next")
	}
	r := s.requests[0]
	if r.Method != "GET" || r.URL.Path != "/repos/gureetk/runnel/releases" || r.URL.RawQuery != "per_page=100&page=1" {
		t.Errorf("asked %s %s", r.Method, r.URL)
	}
	want := map[string]string{"Accept": "application/vnd.github+json", "X-Github-Api-Version": "2026-03-10", "User-Agent": "runnel", "Accept-Encoding": "gzip"}
	var names []string
	for k := range r.Header {
		names = append(names, k)
		if w, ok := want[k]; !ok {
			t.Errorf("a header of the server's own: %s: %s", k, r.Header.Get(k))
		} else if r.Header.Get(k) != w {
			t.Errorf("%s: %q, want %q", k, r.Header.Get(k), w)
		}
	}
	sort.Strings(names)
	if len(names) != len(want) {
		t.Errorf("headers %v", names)
	}
}

func TestWhichCount(t *testing.T) {
	for _, tc := range []struct {
		current, newest, newer string
	}{
		// On a release, releases only: v0.3.1 is marked as a pre-release.
		{"v0.3.0", "v0.3.0", "false"},
		{"v0.2.0", "v0.3.0", "true"},
		// On a pre-release, pre-releases too, ordered by their numbers.
		{"v0.4.0-rc.2", "v0.4.0-rc.10", "true"},
		{"v0.4.0-rc.10", "v0.4.0-rc.10", "false"},
		// A build that is not a release: the newest of all, and no order.
		{"dev", "v0.4.0-rc.10", "<nil>"},
	} {
		c, _ := newChecker(t, tc.current)
		c.Check(context.Background())
		st := c.State()
		newer := "<nil>"
		if st.Newer != nil {
			newer = strconv.FormatBool(*st.Newer)
		}
		if !st.Check || st.Current != tc.current || str(st.Newest) != tc.newest || newer != tc.newer || st.Error != nil || st.CheckedAt == nil || *st.CheckedAt != 1_796_000_000_000 {
			t.Errorf("%s: newest %s, newer %s, error %s", tc.current, str(st.Newest), newer, str(st.Error))
		}
		if str(st.URL) != "https://github.com/gureetk/runnel/releases/tag/"+tc.newest {
			t.Errorf("%s: url %s, made from the tag", tc.current, str(st.URL))
		}
	}
}

func TestNoneCounts(t *testing.T) {
	c, s := newChecker(t, "v0.1.0")
	s.set(200, nil, `[{"tag_name": "v0.2.0-rc.1", "draft": false, "prerelease": true}]`)
	c.Check(context.Background())
	st := c.State()
	if st.Newest != nil || st.URL != nil || st.Newer == nil || *st.Newer || st.CheckedAt == nil {
		t.Errorf("none that counts: %+v", st)
	}
}

func TestBeforeTheFirst(t *testing.T) {
	c, s := newChecker(t, "v0.3.0")
	st := c.State()
	if !st.Check || st.Newest != nil || st.Newer != nil || st.URL != nil || st.CheckedAt != nil || st.Error != nil || len(s.requests) != 0 {
		t.Errorf("before any check: %+v", st)
	}
	off := Off("v0.3.0")
	if off.Check || off.Current != "v0.3.0" || off.Newest != nil || off.Newer != nil || off.CheckedAt != nil || off.Error != nil {
		t.Errorf("off: %+v", off)
	}
}

func TestFailures(t *testing.T) {
	c, s := newChecker(t, "v0.2.0")
	c.Check(context.Background())
	now := c.Now()
	for _, tc := range []struct {
		status int
		header http.Header
		body   string
		wait   time.Duration
	}{
		{500, nil, `{"message": "no"}`, Retry},
		{200, nil, `not json`, Retry},
		// The primary limit: until its reset, two hours on.
		{403, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {strconv.FormatInt(now.Add(2*time.Hour).Unix(), 10)}}, `{}`, 2 * time.Hour},
		// A secondary limit: retry-after's seconds.
		{429, http.Header{"Retry-After": {"10800"}}, `{}`, 3 * time.Hour},
		// One that asks for more than a day waits a day, however large.
		{429, http.Header{"Retry-After": {"9223372036854775807"}}, `{}`, Every},
		{403, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"9223372036854775807"}}, `{}`, Every},
		// A limit that asks for less than an hour still waits an hour.
		{429, http.Header{"Retry-After": {"60"}}, `{}`, Retry},
		{403, nil, `{}`, Retry},
	} {
		s.set(tc.status, tc.header, tc.body)
		if got := c.Check(context.Background()); got != tc.wait {
			t.Errorf("HTTP %d %v: waits %v, want %v", tc.status, tc.header, got, tc.wait)
		}
		st := c.State()
		if st.Error == nil || str(st.Newest) != "v0.3.0" || st.Newer == nil || !*st.Newer {
			t.Errorf("HTTP %d: the last good answer and the error: %+v %s", tc.status, st, str(st.Error))
		}
	}
	s.set(200, nil, releases)
	c.Check(context.Background())
	if st := c.State(); st.Error != nil {
		t.Errorf("a good check leaves an error: %s", str(st.Error))
	}
}

func TestUnreachable(t *testing.T) {
	c := New("http://127.0.0.1:1", "v0.3.0", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if c.Check(context.Background()) != Retry || c.State().Error == nil {
		t.Error("an address that does not answer: an error, and again in an hour")
	}
}

func TestRun(t *testing.T) {
	c, s := newChecker(t, "v0.3.0")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		c.Run(ctx, 10*time.Millisecond)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		n := len(s.requests)
		s.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no check after the first wait")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop with its context")
	}
	if s.requests[0].Header.Get("User-Agent") != "runnel" {
		t.Error("Run's request")
	}
}
