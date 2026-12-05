// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// putBack puts a copy of the database in place of the test server's, with
// the server stopped, as docs/03-data-model.md, section 7, says: copied
// over runnel.db, and the -wal and -shm files removed.
func (ts *testServer) putBack(t *testing.T, copyPath string) {
	t.Helper()
	src, err := os.Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(ts.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	os.Remove(ts.path + "-wal")
	os.Remove(ts.path + "-shm")
}

// TestACopyPutBackResetsAnApp is the case the epoch is for (D60). An app
// keeps a copy of the library. An older copy of the database, one the
// server made, is put back, and the server's sequence, which went back
// with it, passes the value the app last saw. Then the app syncs.
//
// The sequence alone lets it carry on: its since is not ahead, and not
// below the floor. It would keep rows of the timeline that was lost and
// never be sent the rows that now carry the values it thinks it has. The
// epoch tells it to start again, and its copy ends as one made from
// nothing. A tag of a page from before is not answered 304 either, though
// the instance, the sequence value and the user are the same again.
func TestACopyPutBackResetsAnApp(t *testing.T) {
	b := newBrowse(t)
	ctx := context.Background()
	first := b.start(t)
	instance := b.info.InstanceID
	comets, garden, road := b.film(t, "Paper Comets"), b.film(t, "An Echo Garden"), b.film(t, "The Salt Road")
	list := func(method string, film cardBody) {
		t.Helper()
		if rec := b.call(t, method, "/api/v1/items/"+idStr(film.ID)+"/list", b.token, "", nil, nil); rec.Code != 204 {
			t.Fatalf("%s the listing of %s: %d %s", method, film.Title, rec.Code, rec.Body.String())
		}
	}
	seq := func() int64 {
		t.Helper()
		n, err := b.db.Seq(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	home := func(inm string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/home", nil)
		req.Header.Set("Authorization", "Bearer "+b.token)
		if inm != "" {
			req.Header.Set("If-None-Match", inm)
		}
		rec := httptest.NewRecorder()
		b.Handler().ServeHTTP(rec, req)
		return rec
	}

	app := newCopy()
	b.sync(t, b.token, 500, app)

	// The copy the server makes, as runnel backup asks for one.
	made, err := b.db.RequestedBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copied := seq()

	// What happens after the copy, and is lost with it: a second device
	// signs in, and two films go on the person's list. The app syncs, and
	// a browser keeps Home.
	var later loginAnswer
	if rec := b.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "later"), &later); rec.Code != 200 {
		t.Fatalf("a second sign-in: %d", rec.Code)
	}
	list("PUT", comets)
	list("PUT", garden)
	b.sync(t, b.token, 500, app)
	seen := app.latest
	if seen != seq() || seen != copied+2 || len(app.list) != 2 || app.epoch != first.ID || app.instance != instance {
		t.Fatalf("the app before: at %d of epoch %q with %d listings; the server at %d, the copy at %d", seen, app.epoch, len(app.list), seq(), copied)
	}
	tag := home("").Header().Get("ETag")
	if rec := home(tag); rec.Code != 304 {
		t.Fatalf("Home with its tag, before: %d", rec.Code)
	}

	// The server is stopped, the copy put back, and the server started.
	// The copy was made while the server ran: it records no stop.
	e := b.restart(t, func() { b.putBack(t, made.Path) })
	if e.Why != db.EpochNotStopped || e.ID == first.ID || e.Seq != copied || len(e.Before) != 0 {
		t.Fatalf("the start on the copy: %+v, want a new epoch at sequence %d that carries on from none", e, copied)
	}
	if b.info.InstanceID != instance {
		t.Fatalf("instance id %q, was %q: a copy put back is the same server", b.info.InstanceID, instance)
	}
	// The device that signed in after the copy was made is not in it.
	if rec := b.call(t, "GET", "/api/v1/home", later.Token, "", nil, nil); rec.Code != 401 {
		t.Errorf("a token made after the copy: %d", rec.Code)
	}
	var server struct {
		InstanceID string `json:"instance_id"`
		Epoch      string `json:"epoch"`
	}
	if b.do(t, "GET", "/api/v1/server", nil, &server); server.InstanceID != instance || server.Epoch != e.ID {
		t.Fatalf("GET /server after: %+v", server)
	}

	// Life goes on from the copy, another way: one other film goes on the
	// list, and comes off. That takes the two values the lost changes had.
	list("PUT", road)
	list("DELETE", road)
	if seq() != seen {
		t.Fatalf("the sequence is at %d, and the app saw %d", seq(), seen)
	}
	// The instance, the sequence value and the user are what they were
	// when the browser kept Home, and Home is not: the list is empty.
	rec := home(tag)
	if rec.Code != 200 || rec.Header().Get("ETag") == tag {
		t.Fatalf("Home with the tag from before the copy was put back: %d, tag %q, was %q", rec.Code, rec.Header().Get("ETag"), tag)
	}
	// Then the sequence passes what the app saw.
	list("PUT", road)
	if seq() <= seen {
		t.Fatalf("the sequence is at %d", seq())
	}

	// The sequence alone carries the app on: asked in the server's epoch,
	// its since is answered as any other. An app that carried on would
	// hold two listings the server does not have, and lack none of what
	// came after, so nothing would ever put it right.
	naive := *app
	naive.list = map[int64]json.RawMessage{}
	for id, raw := range app.list {
		naive.list[id] = raw
	}
	naive.epoch = e.ID
	b.sync(t, b.token, 500, &naive)
	fresh := newCopy()
	b.sync(t, b.token, 500, fresh)
	if d := naive.diff(fresh); d == "" || len(naive.list) != 3 || len(fresh.list) != 1 {
		t.Fatalf("a copy that carried on from %d: %d listings against %d, differs: %q", seen, len(naive.list), len(fresh.list), d)
	}

	// The app names the epoch its copy is of, and is told to start again.
	var p changesPage
	b.call(t, "GET", "/api/v1/changes?since="+strconv.FormatInt(seen, 10)+"&epoch="+app.epoch, b.token, "", nil, &p)
	if !p.Reset || p.Epoch != e.ID || p.InstanceID != instance || p.Latest <= seen {
		t.Fatalf("the app's sync after: %+v, want a reset in epoch %s", p, e.ID)
	}
	app.startsAgain = true
	b.sync(t, b.token, 500, app)
	if d := app.diff(fresh); d != "" || app.resets != 1 || app.epoch != e.ID || len(app.list) != 1 {
		t.Fatalf("the app's copy after it started again: %d resets, epoch %q, %d listings, differs: %q", app.resets, app.epoch, len(app.list), d)
	}

	// From there it carries on, across a clean stop too: the start after
	// makes a new epoch that carries on from the app's, and the app's copy
	// is of the new one once it has applied a page of it.
	list("PUT", comets)
	again := b.restart(t, nil)
	if again.Why != db.EpochCarriesOn || again.ID == e.ID || again.ID == first.ID {
		t.Fatalf("the start after a clean stop: %+v", again)
	}
	if b.sync(t, b.token, 500, app); app.resets != 1 || len(app.list) != 2 || app.epoch != again.ID {
		t.Fatalf("the next sync: %d resets, %d listings, epoch %q where the server has %q", app.resets, len(app.list), app.epoch, again.ID)
	}
	// And a tag from before a clean stop is not answered 304 either: it
	// costs the page one answer in full.
	if rec := home(tag); rec.Code != 200 {
		t.Errorf("Home with a tag of two epochs before: %d", rec.Code)
	}
}

// TestADataDirectoryPutBackWholeResetsAnApp is the case that a record kept
// beside the database could not see (D73). The whole data directory is
// copied while the server is stopped, as a backup that stops the server
// first does it, and as a snapshot of a machine that is shut down is. The
// server runs on, and an app syncs. Then the directory is put back whole,
// and the sequence passes what the app saw.
//
// The database put back holds the stop it was copied at, and has not heard
// of the epoch the server made after it. The app that synced in that epoch
// is told to start again. A second device, which last synced before the
// directory was copied, is carried on, and rightly: both end as a copy
// made from nothing.
func TestADataDirectoryPutBackWholeResetsAnApp(t *testing.T) {
	b := newBrowse(t)
	ctx := context.Background()
	first := b.start(t)
	comets, garden, road := b.film(t, "Paper Comets"), b.film(t, "An Echo Garden"), b.film(t, "The Salt Road")
	list := func(method string, film cardBody) {
		t.Helper()
		if rec := b.call(t, method, "/api/v1/items/"+idStr(film.ID)+"/list", b.token, "", nil, nil); rec.Code != 204 {
			t.Fatalf("%s the listing of %s: %d %s", method, film.Title, rec.Code, rec.Body.String())
		}
	}
	seq := func() int64 {
		t.Helper()
		n, err := b.db.Seq(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	list("PUT", garden)
	tv, phone := newCopy(), newCopy()
	b.sync(t, b.token, 500, tv)
	b.sync(t, b.token, 500, phone)
	copied := seq()

	// The server is stopped and its directory copied: the database, with
	// nothing left in a write-ahead log.
	backup := filepath.Join(t.TempDir(), "runnel.db")
	second := b.restart(t, func() {
		if _, err := os.Stat(b.path + "-wal"); err == nil {
			t.Fatal("a write-ahead log is left after a clean stop")
		}
		copyFile(t, b.path, backup)
	})
	if second.Why != db.EpochCarriesOn || second.ID == first.ID {
		t.Fatalf("the start after the directory was copied: %+v", second)
	}
	// The server runs on. The TV syncs, twice: it is carried on into the
	// new epoch without starting again. The phone stays away.
	b.sync(t, b.token, 500, tv)
	list("PUT", comets)
	list("DELETE", garden)
	b.sync(t, b.token, 500, tv)
	seen := tv.latest
	if tv.resets != 0 || tv.epoch != second.ID || seen != copied+2 || len(tv.list) != 2 || phone.epoch != first.ID || phone.latest != copied {
		t.Fatalf("before the directory is put back: the TV at %d of %q, the phone at %d of %q", seen, tv.epoch, phone.latest, phone.epoch)
	}
	tag := b.call(t, "GET", "/api/v1/home", b.token, "", nil, nil).Header().Get("ETag")

	// The directory is put back whole, and the server started.
	third := b.restart(t, func() { b.putBack(t, backup) })
	if third.Why != db.EpochCarriesOn || third.Seq != copied || !reflect.DeepEqual(third.Before, []db.Stopped{{Epoch: first.ID, Seq: copied}}) {
		t.Fatalf("the start on the directory put back: %+v, want an epoch at %d that carries on from %s alone", third, copied, first.ID)
	}
	// Life goes on from there, another way, and the sequence passes what
	// the TV saw.
	list("PUT", road)
	list("DELETE", road)
	list("PUT", road)
	if seq() <= seen {
		t.Fatalf("the sequence is at %d, and the TV saw %d", seq(), seen)
	}
	fresh := newCopy()
	b.sync(t, b.token, 500, fresh)

	// The TV names the epoch that the database has not heard of, and is
	// told to start again, though the sequence alone would carry it on.
	var p changesPage
	b.call(t, "GET", "/api/v1/changes?since="+strconv.FormatInt(seen, 10)+"&epoch="+third.ID, b.token, "", nil, &p)
	if p.Reset {
		t.Fatalf("the sequence alone: %+v", p)
	}
	b.call(t, "GET", "/api/v1/changes?since="+strconv.FormatInt(seen, 10)+"&epoch="+tv.epoch, b.token, "", nil, &p)
	if !p.Reset || p.Epoch != third.ID {
		t.Fatalf("the TV's sync after the directory was put back: %+v, want a reset in epoch %s", p, third.ID)
	}
	tv.startsAgain = true
	b.sync(t, b.token, 500, tv)
	if d := tv.diff(fresh); d != "" || tv.resets != 1 || tv.epoch != third.ID {
		t.Fatalf("the TV after it started again: %d resets, epoch %q, differs: %q", tv.resets, tv.epoch, d)
	}
	// The phone names the epoch whose stop the database holds, at the
	// value of that stop: it is carried on, and ends with the same copy.
	b.sync(t, b.token, 500, phone)
	if d := phone.diff(fresh); d != "" || phone.resets != 0 || phone.epoch != third.ID || len(phone.list) != 2 {
		t.Fatalf("the phone after: %d resets, epoch %q, %d listings, differs: %q", phone.resets, phone.epoch, len(phone.list), d)
	}
	// A page a browser kept in the lost epoch is not answered 304.
	req := httptest.NewRequest("GET", "/api/v1/home", nil)
	req.Header.Set("Authorization", "Bearer "+b.token)
	req.Header.Set("If-None-Match", tag)
	rec := httptest.NewRecorder()
	if b.Handler().ServeHTTP(rec, req); rec.Code != 200 || rec.Header().Get("ETag") == tag {
		t.Fatalf("Home with a tag of the lost epoch: %d", rec.Code)
	}
}

// copyFile copies one file.
func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
