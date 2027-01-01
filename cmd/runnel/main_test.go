// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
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
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/logtail"
	"github.com/gureetk/runnel/internal/meta/jellyfin/standin"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

func TestVersionHasADefault(t *testing.T) {
	if version == "" {
		t.Fatal("version must never be empty")
	}
}

func TestCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"version"}, os.Stdin, &out, &errOut); code != 0 || strings.TrimSpace(out.String()) != version {
		t.Errorf("version: %d %q", code, out.String())
	}
	if code := run([]string{"frobnicate"}, os.Stdin, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "unknown command") {
		t.Errorf("unknown command: %d %q", code, errOut.String())
	}
	for _, args := range [][]string{{"user", "remove", "ada"}, {"user"}, {"user", "list", "ada"}, {"user", "passwd"},
		{"user", "passwd", "ada", "--admin"}} {
		if code := run(args, os.Stdin, &out, &errOut); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	for _, args := range [][]string{{"library"}, {"library", "list", "extra"}, {"library", "remove"}, {"library", "remove", "x"},
		{"library", "remove", "0"}, {"library", "rename", "1"}, {"library", "change", "1"}, {"library", "change", "x", "--kind", "mixed"},
		{"library", "change", "--kind", "mixed"}, {"import"}, {"import", "plex"}, {"import", "jellyfin"},
		{"import", "jellyfin", "users", "--url", "http://jf.lan", "--write"}, {"import", "jellyfin", "--url", "http://jf.lan", "--user", "ada"}} {
		if code := run(args, os.Stdin, &out, &errOut); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	if code := run(nil, os.Stdin, &out, &errOut); code != 2 {
		t.Errorf("no command: %d", code)
	}
}

// logBuffer collects the server's log while it runs.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// running is a server started inside the test.
type running struct {
	addr string
	data string
	logs *logBuffer
	stop func() error // stops the server and returns what runServer returned
}

// startServer starts a server on a new data directory, with the changes
// given made to its configuration.
func startServer(t *testing.T, change ...func(*config.Config)) *running {
	t.Helper()
	return startServerIn(t, filepath.Join(t.TempDir(), "data"), change...)
}

// startServerIn starts a server on a data directory, which an earlier
// server of the test may have used and stopped.
func startServerIn(t *testing.T, data string, change ...func(*config.Config)) *running {
	t.Helper()
	cfg := config.Config{Listen: "127.0.0.1:0", DataDir: data, Name: "Test", LogLevel: slog.LevelInfo}
	for _, c := range change {
		c(&cfg)
	}
	logs := &logBuffer{}
	last := &logtail.Ring{}
	log := slog.New(last.Handler(logs, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runServer(ctx, cfg, log, last) }()

	// The server listens once it has checked what it can encode, and each of
	// the check's encodes has 3 seconds (docs/05-playback.md, section 8). How
	// long that takes is the machine's, and is not what a test that starts a
	// server is about. So this waits for what the server does, and not for a
	// time: it listens, or it ends and says why.
	addr := ""
	re := regexp.MustCompile(`msg=listening addr=(\S+)`)
	look := time.NewTicker(10 * time.Millisecond)
	defer look.Stop()
	for addr == "" {
		select {
		case err := <-done:
			cancel()
			t.Fatalf("the server did not start: %v\n%s", err, logs.String())
		case <-look.C:
		}
		if m := re.FindStringSubmatch(logs.String()); m != nil {
			addr = m[1]
		}
	}
	stopped := false
	r := &running{addr: addr, data: data, logs: logs}
	r.stop = func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("the server took more than 5 seconds to stop")
			return nil
		}
	}
	t.Cleanup(func() { r.stop() })
	return r
}

// TestServeClosesSilentPlaybacks holds the server to starting what closes
// a playback that sends no report (D64); internal/api tests what it then
// does.
func TestServeClosesSilentPlaybacks(t *testing.T) {
	srv := startServer(t, func(c *config.Config) { c.LogLevel = slog.LevelDebug })
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(srv.logs.String(), `msg="closing silent playbacks"`) {
		if time.Now().After(deadline) {
			t.Fatalf("the server did not start closing silent playbacks:\n%s", srv.logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServeStartsAnswersAndStops(t *testing.T) {
	srv := startServer(t)

	resp, err := http.Get("http://" + srv.addr + "/api/v1/server")
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Product, Name string
		SetupDone     bool `json:"setup_done"`
	}
	json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if resp.StatusCode != 200 || body.Product != "runnel" || body.Name != "Test" || body.SetupDone {
		t.Fatalf("GET /server: %d %+v", resp.StatusCode, body)
	}

	// The data directory holds the database and the local admin token,
	// readable by their owner only.
	for name, perm := range map[string]os.FileMode{"": 0o700, "admin.token": 0o600} {
		fi, err := os.Stat(filepath.Join(srv.data, name))
		if err != nil || fi.Mode().Perm() != perm {
			t.Fatalf("%q: %v %v, want %v", name, fi.Mode(), err, perm)
		}
	}
	if _, err := os.Stat(filepath.Join(srv.data, "runnel.db")); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	t.Logf("stopped in %v", time.Since(start))
}

func TestUserAdd(t *testing.T) {
	srv := startServer(t)
	ctx := context.Background()
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := userAdd(ctx, client, "ada", "correct horse", false, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Added user 1, ada, an admin.\n" {
		t.Fatalf("output %q", out.String())
	}
	out.Reset()
	if err := userAdd(ctx, client, "noor", "another horse", false, &out); err != nil || out.String() != "Added user 2, noor.\n" {
		t.Fatalf("second user: %q %v", out.String(), err)
	}

	var e *apiError
	if err := userAdd(ctx, client, "ADA", "correct horse", false, &out); !errors.As(err, &e) || e.Code != "conflict" {
		t.Fatalf("a taken name: %v", err)
	}
	if err := userAdd(ctx, client, "sam", "short", false, &out); !errors.As(err, &e) || e.Code != "weak_password" {
		t.Fatalf("a short password: %v", err)
	}

	// The user can now sign in.
	signIn := func(name, password string) int {
		t.Helper()
		resp, err := http.Post("http://"+srv.addr+"/api/v1/auth/login", "application/json", strings.NewReader(
			`{"name":"`+name+`","password":"`+password+`","device":{"id":"test-device"}}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := signIn("ada", "correct horse"); code != 200 {
		t.Fatalf("sign-in: %d", code)
	}

	// A new password, for a name in any case; the list.
	out.Reset()
	if err := userPasswd(ctx, client, "NOOR", "a third horse", &out); err != nil ||
		out.String() != "Set a new password for noor. Their devices stay signed in.\n" {
		t.Fatalf("passwd: %q %v", out.String(), err)
	}
	if signIn("noor", "another horse") != 401 || signIn("noor", "a third horse") != 200 {
		t.Fatal("the new password is not the one that signs in")
	}
	if err := userPasswd(ctx, client, "kim", "a third horse", &out); err == nil || !strings.Contains(err.Error(), "no user named kim") {
		t.Fatalf("passwd for nobody: %v", err)
	}
	if err := userPasswd(ctx, client, "noor", "short", &out); !errors.As(err, &e) || e.Code != "weak_password" {
		t.Fatalf("passwd, a short password: %v", err)
	}
	out.Reset()
	if err := userList(ctx, client, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "1  ada: admin, signs in with a password; 1 device, last active ") ||
		!strings.HasPrefix(lines[1], "2  noor: signs in with a password; 1 device, last active ") {
		t.Fatalf("list:\n%s", out.String())
	}

	// With the server stopped, the subcommand says so.
	srv.stop()
	if err := userAdd(ctx, client, "kim", "correct horse", false, &out); err == nil || !strings.Contains(err.Error(), "is runnel serve running?") {
		t.Fatalf("with the server stopped: %v", err)
	}
}

func TestAdminClientNeedsTheToken(t *testing.T) {
	_, err := newAdminClient(config.Config{Listen: ":8610", DataDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "is the server running") {
		t.Fatalf("no admin.token: %v", err)
	}
}

func TestLocalAddress(t *testing.T) {
	for in, want := range map[string]string{
		":8610":             "127.0.0.1:8610",
		"0.0.0.0:8610":      "127.0.0.1:8610",
		"[::]:8610":         "127.0.0.1:8610",
		"192.0.2.10:8610":   "192.0.2.10:8610",
		"[2001:db8::1]:900": "[2001:db8::1]:900",
	} {
		if got := localAddress(in); got != want {
			t.Errorf("localAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadPasswordFromAPipe(t *testing.T) {
	for in, want := range map[string]string{"correct horse\n": "correct horse", "correct horse\r\n": "correct horse", "no newline": "no newline", "\n": ""} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		w.WriteString(in)
		w.Close()
		got, err := readPassword(r, io.Discard, "ada")
		r.Close()
		if want == "" {
			if err == nil {
				t.Errorf("%q: no error", in)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}

func TestParseArgs(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	admin := fs.Bool("admin", false, "")
	pos, err := parseArgs(fs, []string{"ada", "--admin"})
	if err != nil || len(pos) != 1 || pos[0] != "ada" || !*admin {
		t.Fatalf("%v %v %v", pos, *admin, err)
	}
}

// waitFor waits until the server's log has a line that matches re.
func (r *running) waitFor(t *testing.T, re string) string {
	t.Helper()
	pattern := regexp.MustCompile(re)
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if m := pattern.FindString(r.logs.String()); m != "" {
			return m
		}
	}
	t.Fatalf("no log line matching %q:\n%s", re, r.logs.String())
	return ""
}

// A home-videos library's items are videos, in the list and in the
// question before it is removed.
func TestLibraryListVideos(t *testing.T) {
	tm.Tools(t)
	srv := startServer(t)
	ctx := context.Background()
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "home")
	p := filepath.Join(root, "2019", "Lake Day.mp4")
	os.MkdirAll(filepath.Dir(p), 0o755)
	tm.Make(t, p, tm.Join(tm.Video("1"), tm.Tone("440", "1"), []string{"-c:v", "libx264", "-c:a", "aac"})...)
	tm.Settle(t, root)

	var out bytes.Buffer
	if err := libraryAdd(ctx, client, "Home", "videos", "", []string{root}, &out); err != nil {
		t.Fatal(err)
	}
	srv.waitFor(t, `msg="items built" library=1 \S+ added=1`)
	for range 100 {
		out.Reset()
		if err := libraryList(ctx, client, &out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "scan: idle") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if want := "1  Home (videos): 1 video; scan: idle\n"; !strings.Contains(out.String(), want) {
		t.Fatalf("the list lacks %q:\n%s", want, out.String())
	}
	for _, c := range []struct {
		kind string
		n    int
		want string
	}{{"videos", 3, "3 videos"}, {"videos", 0, "0 videos"}, {"mixed", 2, "2 films and series"}, {"movies", 2, "2 films and series"}} {
		if got := itemsOf(c.kind, c.n); got != c.want {
			t.Errorf("itemsOf(%q, %d) = %q, want %q", c.kind, c.n, got, c.want)
		}
	}
}

func TestLibraryAddAndScan(t *testing.T) {
	tm.Tools(t)
	srv := startServer(t)
	ctx := context.Background()
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "films")
	for _, rel := range []string{"Invented Film (2001)/Invented Film (2001).mkv", "Lone Film (1999).mp4"} {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		tm.Make(t, p, tm.Join(tm.Video("1"), tm.Tone("440", "1"), []string{"-c:v", "libx264", "-c:a", "aac"})...)
	}
	tm.Settle(t, root)

	var out bytes.Buffer
	if err := libraryAdd(ctx, client, "Films", "movies", "", []string{root}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "Added library 1, Films (movies), with folders: 1 "+root+".") {
		t.Fatalf("output %q", out.String())
	}
	srv.waitFor(t, `msg="scan done" root=\S+ ms=\d+ files=2 added=2`)
	srv.waitFor(t, `msg="probing done" probed=2 unreadable=0`)

	out.Reset()
	if err := scanRequest(ctx, client, 1, &out); err != nil || out.String() != "Asked the server to scan library 1.\n" {
		t.Fatalf("scan: %q %v", out.String(), err)
	}
	srv.waitFor(t, `msg="scan done" root=\S+ ms=\d+ files=2 added=0 back=0 changed=0 moved=0 missing=0`)
	var e *apiError
	if err := scanRequest(ctx, client, 7, &out); err == nil || !strings.Contains(err.Error(), "no library 7") {
		t.Fatalf("an unknown library: %v (%v)", err, errors.As(err, &e))
	}

	// Items were built, and the report says how the names parsed.
	srv.waitFor(t, `msg="items built" library=1 ms=\d+ added=2`)
	out.Reset()
	if err := report(ctx, client, 0, "all", false, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Library 1, Films (movies): 2 files. explicit 2, anchored 0, dash 0, guess 0, unnumbered 0, none 0. With a note 0. ffprobe could not read 0.",
		"explicit\t1\tInvented Film (2001)\tInvented Film (2001)/Invented Film (2001).mkv",
		"explicit\t2\tLone Film (1999)\tLone Film (1999).mp4",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the report lacks %q:\n%s", want, out.String())
		}
	}

	// The list, once the second scan has built its items, and the
	// library's removal.
	srv.waitFor(t, `msg="items built" library=1 ms=\d+ added=0 changed=0 removed=0`)
	// The scan is not done until what follows its build is: wait for it.
	for range 100 {
		out.Reset()
		if err := libraryList(ctx, client, &out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "scan: idle") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, want := range []string{"1  Films (movies): 2 films and series; scan: idle\n", "   folder 1  " + root + "  scanned ",
		" ms: 0 added, 0 changed, 0 removed\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the list lacks %q:\n%s", want, out.String())
		}
	}
	// A change of kind asks first, and needs --yes without a terminal. A
	// new name does not ask.
	mixed, films, cinema := "mixed", "movies", "Cinema"
	if err := libraryChange(ctx, client, 1, libraryChanges{kind: &mixed}, false, nil, &out, io.Discard); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("a change of kind without a terminal or --yes: %v", err)
	}
	out.Reset()
	if err := libraryChange(ctx, client, 1, libraryChanges{name: &cinema, kind: &films}, false, nil, &out, io.Discard); err != nil ||
		out.String() != "Changed library 1, Cinema (movies).\n" {
		t.Fatalf("a new name: %q %v", out.String(), err)
	}
	if err := libraryChange(ctx, client, 9, libraryChanges{kind: &mixed}, true, nil, &out, io.Discard); err == nil || !strings.Contains(err.Error(), "no library 9") {
		t.Fatalf("an unknown library: %v", err)
	}
	out.Reset()
	if err := libraryChange(ctx, client, 1, libraryChanges{name: new(string), kind: &mixed}, true, nil, &out, io.Discard); err == nil {
		t.Fatalf("an empty name was taken: %q", out.String())
	}
	out.Reset()
	if err := libraryChange(ctx, client, 1, libraryChanges{kind: &mixed}, true, nil, &out, io.Discard); err != nil ||
		!strings.HasPrefix(out.String(), "Changed library 1, Cinema (mixed).\nIts folders are being read again") {
		t.Fatalf("made mixed: %q %v", out.String(), err)
	}
	// Its third build, after the scan the change asked for, finds every
	// film read the same.
	builds := regexp.MustCompile(`msg="items built" library=1 ms=\d+ added=0 changed=0 removed=0`)
	for deadline := time.Now().Add(20 * time.Second); len(builds.FindAllString(srv.logs.String(), -1)) < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no build after the change of kind:\n%s", srv.logs.String())
		}
	}
	// The folder is at another path now: move-root says so. Nothing is
	// removed, and the scan of the new path finds every file where it
	// was below the folder, and builds nothing new.
	moved := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := libraryMoveRoot(ctx, client, 1, moved, &out); err != nil ||
		!strings.HasPrefix(out.String(), "Folder 1 of library 1, Cinema, is at "+moved+" now; it was at "+root+".\nNothing was removed.") {
		t.Fatalf("move-root: %q %v", out.String(), err)
	}
	srv.waitFor(t, `msg="scan done" root=`+regexp.QuoteMeta(moved)+` ms=\d+ files=2 added=0 back=0 changed=0 moved=0 missing=0`)
	for deadline := time.Now().Add(20 * time.Second); len(builds.FindAllString(srv.logs.String(), -1)) < 3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no build after the folder's move:\n%s", srv.logs.String())
		}
	}
	out.Reset()
	if err := libraryList(ctx, client, &out); err != nil || !strings.Contains(out.String(), "1  Cinema (mixed): 2 films and series;") ||
		!strings.Contains(out.String(), "   folder 1  "+moved+"  scanned ") {
		t.Fatalf("the list after the folder's move: %q %v", out.String(), err)
	}
	if err := libraryMoveRoot(ctx, client, 9, moved, &out); err == nil || !strings.Contains(err.Error(), "no folder 9") {
		t.Fatalf("an unknown folder: %v", err)
	}
	if err := libraryMoveRoot(ctx, client, 1, filepath.Join(moved, "absent"), &out); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Fatalf("a path that is no folder: %v", err)
	}
	if err := libraryRemove(ctx, client, 1, false, nil, &out, io.Discard); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("without a terminal or --yes: %v", err)
	}
	if err := libraryRemove(ctx, client, 9, true, nil, &out, io.Discard); err == nil || !strings.Contains(err.Error(), "no library 9") {
		t.Fatalf("an unknown library: %v", err)
	}
	out.Reset()
	if err := libraryRemove(ctx, client, 1, true, nil, &out, io.Discard); err != nil || out.String() != "Removed library 1, Cinema.\n" {
		t.Fatalf("remove: %q %v", out.String(), err)
	}
	out.Reset()
	if err := libraryList(ctx, client, &out); err != nil || !strings.HasPrefix(out.String(), "There is no library yet.") {
		t.Fatalf("an empty list: %q %v", out.String(), err)
	}
}

// TestANewFileIsPlayableSoon is stage 2's sixth exit criterion in the
// test's own sandbox: a file written into a library is playable through
// the API within 15 seconds, without a scan being asked for
// (docs/01-roadmap.md, section 4).
func TestANewFileIsPlayableSoon(t *testing.T) {
	tm.Tools(t)
	srv := startServer(t)
	ctx := context.Background()
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "films")
	first := filepath.Join(root, "Invented Film (2001)", "Invented Film (2001).mkv")
	os.MkdirAll(filepath.Dir(first), 0o755)
	tm.Make(t, first, tm.Join(tm.Video("1"), tm.Tone("440", "1"), []string{"-c:v", "libx264", "-c:a", "aac"})...)
	tm.Settle(t, root)
	if err := userAdd(ctx, client, "ada", "correct horse", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := libraryAdd(ctx, client, "Films", "movies", "", []string{root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	srv.waitFor(t, `msg="probing done" probed=1 unreadable=0`)

	// Sign in as a client does.
	base := "http://" + srv.addr + "/api/v1"
	body := `{"name":"ada","password":"correct horse","device":{"id":"test"}}`
	resp, err := http.Post(base+"/auth/login", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var login struct{ Token string }
	json.NewDecoder(resp.Body).Decode(&login)
	resp.Body.Close()
	get := func(path string, out any) {
		req, _ := http.NewRequest("GET", base+path, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		json.NewDecoder(resp.Body).Decode(out)
	}

	// A new film is written into the library as a copy is: a file whose
	// time is now.
	made := filepath.Join(t.TempDir(), "made.mkv")
	tm.Make(t, made, tm.Join(tm.Video("1"), tm.Tone("440", "1"), []string{"-c:v", "libx264", "-c:a", "aac"})...)
	b, _ := os.ReadFile(made)
	start := time.Now()
	dir := filepath.Join(root, "Paper Comets (2019)")
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "Paper Comets (2019).mkv"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	for time.Since(start) < 20*time.Second {
		var page struct {
			Items []struct {
				ID    int64
				Title string
			}
		}
		get("/items?library=1", &page)
		for _, it := range page.Items {
			if it.Title != "Paper Comets" {
				continue
			}
			var d struct{ Files []struct{ ID int64 } }
			get("/items/"+strconv.FormatInt(it.ID, 10), &d)
			if len(d.Files) == 1 {
				// Playable is a first piece of the file that comes: the
				// detail lists the file, and its bytes are read.
				req, _ := http.NewRequest("GET", base+"/files/"+strconv.FormatInt(d.Files[0].ID, 10)+"/raw", nil)
				req.Header.Set("Authorization", "Bearer "+login.Token)
				req.Header.Set("Range", "bytes=0-1023")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				piece, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusPartialContent || len(piece) != 1024 {
					t.Fatalf("the first kilobyte of the file: %d, %d bytes", resp.StatusCode, len(piece))
				}
				took := time.Since(start)
				t.Logf("playable after %v", took.Round(10*time.Millisecond))
				if took > 15*time.Second {
					t.Fatalf("playable after %v, more than 15 seconds", took)
				}
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("not playable after 20 seconds:\n%s", srv.logs.String())
}

func TestImportJellyfin(t *testing.T) {
	srv := startServer(t)
	ctx := context.Background()
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	pollEvery = 10 * time.Millisecond
	if err := userAdd(ctx, client, "ada", "correct horse", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "films")
	film := filepath.Join(root, "Low Water (2001)", "Low Water (2001).mkv")
	os.MkdirAll(filepath.Dir(film), 0o755)
	os.WriteFile(film, []byte("not a video"), 0o644)
	tm.Settle(t, root)
	if err := libraryAdd(ctx, client, "Films", "movies", "", []string{root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	srv.waitFor(t, `msg="items built" library=1 ms=\d+ added=1`)

	jf := &standin.Server{Key: "0123456789abcdef0123456789abcdef", Version: "12.4.0",
		Users: []standin.User{{ID: "4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c", Name: "Ada"}},
		Items: []standin.Item{{ID: "a1", Type: "Movie", Path: "/films/Low Water (2001)/Low Water (2001).mkv",
			UserData:    map[string]standin.UserData{"4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c": {Played: true, PlayCount: 1, LastPlayedDate: "2026-10-01T20:00:00Z", IsFavorite: true}},
			DateCreated: "2020-03-01T00:00:00.0000000Z"},
			{ID: "a2", Type: "Movie", Path: "/films/Gone (2000)/Gone (2000).mkv"}},
		People: map[string]int{"4a3c19a6d4ce4e1f9f1c2d3e4f5a6b7c": 2}}
	url := jf.Start(t).URL

	var out bytes.Buffer
	if err := jellyfinUsers(ctx, client, url, jf.Key, &out); err != nil || out.String() != "Jellyfin 12.4.0 has 1 users:\n  Ada\n" {
		t.Fatalf("users: %q %v", out.String(), err)
	}
	body := map[string]any{"url": url, "api_key": jf.Key, "users": map[string]string{"ada": "ada"},
		"paths": []map[string]string{{"from": "/films", "to": root}}, "dry_run": true}
	out.Reset()
	if err := importJellyfin(ctx, client, body, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"A dry run against Jellyfin 12.4.0: nothing was written.", "Films and episodes: 1 joined, 1 not (50.0% joined).",
		"The day added for 1 films, episodes and home videos.\n", "Favourites put on My list for ada: 1.\n",
		"Favourites left out, which are no films, series or home videos: 2.\n",
		"Play states for ada: 1.", "Not joined (1):\n  movie\t/films/Gone (2000)/Gone (2000).mkv\tno file at that path here\n"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the dry run's report lacks %q:\n%s", want, out.String())
		}
	}
	body["dry_run"] = false
	out.Reset()
	if err := importJellyfin(ctx, client, body, &out); err != nil || !strings.HasPrefix(out.String(), "Imported from Jellyfin 12.4.0.\n") ||
		!strings.Contains(out.String(), "Play states for ada: 1.") {
		t.Fatalf("the import: %q %v", out.String(), err)
	}
	// A count that Jellyfin fails to give is said to be unknown.
	jf.FailCounts = 500
	out.Reset()
	if err := importJellyfin(ctx, client, body, &out); err != nil || !strings.Contains(out.String(), "home videos: unknown, since Jellyfin could not count them.\n") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	body["api_key"] = "wrong-key"
	var e *apiError
	// The report says done only once another import is taken, so none of
	// these is refused because one runs.
	err = importJellyfin(ctx, client, body, &out)
	if !errors.As(err, &e) || e.Code != "bad_key" {
		t.Fatalf("a wrong key: %v", err)
	}
	srv.waitFor(t, `msg="Jellyfin import done" dry_run=false joined=1 not_joined=1`)
}

// TestAStartEndsAnImportLeftInTheQueue: a task that an older server left,
// with Jellyfin's key in it, is gone once this one has started, and the
// import is reported as failed.
func TestAStartEndsAnImportLeftInTheQueue(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	ctx := context.Background()
	data := filepath.Join(t.TempDir(), "data")
	srv := startServerIn(t, data)
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, filepath.Join(data, "runnel.db"))
	if err != nil {
		t.Fatal(err)
	}
	err = d.AddTask(ctx, "import", "jellyfin", 0, `{"url":"http://192.0.2.7:8096","api_key":"`+key+`","users":null,"paths":null,"dry_run":false}`, 1)
	d.Close()
	if err != nil {
		t.Fatal(err)
	}

	srv = startServerIn(t, data)
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	var rep importReport
	if err := client.do(ctx, "GET", "/admin/import/jellyfin", nil, &rep); err != nil || rep.State != "failed" || rep.Error == nil {
		t.Fatalf("%+v %v", rep, err)
	}
	if err := srv.stop(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(data, "runnel.db"))
	if err != nil || bytes.Contains(b, []byte(key)) || strings.Contains(srv.logs.String(), key) {
		t.Fatalf("the key is still in the database or the log: %v", err)
	}
}

// Every command the program runs is in the list of commands it prints,
// and in the usage of its own, where it has one.
func TestTheUsageNamesEachLibraryCommand(t *testing.T) {
	for _, sub := range []string{"add", "list", "change", "move-root", "remove"} {
		if !strings.Contains(usage, "  library "+sub) {
			t.Errorf("the list of commands has no `library %s`", sub)
		}
		if !strings.Contains(libraryUsage, "runnel library "+sub) {
			t.Errorf("the usage of library has no `%s`", sub)
		}
	}
}

// TestAStalledDownloadDoesNotHoldTheShutdown reads the status line of a
// film's /raw and then no more, as a player that has stopped reading does,
// and stops the server: it is down within its 5 seconds, which is what
// docs/02-architecture.md, section 5, says of a stalled client.
func TestAStalledDownloadDoesNotHoldTheShutdown(t *testing.T) {
	tm.Tools(t)
	srv := startServer(t)
	ctx := context.Background()
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "films")
	film := filepath.Join(root, "Invented Film (2001)", "Invented Film (2001).mkv")
	os.MkdirAll(filepath.Dir(film), 0o755)
	// A file far larger than what the sockets between the two hold, so that
	// the server is still writing when the client stops reading.
	tm.Make(t, film, "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=12", "-c:v", "mjpeg", "-q:v", "1")
	if st, err := os.Stat(film); err != nil || st.Size() < 24<<20 {
		t.Fatalf("the film is too small to fill the sockets: %v", err)
	}
	tm.Settle(t, root)
	if err := userAdd(ctx, client, "ada", "correct horse", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := libraryAdd(ctx, client, "Films", "movies", "", []string{root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	srv.waitFor(t, `msg="probing done" probed=1 unreadable=0`)

	base := "http://" + srv.addr + "/api/v1"
	resp, err := http.Post(base+"/auth/login", "application/json",
		strings.NewReader(`{"name":"ada","password":"correct horse","device":{"id":"test"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var login struct{ Token string }
	json.NewDecoder(resp.Body).Decode(&login)
	resp.Body.Close()
	get := func(path string, out any) {
		req, _ := http.NewRequest("GET", base+path, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		json.NewDecoder(resp.Body).Decode(out)
	}
	var page struct{ Items []struct{ ID int64 } }
	get("/items?library=1", &page)
	var d struct{ Files []struct{ ID int64 } }
	get("/items/"+strconv.FormatInt(page.Items[0].ID, 10), &d)
	if len(d.Files) != 1 {
		t.Fatalf("%d files", len(d.Files))
	}

	conn, err := net.Dial("tcp", srv.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /api/v1/files/%d/raw HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n\r\n", d.Files[0].ID, srv.addr, login.Token)
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "HTTP/1.1 200") {
		t.Fatalf("the status line of /raw: %q %v", line, err)
	}
	// The client stops reading with the film not yet sent.
	time.Sleep(500 * time.Millisecond)
	start := time.Now()
	if err := srv.stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	t.Logf("stopped in %v with a stalled download", time.Since(start).Round(10*time.Millisecond))
}
