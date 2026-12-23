// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/tasks"
)

// animeServer stands in for GitHub: the titles' file behind a "latest"
// address that redirects to a release's tag, and the mapping with an
// ETag. It counts the bodies it sends.
type animeServer struct {
	mu     sync.Mutex
	tag    string
	titles string
	xml    string
	etag   string
	bodies map[string]int
	during func() // called while the mapping is sent, when set
}

func (s *animeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.URL.Path == "/releases/latest/download/aod.jsonl":
		http.Redirect(w, r, "/releases/download/"+s.tag+"/aod.jsonl", http.StatusFound)
	case strings.HasPrefix(r.URL.Path, "/releases/download/"):
		s.bodies["titles"]++
		io.WriteString(w, s.titles)
	case r.URL.Path == "/master/anime-list-master.xml":
		if r.Header.Get("If-None-Match") == s.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", s.etag)
		s.bodies["map"]++
		if s.during != nil {
			s.during()
		}
		io.WriteString(w, s.xml)
	default:
		http.NotFound(w, r)
	}
}

// Invented anime, in anime-offline-database's shape: one that AniDB has
// with two synonyms, one AniDB has not, a line that cannot be read, and
// one more of AniDB's.
const animeTitles = `{"$schema":"x","license":{"name":"ODbL"},"repository":"x","lastUpdate":"2099-01-01"}
{"sources":["https://anidb.net/anime/101","https://myanimelist.net/anime/9"],"title":"Hoshi no Tsuri","type":"TV","episodes":24,"status":"FINISHED","animeSeason":{"season":"SPRING","year":2010},"synonyms":["Star Fishing","Hoshi no Tsuri!"]}
{"sources":["https://myanimelist.net/anime/10"],"title":"Not On AniDB","type":"TV","animeSeason":{"year":2011},"synonyms":[]}
{"sources":["https://anidb.net/anime/
{"sources":["https://anidb.net/anime/202"],"title":"Kaze Ressha","type":"MOVIE","animeSeason":{"season":"UNDEFINED","year":null},"synonyms":["Wind Train"]}
`

const animeXML = `<?xml version="1.0" encoding="utf-8"?>
<anime-list>
  <anime anidbid="101" tvdbid="1" defaulttvdbseason="1" episodeoffset="" tmdbtv="5001" tmdbseason="2" tmdboffset="12" tmdbid="" imdbid="">
    <name>Hoshi no Tsuri</name>
    <mapping-list><mapping anidbseason="0" tmdbseason="0">;1-2;</mapping></mapping-list>
  </anime>
  <anime anidbid="202" tvdbid="movie" defaulttvdbseason="1" episodeoffset="" tmdbtv="" tmdbseason="" tmdboffset="" tmdbid="7001" imdbid="">
    <name>Kaze Ressha</name>
  </anime>
  <anime anidbid="303" tvdbid="" defaulttvdbseason="" episodeoffset="" tmdbtv="" tmdbseason="" tmdboffset="" tmdbid="" imdbid=""><name>Nothing Known</name></anime>
</anime-list>
`

// TestAnimeFiles: nothing is downloaded until an admin agrees; then each
// file is read into the database, as a stream, keeping the titles of what
// AniDB has and the mapping to TMDB; a release whose tag has not changed,
// or a mapping that answers 304, is not read again, and a new release
// replaces the old rows; withdrawing the agreement drops them (D54; 06
// §6.4, §6.5).
func TestAnimeFiles(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	srv := &animeServer{tag: "2099-01", titles: animeTitles, xml: animeXML, etag: `"one"`, bodies: map[string]int{}}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := NewAnime(d, log)
	a.SetURL("anime-offline-database.jsonl", ts.URL+"/releases/latest/download/aod.jsonl")
	a.SetURL("anime-list-master.xml", ts.URL+"/master/anime-list-master.xml")
	clock := time.UnixMilli(1_800_000_000_000)
	a.now = func() time.Time { return clock }
	q := tasks.New(d, tasks.NewGate(), log)
	a.Queued = q.Wake
	q.Register(a.Kind())
	changed := 0
	a.Changed = func(context.Context) error { changed++; return nil }
	round := func() int {
		t.Helper()
		n, err := a.Queue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := q.Drain(ctx); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if n := round(); n != 0 || len(srv.bodies) != 0 {
		t.Fatalf("downloaded without an agreement: %d %v", n, srv.bodies)
	}
	on := "on"
	if err := d.SetSetting(ctx, AnimeSetting, &on); err != nil {
		t.Fatal(err)
	}
	if n := round(); n != 2 {
		t.Fatalf("queued %d", n)
	}
	have, _ := d.AnimeSources(ctx)
	if s := have["anime-offline-database.jsonl"]; s.Entries != 2 || s.Version != "tag:2099-01" || s.FetchedAt != clock.UnixMilli() {
		t.Errorf("the titles: %+v", s)
	}
	if s := have["anime-list-master.xml"]; s.Entries != 2 || s.Version != `"one"` {
		t.Errorf("the mapping: %+v", s)
	}
	if titles, maps, _ := d.AnimeRows(ctx); titles != 4 || maps != 2 {
		t.Errorf("rows: %d titles, %d entries; want 4 (two of each: a synonym that normalises as the title is one) and 2", titles, maps)
	}
	if changed != 1 {
		t.Errorf("told of a change %d times, want once, when both were held", changed)
	}

	// Within a week and a day nothing is due.
	clock = clock.Add(23 * time.Hour)
	if n := round(); n != 0 {
		t.Errorf("queued %d within a day", n)
	}
	// A day later the mapping answers 304; a week later the release has
	// the same tag: neither is read again.
	clock = clock.Add(8 * 24 * time.Hour)
	if n := round(); n != 2 || srv.bodies["titles"] != 1 || srv.bodies["map"] != 1 {
		t.Errorf("unchanged files: queued %d, bodies %v", n, srv.bodies)
	}
	// A new release replaces the rows.
	srv.mu.Lock()
	srv.tag = "2099-02"
	srv.titles = strings.Replace(animeTitles, `"Star Fishing",`, "", 1)
	srv.mu.Unlock()
	clock = clock.Add(8 * 24 * time.Hour)
	round()
	if titles, _, _ := d.AnimeRows(ctx); titles != 3 || srv.bodies["titles"] != 2 || changed != 2 {
		t.Errorf("after a new release: %d titles, bodies %v, told of %d changes", titles, srv.bodies, changed)
	}

	// Withdrawn while a file is read: what it read is dropped with the
	// rest.
	srv.mu.Lock()
	srv.etag = `"two"`
	srv.during = func() { d.SetSetting(ctx, AnimeSetting, nil) }
	srv.mu.Unlock()
	clock = clock.Add(2 * 24 * time.Hour)
	if n := round(); n != 1 || srv.bodies["map"] != 2 {
		t.Fatalf("the mapping's download: queued %d, bodies %v", n, srv.bodies)
	}
	if titles, maps, _ := d.AnimeRows(ctx); titles != 0 || maps != 0 || changed != 2 {
		t.Errorf("withdrawn during a download: %d titles, %d entries, told of %d changes", titles, maps, changed)
	}
	if have, _ := d.AnimeSources(ctx); len(have) != 0 {
		t.Errorf("sources kept: %+v", have)
	}
	if err := d.SetSetting(ctx, AnimeSetting, &on); err != nil {
		t.Fatal(err)
	}

	// Withdrawn: nothing is downloaded, and a queued download does nothing.
	if err := d.SetSetting(ctx, AnimeSetting, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.DropAnime(ctx); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(30 * 24 * time.Hour)
	if n := round(); n != 0 {
		t.Errorf("queued %d after the agreement was withdrawn", n)
	}
	if titles, maps, _ := d.AnimeRows(ctx); titles != 0 || maps != 0 {
		t.Errorf("rows after dropping: %d %d", titles, maps)
	}
}

// TestAnimeEmptyDownload: an answer that holds no entry, such as an empty
// one or an error page sent with 200, is a download that failed: what is
// held stays, with the version it was read from (06 §6.4).
func TestAnimeEmptyDownload(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "an error page": "<html><body>Try again later.</body></html>\n"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			d, err := db.Open(ctx, filepath.Join(t.TempDir(), "runnel.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			srv := &animeServer{tag: "2099-01", titles: animeTitles, xml: animeXML, etag: `"one"`, bodies: map[string]int{}}
			ts := httptest.NewServer(srv)
			t.Cleanup(ts.Close)
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			a := NewAnime(d, log)
			a.SetURL("anime-offline-database.jsonl", ts.URL+"/releases/latest/download/aod.jsonl")
			a.SetURL("anime-list-master.xml", ts.URL+"/master/anime-list-master.xml")
			clock := time.UnixMilli(1_800_000_000_000)
			a.now = func() time.Time { return clock }
			q := tasks.New(d, tasks.NewGate(), log)
			a.Queued = q.Wake
			q.Register(a.Kind())
			changed := 0
			a.Changed = func(context.Context) error { changed++; return nil }
			on := "on"
			if err := d.SetSetting(ctx, AnimeSetting, &on); err != nil {
				t.Fatal(err)
			}
			round := func() {
				t.Helper()
				if _, err := a.Queue(ctx); err != nil {
					t.Fatal(err)
				}
				if err := q.Drain(ctx); err != nil {
					t.Fatal(err)
				}
			}
			round()

			srv.mu.Lock()
			srv.tag, srv.titles = "2099-02", body
			srv.etag, srv.xml = `"two"`, body
			srv.mu.Unlock()
			clock = clock.Add(8 * 24 * time.Hour)
			round()
			have, err := d.AnimeSources(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for file, version := range map[string]string{"anime-offline-database.jsonl": "tag:2099-01", "anime-list-master.xml": `"one"`} {
				if s := have[file]; s.Version != version || s.Entries != 2 {
					t.Errorf("%s is held as %+v", file, s)
				}
			}
			if titles, maps, err := d.AnimeRows(ctx); err != nil || titles != 4 || maps != 2 {
				t.Errorf("%d titles and %d entries are left, want 4 and 2: %v", titles, maps, err)
			}
			if srv.bodies["titles"] != 2 || srv.bodies["map"] != 2 || changed != 1 {
				t.Errorf("read %v, told of %d changes", srv.bodies, changed)
			}
		})
	}
}

// TestAnimeDownloadsRefused: a download that may be part of a file, one
// larger than a file may be, and one sent from an encrypted address to a
// plain one each fail, and nothing is held of them (06 §6.4).
func TestAnimeDownloadsRefused(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, animeTitles)
	}))
	t.Cleanup(plain.Close)
	noLength := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// An answer whose end is the end of the connection.
		c, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		buf.WriteString("HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n" + animeTitles)
		buf.Flush()
	}))
	t.Cleanup(noLength.Close)
	downgrade := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusFound))
	t.Cleanup(downgrade.Close)

	for name, c := range map[string]struct {
		url    string
		limit  int64
		client *http.Client
		why    string
	}{
		"no length":       {url: noLength.URL, why: "gives no length"},
		"too large":       {url: plain.URL, limit: int64(len(animeTitles)) - 1, why: "larger than"},
		"just small":      {url: plain.URL, limit: int64(len(animeTitles))},
		"off to plain":    {url: downgrade.URL, client: downgrade.Client(), why: "without TLS"},
		"plain all along": {url: plain.URL},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			d, err := db.Open(ctx, filepath.Join(t.TempDir(), "runnel.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			a := NewAnime(d, slog.New(slog.NewTextHandler(io.Discard, nil)))
			a.SetURL("anime-offline-database.jsonl", c.url)
			if c.limit > 0 {
				a.limit = c.limit
			}
			if c.client != nil {
				a.http = c.client
			}
			on := "on"
			if err := d.SetSetting(ctx, AnimeSetting, &on); err != nil {
				t.Fatal(err)
			}
			err = a.fetch(ctx, AnimeFiles[0])
			switch {
			case c.why == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.why != "" && (err == nil || !strings.Contains(err.Error(), c.why)):
				t.Fatalf("the error: %v, want %q", err, c.why)
			}
			have, err := d.AnimeSources(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if held := have[AnimeFiles[0].Name].Entries > 0; held != (c.why == "") {
				t.Errorf("held: %+v", have)
			}
		})
	}
}
