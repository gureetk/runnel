// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/away"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/jellyfin/standin"
	"github.com/gureetk/runnel/internal/play"
)

// TestTheSlowCallsOfAdministration: the calls that can take long are
// answered after the time the other JSON routes have, and no other call is
// (docs/02-architecture.md, section 9).
func TestTheSlowCallsOfAdministration(t *testing.T) {
	ts := newTestServer(t)
	ts.encoders = &fakeEncoders{}
	lib, err := ts.db.CreateLibrary(context.Background(), "Films", "movies", "default", []string{t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	jf := &standin.Server{Key: "0123456789abcdef0123456789abcdef", Version: "12.4.0"}
	url := jf.Start(t).URL
	id := strconv.FormatInt(lib.ID, 10)
	// The time of a JSON route is over before its handler begins.
	ts.deadline = time.Nanosecond
	for _, c := range []struct {
		method, path string
		body         any
		status       int
	}{
		{"GET", "/admin/libraries", nil, 500},
		{"GET", "/admin/users", nil, 500},
		{"GET", "/admin/parse-report", nil, 200},
		{"GET", "/admin/fs?path=" + t.TempDir(), nil, 200},
		{"POST", "/admin/encoders/check", nil, 200},
		{"POST", "/admin/import/jellyfin/users", map[string]string{"url": url, "api_key": jf.Key}, 200},
		{"POST", "/admin/backup", nil, 200},
		{"POST", "/admin/libraries", map[string]any{"name": "Shows", "kind": "shows", "roots": []string{t.TempDir()}}, 201},
		{"PATCH", "/admin/libraries/" + id, map[string]any{"name": "More films"}, 200},
		{"DELETE", "/admin/libraries/" + id, nil, 204},
	} {
		if rec := ts.call(t, c.method, "/api/v1"+c.path, ts.adminToken, local, c.body, nil); rec.Code != c.status {
			t.Errorf("%s %s: %d %s, want %d", c.method, c.path, rec.Code, rec.Body, c.status)
		}
	}
}

// heldBackups is a copy that lasts until its context ends.
type heldBackups struct {
	began chan struct{}
	ended chan error
}

func (h heldBackups) RequestedBackup(ctx context.Context) (db.Copy, error) {
	close(h.began)
	<-ctx.Done()
	h.ended <- ctx.Err()
	return db.Copy{}, ctx.Err()
}

// TestASlowCallWhoseClientLeaves: the work of a slow call ends with its
// client, long before its limit.
func TestASlowCallWhoseClientLeaves(t *testing.T) {
	ts := newTestServer(t)
	b := heldBackups{make(chan struct{}), make(chan error, 1)}
	ts.backups = b
	srv := httptest.NewServer(ts.Handler())
	defer srv.Close()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	go func() {
		<-b.began
		leave()
	}()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/v1/admin/backup", nil)
	req.Header.Set("Authorization", "Bearer "+ts.adminToken)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Error("the call was answered")
	}
	select {
	case err := <-b.ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the copy ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the copy went on without its client")
	}
}

// TestASlowCallThatRunsOut: a slow call whose limit passes is still
// answered, over a real connection.
func TestASlowCallThatRunsOut(t *testing.T) {
	ts := newTestServer(t)
	srv := httptest.NewServer(ts.base(ts.slow(50*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		ts.outOfTime(w, r)
	})))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); resp.StatusCode != 503 || !strings.Contains(string(b), `"unavailable"`) {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
}

// TestACheckOfTheEncodersFitsItsLimit: the limit holds the longest check
// there can be, and one before it: every child as long as it may be.
func TestACheckOfTheEncodersFitsItsLimit(t *testing.T) {
	if longest := play.LongestCheck(); 2*longest > EncodersLimit {
		t.Errorf("two checks take up to %v, and the limit is %v", 2*longest, EncodersLimit)
	}
}

// TestAFolderThatDoesNotOpen: a library's folder is opened and read, not
// only looked at, and one that never answers, as on a network mount whose
// server is gone, is given up. However often it is tried, one open is left
// waiting for it, and the folders beside it still open.
func TestAFolderThatDoesNotOpen(t *testing.T) {
	ts := newTestServer(t)
	var dead sync.Map // the folders that do not answer
	var waiting atomic.Int32
	back := make(chan struct{})
	ts.openFolder = func(p string) error {
		if _, is := dead.Load(p); is {
			waiting.Add(1)
			<-back
		}
		return openFolder(p)
	}
	add := func(name, root string) (int, apiError) {
		var e apiError
		rec := ts.call(t, "POST", "/api/v1/admin/libraries", ts.adminToken, local,
			map[string]any{"name": name, "kind": "movies", "roots": []string{root}}, &e)
		return rec.Code, e
	}

	closed := filepath.Join(t.TempDir(), "none")
	if code, e := add("Films", closed); code != 400 || e.Error.Message != "not a folder this server can open: "+closed {
		t.Errorf("a folder that cannot be read: %d %+v", code, e)
	}

	root := t.TempDir()
	dead.Store(root, true)
	ts.folderLimit = 50 * time.Millisecond
	for range 6 {
		if code, e := add("Films", root); code != 400 || !strings.Contains(e.Error.Message, "did not open in time") {
			t.Errorf("a folder that never answers: %d %+v", code, e)
		}
	}
	if n := waiting.Load(); n != 1 {
		t.Errorf("%d opens are waiting for one folder", n)
	}
	// As many dead folders as a library can have, and a good one.
	die := func(most int32) {
		ts.folderLimit = 5 * time.Millisecond
		for waiting.Load() < most {
			p := t.TempDir()
			dead.Store(p, true)
			add("Films", p)
		}
	}
	die(db.MaxRoots)
	ts.folderLimit = folderLimit
	if code, e := add("Shows", t.TempDir()); code != 201 {
		t.Errorf("a good folder beside dead ones: %d %+v", code, e)
	}
	// Once no more may wait, it is said that the folder was not looked at.
	die(away.Most)
	good := t.TempDir()
	if code, e := add("Anime", good); code != 503 || e.Error.Code != "unavailable" || !strings.HasSuffix(e.Error.Message, "could not look at this one: "+good) {
		t.Errorf("with no room left: %d %+v", code, e)
	}
	// The mounts are back: what waited is done, and the folders are taken.
	close(back)
	ts.folderLimit = folderLimit
	for name, p := range map[string]string{"Films": root, "Anime": good} {
		if code, e := add(name, p); code != 201 {
			t.Errorf("%s, once the mounts answer: %d %+v", name, code, e)
		}
	}
}

// TestOpenFolder: a folder is one that can be listed and gone into. What
// its first entry names is not looked at.
func TestOpenFolder(t *testing.T) {
	// Not below t.TempDir, whose parent only its owner may enter.
	dir, err := os.MkdirTemp("", "folders")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	at := func(name string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "a.mkv"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	open, unlisted, closed := at("open", 0o755), at("unlisted", 0o311), at("closed", 0o644)
	hidden := filepath.Join(at("outer", 0o700), "inner")
	os.Mkdir(hidden, 0o755)
	os.Chmod(filepath.Dir(hidden), 0o600)
	empty := filepath.Join(dir, "empty")
	os.Mkdir(empty, 0o755)
	// Its only entry is a link out of it, to nothing.
	linked := filepath.Join(dir, "linked")
	os.Mkdir(linked, 0o755)
	os.Symlink("/nowhere/at/all", filepath.Join(linked, "a"))
	link := filepath.Join(dir, "link")
	os.Symlink(open, link)
	for _, c := range []struct {
		path string
		ok   bool
	}{
		{open, true}, {empty, true}, {linked, true}, {link, true},
		{unlisted, false}, {closed, false}, {hidden, false},
		{filepath.Join(open, "a.mkv"), false}, {filepath.Join(dir, "none"), false},
	} {
		// In a goroutine of its own, whose thread ends with it: root gives
		// up there what it may do with any folder.
		done := make(chan error)
		go func() {
			runtime.LockOSThread()
			if err := asNobody(); err != nil {
				t.Errorf("as another user: %v", err)
			}
			done <- openFolder(c.path)
		}()
		if err := <-done; (err == nil) != c.ok {
			t.Errorf("%s: %v, want it to open: %v", filepath.Base(c.path), err, c.ok)
		}
	}
}

// TestFoldersThatRunOut: the folder browser says so when a folder never
// answers, and however often it is asked, one listing is left waiting. Another
// folder is listed meanwhile.
func TestFoldersThatRunOut(t *testing.T) {
	ts := newTestServer(t)
	dead, back := t.TempDir(), make(chan struct{})
	defer close(back)
	var waiting atomic.Int32
	ts.listFolder = func(ctx context.Context, p string) (fsFolders, error) {
		if p == dead {
			waiting.Add(1)
			<-back
		}
		return listFolder(ctx, p)
	}
	list := func(p string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		if p != dead {
			ctx, cancel = context.WithCancel(context.Background())
		}
		defer cancel()
		rec := httptest.NewRecorder()
		ts.handleFS(rec, httptest.NewRequest("GET", "/api/v1/admin/fs?path="+p, nil).WithContext(ctx))
		return rec
	}
	for range 6 {
		if rec := list(dead); rec.Code != 503 || !strings.Contains(rec.Body.String(), "did not open in time") {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	}
	if n := waiting.Load(); n != 1 {
		t.Errorf("%d listings are waiting for one folder", n)
	}
	if rec := list(t.TempDir()); rec.Code != 200 {
		t.Errorf("another folder: %d %s", rec.Code, rec.Body)
	}
}
