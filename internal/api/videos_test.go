// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
	"github.com/gureetk/runnel/internal/tasks"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// videoLibrary is a home-videos library of generated files in two roots,
// scanned, probed and built, with an admin signed in.
type videoLibrary struct {
	*testServer
	token string
	lib   int64
	roots [2]string
	scan  func()
}

func newVideoLibrary(t *testing.T, files map[string][]string) *videoLibrary {
	t.Helper()
	_, ffprobe := tm.Tools(t)
	ts := newTestServer(t)
	v := &videoLibrary{testServer: ts, roots: [2]string{filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")}}
	for rel, extra := range files {
		root, rel, _ := strings.Cut(rel, ":")
		p := filepath.Join(v.roots[map[string]int{"a": 0, "b": 1}[root]], rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		secs := "1"
		if len(extra) > 0 && strings.HasPrefix(extra[0], "seconds=") {
			secs, extra = strings.TrimPrefix(extra[0], "seconds="), extra[1:]
		}
		tm.Make(t, p, tm.Join(tm.Video(secs), tm.Tone("440", secs),
			[]string{"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac"}, extra)...)
	}
	tm.Settle(t, v.roots[0])
	tm.Settle(t, v.roots[1])
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	v.token = a.Token

	var lib adminLibraryBody
	if rec := ts.call(t, "POST", "/api/v1/admin/libraries", v.token, local, map[string]any{"name": "Home", "kind": "videos",
		"roots": []string{v.roots[0], v.roots[1]}}, &lib); rec.Code != http.StatusCreated {
		t.Fatalf("a home-videos library: %d", rec.Code)
	}
	if rec := ts.call(t, "POST", "/api/v1/admin/libraries", v.token, local, map[string]any{"name": "Anime videos", "kind": "videos",
		"profile": "anime", "roots": []string{t.TempDir()}}, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a home-videos library with the anime profile: %d", rec.Code)
	}
	v.lib = lib.ID
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := scan.New(ts.db, logger)
	q := tasks.New(ts.db, tasks.NewGate(), logger)
	q.Register(scan.NewProbes(ts.db, probe.New(ffprobe, 2), logger).Kind())
	s.Built = func(ctx context.Context, id int64, scope db.Scope, _ db.Allowed) error {
		_, err := library.BuildIn(ctx, ts.db, id, scope, 1)
		return err
	}
	v.scan = func() {
		t.Helper()
		l, err := ts.db.Library(ctx, v.lib, db.AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ScanLibrary(ctx, l); err != nil {
			t.Fatal(err)
		}
		if err := q.Drain(ctx); err != nil {
			t.Fatal(err)
		}
	}
	v.scan()
	return v
}

// videos are a list's cards by title.
func videosOf(t *testing.T, v *videoLibrary, query string) map[string]cardBody {
	t.Helper()
	var page itemsPage
	v.call(t, "GET", "/api/v1/items?"+query, v.token, "", nil, &page)
	out := map[string]cardBody{}
	for _, c := range page.Items {
		out[c.Title] = c
	}
	return out
}

// TestHomeVideos follows D49's home videos through the API (01 §6,
// criterion 12, but for the picture): every video file is an item of its
// own, extras folders and trailer names included, titled from its name,
// dated by the container's creation time or else by the file, with its
// runtime; listed by folder across both roots; played, resumed, listed
// and searched as a film is.
func TestHomeVideos(t *testing.T) {
	v := newVideoLibrary(t, map[string][]string{
		"a:2019/Summer/Lake Day.mp4":         {"seconds=60", "-metadata", "creation_time=2019-07-04T12:34:56Z"},
		"a:2019/Summer/Pier at Dusk.mkv":     {"-metadata", "creation_time=2019-08-01T23:59:59Z"},
		"a:2019/Birthday.mp4":                nil,
		"a:Extras/trailer.mp4":               nil,
		"a:First Steps.mov":                  {"-metadata", "creation_time=2018-03-02T08:00:00Z"},
		"b:2019/Summer/Garden Party.mp4":     nil,
		"b:2019/Summer/Extras/Behind it.mp4": nil,
	})
	all := videosOf(t, v, "library="+idStr(v.lib)+"&limit=100")
	if len(all) != 7 {
		t.Fatalf("%d videos: %v", len(all), all)
	}
	lake := all["Lake Day"]
	if lake.Type != "video" || lake.Date != "2019-07-04" || lake.Year == nil || *lake.Year != 2019 ||
		lake.Folder == nil || *lake.Folder != "2019/Summer" || lake.RootID == nil || lake.RuntimeMS == nil ||
		*lake.RuntimeMS < 59000 || *lake.RuntimeMS > 61000 || lake.State == nil {
		t.Errorf("a video with a creation time: %+v", lake)
	}
	if c := all["Pier at Dusk"]; c.Date != "2019-08-01" {
		t.Errorf("a Matroska video's date: %q", c.Date)
	}
	// Without a creation time, the file's modification time dates it.
	info, _ := os.Stat(filepath.Join(v.roots[0], "2019", "Birthday.mp4"))
	if c := all["Birthday"]; c.Date != info.ModTime().UTC().Format("2006-01-02") {
		t.Errorf("a video dated by its file: %q, the file %s", c.Date, info.ModTime().UTC())
	}
	if c := all["trailer"]; c.Folder == nil || *c.Folder != "Extras" {
		t.Errorf("a trailer's name in an extras folder is a video too: %+v", c)
	}
	if c := all["First Steps"]; c.Folder == nil || *c.Folder != "" {
		t.Errorf("a video at the top: %+v", c)
	}

	// By folder: the videos directly in one, from both roots, and the
	// folders in one with what they hold at any depth.
	summer := videosOf(t, v, "library="+idStr(v.lib)+"&folder=2019/Summer")
	if len(summer) != 3 || summer["Garden Party"].ID == 0 || summer["Lake Day"].ID == 0 {
		t.Errorf("2019/Summer: %v", summer)
	}
	if top := videosOf(t, v, "library="+idStr(v.lib)+"&folder="); len(top) != 1 || top["First Steps"].ID == 0 {
		t.Errorf("the top: %v", top)
	}
	type folders struct {
		Folder  string `json:"folder"`
		Videos  int    `json:"videos"`
		Folders []struct {
			Name   string `json:"name"`
			Path   string `json:"path"`
			Videos int    `json:"videos"`
		} `json:"folders"`
	}
	var f folders
	v.call(t, "GET", "/api/v1/items/folders?library="+idStr(v.lib), v.token, "", nil, &f)
	if f.Videos != 1 || len(f.Folders) != 2 || f.Folders[0].Path != "2019" || f.Folders[0].Videos != 5 ||
		f.Folders[1].Name != "Extras" || f.Folders[1].Videos != 1 {
		t.Errorf("the top's folders: %+v", f)
	}
	f = folders{}
	v.call(t, "GET", "/api/v1/items/folders?library="+idStr(v.lib)+"&folder=2019/", v.token, "", nil, &f)
	if f.Folder != "2019" || f.Videos != 1 || len(f.Folders) != 1 || f.Folders[0].Path != "2019/Summer" || f.Folders[0].Videos != 4 {
		t.Errorf("2019's folders: %+v", f)
	}
	expect(t, v.testServer, "GET", "/api/v1/items/folders?library="+idStr(v.lib)+"&folder=1999", v.token, http.StatusNotFound)

	// Played, resumed, on Home and My list, and found by search.
	file := (*v.detail(t, lake.ID).Files)[0].ID
	v.call(t, "POST", "/api/v1/progress", v.token, "", map[string]any{"session": "s1", "item_id": lake.ID, "file_id": file,
		"position_ms": 40000, "state": "stopped", "mode": "direct"}, nil)
	var home struct {
		Continue, Recent []cardBody
	}
	// The files were found now, by the real clock: the test clock starts
	// there too, for Recently added.
	v.clockMu.Lock()
	v.clock = time.Now()
	v.clockMu.Unlock()
	v.call(t, "GET", "/api/v1/home", v.token, "", nil, &home)
	if len(home.Continue) != 1 || home.Continue[0].ID != lake.ID || len(home.Recent) != 7 {
		t.Errorf("Home: continue %+v, %d recent", home.Continue, len(home.Recent))
	}
	expect(t, v.testServer, "PUT", "/api/v1/items/"+idStr(lake.ID)+"/list", v.token, http.StatusNoContent)
	if listed := videosOf(t, v, "list=true"); listed["Lake Day"].ListedAt == nil {
		t.Errorf("My list: %v", listed)
	}
	var found struct{ Items []cardBody }
	v.call(t, "GET", "/api/v1/search?q=garden", v.token, "", nil, &found)
	if len(found.Items) != 1 || found.Items[0].Type != "video" {
		t.Errorf("search: %+v", found.Items)
	}
	v.call(t, "PUT", "/api/v1/items/played", v.token, "", map[string]any{"ids": []int64{all["Birthday"].ID}}, nil)
	if unplayed := videosOf(t, v, "library="+idStr(v.lib)+"&played=false&limit=100"); len(unplayed) != 6 || unplayed["Birthday"].ID != 0 {
		t.Errorf("unplayed: %v", unplayed)
	}
	// Undo puts a home video back as it was (04-api.md, section 7.7).
	var prev struct{ Previous []map[string]any }
	v.call(t, "PUT", "/api/v1/items/"+idStr(all["Garden Party"].ID)+"/played?return=previous", v.token, "", nil, &prev)
	if len(prev.Previous) != 1 {
		t.Fatalf("previous: %+v", prev)
	}
	if rec := v.call(t, "PUT", "/api/v1/items/state", v.token, "", map[string]any{"states": prev.Previous}, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
	if unplayed := videosOf(t, v, "library="+idStr(v.lib)+"&played=false&limit=100"); len(unplayed) != 6 || unplayed["Garden Party"].ID == 0 {
		t.Errorf("after undo: %v", unplayed)
	}
	var libs struct{ Libraries []libraryBody }
	v.call(t, "GET", "/api/v1/libraries", v.token, "", nil, &libs)
	if len(libs.Libraries) != 1 || libs.Libraries[0].Kind != "videos" || libs.Libraries[0].Items != 7 || libs.Libraries[0].Unplayed != 6 ||
		!libs.Libraries[0].NewOnHome {
		t.Errorf("libraries: %+v", libs.Libraries)
	}

	// D56: an admin keeps the library's new videos off Home for every
	// library; Home for the library alone keeps them.
	var copied changesPage
	v.call(t, "GET", "/api/v1/changes?since=0&limit=2000", v.token, "", nil, &copied)
	var changed adminLibraryBody
	if rec := v.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(v.lib), v.token, "", map[string]any{"new_on_home": false}, &changed); rec.Code != 200 ||
		changed.NewOnHome || changed.Kind != "videos" || len(changed.Roots) != 2 {
		t.Fatalf("new_on_home off: %d %+v", rec.Code, changed)
	}
	home.Recent = nil
	v.call(t, "GET", "/api/v1/home", v.token, "", nil, &home)
	if len(home.Recent) != 0 || len(home.Continue) != 1 {
		t.Errorf("Home for every library with new_on_home off: continue %d, recent %d", len(home.Continue), len(home.Recent))
	}
	v.call(t, "GET", "/api/v1/home?library="+idStr(v.lib), v.token, "", nil, &home)
	if len(home.Recent) != 7 {
		t.Errorf("Home for the library alone: %d recent", len(home.Recent))
	}
	libs.Libraries = nil
	v.call(t, "GET", "/api/v1/libraries", v.token, "", nil, &libs)
	if libs.Libraries[0].NewOnHome {
		t.Errorf("GET /libraries: %+v", libs.Libraries[0])
	}
	var delta changesPage
	v.call(t, "GET", "/api/v1/changes?since="+strconv.FormatInt(copied.Latest, 10)+"&epoch="+copied.Epoch, v.token, "", nil, &delta)
	if len(delta.Libraries) != 1 || !strings.Contains(string(delta.Libraries[0]), `"new_on_home":false`) || len(delta.Items) != 0 {
		t.Errorf("/changes after the change: %d libraries %s, %d items", len(delta.Libraries), delta.Libraries, len(delta.Items))
	}
	var admin struct{ Libraries []libraryStateBody }
	v.call(t, "GET", "/api/v1/admin/libraries", v.token, "", nil, &admin)
	if admin.Libraries[0].NewOnHome {
		t.Errorf("GET /admin/libraries: %+v", admin.Libraries[0])
	}
	for _, bad := range []string{`"no"`, `null`, `0`} {
		expect(t, v.testServer, "PATCH", "/api/v1/admin/libraries/"+idStr(v.lib), v.token, http.StatusBadRequest, `{"new_on_home": `+bad+`}`)
	}
	var off adminLibraryBody
	if rec := v.call(t, "POST", "/api/v1/admin/libraries", v.token, local, map[string]any{"name": "Phone", "kind": "videos",
		"new_on_home": false, "roots": []string{t.TempDir()}}, &off); rec.Code != http.StatusCreated || off.NewOnHome {
		t.Errorf("a library made with new_on_home off: %d %+v", rec.Code, off)
	}
	v.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(v.lib), v.token, "", map[string]any{"new_on_home": true}, nil)

	// Never on the review list, and nothing to fetch or search for.
	var review struct{ Items []map[string]any }
	v.call(t, "GET", "/api/v1/admin/review", v.token, "", nil, &review)
	if len(review.Items) != 0 {
		t.Errorf("the review list: %v", review.Items)
	}
	ctx := context.Background()
	if n, err := v.db.QueueFetches(ctx, v.lib, 0, 0, true, time.Now().UnixMilli()); err != nil || n != 0 {
		t.Errorf("fetches queued: %d %v", n, err)
	}
	if n, err := v.db.QueueMatches(ctx, v.lib, true, 0, time.Now().UnixMilli()); err != nil || n != 0 {
		t.Errorf("searches queued: %d %v", n, err)
	}

	// The parse report: every video makes its item, in the explicit class.
	var rep struct {
		Libraries []reportLibrary `json:"libraries"`
		Files     []reportFile    `json:"files"`
	}
	v.call(t, "GET", "/api/v1/admin/parse-report?library="+idStr(v.lib), v.token, local, nil, &rep)
	if len(rep.Libraries) != 1 || rep.Libraries[0].Files != 7 || rep.Libraries[0].Counts["explicit"] != 7 || len(rep.Files) != 0 {
		t.Errorf("the parse report: %+v", rep)
	}

	// A renamed video keeps its id and its watch state, and is titled anew.
	old := filepath.Join(v.roots[0], "2019", "Summer", "Lake Day.mp4")
	if err := os.Rename(old, filepath.Join(v.roots[0], "2019", "Summer", "Lake Day, morning.mp4")); err != nil {
		t.Fatal(err)
	}
	v.scan()
	after := videosOf(t, v, "library="+idStr(v.lib)+"&folder=2019/Summer")
	if c := after["Lake Day, morning"]; c.ID != lake.ID || c.State == nil || c.State.PositionMS != 40000 || c.Date != "2019-07-04" {
		t.Errorf("after a rename: %+v", c)
	}
	// A build of an unchanged library changes nothing.
	if res, err := library.Build(ctx, v.db, v.lib, 2); err != nil || res != (db.BuildResult{}) {
		t.Errorf("a second build: %+v %v", res, err)
	}

	// The anime profile, a folder outside a home-videos library, and a
	// type that is not the library's are refused.
	expect(t, v.testServer, "PATCH", "/api/v1/admin/libraries/"+idStr(v.lib), v.token, http.StatusBadRequest, `{"profile":"anime"}`)
	expect(t, v.testServer, "GET", "/api/v1/items?library="+idStr(v.lib)+"&type=movie&folder=2019", v.token, http.StatusBadRequest)
}

// expect makes a request, with a JSON body when one is given, and checks
// its status.
func expect(t *testing.T, ts *testServer, method, target, token string, status int, body ...string) {
	t.Helper()
	var b any
	if len(body) > 0 {
		b = json.RawMessage(body[0])
	}
	if rec := ts.call(t, method, target, token, local, b, nil); rec.Code != status {
		t.Errorf("%s %s: %d %s, want %d", method, target, rec.Code, rec.Body.String(), status)
	}
}

// detail reads an item's detail.
func (v *videoLibrary) detail(t *testing.T, id int64) detailBody {
	t.Helper()
	var d detailBody
	v.call(t, "GET", "/api/v1/items/"+idStr(id), v.token, "", nil, &d)
	return d
}
