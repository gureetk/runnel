// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/logtail"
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
// a client to: from the value it reached, naming the epoch its copy is of,
// and from nothing when a page says reset. The copy is of the epoch of the
// last page it applied, which a server that was restarted cleanly makes
// another than the one named.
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

// TestACopyPutBackStartsTheFeedAgain runs the server through what
// docs/03-data-model.md, section 7, describes: runnel backup makes a copy,
// the server is stopped, the copy is put in place of runnel.db, and the
// server is started. The copy was made while the server ran, so it records
// no clean stop, and the start's epoch carries on from none: an app whose
// copy is of an epoch before is told to start again once the sequence has
// passed what it saw, which the sequence alone would not tell it (D60). A
// clean stop and start before that carries the app on, in a new epoch.
func TestACopyPutBackStartsTheFeedAgain(t *testing.T) {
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

	// A clean stop and a start: a new epoch, which carries on from the
	// one before. The app is carried on, and its copy is of the new one.
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	srv = startServerIn(t, data)
	id, second := serverEpoch(t, srv.addr)
	if id != instance || second == first {
		t.Fatalf("after a clean stop: instance %q, epoch %q, were %q and %q", id, second, instance, first)
	}
	srv.waitFor(t, fmt.Sprintf(`level=INFO msg="the change feed carries on" epoch=%s from=%s seq=%d`, second, first, seen))
	phone.addr = srv.addr
	if phone.sync(t); phone.resets != 0 || phone.epoch != second || phone.since != seen {
		t.Fatalf("the app after a clean stop: %+v, want it carried on into epoch %s", phone, second)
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
	srv.waitFor(t, fmt.Sprintf(`level=WARN msg="the change feed starts again, and every app fetches its copy of the library again: `+
		`the database holds no record of a clean stop\. [^"]*or a copy of the database made while it ran was put back" epoch=[0-9a-f]{16} seq=%d`, copied))
	id, third := serverEpoch(t, srv.addr)
	if id != instance || third == first || third == second {
		t.Fatalf("after the copy was put back: instance %q (was %q), epoch %q (were %q, %q)", id, instance, third, first, second)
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
	if p := changes(t, srv.addr, phone.token, seen, third); p.Reset {
		t.Fatalf("the sequence alone: %+v", p)
	}
	// In the epoch its copy is of, and in the one before that, it is told
	// to start again.
	phone.addr = srv.addr
	for _, epoch := range []string{second, first} {
		if p := changes(t, srv.addr, phone.token, seen, epoch); !p.Reset || p.Epoch != third || p.InstanceID != instance {
			t.Fatalf("the app's sync after, in epoch %s: %+v, want a reset in epoch %s", epoch, p, third)
		}
	}
	phone.sync(t)
	fresh := &app{addr: srv.addr, token: phone.token, libraries: map[int64]string{}}
	fresh.sync(t)
	if phone.resets != 1 || phone.epoch != third || phone.since != fresh.since || phone.libraries[1] != fresh.libraries[1] ||
		!strings.HasPrefix(phone.libraries[1], "Films, take ") {
		t.Fatalf("the app after it started again: %+v, and a new copy: %+v", phone, fresh)
	}
}

// TestOneServerToADataDirectory: a second server started on a data
// directory whose server is running stops before it has opened the
// database, made an epoch or replaced the local admin token, whatever
// address it was to listen on. The first serves on as if nothing had been
// tried, and when it stops, the next start carries the apps on. Without
// the lock the second made its own epoch in the database and its own token
// before it failed, and every app paid a full copy of the library for a
// server that never served (D73).
func TestOneServerToADataDirectory(t *testing.T) {
	ctx := context.Background()
	data := filepath.Join(t.TempDir(), "data")
	srv := startServerIn(t, data)
	var out bytes.Buffer
	admin := func() *adminClient {
		t.Helper()
		c, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: data})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if err := userAdd(ctx, admin(), "ada", "correct horse", false, &out); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "films")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := libraryAdd(ctx, admin(), "Films", "movies", "", []string{root}, &out); err != nil {
		t.Fatal(err)
	}
	srv.waitFor(t, `msg="items built" library=1 `)
	instance, first := serverEpoch(t, srv.addr)
	tv := &app{addr: srv.addr, token: signIn(t, srv.addr, "ada", "correct horse"), libraries: map[int64]string{}}
	// The app's copy is above 0: from there a server that did not vouch
	// for its epoch would tell it to start again.
	if tv.sync(t); tv.since == 0 {
		t.Fatal("the app's copy is at sequence 0")
	}
	token, err := os.ReadFile(filepath.Join(data, "admin.token"))
	if err != nil {
		t.Fatal(err)
	}

	// The second server: once on the first one's address, where it could
	// not have listened anyway, and once on an address of its own.
	for _, listen := range []string{srv.addr, "127.0.0.1:0"} {
		logs := &logBuffer{}
		err := runServer(ctx, config.Config{Listen: listen, DataDir: data, Name: "Second", LogLevel: slog.LevelInfo}, slog.New(slog.NewTextHandler(logs, nil)), &logtail.Ring{})
		if !errors.Is(err, errServerRunning) || !strings.Contains(err.Error(), data) {
			t.Fatalf("a second server on %s: %v, want it refused for the data directory\n%s", listen, err, logs.String())
		}
		if logs.String() != "" {
			t.Errorf("a second server on %s logged before it was refused:\n%s", listen, logs.String())
		}
	}
	if now, err := os.ReadFile(filepath.Join(data, "admin.token")); err != nil || !bytes.Equal(now, token) {
		t.Fatalf("the local admin token changed under the running server: %v", err)
	}
	// The first server's subcommands still work, with the token it made.
	if err := userAdd(ctx, admin(), "grace", "battery staple", false, &out); err != nil {
		t.Fatalf("a subcommand after the second server was refused: %v", err)
	}
	if id, epoch := serverEpoch(t, srv.addr); id != instance || epoch != first {
		t.Fatalf("the first server after: instance %q, epoch %q", id, epoch)
	}
	tv.sync(t)
	seen := tv.since

	// The first stops, and the lock goes with it: the next start is not
	// refused, and it carries on from the first one's epoch.
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	srv = startServerIn(t, data)
	_, second := serverEpoch(t, srv.addr)
	srv.waitFor(t, fmt.Sprintf(`msg="the change feed carries on" epoch=%s from=%s seq=%d`, second, first, seen))
	tv.addr = srv.addr
	if tv.sync(t); tv.resets != 0 || tv.epoch != second {
		t.Fatalf("the app after the first server was restarted: %+v", tv)
	}
}

// TestAStartThatCannotListenChangesNothing: a server whose address is taken
// by another program stops before it has opened the database, made an
// epoch or replaced the local admin token. Before, it did all three and
// then failed to listen, so a mistake in an address cost every app a full
// copy of the library, and the running programs that hold the old token
// lost it.
func TestAStartThatCannotListenChangesNothing(t *testing.T) {
	ctx := context.Background()
	data := filepath.Join(t.TempDir(), "data")
	srv := startServerIn(t, data)
	_, first := serverEpoch(t, srv.addr)
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(filepath.Join(data, "admin.token"))
	if err != nil {
		t.Fatal(err)
	}

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	logs := &logBuffer{}
	err = runServer(ctx, config.Config{Listen: taken.Addr().String(), DataDir: data, Name: "Blocked", LogLevel: slog.LevelInfo},
		slog.New(slog.NewTextHandler(logs, nil)), &logtail.Ring{})
	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("a start on an address that is taken: %v", err)
	}
	if now, err := os.ReadFile(filepath.Join(data, "admin.token")); err != nil || !bytes.Equal(now, token) {
		t.Errorf("the local admin token changed in a start that did not listen: %v", err)
	}
	if strings.Contains(logs.String(), "change feed") {
		t.Errorf("a start that did not listen made an epoch:\n%s", logs.String())
	}

	// The start after carries on from the epoch of the last server that served.
	srv = startServerIn(t, data)
	_, second := serverEpoch(t, srv.addr)
	srv.waitFor(t, fmt.Sprintf(`msg="the change feed carries on" epoch=%s from=%s `, second, first))
}
