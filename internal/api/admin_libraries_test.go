// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/model"
)

const local = "127.0.0.1:40000"

type adminLibrariesBody struct {
	Libraries []libraryStateBody `json:"libraries"`
}

// filmFiles are files of films with the titles given, each in its folder.
func filmFiles(titles ...string) []db.SeenFile {
	var out []db.SeenFile
	for i, title := range titles {
		out = append(out, db.SeenFile{RelPath: title + "/" + title + ".mkv", Kind: "video", Size: int64(100 + i), MtimeNS: 1})
	}
	return out
}

func TestAdminLibraries(t *testing.T) {
	ts := newTestServer(t)
	scans := &scansAsked{}
	ts.scans = scans
	ctx := context.Background()
	lib, err := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{t.TempDir(), t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	c := db.ScanChanges{New: filmFiles("Low Water (2001)", "Salt Road (2004)"), Result: model.ScanResult{At: 5, MS: 7, Added: 2}}
	if err := ts.db.ApplyScan(ctx, lib.Roots[0].ID, c, 5, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Build(ctx, ts.db, lib.ID, 5); err != nil {
		t.Fatal(err)
	}
	get := func() libraryStateBody {
		t.Helper()
		var body adminLibrariesBody
		if rec := ts.call(t, "GET", "/api/v1/admin/libraries", ts.adminToken, local, nil, &body); rec.Code != 200 || len(body.Libraries) != 1 {
			t.Fatalf("%d %+v", rec.Code, body)
		}
		return body.Libraries[0]
	}

	l := get()
	if l.Items != 2 || l.Scan.State != "idle" || l.Scan.Done != nil || len(l.Roots) != 2 || l.Roots[1].LastScan != nil {
		t.Fatalf("%+v", l)
	}
	if ls := l.Roots[0].LastScan; ls == nil || ls.At != 5 || ls.MS != 7 || ls.Added != 2 || ls.Error != nil {
		t.Fatalf("last scan: %+v", ls)
	}

	if _, err := ts.db.QueueProbes(ctx, 0, 1, 6); err != nil {
		t.Fatal(err)
	}
	if l = get(); l.Scan.State != "probing" || *l.Scan.Done != 0 || *l.Scan.Total != 2 {
		t.Fatalf("probing: %+v", l.Scan)
	}
	scans.mu.Lock()
	scans.walking = lib.ID
	scans.mu.Unlock()
	if l = get(); l.Scan.State != "walking" || l.Scan.Total != nil {
		t.Fatalf("walking: %+v", l.Scan)
	}
	scans.mu.Lock()
	scans.walking = 0
	scans.mu.Unlock()

	// A folder whose last scan failed, with nothing running.
	if _, err := ts.db.CancelWork(ctx, "probe", lib.ID); err != nil {
		t.Fatal(err)
	}
	if err := ts.db.RootUnavailable(ctx, lib.Roots[1].ID, model.ScanResult{At: 8, Error: "the folder cannot be listed"}); err != nil {
		t.Fatal(err)
	}
	l = get()
	if l.Scan.State != "failed" || l.Roots[1].Available || l.Roots[1].LastScan == nil || *l.Roots[1].LastScan.Error != "the folder cannot be listed" {
		t.Fatalf("failed: %+v", l)
	}

	ts.addUser(t, "ada", "correct horse", true)
	ts.addUser(t, "noor", "correct horse", false)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("noor", "correct horse", "d"), &a)
	if rec := ts.call(t, "GET", "/api/v1/admin/libraries", a.Token, "", nil, nil); rec.Code != 403 {
		t.Fatalf("someone who is no admin: %d", rec.Code)
	}
}

func TestChangeLibraryAPI(t *testing.T) {
	ts := newTestServer(t)
	scans := &scansAsked{}
	ts.scans = scans
	ctx := context.Background()
	dirA, dirB, dirC := t.TempDir(), t.TempDir(), t.TempDir()
	films, _ := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{dirA, dirB}, 1)
	ts.db.CreateLibrary(ctx, "Shows", "shows", "default", []string{t.TempDir()}, 1)
	if err := ts.db.ApplyScan(ctx, films.Roots[1].ID, db.ScanChanges{New: filmFiles("North Light (1999)")}, 2, 0); err != nil {
		t.Fatal(err)
	}
	library.Build(ctx, ts.db, films.ID, 2)
	path := "/api/v1/admin/libraries/" + idStr(films.ID)

	var e apiError
	for _, c := range []struct {
		body   any
		status int
		code   string
	}{
		{map[string]any{"kind": "shows"}, 400, "bad_request"},
		{map[string]any{"kind": "videos"}, 400, "bad_request"},
		{map[string]any{"kind": nil}, 400, "bad_request"},
		{map[string]any{"kind": 3}, 400, "bad_request"},
		{map[string]any{"kind": "mixed", "name": "Shows"}, 409, "conflict"},
		{map[string]any{"colour": "blue"}, 400, "bad_request"},
		{map[string]any{"name": nil}, 400, "bad_request"},
		{map[string]any{"name": " Films"}, 400, "bad_request"},
		{map[string]any{"name": 3}, 400, "bad_request"},
		{map[string]any{"profile": "kids"}, 400, "bad_request"},
		{map[string]any{"add_roots": []string{"relative"}}, 400, "bad_request"},
		{map[string]any{"add_roots": []string{filepath.Join(dirC, "absent")}}, 400, "bad_request"},
		{map[string]any{"remove_roots": []int64{999}}, 400, "bad_request"},
		{map[string]any{"remove_roots": []int64{films.Roots[0].ID, films.Roots[1].ID}}, 400, "bad_request"},
		{map[string]any{"name": "Shows"}, 409, "conflict"},
		{map[string]any{"add_roots": []string{dirA}}, 409, "conflict"},
		{map[string]any{"move_roots": []any{map[string]any{"id": films.Roots[0].ID}}}, 400, "bad_request"},
		{map[string]any{"move_roots": []any{map[string]any{"path": dirC}}}, 400, "bad_request"},
		{map[string]any{"move_roots": map[string]any{"id": films.Roots[0].ID, "path": dirC}}, 400, "bad_request"},
		{map[string]any{"move_roots": []any{map[string]any{"id": films.Roots[0].ID, "path": "relative"}}}, 400, "bad_request"},
		{map[string]any{"move_roots": []any{map[string]any{"id": films.Roots[0].ID, "path": filepath.Join(dirC, "absent")}}}, 400, "bad_request"},
		{map[string]any{"move_roots": []any{map[string]any{"id": 999, "path": dirC}}}, 400, "bad_request"},
		{map[string]any{"move_roots": []any{map[string]any{"id": films.Roots[0].ID, "path": dirC}},
			"remove_roots": []int64{films.Roots[0].ID}}, 400, "bad_request"},
		{map[string]any{"move_roots": []any{map[string]any{"id": films.Roots[0].ID, "path": dirB}}}, 409, "conflict"},
		{map[string]any{"move_roots": []any{map[string]any{"id": films.Roots[0].ID, "path": dirC}}, "add_roots": []string{dirC}}, 409, "conflict"},
	} {
		e = apiError{}
		if rec := ts.call(t, "PATCH", path, ts.adminToken, local, c.body, &e); rec.Code != c.status || e.Error.Code != c.code {
			t.Errorf("%v: %d %+v, want %d %s", c.body, rec.Code, e, c.status, c.code)
		}
	}
	if rec := ts.call(t, "PATCH", "/api/v1/admin/libraries/99", ts.adminToken, local, map[string]any{"name": "X"}, &e); rec.Code != 404 {
		t.Fatalf("no such library: %d", rec.Code)
	}
	if got := scans.got(); len(got) != 0 {
		t.Fatalf("refused changes asked for scans: %v", got)
	}

	var lib adminLibraryBody
	rec := ts.call(t, "PATCH", path, ts.adminToken, local, map[string]any{"name": "Cinema", "profile": "anime",
		"add_roots": []string{dirC}, "remove_roots": []int64{films.Roots[1].ID}}, &lib)
	if rec.Code != 200 || lib.Name != "Cinema" || lib.Profile != "anime" || len(lib.Roots) != 2 ||
		lib.Roots[0].Path != dirA || lib.Roots[1].Path != dirC {
		t.Fatalf("%d %+v", rec.Code, lib)
	}
	if got := scans.got(); !slices.Equal(got, []int64{films.ID}) {
		t.Fatalf("scans asked for: %v, want the library's", got)
	}
	if !slices.Equal(scans.forgot, []int64{films.Roots[1].ID}) {
		t.Fatalf("folders forgotten: %v", scans.forgot)
	}
	if items, _ := ts.db.LibraryItems(ctx, films.ID); len(items) != 0 {
		t.Fatalf("the removed folder's film is left: %+v", items)
	}
	// A rename alone asks for no scan.
	if rec := ts.call(t, "PATCH", path, ts.adminToken, local, map[string]any{"name": "Films"}, &lib); rec.Code != 200 || lib.Name != "Films" {
		t.Fatalf("%d %+v", rec.Code, lib)
	}
	if got := scans.got(); len(got) != 1 {
		t.Fatalf("a rename asked for a scan: %v", got)
	}

	// Its own kind changes nothing, and asks for no scan.
	if rec := ts.call(t, "PATCH", path, ts.adminToken, local, map[string]any{"kind": "movies"}, &lib); rec.Code != 200 || lib.Kind != "movies" {
		t.Fatalf("%d %+v", rec.Code, lib)
	}
	if got := scans.got(); len(got) != 1 {
		t.Fatalf("the same kind asked for a scan: %v", got)
	}
	// Mixed: the library is read again by it, with a scan.
	before, _ := ts.db.Seq(ctx)
	if rec := ts.call(t, "PATCH", path, ts.adminToken, local, map[string]any{"kind": "mixed"}, &lib); rec.Code != 200 || lib.Kind != "mixed" {
		t.Fatalf("%d %+v", rec.Code, lib)
	}
	if got := scans.got(); !slices.Equal(got, []int64{films.ID, films.ID}) {
		t.Fatalf("scans asked for: %v, want one more of the library", got)
	}
	if l, _ := ts.db.Library(ctx, films.ID, db.AllAccess()); l.Kind != "mixed" || l.UpdatedSeq <= before {
		t.Fatalf("the library: %+v, want mixed at a new sequence value", l)
	}
	if rec := ts.call(t, "PATCH", path, ts.adminToken, local, map[string]any{"kind": "movies"}, &e); rec.Code != 400 || e.Error.Code != "bad_request" {
		t.Fatalf("back from mixed: %d %+v", rec.Code, e)
	}

	if rec := ts.call(t, "DELETE", path, ts.adminToken, local, nil, nil); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if len(scans.forgot) != 3 || scans.forgot[1] != films.Roots[0].ID {
		t.Fatalf("folders forgotten: %v, want the library's %d and %d too", scans.forgot, films.Roots[0].ID, lib.Roots[1].ID)
	}
	if rec := ts.call(t, "DELETE", path, ts.adminToken, local, nil, &e); rec.Code != 404 || e.Error.Code != "not_found" {
		t.Fatalf("delete again: %d %+v", rec.Code, e)
	}
	if libs, _ := ts.db.Libraries(ctx, db.AllAccess()); len(libs) != 1 || libs[0].Name != "Shows" {
		t.Fatalf("libraries left: %+v", libs)
	}
}

// TestMoveALibrarysFolder: move_roots gives a folder the path it is at
// now. The folder keeps its id, and its files, its items and what hangs
// on them are as they were: nothing is deleted, no item is written, and
// the library is scanned, with the old path watched no more
// (docs/04-api.md, section 8.2).
func TestMoveALibrarysFolder(t *testing.T) {
	ts := newTestServer(t)
	scans := &scansAsked{}
	ts.scans = scans
	ctx := context.Background()
	was, now := t.TempDir(), t.TempDir()
	films, _ := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{was, t.TempDir()}, 1)
	if err := ts.db.ApplyScan(ctx, films.Roots[0].ID, db.ScanChanges{New: filmFiles("North Light (1999)")}, 2, 0); err != nil {
		t.Fatal(err)
	}
	library.Build(ctx, ts.db, films.ID, 2)
	items, _ := ts.db.LibraryItems(ctx, films.ID)
	files, _ := ts.db.LibraryFiles(ctx, films.ID)
	if len(items) != 1 || len(files) != 1 {
		t.Fatalf("%d items, %d files", len(items), len(files))
	}
	ada, err := ts.db.CreateUser(ctx, "ada", nil, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.db.MarkPlayed(ctx, ada.ID, []int64{items[0].ID}, true, 5, db.AllAccess()); err != nil {
		t.Fatal(err)
	}

	var lib adminLibraryBody
	rec := ts.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(films.ID), ts.adminToken, local,
		map[string]any{"move_roots": []any{map[string]any{"id": films.Roots[0].ID, "path": now}}}, &lib)
	if rec.Code != 200 || len(lib.Roots) != 2 || lib.Roots[0].ID != films.Roots[0].ID || lib.Roots[0].Path != now ||
		lib.Roots[1].Path != films.Roots[1].Path {
		t.Fatalf("%d %+v", rec.Code, lib)
	}
	if got := scans.got(); !slices.Equal(got, []int64{films.ID}) {
		t.Fatalf("scans asked for: %v, want the library's", got)
	}
	if !slices.Equal(scans.forgot, []int64{films.Roots[0].ID}) {
		t.Fatalf("folders whose old path is watched no more: %v", scans.forgot)
	}
	after, _ := ts.db.LibraryItems(ctx, films.ID)
	left, _ := ts.db.LibraryFiles(ctx, films.ID)
	if !reflect.DeepEqual(after, items) || !reflect.DeepEqual(left, files) {
		t.Fatalf("the move changed items or files: %+v, then %+v; %+v, then %+v", items, after, files, left)
	}
	if states, _ := ts.db.StatesOf(ctx, ada.ID, []int64{items[0].ID}, db.AllAccess()); !states[items[0].ID].Played {
		t.Fatalf("the film's played mark after the move: %+v", states)
	}
	// No delete marker was written, and no item: each has the sequence
	// value it had.
	if gone, err := ts.db.TombstonesSince(ctx, 0, 10); err != nil || len(gone) != 0 {
		t.Fatalf("the move wrote delete markers: %+v (%v)", gone, err)
	}
}

// TestRemovalsReachACopy: a folder taken out of a library, a library
// removed, and a library and a folder added after them reach a copy kept
// with /changes as they reach one made from zero (docs/04-api.md,
// section 5).
func TestRemovalsReachACopy(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	b := &browse{testServer: ts}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	b.token = a.Token

	films, _ := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{t.TempDir(), t.TempDir()}, 1)
	shows, _ := ts.db.CreateLibrary(ctx, "Shows", "shows", "default", []string{t.TempDir()}, 1)
	b.applyAndBuild(t, films, db.ScanChanges{New: filmFiles("Low Water (2001)", "Salt Road (2004)")}, 0)
	second := films
	second.Roots = films.Roots[1:]
	b.applyAndBuild(t, second, db.ScanChanges{New: filmFiles("North Light (1999)")}, 0)
	var eps []db.SeenFile
	for e := 1; e <= 3; e++ {
		eps = append(eps, db.SeenFile{RelPath: fmt.Sprintf("Harbor Lantern (2010)/Season 01/Harbor Lantern - S01E%02d.mkv", e),
			Kind: "video", Size: int64(900 + e), MtimeNS: 1})
	}
	b.applyAndBuild(t, shows, db.ScanChanges{New: eps}, 0)

	var page itemsPage
	b.call(t, "GET", "/api/v1/items?library="+idStr(shows.ID), b.token, "", nil, &page)
	series := page.Items[0].ID
	b.call(t, "PUT", "/api/v1/items/"+idStr(series)+"/played", b.token, "", nil, nil)
	b.call(t, "PUT", "/api/v1/items/"+idStr(series)+"/prefs", b.token, "", map[string]any{"sub_mode": "on"}, nil)
	b.call(t, "PUT", "/api/v1/items/"+idStr(series)+"/list", b.token, "", nil, nil)

	kept := newCopy()
	b.sync(t, b.token, 500, kept)
	if len(kept.items) != 3+1+1+3 || len(kept.libraries) != 2 || len(kept.state) != 3 || len(kept.prefs) != 1 || len(kept.list) != 1 {
		t.Fatalf("%d items, %d libraries, %d states, %d choices, %d listings", len(kept.items), len(kept.libraries),
			len(kept.state), len(kept.prefs), len(kept.list))
	}

	// The second folder of films goes, and so does the library of shows.
	// A new library of shows and a new folder of films follow.
	if rec := b.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(films.ID), ts.adminToken, local,
		map[string]any{"remove_roots": []int64{films.Roots[1].ID}}, nil); rec.Code != 200 {
		t.Fatalf("remove a folder: %d", rec.Code)
	}
	if rec := b.call(t, "DELETE", "/api/v1/admin/libraries/"+idStr(shows.ID), ts.adminToken, local, nil, nil); rec.Code != 204 {
		t.Fatalf("remove a library: %d", rec.Code)
	}
	anime, _ := ts.db.CreateLibrary(ctx, "Anime", "shows", "anime", []string{t.TempDir()}, 2)
	b.applyAndBuild(t, anime, db.ScanChanges{New: eps[:2]}, 0)
	dir := t.TempDir()
	var changed adminLibraryBody
	b.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(films.ID), ts.adminToken, local, map[string]any{"add_roots": []string{dir}}, &changed)
	third := films
	third.Roots = []model.Root{{ID: changed.Roots[1].ID, LibraryID: films.ID, Path: dir}}
	b.applyAndBuild(t, third, db.ScanChanges{New: filmFiles("Tidewater (2020)")}, 0)

	b.sync(t, b.token, 500, kept)
	fresh := newCopy()
	b.sync(t, b.token, 500, fresh)
	if d := kept.diff(fresh); d != "" {
		t.Fatalf("the copy kept up to date differs from a fresh one: %s", d)
	}
	if len(fresh.items) != 2+1+1+1+2 || len(fresh.libraries) != 2 || len(fresh.state) != 0 || len(fresh.list) != 0 {
		t.Fatalf("%d items, %d libraries, %d states, %d listings", len(fresh.items), len(fresh.libraries), len(fresh.state), len(fresh.list))
	}
}

type fsBody struct {
	Path      string         `json:"path"`
	Parent    *string        `json:"parent"`
	Truncated bool           `json:"truncated"`
	Folders   []fsFolderBody `json:"folders"`
}

func TestFolderBrowser(t *testing.T) {
	ts := newTestServer(t)
	root := t.TempDir()
	for _, d := range []string{"films/a", "films/b", "shows", ".hidden", "locked"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "films", "notes.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(root, "file.mkv"), nil, 0o644)
	os.Symlink(filepath.Join(root, "films"), filepath.Join(root, "linked"))
	os.Symlink(filepath.Join(root, "file.mkv"), filepath.Join(root, "linked-file"))
	os.Chmod(filepath.Join(root, "locked"), 0)
	defer os.Chmod(filepath.Join(root, "locked"), 0o755)

	var body fsBody
	if rec := ts.call(t, "GET", "/api/v1/admin/fs?path="+root+"/", ts.adminToken, local, nil, &body); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	var names []string
	for _, f := range body.Folders {
		names = append(names, f.Name)
	}
	if body.Path != root || body.Parent == nil || *body.Parent != filepath.Dir(root) || body.Truncated ||
		!slices.Equal(names, []string{"films", "linked", "locked", "shows"}) {
		t.Fatalf("%+v", body)
	}
	if f := body.Folders[0]; f.Path != filepath.Join(root, "films") || !f.Readable || f.Entries == nil || *f.Entries != 3 {
		t.Fatalf("films: %+v", f)
	}
	if f := body.Folders[3]; !f.Readable || *f.Entries != 0 {
		t.Fatalf("shows: %+v", f)
	}
	// Root reads every folder; anyone else is refused this one.
	if os.Geteuid() != 0 {
		if f := body.Folders[2]; f.Readable || f.Entries != nil {
			t.Fatalf("locked: %+v", f)
		}
	}

	if rec := ts.call(t, "GET", "/api/v1/admin/fs", ts.adminToken, local, nil, &body); rec.Code != 200 || body.Path != "/" || body.Parent != nil {
		t.Fatalf("without a path: %d %+v", rec.Code, body)
	}
	var e apiError
	for _, c := range []struct {
		query  string
		status int
	}{
		{"?path=" + filepath.Join(root, "file.mkv"), 404},
		{"?path=" + filepath.Join(root, "absent"), 404},
		{"?path=relative", 400},
		{"?path=/&depth=2", 400},
	} {
		if rec := ts.call(t, "GET", "/api/v1/admin/fs"+c.query, ts.adminToken, local, nil, &e); rec.Code != c.status {
			t.Errorf("%s: %d %+v, want %d", c.query, rec.Code, e, c.status)
		}
	}

	many := t.TempDir()
	for i := range fsMaxFolders + 1 {
		os.Mkdir(filepath.Join(many, fmt.Sprintf("f%04d", i)), 0o755)
	}
	if rec := ts.call(t, "GET", "/api/v1/admin/fs?path="+many, ts.adminToken, local, nil, &body); rec.Code != 200 ||
		!body.Truncated || len(body.Folders) != fsMaxFolders || body.Folders[0].Name != "f0000" {
		t.Fatalf("a folder of %d folders: %d, %d listed, truncated %v", fsMaxFolders+1, rec.Code, len(body.Folders), body.Truncated)
	}
}

// TestFolderBrowserCountsToACapAndStopsWhenTheRequestEnds: a folder with
// more entries than the cap says the cap, and a request that was ended is not
// read on: the folders after the one it was at are not opened.
func TestFolderBrowserCountsToACapAndStopsWhenTheRequestEnds(t *testing.T) {
	ts := newTestServer(t)
	root := t.TempDir()
	for _, d := range []string{"big", "small"} {
		os.Mkdir(filepath.Join(root, d), 0o755)
	}
	for i := range 12 {
		os.WriteFile(filepath.Join(root, "big", fmt.Sprintf("f%02d", i)), nil, 0o644)
	}
	os.WriteFile(filepath.Join(root, "small", "one"), nil, 0o644)
	was := fsCountCap
	fsCountCap = 5
	defer func() { fsCountCap = was }()
	var body fsBody
	if rec := ts.call(t, "GET", "/api/v1/admin/fs?path="+root, ts.adminToken, local, nil, &body); rec.Code != 200 ||
		len(body.Folders) != 2 || *body.Folders[0].Entries != 5 || *body.Folders[1].Entries != 1 {
		t.Fatalf("%d %+v", rec.Code, body)
	}

	// A request whose client has gone is not answered, and nothing is counted
	// for it.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n, err := countEntries(ctx, filepath.Join(root, "big"), 100); err == nil || n != 0 {
		t.Errorf("a count for a request that ended: %d, %v", n, err)
	}
	req := httptest.NewRequest("GET", "/api/v1/admin/fs?path="+root, nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	ts.handleFS(rec, req)
	if rec.Body.Len() != 0 {
		t.Errorf("an answer was written for a request that ended: %s", rec.Body.String())
	}
}

// TestMixedLibraryAPI: a mixed library is made by POST /admin/libraries,
// lists its films and series together, and its parse report reads each
// file as its folder's kind (docs/04-api.md, sections 4.3 and 8.2).
func TestMixedLibraryAPI(t *testing.T) {
	ts := newTestServer(t)
	ts.scans = &scansAsked{}
	ctx := context.Background()
	var lib adminLibraryBody
	if rec := ts.call(t, "POST", "/api/v1/admin/libraries", ts.adminToken, local,
		map[string]any{"name": "Everything", "kind": "mixed", "roots": []string{t.TempDir()}}, &lib); rec.Code != 201 || lib.Kind != "mixed" {
		t.Fatalf("%d %+v", rec.Code, lib)
	}
	var c db.ScanChanges
	for i, p := range []string{
		"films/Paper Comets (2019)/Paper Comets (2019).mkv",
		"series/Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E01.mkv",
		"Stray Cove - S01E01.mkv",
	} {
		c.New = append(c.New, db.SeenFile{RelPath: p, Kind: "video", Size: int64(10 + i), MtimeNS: 1})
	}
	if err := ts.db.ApplyScan(ctx, lib.Roots[0].ID, c, 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Build(ctx, ts.db, lib.ID, 2); err != nil {
		t.Fatal(err)
	}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	tok := a.Token
	var page struct {
		Items []cardBody `json:"items"`
	}
	ts.call(t, "GET", "/api/v1/items?library="+idStr(lib.ID), tok, "", nil, &page)
	var types []string
	for _, it := range page.Items {
		types = append(types, it.Type+" "+it.Title)
	}
	if !slices.Equal(types, []string{"series Harbor Lantern", "movie Paper Comets"}) {
		t.Fatalf("a mixed library's list: %q", types)
	}
	ts.call(t, "GET", "/api/v1/items?type=movie&library="+idStr(lib.ID), tok, "", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Type != "movie" {
		t.Fatalf("its films: %+v", page.Items)
	}
	var libs struct {
		Libraries []libraryBody `json:"libraries"`
	}
	ts.call(t, "GET", "/api/v1/libraries", tok, "", nil, &libs)
	if len(libs.Libraries) != 1 || libs.Libraries[0].Kind != "mixed" || libs.Libraries[0].Items != 2 || libs.Libraries[0].Unplayed != 2 {
		t.Fatalf("GET /libraries: %+v", libs)
	}

	var r struct {
		Files []reportFile `json:"files"`
	}
	ts.call(t, "GET", "/api/v1/admin/parse-report?class=all", ts.adminToken, local, nil, &r)
	got := map[string]reportFile{}
	for _, f := range r.Files {
		got[f.Path] = f
	}
	if f := got["films/Paper Comets (2019)/Paper Comets (2019).mkv"]; f.Class != "explicit" || f.Season != nil || f.Episode != nil || f.Title != "Paper Comets" {
		t.Errorf("a film's file: %+v", f)
	}
	if f := got["series/Harbor Lantern (2021)/Season 01/Harbor Lantern - S01E01.mkv"]; f.Class != "explicit" || f.Season == nil || *f.Episode != 1 {
		t.Errorf("an episode's file: %+v", f)
	}
	if f := got["Stray Cove - S01E01.mkv"]; f.Class != "none" || f.Season != nil || f.Note == "" {
		t.Errorf("a lone episode at the top: %+v", f)
	}
}

// TestAFilmsLibraryHasTheAnimeProfile: a films library takes the anime
// profile, when it is made and when it is changed, and keeps it through
// every change that does not name a profile (docs/04-api.md, section
// 8.2). Its films are then looked up among the anime files' film entries
// (docs/06-library-and-metadata.md, section 6.5).
func TestAFilmsLibraryHasTheAnimeProfile(t *testing.T) {
	ts := newTestServer(t)
	ts.scans = &scansAsked{}
	ctx := context.Background()
	dirA, dirB := t.TempDir(), t.TempDir()

	var lib adminLibraryBody
	rec := ts.call(t, "POST", "/api/v1/admin/libraries", ts.adminToken, local,
		map[string]any{"name": "Anime films", "kind": "movies", "profile": "anime", "roots": []string{dirA}}, &lib)
	if rec.Code != 201 || lib.Kind != "movies" || lib.Profile != "anime" {
		t.Fatalf("made: %d %+v", rec.Code, lib)
	}
	path := "/api/v1/admin/libraries/" + idStr(lib.ID)

	// Both the admin's list and the database say which profile it has.
	profileIs := func(want string) {
		t.Helper()
		var body adminLibrariesBody
		if rec := ts.call(t, "GET", "/api/v1/admin/libraries", ts.adminToken, local, nil, &body); rec.Code != 200 || len(body.Libraries) != 1 {
			t.Fatalf("%d %+v", rec.Code, body)
		}
		stored, err := ts.db.Library(ctx, lib.ID, db.AllAccess())
		if err != nil {
			t.Fatal(err)
		}
		if got := body.Libraries[0].Profile; got != want || stored.Profile != want {
			t.Fatalf("the profile is %q in the list and %q in the database, want %q", got, stored.Profile, want)
		}
	}
	profileIs("anime")

	// A change that does not name the profile leaves it alone.
	for _, c := range []struct {
		what string
		body map[string]any
	}{
		{"a new name", map[string]any{"name": "Cinema"}},
		{"new_on_home", map[string]any{"new_on_home": false}},
		{"its own kind", map[string]any{"kind": "movies"}},
		{"a folder added", map[string]any{"add_roots": []string{dirB}}},
		{"mixed", map[string]any{"kind": "mixed"}},
	} {
		var got adminLibraryBody
		if rec := ts.call(t, "PATCH", path, ts.adminToken, local, c.body, &got); rec.Code != 200 || got.Profile != "anime" {
			t.Fatalf("%s: %d %+v, want the anime profile kept", c.what, rec.Code, got)
		}
		profileIs("anime")
	}

	// Naming it changes it, and names it again.
	var got adminLibraryBody
	if rec := ts.call(t, "PATCH", path, ts.adminToken, local, map[string]any{"profile": "default"}, &got); rec.Code != 200 || got.Profile != "default" {
		t.Fatalf("to the default: %d %+v", rec.Code, got)
	}
	profileIs("default")
	if rec := ts.call(t, "PATCH", path, ts.adminToken, local, map[string]any{"name": "Anime films", "profile": "anime"}, &got); rec.Code != 200 || got.Profile != "anime" {
		t.Fatalf("to anime: %d %+v", rec.Code, got)
	}
	profileIs("anime")

	// A films library that was made without one has the default, and takes
	// the anime profile alone, without anything else in the call.
	var plain adminLibraryBody
	if rec := ts.call(t, "POST", "/api/v1/admin/libraries", ts.adminToken, local,
		map[string]any{"name": "Films", "kind": "movies", "roots": []string{t.TempDir()}}, &plain); rec.Code != 201 || plain.Profile != "default" {
		t.Fatalf("made without a profile: %d %+v", rec.Code, plain)
	}
	if rec := ts.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(plain.ID), ts.adminToken, local, map[string]any{"profile": "anime"}, &got); rec.Code != 200 || got.Profile != "anime" {
		t.Fatalf("the profile alone: %d %+v", rec.Code, got)
	}
}

// TestAFolderRemovedAndAddedAgain: a change that removes a folder and adds
// the same path, as the dialog sent when a folder removed by mistake was
// added again before saving, leaves it as it is, with its items and what
// was watched of them.
func TestAFolderRemovedAndAddedAgain(t *testing.T) {
	ts := newTestServer(t)
	scans := &scansAsked{}
	ts.scans = scans
	ctx := context.Background()
	dirA, dirB := t.TempDir(), t.TempDir()
	films, err := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{dirA, dirB}, 1)
	if err != nil {
		t.Fatal(err)
	}
	root := films.Roots[1]
	if err := ts.db.ApplyScan(ctx, root.ID, db.ScanChanges{New: filmFiles("North Light (1999)")}, 2, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Build(ctx, ts.db, films.ID, 2); err != nil {
		t.Fatal(err)
	}
	before, err := ts.db.LibraryItems(ctx, films.ID)
	if err != nil || len(before) != 1 {
		t.Fatalf("%+v %v", before, err)
	}

	var lib adminLibraryBody
	rec := ts.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(films.ID), ts.adminToken, local,
		map[string]any{"remove_roots": []int64{root.ID}, "add_roots": []string{dirB + "/"}}, &lib)
	if rec.Code != 200 || len(lib.Roots) != 2 || lib.Roots[1].ID != root.ID || lib.Roots[1].Path != dirB {
		t.Fatalf("%d %+v, want the folder %d as it was", rec.Code, lib, root.ID)
	}
	after, err := ts.db.LibraryItems(ctx, films.ID)
	if err != nil || len(after) != 1 || after[0].ID != before[0].ID || !slices.Equal(after[0].FileIDs, before[0].FileIDs) {
		t.Fatalf("its items: %+v %v, were %+v", after, err, before)
	}
	if len(scans.forgot) != 0 {
		t.Errorf("folders watched no more: %v", scans.forgot)
	}
}

// TestRemoveAFolderWhoseFilesWereMoved: a folder is taken out after its
// film was moved into another library. The film goes there with its id,
// what was watched of it and its place on My list; a client's copy that
// is brought up to date is the one a client makes anew; and both
// libraries are scanned. Another film of the folder, found nowhere else,
// is deleted.
func TestRemoveAFolderWhoseFilesWereMoved(t *testing.T) {
	ts := newTestServer(t)
	scans := &scansAsked{}
	ts.scans = scans
	ctx := context.Background()
	local := "127.0.0.1:40000"
	films, err := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{t.TempDir(), t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	kids, err := ts.db.CreateLibrary(ctx, "Kids", "movies", "default", []string{t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	b := &browse{testServer: ts}
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	b.token = a.Token

	seen := []db.SeenFile{
		{RelPath: "Salt Road (2005)/Salt Road (2005).mkv", Kind: "video", Size: 1001, MtimeNS: 1},
		{RelPath: "Amber Atlas (1969)/Amber Atlas (1969).mkv", Kind: "video", Size: 1002, MtimeNS: 1},
	}
	b.applyAndBuild(t, films, db.ScanChanges{New: seen}, 0)
	b.applyAndBuild(t, kids, db.ScanChanges{New: seen[:1]}, 0)
	for _, root := range []int64{films.Roots[0].ID, kids.Roots[0].ID} {
		known, _ := ts.db.KnownFiles(ctx, root)
		for _, k := range known {
			if _, err := ts.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Size: k.Size, MtimeNS: k.MtimeNS}, model.Probe{},
				fmt.Sprintf("%d-invented", k.Size), 1, 1); err != nil {
				t.Fatal(err)
			}
		}
	}
	var film int64
	items, _ := ts.db.LibraryItems(ctx, films.ID)
	for _, it := range items {
		if it.Title == "Salt Road" {
			film = it.ID
		}
		b.call(t, "PUT", "/api/v1/items/"+idStr(it.ID)+"/played", b.token, "", nil, nil)
		b.call(t, "PUT", "/api/v1/items/"+idStr(it.ID)+"/list", b.token, "", nil, nil)
	}
	kept := newCopy()
	b.sync(t, b.token, 500, kept)
	if len(kept.items) != 3 || len(kept.state) != 2 || len(kept.list) != 2 {
		t.Fatalf("%d items, %d states, %d on My list", len(kept.items), len(kept.state), len(kept.list))
	}

	if rec := ts.call(t, "PATCH", "/api/v1/admin/libraries/"+idStr(films.ID), ts.adminToken, local,
		map[string]any{"remove_roots": []int64{films.Roots[0].ID}}, nil); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := scans.got(); !slices.Equal(got, []int64{films.ID, kids.ID}) {
		t.Errorf("scans asked for: %v, want both libraries", got)
	}
	items, _ = ts.db.LibraryItems(ctx, kids.ID)
	if left, _ := ts.db.LibraryItems(ctx, films.ID); len(left) != 0 || len(items) != 1 || items[0].ID != film {
		t.Fatalf("Films holds %+v and Kids %+v, want film %d in Kids", left, items, film)
	}
	b.sync(t, b.token, 500, kept)
	fresh := newCopy()
	b.sync(t, b.token, 500, fresh)
	if d := kept.diff(fresh); d != "" {
		t.Fatalf("the copy kept up to date differs from a fresh one: %s", d)
	}
	if len(fresh.items) != 1 || len(fresh.state) != 1 || len(fresh.list) != 1 {
		t.Errorf("%d items, %d states, %d on My list, want the one film with its own", len(fresh.items), len(fresh.state), len(fresh.list))
	}
}

// TestAFolderThatCannotBeTakenOutInTime: a change that runs out of time is
// answered, over a real connection: 503 busy, with when to try again, and
// nothing is changed. Before, the connection's writes ended at the same
// moment as the change did, so it was closed without an answer.
func TestAFolderThatCannotBeTakenOutInTime(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	films, err := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{t.TempDir(), t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The route, with less time than it has.
	mux := http.NewServeMux()
	mux.Handle("PATCH /api/v1/admin/libraries/{id}", ts.slow(time.Second, ts.admin(ts.handleChangeLibrary)))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	takeOut := func(root int64) (*http.Response, apiError, error) {
		body, _ := json.Marshal(map[string]any{"remove_roots": []int64{root}})
		req, _ := http.NewRequest("PATCH", srv.URL+"/api/v1/admin/libraries/"+idStr(films.ID), bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+ts.adminToken)
		resp, err := http.DefaultClient.Do(req)
		var e apiError
		if err == nil {
			defer resp.Body.Close()
			json.NewDecoder(resp.Body).Decode(&e)
		}
		return resp, e, err
	}
	// writing holds the one writing connection, as a build of a large
	// library does, until the function it returns is called.
	writing := func() func() {
		began, end, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			ts.db.Write(ctx, func(context.Context, *db.Tx) error { close(began); <-end; return nil })
		}()
		<-began
		return func() { close(end); <-done }
	}

	release := writing()
	resp, e, err := takeOut(films.Roots[0].ID)
	release()
	if err != nil {
		t.Fatalf("out of time: no answer: %v", err)
	}
	if resp.StatusCode != 503 || e.Error.Code != "busy" || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("out of time: %d %+v, Retry-After %q, want 503 busy", resp.StatusCode, e, resp.Header.Get("Retry-After"))
	}
	if lib, err := ts.db.Library(ctx, films.ID, db.AllAccess()); err != nil || len(lib.Roots) != 2 {
		t.Fatalf("%+v (%v), want the library as it was", lib, err)
	}
}

// deadlined is an answer that keeps the deadline its writes are given.
type deadlined struct {
	*httptest.ResponseRecorder
	at time.Time
}

func (d *deadlined) SetWriteDeadline(t time.Time) error { d.at = t; return nil }

// TestAChangeHasTimeForALargeFolder: a change to a library has longer than
// another call that deletes items, since the titles of a folder that is
// taken out follow their files first (docs/06-library-and-metadata.md,
// section 2.1, has what that took).
func TestAChangeHasTimeForALargeFolder(t *testing.T) {
	ts := newTestServer(t)
	lib, err := ts.db.CreateLibrary(context.Background(), "Films", "movies", "default", []string{t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method string
		limit  time.Duration
	}{{"PATCH", ChangeLimit}, {"DELETE", LibraryLimit}} {
		req := httptest.NewRequest(c.method, "/api/v1/admin/libraries/"+idStr(lib.ID), strings.NewReader(`{"name": "Cinema"}`))
		req.RemoteAddr = local
		req.Header.Set("Authorization", "Bearer "+ts.adminToken)
		rec, start := &deadlined{ResponseRecorder: httptest.NewRecorder()}, time.Now()
		ts.Handler().ServeHTTP(rec, req)
		if got := rec.at.Sub(start).Round(time.Second); got != c.limit+jsonDeadline || rec.Code >= 300 {
			t.Errorf("%s: %d, answered within %v, want %v and then %v", c.method, rec.Code, got, c.limit, jsonDeadline)
		}
	}
	if ChangeLimit < 2*time.Minute+time.Minute {
		t.Errorf("a change has %v, and 50,000 files took 110 s on a slow machine", ChangeLimit)
	}
}
