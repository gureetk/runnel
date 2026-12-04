// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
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
	e := b.restart(t, func() { b.putBack(t, made.Path) })
	if e.Why != db.EpochSequence || e.ID == first.ID || e.Seq != copied || e.StoppedAt != seen {
		t.Fatalf("the start on the copy: %+v, want a new epoch for sequence %d where the stop left %d", e, copied, seen)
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

	// The app names the epoch its copy was made in, and is told to start
	// again.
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

	// From there it carries on, across a clean stop too.
	list("PUT", comets)
	if again := b.restart(t, nil); again.ID != e.ID || again.Why != db.EpochKept {
		t.Fatalf("the start after a clean stop: %+v", again)
	}
	if b.sync(t, b.token, 500, app); app.resets != 1 || len(app.list) != 2 {
		t.Fatalf("the next sync: %d resets, %d listings", app.resets, len(app.list))
	}
}
