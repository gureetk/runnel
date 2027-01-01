// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/model"
)

type changesPage struct {
	InstanceID string `json:"instance_id"`
	Epoch      string `json:"epoch"`
	Since      int64  `json:"since"`
	Upto       int64  `json:"upto"`
	Latest     int64  `json:"latest"`
	Reset      bool   `json:"reset"`
	Total      *struct {
		Items int `json:"items"`
	} `json:"total"`
	Items        []json.RawMessage `json:"items"`
	State        []json.RawMessage `json:"state"`
	Prefs        []json.RawMessage `json:"prefs"`
	SeasonPrefs  []json.RawMessage `json:"season_prefs"`
	LibraryPrefs []json.RawMessage `json:"library_prefs"`
	List         []json.RawMessage `json:"list"`
	Deleted      []int64           `json:"deleted"`
	Libraries    []json.RawMessage `json:"libraries"`
	LibraryIDs   []int64           `json:"library_ids"`
}

// row is what a test needs to know of any row of a page.
type row struct {
	ID        int64  `json:"id"`
	ItemID    int64  `json:"item_id"`
	SeriesID  int64  `json:"series_id"`
	SeasonID  int64  `json:"season_id"`
	Type      string `json:"type"`
	LibraryID int64  `json:"library_id"`
	Season    *int   `json:"season"`
	ListedAt  *int64 `json:"listed_at"`
	Seq       int64  `json:"seq"`
}

// localCopy is a client's copy of the library, built from /changes as
// docs/04-api.md, section 5, tells a client to build it. It belongs to one
// instance id and one person, and is of the epoch that the last page it
// applied carried.
type localCopy struct {
	instance, epoch           string
	latest                    int64
	items, state, prefs, list map[int64]json.RawMessage
	libraries                 map[int64]json.RawMessage
	// The choices of tracks at the other levels (D110), by season and by library.
	seasonPrefs, libraryPrefs map[int64]json.RawMessage
	rows                      map[int64]row // items
	// total is what the first page from 0 said the copy would hold.
	total int

	// startsAgain lets sync do what a client does when a page says reset:
	// drop the copy and build it again from 0. Without it such a page
	// fails the test. resets counts them.
	startsAgain bool
	resets      int
}

func newCopy() *localCopy {
	return &localCopy{items: map[int64]json.RawMessage{}, state: map[int64]json.RawMessage{}, prefs: map[int64]json.RawMessage{},
		list: map[int64]json.RawMessage{}, libraries: map[int64]json.RawMessage{}, rows: map[int64]row{},
		seasonPrefs: map[int64]json.RawMessage{}, libraryPrefs: map[int64]json.RawMessage{}}
}

func decodeRow(t *testing.T, raw json.RawMessage) row {
	t.Helper()
	var r row
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// sync brings a copy up to date a page at a time, and checks every page:
// whole sequence values only, its size, and that it leaves no episode or
// season without its parents. It returns how many pages it took. Above 0
// it sends the epoch the copy is of, as a client does, and it takes the
// epoch of every page it applies: only a page that says reset makes it
// start again.
func (b *browse) sync(t *testing.T, token string, limit int, c *localCopy) int {
	t.Helper()
	pageOfSeq := map[int64]int{}
	pages := 0
	for {
		var p changesPage
		target := "/api/v1/changes?since=" + strconv.FormatInt(c.latest, 10) + "&limit=" + strconv.Itoa(limit)
		if c.latest > 0 {
			target += "&epoch=" + c.epoch
		}
		if rec := b.call(t, "GET", target, token, "", nil, &p); rec.Code != 200 {
			t.Fatalf("%s: %d", target, rec.Code)
		}
		pages++
		if p.InstanceID != b.info.InstanceID || p.Epoch != b.info.Epoch {
			t.Fatalf("%s: a page of instance %q and epoch %q, and the server is %q in %q", target, p.InstanceID, p.Epoch, b.info.InstanceID, b.info.Epoch)
		}
		if p.Reset {
			if !c.startsAgain {
				t.Fatalf("a page from %d was reset", c.latest)
			}
			if len(p.Items)+len(p.State)+len(p.Prefs)+len(p.SeasonPrefs)+len(p.LibraryPrefs)+len(p.List)+len(p.Deleted)+len(p.Libraries) != 0 {
				t.Fatalf("%s: a reset page that holds rows", target)
			}
			resets := c.resets + 1
			*c = *newCopy()
			c.startsAgain, c.resets = true, resets
			pageOfSeq = map[int64]int{}
			continue
		}
		// The copy is of the epoch of the last page applied: the server's,
		// which may be a newer one than the copy named.
		c.instance, c.epoch = p.InstanceID, p.Epoch
		if p.Since != c.latest || p.Upto < p.Since || p.Upto > p.Latest {
			t.Fatalf("page %d: since %d upto %d latest %d", pages, p.Since, p.Upto, p.Latest)
		}
		// A page from 0 says how many items the copy will hold, and no
		// other page does.
		if (p.Total != nil) != (p.Since == 0) {
			t.Fatalf("page %d from %d: total %+v", pages, p.Since, p.Total)
		}
		if p.Total != nil {
			c.total = p.Total.Items
		}
		counted := 0
		count := func(seq int64) {
			if seq <= p.Since || seq > p.Upto {
				return
			}
			counted++
			if at, ok := pageOfSeq[seq]; ok && at != pages {
				t.Fatalf("value %d is split over pages %d and %d", seq, at, pages)
			}
			pageOfSeq[seq] = pages
		}
		for _, raw := range p.Items {
			r := decodeRow(t, raw)
			if r.Seq > p.Upto && r.Type != "series" && r.Type != "season" {
				t.Fatalf("an item above upto that is no parent: %s", raw)
			}
			count(r.Seq)
			c.items[r.ID], c.rows[r.ID] = raw, r
		}
		for _, raw := range p.State {
			r := decodeRow(t, raw)
			count(r.Seq)
			c.state[r.ItemID] = raw
		}
		for _, raw := range p.Prefs {
			r := decodeRow(t, raw)
			count(r.Seq)
			c.prefs[r.SeriesID] = raw
		}
		for _, raw := range p.SeasonPrefs {
			r := decodeRow(t, raw)
			count(r.Seq)
			c.seasonPrefs[r.SeasonID] = raw
		}
		for _, raw := range p.LibraryPrefs {
			r := decodeRow(t, raw)
			count(r.Seq)
			c.libraryPrefs[r.LibraryID] = raw
		}
		for _, raw := range p.List {
			r := decodeRow(t, raw)
			count(r.Seq)
			c.list[r.ItemID] = raw
		}
		for _, raw := range p.Libraries {
			r := decodeRow(t, raw)
			count(r.Seq)
			c.libraries[r.ID] = raw
		}
		counted += len(p.Deleted)
		for _, id := range p.Deleted {
			delete(c.items, id)
			delete(c.rows, id)
			delete(c.state, id)
			delete(c.list, id)
			delete(c.prefs, id)
			delete(c.seasonPrefs, id)
		}
		if counted > max(limit, db.StampBatch) {
			t.Fatalf("page %d holds %d rows, with a limit of %d", pages, counted, limit)
		}
		// A library that is gone goes with its items, and with what the
		// user had on them.
		live := map[int64]bool{}
		for _, id := range p.LibraryIDs {
			live[id] = true
		}
		for id, r := range c.rows {
			if !live[r.LibraryID] {
				delete(c.items, id)
				delete(c.rows, id)
				delete(c.state, id)
				delete(c.list, id)
				delete(c.prefs, id)
				delete(c.seasonPrefs, id)
			}
		}
		for id := range c.libraries {
			if !live[id] {
				delete(c.libraries, id)
			}
		}
		for id := range c.libraryPrefs {
			if !live[id] {
				delete(c.libraryPrefs, id)
			}
		}
		// Applied on its own, the copy has every episode's season and
		// series, and every season's series.
		seasons := map[string]bool{}
		for _, r := range c.rows {
			if r.Type == "season" {
				seasons[fmt.Sprint(r.SeriesID, "/", *r.Season)] = true
			}
		}
		for _, r := range c.rows {
			if r.Type != "season" && r.Type != "episode" {
				continue
			}
			if _, ok := c.rows[r.SeriesID]; !ok || (r.Type == "episode" && !seasons[fmt.Sprint(r.SeriesID, "/", *r.Season)]) {
				t.Fatalf("after page %d, %s %d has no parent in the copy", pages, r.Type, r.ID)
			}
		}
		c.latest = p.Upto
		if p.Upto == p.Latest {
			return pages
		}
	}
}

// equal reports how two copies differ: in items, state, the listings that
// are on and the choices that are set, and libraries.
func (c *localCopy) diff(o *localCopy) string {
	on := func(m map[int64]json.RawMessage, key string) map[int64]string {
		out := map[int64]string{}
		for k, v := range m {
			var f map[string]any
			json.Unmarshal(v, &f)
			if key != "" && f[key] == nil {
				continue
			}
			out[k] = string(v)
		}
		return out
	}
	for _, part := range []struct {
		name string
		a, b map[int64]string
	}{
		{"items", on(c.items, ""), on(o.items, "")},
		{"state", on(c.state, ""), on(o.state, "")},
		{"list", on(c.list, "listed_at"), on(o.list, "listed_at")},
		{"prefs", on(c.prefs, "sub_mode"), on(o.prefs, "sub_mode")},
		{"season_prefs", on(c.seasonPrefs, "sub_mode"), on(o.seasonPrefs, "sub_mode")},
		{"library_prefs", on(c.libraryPrefs, "sub_mode"), on(o.libraryPrefs, "sub_mode")},
		{"libraries", on(c.libraries, ""), on(o.libraries, "")},
	} {
		if !maps.Equal(part.a, part.b) {
			for k, v := range part.a {
				if part.b[k] != v {
					return fmt.Sprintf("%s %d: %s against %s", part.name, k, v, part.b[k])
				}
			}
			for k, v := range part.b {
				if _, ok := part.a[k]; !ok {
					return fmt.Sprintf("%s %d: missing, against %s", part.name, k, v)
				}
			}
		}
	}
	return ""
}

// bigLibraries adds a films library of 3,000 films and a shows library of
// 200 series, each of four seasons of 20 episodes: 20,000 items. The
// files are rows only: nothing is probed.
func bigLibraries(t *testing.T, ts *testServer) (films, shows model.Library) {
	t.Helper()
	ctx := context.Background()
	var err error
	if films, err = ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{"/big/films"}, 1); err != nil {
		t.Fatal(err)
	}
	if shows, err = ts.db.CreateLibrary(ctx, "Shows", "shows", "default", []string{"/big/shows"}, 1); err != nil {
		t.Fatal(err)
	}
	var f, s []db.SeenFile
	for i := 1; i <= 3000; i++ {
		name := fmt.Sprintf("Film %04d (%d)", i, 1950+i%70)
		f = append(f, db.SeenFile{RelPath: name + "/" + name + ".mkv", Kind: "video", Size: int64(i), MtimeNS: 1})
	}
	for i := 1; i <= 200; i++ {
		for season := 1; season <= 4; season++ {
			for e := 1; e <= 20; e++ {
				s = append(s, db.SeenFile{RelPath: fmt.Sprintf("Series %03d (2010)/Season %02d/Series %03d - S%02dE%02d.mkv", i, season, i, season, e),
					Kind: "video", Size: int64(i*1000 + season*100 + e), MtimeNS: 1})
			}
		}
	}
	b := &browse{testServer: ts}
	b.applyAndBuild(t, films, db.ScanChanges{New: f}, 0)
	b.applyAndBuild(t, shows, db.ScanChanges{New: s}, 0)
	return films, shows
}

func (b *browse) applyAndBuild(t *testing.T, lib model.Library, c db.ScanChanges, purgeBefore int64) {
	t.Helper()
	ctx := context.Background()
	now := b.now().UnixMilli()
	if err := b.db.ApplyScan(ctx, lib.Roots[0].ID, c, now, purgeBefore); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Build(ctx, b.db, lib.ID, now); err != nil {
		t.Fatal(err)
	}
}

// TestFirstSyncOfTwentyThousandItems copies a library of 20,000 items
// from /changes, then lets a day of scans and playback pass, and checks
// that the copy brought up to date equals a copy made from zero
// (docs/01-roadmap.md, section 4, exit criterion 4).
func TestFirstSyncOfTwentyThousandItems(t *testing.T) {
	if testing.Short() {
		t.Skip("builds 20,000 items")
	}
	ts := newTestServer(t)
	films, shows := bigLibraries(t, ts)
	b := &browse{testServer: ts}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	b.token = a.Token

	first := newCopy()
	pages := b.sync(t, b.token, 2000, first)
	if len(first.items) != 20_000 || len(first.libraries) != 2 || first.total != 20_000 {
		t.Fatalf("%d items and %d libraries in %d pages, of a total of %d", len(first.items), len(first.libraries), pages, first.total)
	}
	if pages < 10 {
		t.Fatalf("20,000 items in %d pages of at most 2,000", pages)
	}

	// A day: new episodes in seasons that exist, and a new season, which
	// counts again in seasons and series stamped long after their first
	// episodes; films removed; playback, marks, a list and track choices.
	var more []db.SeenFile
	for i := 1; i <= 50; i++ {
		more = append(more, db.SeenFile{RelPath: fmt.Sprintf("Series %03d (2010)/Season 01/Series %03d - S01E21.mkv", i, i),
			Kind: "video", Size: int64(900_000 + i), MtimeNS: 1})
	}
	more = append(more, db.SeenFile{RelPath: "Series 001 (2010)/Season 05/Series 001 - S05E01.mkv", Kind: "video", Size: 950_000, MtimeNS: 1})
	b.applyAndBuild(t, shows, db.ScanChanges{New: more}, 0)
	known, err := ts.db.KnownFiles(context.Background(), films.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var gone []int64
	for rel, f := range known {
		if len(gone) < 30 && strings.HasSuffix(rel, "(1951).mkv") {
			gone = append(gone, f.ID)
		}
	}
	b.applyAndBuild(t, films, db.ScanChanges{Missing: gone}, 0)
	b.advance(time.Second)
	b.applyAndBuild(t, films, db.ScanChanges{}, b.now().UnixMilli())

	var page itemsPage
	b.call(t, "GET", "/api/v1/items?library="+idStr(shows.ID)+"&limit=3", b.token, "", nil, &page)
	series, other := page.Items[0], page.Items[1]
	b.call(t, "GET", "/api/v1/items?parent="+idStr(series.ID), b.token, "", nil, &page)
	if code := b.call(t, "PUT", "/api/v1/items/"+idStr(page.Items[0].ID)+"/played", b.token, "", nil, nil).Code; code != 204 {
		t.Fatalf("mark a season: %d", code)
	}
	b.call(t, "GET", "/api/v1/items?library="+idStr(films.ID)+"&limit=5", b.token, "", nil, &page)
	for i, c := range page.Items {
		b.call(t, "PUT", "/api/v1/items/"+idStr(c.ID)+"/list", b.token, "", nil, nil)
		if i == 0 {
			b.call(t, "DELETE", "/api/v1/items/"+idStr(c.ID)+"/list", b.token, "", nil, nil)
		}
		b.call(t, "PUT", "/api/v1/items/played", b.token, "", map[string]any{"ids": []int64{c.ID}}, nil)
	}
	// Playback: a film played to a position, paused and stopped, and
	// another left playing.
	for i, state := range []string{"playing", "paused", "stopped"} {
		film := page.Items[1]
		report := map[string]any{"session": "kept", "seq": i + 1, "item_id": film.ID, "file_id": probedFileOf(t, ts, films, film.ID),
			"state": state, "mode": "direct", "position_ms": 30_000 + 1000*i}
		if code := b.call(t, "POST", "/api/v1/progress", b.token, "", report, nil).Code; code != 204 {
			t.Fatalf("progress %s: %d", state, code)
		}
	}
	left := page.Items[2]
	if code := b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": "left", "seq": 1, "item_id": left.ID,
		"file_id": probedFileOf(t, ts, films, left.ID), "state": "playing", "mode": "direct", "position_ms": 5000}, nil).Code; code != 204 {
		t.Fatalf("progress: %d", code)
	}
	b.call(t, "PUT", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", map[string]any{"audio_lang": "eng", "sub_mode": "on"}, nil)
	b.call(t, "DELETE", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", nil, nil)
	b.call(t, "PUT", "/api/v1/items/"+idStr(other.ID)+"/prefs", b.token, "", map[string]any{"sub_mode": "off"}, nil)

	b.sync(t, b.token, 500, first)
	fresh := newCopy()
	b.sync(t, b.token, 500, fresh)
	if d := first.diff(fresh); d != "" {
		t.Fatalf("the copy kept up to date differs from a fresh one: %s", d)
	}
	if len(fresh.items) != 20_000+51+1-len(gone) || len(fresh.state) == 0 || len(fresh.list) == 0 || fresh.total != len(fresh.items) {
		t.Fatalf("%d items, %d states, %d listings, of a total of %d", len(fresh.items), len(fresh.state), len(fresh.list), fresh.total)
	}
}

func TestChangesRefusals(t *testing.T) {
	b := newBrowse(t)
	for _, target := range []string{"/api/v1/changes?since=-1", "/api/v1/changes?limit=0", "/api/v1/changes?limit=2001",
		"/api/v1/changes?since=abc", "/api/v1/changes?library=1"} {
		var e apiError
		if rec := b.call(t, "GET", target, b.token, "", nil, &e); rec.Code != 400 {
			t.Errorf("%s: %d %+v", target, rec.Code, e)
		}
	}
	if rec := b.call(t, "GET", "/api/v1/changes", "", "", nil, nil); rec.Code != 401 {
		t.Fatalf("without a token: %d", rec.Code)
	}
	// Ahead of this database's sequence: the copy came from another.
	var p changesPage
	b.call(t, "GET", "/api/v1/changes?since=999999&epoch="+testEpoch, b.token, "", nil, &p)
	if !p.Reset || len(p.Items) != 0 || len(p.LibraryIDs) != 2 {
		t.Fatalf("a page from the future %+v", p)
	}
}

// TestChangesEpoch: the feed carries the server's instance id and the epoch
// of its sequence, and a copy carries on from its since only when it names
// an epoch that the server vouches for: the server's own, or one that the
// server's carries on from, at or below where that one stopped
// (docs/04-api.md, section 5; D60, D73).
func TestChangesEpoch(t *testing.T) {
	b := newBrowse(t)
	film := b.film(t, "Paper Comets")
	get := func(query string) changesPage {
		t.Helper()
		var p changesPage
		if rec := b.call(t, "GET", "/api/v1/changes?"+query, b.token, "", nil, &p); rec.Code != 200 {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body.String())
		}
		if p.InstanceID != b.info.InstanceID || p.Epoch != b.info.Epoch {
			t.Fatalf("%s: instance %q, epoch %q", query, p.InstanceID, p.Epoch)
		}
		return p
	}
	wantReset := func(query string, p changesPage, since, latest int64) {
		t.Helper()
		if !p.Reset || p.Since != since || p.Upto != since || p.Latest != latest || len(p.LibraryIDs) != 2 ||
			len(p.Items)+len(p.State)+len(p.Prefs)+len(p.SeasonPrefs)+len(p.LibraryPrefs)+len(p.List)+len(p.Deleted)+len(p.Libraries) != 0 {
			t.Errorf("%s: %+v, want a reset page", query, p)
		}
	}

	// From 0 there is nothing to carry on from: never reset, whatever
	// epoch is named.
	var first changesPage
	for _, query := range []string{"since=0", "since=0&epoch=" + testEpoch, "since=0&epoch=0000000000000000", "since=0&epoch="} {
		if first = get(query); first.Reset || len(first.Items) == 0 || first.Upto != first.Latest {
			t.Fatalf("%s: %+v", query, first)
		}
	}
	b.call(t, "PUT", "/api/v1/items/"+idStr(film.ID)+"/list", b.token, "", nil, nil)
	since := "since=" + strconv.FormatInt(first.Latest, 10)

	// In the server's epoch, a copy carries on.
	listed := get(since + "&epoch=" + testEpoch)
	if listed.Reset || len(listed.List) != 1 || listed.Upto != listed.Latest || listed.Latest <= first.Latest {
		t.Fatalf("in the server's epoch: %+v", listed)
	}
	// Without an epoch, or in any other, it starts again, though the
	// sequence alone would have let it carry on. The page holds nothing
	// but the latest value and the libraries, and says the epoch that the
	// copy made from 0 will be of.
	others := []string{since, since + "&epoch=", since + "&epoch=0000000000000000", since + "&epoch=" + strings.ToUpper(testEpoch),
		since + "&epoch=" + testEpoch + "0", since + "&epoch=%00", "epoch=" + testEpoch + "&" + since + "&epoch=0000000000000000&limit=1",
		since + "&epoch=" + testEpoch + "&epoch=" + testEpoch}
	for _, query := range others {
		wantReset(query, get(query), first.Latest, listed.Latest)
	}

	// The server stops cleanly with the sequence at listed.Latest and
	// starts again: a new epoch, which carries on from the one before up
	// to there, and from one before that up to first.Latest.
	const older, next = "01d01d01d01d01d0", "0123456789abcdef"
	b.startFrom(next, map[string]int64{older: first.Latest, testEpoch: listed.Latest})
	b.call(t, "DELETE", "/api/v1/items/"+idStr(film.ID)+"/list", b.token, "", nil, nil)
	// A copy of an epoch before, at or below where that one stopped,
	// carries on: it is answered as the sequence says, and the page is of
	// the server's epoch, which the copy is of from then on.
	for query, rows := range map[string]int{
		since + "&epoch=" + testEpoch:                                           1,
		"since=" + strconv.FormatInt(listed.Latest, 10) + "&epoch=" + testEpoch: 1,
		since + "&epoch=" + older:                                               1,
		"since=" + strconv.FormatInt(listed.Latest, 10) + "&epoch=" + next:      1,
		"since=" + strconv.FormatInt(listed.Latest+1, 10) + "&epoch=" + next:    0,
	} {
		if p := get(query); p.Reset || len(p.List) != rows || p.Upto != p.Latest || p.Latest != listed.Latest+1 {
			t.Errorf("%s: %+v, want a page that carries on, with %d rows of the list", query, p, rows)
		}
	}
	// Above where its epoch stopped, a copy saw what this server did not
	// hand out in that epoch: it starts again. So does any other epoch,
	// and none.
	for _, at := range []struct {
		epoch string
		since int64
	}{{testEpoch, listed.Latest + 1}, {older, first.Latest + 1}, {older, listed.Latest}} {
		query := "since=" + strconv.FormatInt(at.since, 10) + "&epoch=" + at.epoch
		wantReset(query, get(query), at.since, listed.Latest+1)
	}
	for _, query := range append(others[:3:3], since+"&epoch="+testEpoch+"&epoch="+next, since+"&epoch="+next+"&epoch="+next) {
		wantReset(query, get(query), first.Latest, listed.Latest+1)
	}

	// A start that cannot vouch for the sequence: its epoch carries on
	// from none, and a copy of any epoch before starts again.
	b.startAgain("fedcba9876543210")
	for _, epoch := range []string{testEpoch, older, next} {
		query := since + "&epoch=" + epoch
		wantReset(query, get(query), first.Latest, listed.Latest+1)
	}
	// A server built without an epoch vouches for no copy.
	b.startAgain("")
	var p changesPage
	if b.call(t, "GET", "/api/v1/changes?"+since+"&epoch=", b.token, "", nil, &p); !p.Reset {
		t.Errorf("a server without an epoch let a copy carry on: %+v", p)
	}
	b.startAgain(testEpoch)
}

func TestETags(t *testing.T) {
	b := newBrowse(t)
	film := b.film(t, "Paper Comets")
	for _, target := range []string{"/api/v1/items?library=1", "/api/v1/items/" + idStr(film.ID)} {
		rec := b.call(t, "GET", target, b.token, "", nil, nil)
		tag := rec.Header().Get("ETag")
		if rec.Code != 200 || tag == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatalf("%s: %d %q %q", target, rec.Code, tag, rec.Header().Get("Cache-Control"))
		}
		get := func(inm string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("GET", target, nil)
			req.Header.Set("Authorization", "Bearer "+b.token)
			req.Header.Set("If-None-Match", inm)
			out := httptest.NewRecorder()
			b.Handler().ServeHTTP(out, req)
			return out
		}
		if r := get(tag); r.Code != 304 || r.Body.Len() != 0 || r.Header().Get("ETag") != tag {
			t.Fatalf("%s with its tag: %d %q", target, r.Code, r.Body.String())
		}
		if r := get(`W/"other", ` + tag); r.Code != 304 {
			t.Fatalf("%s with its tag in a list: %d", target, r.Code)
		}
		// A change of the person's own moves the tag.
		b.call(t, "PUT", "/api/v1/items/"+idStr(film.ID)+"/list", b.token, "", nil, nil)
		b.call(t, "DELETE", "/api/v1/items/"+idStr(film.ID)+"/list", b.token, "", nil, nil)
		if r := get(tag); r.Code != 200 || r.Header().Get("ETag") == tag {
			t.Fatalf("%s after a change: %d", target, r.Code)
		}
	}
	// New track defaults move the tag of a detail, whose prefs they change.
	target := "/api/v1/items/" + idStr(film.ID)
	tag := b.call(t, "GET", target, b.token, "", nil, nil).Header().Get("ETag")
	b.call(t, "PUT", "/api/v1/auth/me/prefs", b.token, "", map[string]any{"sub_mode": "on"}, nil)
	if after := b.call(t, "GET", target, b.token, "", nil, nil).Header().Get("ETag"); after == tag {
		t.Fatal("new defaults kept the tag")
	}
	// Other calls are not to be stored.
	if cc := b.call(t, "GET", "/api/v1/libraries", b.token, "", nil, nil).Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("libraries: %q", cc)
	}
}

// etagged is what sends an ETag, for a film: a list, Home, the pick of the
// day and a detail.
func etagged(film cardBody) []string {
	return []string{"/api/v1/items?library=1", "/api/v1/home", "/api/v1/home/pick", "/api/v1/items/" + idStr(film.ID)}
}

// TestETagsOfTwoPeople: what is one person's alone, such as their progress
// every ten seconds while they watch, leaves what another person's browser
// kept as it was, and moves their own. A change to the catalogue, a start of
// the server among them, moves both (D118).
func TestETagsOfTwoPeople(t *testing.T) {
	b := newBrowse(t)
	b.start(t)
	film := b.film(t, "Paper Comets")
	series := b.series(t)
	file := b.detail(t, b.token, film.ID).Files
	ada, bo := b.token, b.signIn(t, "bo", false, "tablet")
	tags := func(token string) []string {
		t.Helper()
		var out []string
		for _, target := range etagged(film) {
			rec := b.call(t, "GET", target, token, "", nil, nil)
			if rec.Code != 200 || rec.Header().Get("ETag") == "" {
				t.Fatalf("%s: %d %q", target, rec.Code, rec.Header().Get("ETag"))
			}
			out = append(out, rec.Header().Get("ETag"))
		}
		return out
	}
	// kept is how each of a person's pages is answered with its tag from
	// before, all 200 or all 304.
	kept := func(name, token string, tags []string, want int) {
		t.Helper()
		for i, target := range etagged(film) {
			rec := b.callHeaders(t, "GET", target, token, http.Header{"If-None-Match": {tags[i]}}, nil)
			if rec.Code != want {
				t.Errorf("%s: %s with its tag from before: %d, want %d", name, target, rec.Code, want)
			}
		}
	}
	call := func(method, target, token string, body any, want int) {
		t.Helper()
		if rec := b.call(t, method, target, token, "", body, nil); rec.Code != want {
			t.Fatalf("%s %s: %d %s", method, target, rec.Code, rec.Body.String())
		}
	}
	for _, c := range []struct {
		name  string
		write func()
	}{
		{"progress", func() {
			// The film is a second long, so that a stop near its end is what
			// a report can change (docs/04-api.md, section 7.6).
			call("POST", "/api/v1/progress", ada, map[string]any{"session": "s1", "item_id": film.ID, "file_id": (*file)[0].ID,
				"position_ms": 950, "state": "stopped", "mode": "direct", "seq": 1}, 204)
			if !b.state(t, ada, film.ID).Played {
				t.Fatal("the report changed nothing")
			}
		}},
		{"a mark as unplayed", func() { call("DELETE", "/api/v1/items/"+idStr(film.ID)+"/played", ada, nil, 204) }},
		{"a film listed", func() { call("PUT", "/api/v1/items/"+idStr(film.ID)+"/list", ada, nil, 204) }},
		{"a series' track choice", func() {
			call("PUT", "/api/v1/items/"+idStr(series.ID)+"/prefs", ada, map[string]any{"sub_mode": "off"}, 204)
		}},
		{"a track default for a library", func() {
			call("PUT", "/api/v1/libraries/"+idStr(film.LibraryID)+"/prefs", ada, map[string]any{"sub_mode": "off"}, 204)
		}},
		{"track defaults", func() { call("PUT", "/api/v1/auth/me/prefs", ada, map[string]any{"sub_mode": "on"}, 204) }},
	} {
		mine, theirs := tags(ada), tags(bo)
		c.write()
		kept(c.name+", the other person", bo, theirs, 304)
		kept(c.name+", the person", ada, mine, 200)
	}

	both := func(name string, write func()) {
		t.Helper()
		mine, theirs := tags(ada), tags(bo)
		write()
		kept(name, ada, mine, 200)
		kept(name, bo, theirs, 200)
	}
	both("a library renamed", func() { call("PATCH", "/api/v1/admin/libraries/1", ada, map[string]any{"name": "Pictures"}, 200) })
	both("a start of the server", func() { b.restart(t, nil) })

	// Fewer libraries for one person is that person's alone.
	limited, err := b.db.UserByToken(context.Background(), auth.HashToken(bo))
	if err != nil {
		t.Fatal(err)
	}
	mine, theirs := tags(ada), tags(bo)
	call("PATCH", "/api/v1/admin/users/"+idStr(limited.User.ID), ada, map[string]any{"libraries": []int64{1}}, 200)
	kept("another's access, the admin", ada, mine, 304)
	kept("another's access, the person", bo, theirs, 200)
}

// TestATagIsNoNewerThanTheAccessItWasReadWith: a person's libraries are
// read with their token, before the tag is made. When they change in
// between, the answer is still of the old ones, so its tag must be too: a
// tag of the new ones would have that answer confirmed from then on.
func TestATagIsNoNewerThanTheAccessItWasReadWith(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	u, err := f.db.UserByToken(ctx, auth.HashToken(f.noorToken))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.ChangeUser(ctx, f.noor.ID, db.UserChange{SetLibraries: true, Libraries: []int64{}}); err != nil {
		t.Fatal(err)
	}
	const target = "/api/v1/items?library=1"
	old := httptest.NewRecorder()
	f.handleItems(old, withCaller(httptest.NewRequest("GET", target, nil), callerWith(u)))
	if old.Code != 200 || old.Header().Get("ETag") == "" {
		t.Fatalf("the request that the change overtook: %d %q", old.Code, old.Header().Get("ETag"))
	}
	if rec := f.callHeaders(t, "GET", target, f.noorToken, http.Header{"If-None-Match": {old.Header().Get("ETag")}}, nil); rec.Code == 304 {
		t.Fatal("an answer of the libraries from before is confirmed after they changed")
	}
}

// TestAnETagOfAnotherEpochIsNotAnswered304: the same instance, the same
// sequence value and the same user can stand for other content, once the
// sequence has gone back and come forward again. The epoch is in the tag,
// so a tag from before is never taken for the page as it is now (D60).
func TestAnETagOfAnotherEpochIsNotAnswered304(t *testing.T) {
	b := newBrowse(t)
	film := b.film(t, "Paper Comets")
	seq, err := b.db.Seq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/api/v1/home", "/api/v1/items?library=1", "/api/v1/items/" + idStr(film.ID)} {
		get := func(inm string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("GET", target, nil)
			req.Header.Set("Authorization", "Bearer "+b.token)
			if inm != "" {
				req.Header.Set("If-None-Match", inm)
			}
			out := httptest.NewRecorder()
			b.Handler().ServeHTTP(out, req)
			return out
		}
		b.startAgain(testEpoch)
		before := get("").Header().Get("ETag")
		// Nobody has played or listed anything: every change so far was the
		// catalogue's, whose value is where the sequence stands.
		if !strings.Contains(before, "-"+testEpoch+"-"+strconv.FormatInt(seq, 10)+"-") || get(before).Code != 304 {
			t.Fatalf("%s: tag %q, and %d with it", target, before, get(before).Code)
		}
		b.startAgain("0123456789abcdef")
		if now, _ := b.db.Seq(context.Background()); now != seq {
			t.Fatalf("the sequence moved: %d, was %d", now, seq)
		}
		r := get(before)
		after := r.Header().Get("ETag")
		if r.Code != 200 || r.Body.Len() == 0 || after == before {
			t.Fatalf("%s in another epoch, with the tag from before: %d, tag %q", target, r.Code, after)
		}
		// Nothing but the epoch differs between the two.
		if strings.Replace(after, "0123456789abcdef", testEpoch, 1) != before {
			t.Errorf("%s: tags %q and %q differ in more than the epoch", target, before, after)
		}
		if get(after).Code != 304 {
			t.Errorf("%s: the new tag is not answered 304", target)
		}
	}
}

func TestSyncedCountsRows(t *testing.T) {
	ts := newTestServer(t)
	ts.synced(3000, true) // a sync's end, below the count: kept
	ts.synced(1500, false)
	if ts.changesRows != 4500 {
		t.Fatalf("counted %d", ts.changesRows)
	}
	ts.synced(600, true) // past the count, at a sync's end: handed back
	if ts.changesRows != 0 {
		t.Fatalf("after handing back: %d", ts.changesRows)
	}
}

// probedFileOf gives the id of the first file of an item of a library, after
// saving a probe for it as the queue would: a progress report names a file
// that is offered for playback.
func probedFileOf(t *testing.T, ts *testServer, lib model.Library, item int64) int64 {
	t.Helper()
	ctx := context.Background()
	items, err := ts.db.LibraryItems(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	for _, it := range items {
		if it.ID == item && len(it.FileIDs) > 0 {
			id = it.FileIDs[0]
		}
	}
	known, err := ts.db.KnownFiles(ctx, lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range known {
		if f.ID == id {
			p := model.Probe{Container: "matroska", DurationMS: 60_000, Streams: []model.Stream{{Kind: "video", Codec: "h264", Profile: "High", BitDepth: 8}}}
			if _, err := ts.db.SaveProbe(ctx, db.ProbeTarget{FileID: f.ID, Size: f.Size, MtimeNS: f.MtimeNS}, p, "", 1, 1); err != nil {
				t.Fatal(err)
			}
			return id
		}
	}
	t.Fatalf("no file for item %d", item)
	return 0
}
