// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/db"
)

// feedPage is what these tests read of a page of GET /changes.
type feedPage struct {
	InstanceID string `json:"instance_id"`
	Epoch      string `json:"epoch"`
	Upto       int64  `json:"upto"`
	Latest     int64  `json:"latest"`
	Reset      bool   `json:"reset"`
	Libraries  []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"libraries"`
}

// app is a client that keeps a copy of the library, as far as these tests
// need one: the instance and the epoch its copy is of, the sequence value
// it reached, and the names of the libraries.
type app struct {
	addr, token     string
	instance, epoch string
	since           int64
	libraries       map[int64]string
	resets          int
}

// signIn signs a person in at a server, and returns their token.
func signIn(t *testing.T, addr, name, password string) string {
	t.Helper()
	resp, err := http.Post("http://"+addr+"/api/v1/auth/login", "application/json", strings.NewReader(
		`{"name":"`+name+`","password":"`+password+`","device":{"id":"epoch-test","name":"Test","client":"runnel-test/0"}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Token string }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != 200 || out.Token == "" {
		t.Fatalf("sign-in: %d %v", resp.StatusCode, err)
	}
	return out.Token
}

// changes asks a server for one page of the feed.
func changes(t *testing.T, addr, token string, since int64, epoch string) feedPage {
	t.Helper()
	target := "http://" + addr + "/api/v1/changes?since=" + strconv.FormatInt(since, 10)
	if epoch != "" {
		target += "&epoch=" + epoch
	}
	req, _ := http.NewRequest("GET", target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var p feedPage
	if err := json.Unmarshal(body, &p); err != nil || resp.StatusCode != 200 {
		t.Fatalf("%s: %d %s (%v)", target, resp.StatusCode, body, err)
	}
	return p
}

// sync brings the app's copy up to date as docs/04-api.md, section 5, tells
// a client to: from the value it reached, in the epoch its copy is of, and
// from nothing when a page says reset.
func (a *app) sync(t *testing.T) {
	t.Helper()
	for {
		epoch := a.epoch
		if a.since == 0 {
			epoch = ""
		}
		p := changes(t, a.addr, a.token, a.since, epoch)
		if p.Reset {
			a.resets++
			a.since, a.libraries = 0, map[int64]string{}
			continue
		}
		a.instance, a.epoch = p.InstanceID, p.Epoch
		for _, l := range p.Libraries {
			a.libraries[l.ID] = l.Name
		}
		a.since = p.Upto
		if p.Upto == p.Latest {
			return
		}
	}
}

// serverEpoch reads the instance id and the epoch from GET /server.
func serverEpoch(t *testing.T, addr string) (instance, epoch string) {
	t.Helper()
	resp, err := http.Get("http://" + addr + "/api/v1/server")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		InstanceID string `json:"instance_id"`
		Epoch      string `json:"epoch"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.InstanceID == "" || !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(out.Epoch) {
		t.Fatalf("GET /server: %+v %v", out, err)
	}
	return out.InstanceID, out.Epoch
}

// readState reads the record beside a data directory's database.
func readState(t *testing.T, data string) (state struct {
	Epoch, State string
	Seq          int64
}) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(data, db.StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &state); err != nil {
		t.Fatalf("%s: %q: %v", db.StateFile, b, err)
	}
	return state
}

// TestACopyPutBackGivesTheFeedANewEpoch runs the server through what
// docs/03-data-model.md, section 7, describes: runnel backup makes a copy,
// the server is stopped, the copy is put in place of runnel.db, and the
// server is started. The start finds a database that is not where its stop
// left it and makes a new epoch, and an app whose copy is of the epoch
// before is told to start again once the sequence has passed what it saw,
// which the sequence alone would not tell it (D60).
func TestACopyPutBackGivesTheFeedANewEpoch(t *testing.T) {
	ctx := context.Background()
	data := filepath.Join(t.TempDir(), "data")
	root := filepath.Join(t.TempDir(), "films")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := startServerIn(t, data)
	srv.waitFor(t, `msg="the change feed has its first epoch" epoch=[0-9a-f]{16}`)
	admin := func() *adminClient {
		t.Helper()
		c, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: data})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	rename := func(name string) {
		t.Helper()
		if err := libraryChange(ctx, admin(), 1, libraryChanges{name: &name}, false, os.Stdin, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := userAdd(ctx, admin(), "ada", "correct horse", false, &out); err != nil {
		t.Fatal(err)
	}
	if err := libraryAdd(ctx, admin(), "Films", "movies", "", []string{root}, &out); err != nil {
		t.Fatal(err)
	}
	// The library's first scan is over before the app looks: nothing but
	// what this test does moves the sequence from here.
	srv.waitFor(t, `msg="items built" library=1 `)
	instance, first := serverEpoch(t, srv.addr)
	if st := readState(t, data); st.Epoch != first || st.State != "running" {
		t.Fatalf("the record while the server runs: %+v", st)
	}
	phone := &app{addr: srv.addr, token: signIn(t, srv.addr, "ada", "correct horse"), libraries: map[int64]string{}}
	phone.sync(t)
	if phone.epoch != first || phone.instance != instance || phone.libraries[1] != "Films" {
		t.Fatalf("the app's first copy: %+v", phone)
	}

	// The copy, then what is lost with it.
	out.Reset()
	if err := backup(ctx, admin(), &out); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^Copied the database to (\S+) \(\d+ bytes\)\.\n$`).FindStringSubmatch(out.String())
	if m == nil {
		t.Fatalf("runnel backup said %q", out.String())
	}
	copied := phone.since
	rename("Films, renamed")
	rename("Films, renamed twice")
	phone.sync(t)
	seen := phone.since
	if phone.resets != 0 || phone.libraries[1] != "Films, renamed twice" || seen <= copied {
		t.Fatalf("the app before the stop: %+v", phone)
	}

	// A clean stop keeps the epoch: the record says where it stood.
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	if st := readState(t, data); st.Epoch != first || st.State != "stopped" || st.Seq != seen {
		t.Fatalf("the record after a clean stop: %+v, want sequence %d", st, seen)
	}
	srv = startServerIn(t, data)
	if id, epoch := serverEpoch(t, srv.addr); id != instance || epoch != first {
		t.Fatalf("after a clean stop: instance %q, epoch %q", id, epoch)
	}
	phone.addr = srv.addr
	if phone.sync(t); phone.resets != 0 {
		t.Fatal("the app was reset after a clean stop")
	}
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}

	// The copy is put back with the server stopped: over runnel.db, and
	// the -wal and -shm files removed.
	b, err := os.ReadFile(m[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "runnel.db"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(data, "runnel.db-wal"))
	os.Remove(filepath.Join(data, "runnel.db-shm"))

	srv = startServerIn(t, data)
	srv.waitFor(t, fmt.Sprintf(`level=WARN msg="the change feed has a new epoch, and every app fetches its copy of the library again: `+
		`the database is not where the last stop left it, as a copy put back is" epoch=[0-9a-f]{16} seq=%d stopped_at=%d`, copied, seen))
	id, second := serverEpoch(t, srv.addr)
	if id != instance || second == first {
		t.Fatalf("after the copy was put back: instance %q (was %q), epoch %q (was %q)", id, instance, second, first)
	}
	// The sequence went back, and passes what the app saw, another way.
	if p := changes(t, srv.addr, phone.token, 0, ""); p.Latest != copied {
		t.Fatalf("the sequence after the copy was put back: %d, want %d", p.Latest, copied)
	}
	for i := 0; changes(t, srv.addr, phone.token, 0, "").Latest <= seen; i++ {
		rename(fmt.Sprintf("Films, take %d", i))
	}
	// The sequence alone carries the app on, to a copy that is not the
	// server's: in the server's epoch its since is answered as any other.
	if p := changes(t, srv.addr, phone.token, seen, second); p.Reset {
		t.Fatalf("the sequence alone: %+v", p)
	}
	// In the epoch its copy is of, it is told to start again.
	phone.addr = srv.addr
	if p := changes(t, srv.addr, phone.token, seen, first); !p.Reset || p.Epoch != second || p.InstanceID != instance {
		t.Fatalf("the app's sync after: %+v, want a reset in epoch %s", p, second)
	}
	phone.sync(t)
	fresh := &app{addr: srv.addr, token: phone.token, libraries: map[int64]string{}}
	fresh.sync(t)
	if phone.resets != 1 || phone.epoch != second || phone.since != fresh.since || phone.libraries[1] != fresh.libraries[1] ||
		!strings.HasPrefix(phone.libraries[1], "Films, take ") {
		t.Fatalf("the app after it started again: %+v, and a new copy: %+v", phone, fresh)
	}
}
