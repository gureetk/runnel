// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/play"
)

// syncBuffer is a log destination that tests can read while the server
// writes to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

type testServer struct {
	*Server
	db     *db.DB
	path   string // the database's file
	log    *syncBuffer
	logger *slog.Logger

	clockMu        sync.Mutex
	clock          time.Time
	adminToken     string
	adminTokenHash []byte
}

// now is the test server's clock, which tests move with advance.
func (ts *testServer) now() time.Time {
	ts.clockMu.Lock()
	defer ts.clockMu.Unlock()
	return ts.clock
}

func (ts *testServer) advance(d time.Duration) {
	ts.clockMu.Lock()
	ts.clock = ts.clock.Add(d)
	ts.clockMu.Unlock()
}

// testEpoch is the change feed's epoch of a test server. The server's
// start-up check, which makes a real one, is tested where it is
// (internal/db, cmd/runnel).
const testEpoch = "5eed5eed5eed5eed"

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runnel.db")
	d, err := db.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	id, err := d.InstanceID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ts := &testServer{db: d, path: path, log: logs, logger: logger, clock: time.Unix(1_800_000_000, 0)}
	ts.adminToken, ts.adminTokenHash = auth.NewToken()
	ts.Server = New(d, logger, Config{
		Info:           Info{Name: "Test", Version: "0.0.0-test", InstanceID: id, Epoch: testEpoch},
		AdminTokenHash: ts.adminTokenHash,
		Now:            ts.now,
	})
	return ts
}

// startAgain replaces the server with one started on the same database in
// another epoch, one that carries on from none, as a start that cannot
// vouch for the sequence makes it (D60). The instance id, the people and
// their tokens are the database's, and stay.
func (ts *testServer) startAgain(epoch string) { ts.startFrom(epoch, nil) }

// startFrom replaces the server with one started on the same database in
// another epoch, which carries on from the epochs given, each up to the
// sequence value its clean stop left (D73).
func (ts *testServer) startFrom(epoch string, carriesOn map[string]int64) {
	info := ts.info
	info.Epoch, info.CarriesOn = epoch, carriesOn
	ts.Server = New(ts.db, ts.logger, Config{Info: info, AdminTokenHash: ts.adminTokenHash, Now: ts.now})
}

// start runs the start-up check of the change feed's epoch on the test
// server's database, as runnel serve does after it opens it, and replaces
// the server with one of the epoch the check made, of the epochs that one
// carries on from, and of the instance id the database holds.
func (ts *testServer) start(t *testing.T) db.Epoch {
	t.Helper()
	ctx := context.Background()
	e, err := ts.db.StartEpoch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := ts.db.InstanceID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	info := ts.info
	info.InstanceID, info.Epoch, info.CarriesOn = id, e.ID, e.CarriesOn()
	ts.Server = New(ts.db, ts.logger, Config{Info: info, AdminTokenHash: ts.adminTokenHash, Now: ts.now})
	return e
}

// restart stops the server cleanly, as far as its database goes: the
// database is closed. Then stopped, if not nil, does what an admin does
// with the server stopped, and the server starts again on what is there.
func (ts *testServer) restart(t *testing.T, stopped func()) db.Epoch {
	t.Helper()
	if err := ts.db.Close(); err != nil {
		t.Fatal(err)
	}
	if stopped != nil {
		stopped()
	}
	d, err := db.Open(context.Background(), ts.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ts.db = d
	return ts.start(t)
}

// do sends one request to the handler and decodes a JSON answer into out,
// when out is not nil.
func (ts *testServer) do(t *testing.T, method, target string, body io.Reader, out any) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, body)
	rec := httptest.NewRecorder()
	ts.Handler().ServeHTTP(rec, req)
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %d %q: %v", method, target, rec.Code, rec.Body.String(), err)
		}
	}
	return rec
}

type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func TestServerInfo(t *testing.T) {
	ts := newTestServer(t)
	var got map[string]any
	rec := ts.do(t, "GET", "/api/v1/server", nil, &got)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
	// The names are held to the document by TestFeatureNames.
	names := []any{}
	for _, f := range features {
		names = append(names, f)
	}
	want := map[string]any{
		"product":     "runnel",
		"name":        "Test",
		"version":     "0.0.0-test",
		"instance_id": ts.info.InstanceID,
		"epoch":       testEpoch,
		"setup_done":  false,
		"api": map[string]any{"version": 1.0, "revision": float64(len(features)), "features": names, "min_client": map[string]any{
			"runnel-web": "0.0.0", "runnel-androidtv": "0.0.0", "runnel-android": "0.0.0", "runnel-ios": "0.0.0", "runnel-desktop": "0.0.0"}},
		"transcode": map[string]any{"hw": "none", "video": []any{}, "depth10": []any{}, "slots": 0.0, "slots_auto": false},
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("GET /server\n got %s\nwant %s", gotJSON, wantJSON)
	}

	// What the last check found, with the slots.
	row := func(v string, depth int, how string, works bool) play.Row {
		return play.Row{V: v, Depth: depth, How: how, Works: works}
	}
	// A number set is what it says; auto is the most the machine is let
	// run, 16, with slots_auto (D76).
	for _, c := range []struct {
		rows []play.Row
		auto bool
		want string
	}{
		{[]play.Row{row("hevc", 10, "hardware", true), row("hevc", 8, "hardware", true), row("h264", 8, "hardware", true), row("h264", 8, "software", true)},
			false, `{"hw":"vaapi","video":["hevc","h264"],"depth10":["hevc"],"slots":2,"slots_auto":false}`},
		{[]play.Row{row("hevc", 10, "hardware", false), row("hevc", 8, "hardware", false), row("h264", 8, "hardware", false), row("h264", 8, "software", true)},
			false, `{"hw":"none","video":["h264"],"depth10":[],"slots":2,"slots_auto":false}`},
		// VP9 and AV1 follow, each listed once, and at 10 bits where a row
		// of 10 bits works, in the order of play.Codecs.
		{[]play.Row{row("h264", 8, "software", true), row("vp9", 10, "software", true), row("vp9", 8, "software", true),
			row("av1", 10, "software", false), row("av1", 8, "software", true)},
			false, `{"hw":"none","video":["h264","vp9","av1"],"depth10":["vp9"],"slots":2,"slots_auto":false}`},
		{[]play.Row{row("hevc", 8, "hardware", true), row("h264", 8, "software", true), row("vp9", 8, "hardware", false), row("vp9", 8, "software", true),
			row("av1", 10, "hardware", true), row("av1", 8, "hardware", true)},
			false, `{"hw":"vaapi","video":["hevc","h264","vp9","av1"],"depth10":["av1"],"slots":2,"slots_auto":false}`},
		{[]play.Row{row("hevc", 10, "hardware", false), row("h264", 8, "software", false)},
			false, `{"hw":"none","video":[],"depth10":[],"slots":0,"slots_auto":false}`},
		{[]play.Row{row("hevc", 10, "hardware", true), row("hevc", 8, "hardware", true), row("h264", 8, "hardware", true), row("h264", 8, "software", true)},
			true, `{"hw":"vaapi","video":["hevc","h264"],"depth10":["hevc"],"slots":16,"slots_auto":true}`},
		{[]play.Row{row("hevc", 10, "hardware", false), row("h264", 8, "software", false)},
			true, `{"hw":"none","video":[],"depth10":[],"slots":0,"slots_auto":false}`},
	} {
		ts.encoders, ts.slots, ts.autoSlots = &fakeEncoders{res: play.Result{CheckedAt: time.Now(), Rows: c.rows}}, 2, c.auto
		var got struct {
			Transcode json.RawMessage `json:"transcode"`
		}
		ts.do(t, "GET", "/api/v1/server", nil, &got)
		if string(got.Transcode) != c.want {
			t.Errorf("transcode %s, want %s", got.Transcode, c.want)
		}
	}
}

func TestUnknownEndpoint(t *testing.T) {
	ts := newTestServer(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/nothing"},
		{"POST", "/api/v1/server"},
	} {
		var e apiError
		rec := ts.do(t, c.method, c.path, nil, &e)
		if rec.Code != 404 || e.Error.Code != "not_found" {
			t.Errorf("%s %s: %d %+v", c.method, c.path, rec.Code, e)
		}
	}
}

func TestPanicIsRecoveredAndLogged(t *testing.T) {
	ts := newTestServer(t)
	ts.mux.Handle("GET /api/v1/boom", ts.json(func(w http.ResponseWriter, r *http.Request) {
		panic("deliberate")
	}))
	var e apiError
	rec := ts.do(t, "GET", "/api/v1/boom", nil, &e)
	if rec.Code != 500 || e.Error.Code != "internal" {
		t.Fatalf("%d %+v", rec.Code, e)
	}
	id := strings.TrimPrefix(e.Error.Message, "internal error, logged as ")
	if len(id) != 12 {
		t.Fatalf("message %q carries no request id", e.Error.Message)
	}
	logs := ts.log.String()
	if !strings.Contains(logs, "msg=panic id="+id) || !strings.Contains(logs, "deliberate") {
		t.Fatalf("the panic is not in the log under id %s:\n%s", id, logs)
	}
	if !strings.Contains(logs, "msg=request id="+id) || !strings.Contains(logs, "status=500") {
		t.Fatalf("no request line with status 500:\n%s", logs)
	}
}

// TestAnAnswerThatCannotBeWritten: an answer that JSON cannot write, as a
// number that is not one, is a bug: the request is answered 500 internal
// with the id of its log line, and not its own status with an empty body.
func TestAnAnswerThatCannotBeWritten(t *testing.T) {
	ts := newTestServer(t)
	ts.mux.Handle("GET /api/v1/nan", ts.json(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]float64{"speed": math.NaN()})
	}))
	var e apiError
	rec := ts.do(t, "GET", "/api/v1/nan", nil, &e)
	if rec.Code != 500 || e.Error.Code != "internal" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	id := strings.TrimPrefix(e.Error.Message, "internal error, logged as ")
	if logs := ts.log.String(); !strings.Contains(logs, "msg=panic id="+id) || !strings.Contains(logs, "NaN") {
		t.Fatalf("not in the log under id %s:\n%s", id, logs)
	}
}

func TestLogLeavesOutTheQuery(t *testing.T) {
	ts := newTestServer(t)
	ts.do(t, "GET", "/api/v1/server?t=rn_secretvalue", nil, nil)
	logs := ts.log.String()
	if strings.Contains(logs, "secretvalue") {
		t.Fatalf("the query string was logged:\n%s", logs)
	}
	if !strings.Contains(logs, "path=/api/v1/server") || !strings.Contains(logs, "status=200") {
		t.Fatalf("no request line:\n%s", logs)
	}
}

func TestJSONRoutesReachTheConnection(t *testing.T) {
	ts := newTestServer(t)
	var deadlineErr error
	ts.mux.Handle("GET /api/v1/deadline", ts.json(func(w http.ResponseWriter, r *http.Request) {
		// The json wrapper has already set a deadline. Setting one again
		// shows whether the statusWriter lets ResponseController reach
		// the connection.
		deadlineErr = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(jsonDeadline))
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("the request context has no deadline")
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	srv := httptest.NewServer(ts.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/deadline")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || deadlineErr != nil {
		t.Fatalf("status %d, SetWriteDeadline: %v", resp.StatusCode, deadlineErr)
	}
}

// readFromCounter is a ResponseWriter that counts ReadFrom calls.
type readFromCounter struct {
	*httptest.ResponseRecorder
	calls int
}

func (w *readFromCounter) ReadFrom(r io.Reader) (int64, error) {
	w.calls++
	return io.Copy(w.ResponseRecorder, r)
}

func TestStatusWriterPassesReadFrom(t *testing.T) {
	under := &readFromCounter{ResponseRecorder: httptest.NewRecorder()}
	sw := &statusWriter{ResponseWriter: under}
	// http.ServeContent copies through an io.LimitedReader, which has no
	// WriteTo, so io.Copy takes the writer's ReadFrom.
	n, err := io.Copy(sw, io.LimitReader(strings.NewReader("twelve bytes"), 12))
	if err != nil || n != 12 || under.calls != 1 || sw.status != 200 {
		t.Fatalf("copied %d (%v), ReadFrom calls %d, status %d", n, err, under.calls, sw.status)
	}
}

// TestHealth: GET /healthz answers without a token, outside the API, and a
// check that passes is logged at debug level only.
func TestHealth(t *testing.T) {
	ts := newTestServer(t)
	logs := &syncBuffer{}
	ts.log = logs
	ts.Server.log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	for _, method := range []string{"GET", "HEAD"} {
		rec := ts.do(t, method, "/healthz", nil, nil)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" ||
			rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s /healthz: %d %v", method, rec.Code, rec.Header())
		}
		// A recorder keeps a HEAD's body, which net/http drops.
		if method == "GET" && rec.Body.String() != "ok\n" {
			t.Errorf("GET /healthz: body %q", rec.Body.String())
		}
	}
	if strings.Contains(logs.String(), "/healthz") {
		t.Fatalf("a passing health check was logged at info level:\n%s", logs)
	}
	if rec := ts.do(t, "POST", "/healthz", nil, nil); rec.Code != 405 {
		t.Errorf("POST /healthz: %d", rec.Code)
	}
	if !strings.Contains(logs.String(), "path=/healthz status=405") {
		t.Errorf("a health check that did not pass was not logged:\n%s", logs)
	}
	if rec := ts.do(t, "GET", "/api/v1/healthz", nil, nil); rec.Code != 404 {
		t.Errorf("GET /api/v1/healthz: %d", rec.Code)
	}
}

// TestWebInterfaceAddresses: with the web interface, every address outside
// /api/, /img/ and /healthz gets it, and those three never do
// (docs/02-architecture.md, section 9).
func TestWebInterfaceAddresses(t *testing.T) {
	ts := newTestServer(t)
	ts.web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<html>page</html>")
	})
	for _, p := range []string{"/", "/library/2", "/server/review", "/pair?code=K7Q2M9", "/apix", "/images/a"} {
		if rec := ts.do(t, "GET", p, nil, nil); rec.Code != 200 || rec.Body.String() != "<html>page</html>" {
			t.Errorf("GET %s: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	for _, p := range []string{"/api", "/api/", "/api/v2/server", "/api/v1/nothing"} {
		var e apiError
		if rec := ts.do(t, "GET", p, nil, &e); rec.Code != 404 || e.Error.Code != "not_found" {
			t.Errorf("GET %s: %d %+v", p, rec.Code, e)
		}
	}
	for _, p := range []string{"/img", "/img/abc/300", "/healthz/x"} {
		if rec := ts.do(t, "GET", p, nil, nil); rec.Code != 404 || strings.Contains(rec.Body.String(), "<html>") {
			t.Errorf("GET %s: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	if rec := ts.do(t, "GET", "/healthz", nil, nil); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Errorf("GET /healthz: %d %q", rec.Code, rec.Body.String())
	}
	var info struct{ Product string }
	if rec := ts.do(t, "GET", "/api/v1/server", nil, &info); rec.Code != 200 || info.Product != "runnel" {
		t.Errorf("GET /api/v1/server: %d %+v", rec.Code, info)
	}
	if !strings.Contains(ts.log.String(), "path=/library/2 status=200") {
		t.Error("a page's request was not logged")
	}
}
