// SPDX-License-Identifier: GPL-3.0-or-later

// Package update asks GitHub once a day whether a newer release of Runnel
// exists, and keeps the answer for an admin to read (D47;
// docs/02-architecture.md, section 12.1; docs/04-api.md, section 8.8). It
// never updates the server.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// GitHub is the address the check asks. Only a development build, or a
// test, gives the checker another.
const GitHub = "https://api.github.com"

const (
	repo       = "gureetk/runnel"
	apiVersion = "2026-03-10"
	// userAgent names the program, as GitHub asks, and nothing of the
	// server: the same from every server, with no version.
	userAgent = "runnel"
	// maxBody bounds the answer read: 100 releases with their notes.
	maxBody = 8 << 20
	// perPage is how many releases a page of the list holds, GitHub's most,
	// and maxPages how many pages a check reads at most.
	perPage  = 100
	maxPages = 10

	// Every is how often the check runs, and Retry how soon after a
	// failure.
	Every = 24 * time.Hour
	Retry = time.Hour
	// First is how long after the start the first check runs.
	First = 5 * time.Minute
)

// State is GET /admin/update's body.
type State struct {
	Check     bool    `json:"check"`
	Current   string  `json:"current"`
	Newest    *string `json:"newest"`
	Newer     *bool   `json:"newer"`
	URL       *string `json:"url"`
	CheckedAt *int64  `json:"checked_at"`
	Error     *string `json:"error"`
}

// Off is the state of a server whose environment turned the check off.
func Off(current string) State { return State{Check: false, Current: current} }

// Checker asks GitHub and keeps the last good answer, in memory only.
type Checker struct {
	base    string
	current string
	client  *http.Client
	log     *slog.Logger
	// Now is the clock, replaced in tests.
	Now func() time.Time

	mu      sync.Mutex
	good    bool
	newest  string
	checked time.Time
	err     string
}

// New makes a checker for a server of version current that asks base,
// GitHub's API or a stand-in for it.
func New(base, current string, log *slog.Logger) *Checker {
	return &Checker{base: base, current: current, client: &http.Client{Timeout: 30 * time.Second}, log: log, Now: time.Now}
}

// Run checks after first, then every day, and an hour after a failure or
// later when GitHub asks for longer, until ctx ends.
func (c *Checker) Run(ctx context.Context, first time.Duration) {
	wait := first
	for {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		wait = c.Check(ctx)
	}
}

// release is what the check reads of each of GitHub's releases.
type release struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// Check asks GitHub once, and for further pages of the list while it has
// not seen a release that counts, and returns how long to wait before the
// next check.
func (c *Checker) Check(ctx context.Context) time.Duration {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var list []release
	for page := 1; page <= maxPages; page++ {
		got, wait := c.page(ctx, page)
		if wait != 0 {
			return wait
		}
		list = append(list, got...)
		// The list comes with the latest made first: a server on a release
		// may have to look past a page of pre-releases for one.
		if len(got) < perPage || pick(list, c.current) != "" {
			break
		}
	}
	newest := pick(list, c.current)
	c.mu.Lock()
	c.good, c.newest, c.checked, c.err = true, newest, c.Now(), ""
	c.mu.Unlock()
	st := c.State()
	c.log.Info("checked for a newer release", "current", c.current, "newest", newest, "newer", st.Newer != nil && *st.Newer)
	return Every
}

// page reads one page of the list. A wait other than 0 says that it was not
// read, and how long to wait before the next check.
func (c *Checker) page(ctx context.Context, n int) ([]release, time.Duration) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/repos/%s/releases?per_page=%d&page=%d", c.base, repo, perPage, n), nil)
	if err != nil {
		return nil, c.fail(err.Error(), Retry)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil && ctx.Err() != context.DeadlineExceeded {
			return nil, Retry
		}
		return nil, c.fail("GitHub could not be reached: "+err.Error(), Retry)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		wait := limitWait(resp.Header, c.Now())
		if wait < Retry {
			wait = Retry
		}
		return nil, c.fail(fmt.Sprintf("GitHub asked the server to wait (HTTP %d)", resp.StatusCode), wait)
	case resp.StatusCode != http.StatusOK:
		return nil, c.fail(fmt.Sprintf("GitHub answered HTTP %d", resp.StatusCode), Retry)
	}
	var list []release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&list); err != nil {
		return nil, c.fail("GitHub's list of releases could not be read", Retry)
	}
	return list, 0
}

// fail keeps the message beside the last good answer.
func (c *Checker) fail(msg string, wait time.Duration) time.Duration {
	c.mu.Lock()
	c.err = msg
	c.mu.Unlock()
	c.log.Warn("the check for a newer release failed", "err", msg, "next", wait.Round(time.Minute).String())
	return wait
}

// limitWait is how long GitHub asked for: retry-after's seconds, or until
// x-ratelimit-reset when x-ratelimit-remaining is 0. No answer puts the next
// check further off than one that succeeds would.
func limitWait(h http.Header, now time.Time) time.Duration {
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s > 0 {
		// Capped as seconds: a large number would overflow as a duration.
		return time.Duration(min(s, int(Every/time.Second))) * time.Second
	}
	if h.Get("X-Ratelimit-Remaining") == "0" {
		if r, err := strconv.ParseInt(h.Get("X-Ratelimit-Reset"), 10, 64); err == nil {
			// Compared as seconds: the furthest do not fit a time.
			if r >= now.Add(Every).Unix() {
				return Every
			}
			if d := time.Unix(r, 0).Sub(now); d > 0 {
				return d
			}
		}
	}
	return 0
}

// pick is the newest release that counts for a server of version current:
// on a release, releases only; on a pre-release or a build that is not a
// release, pre-releases too. Drafts and tags of another form are left out.
func pick(list []release, current string) string {
	cur, ok := parse(current)
	withPre := !ok || len(cur.pre) > 0
	var best version
	tag := ""
	for _, r := range list {
		if r.Draft {
			continue
		}
		v, ok := parse(r.Tag)
		if !ok {
			continue
		}
		if (r.Prerelease || len(v.pre) > 0) && !withPre {
			continue
		}
		if tag == "" || compare(v, best) > 0 {
			best, tag = v, r.Tag
		}
	}
	return tag
}

// URL is a release's page, made from its tag.
func URL(tag string) string {
	return "https://github.com/" + repo + "/releases/tag/" + url.PathEscape(tag)
}

// State is what an admin reads.
func (c *Checker) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := State{Check: true, Current: c.current}
	if c.good {
		at := c.checked.UnixMilli()
		s.CheckedAt = &at
		if c.newest != "" {
			n, u := c.newest, URL(c.newest)
			s.Newest, s.URL = &n, &u
		}
		if cur, ok := parse(c.current); ok {
			newer := false
			if n, ok := parse(c.newest); ok {
				newer = compare(n, cur) > 0
			}
			s.Newer = &newer
		}
	}
	if c.err != "" {
		e := c.err
		s.Error = &e
	}
	return s
}
