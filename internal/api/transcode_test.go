// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/play"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
	"github.com/gureetk/runnel/internal/tasks"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

func (f *fakeEncoders) Hardware() play.Hardware { return play.Hardware{Device: f.device} }

var softwareH264 = play.Result{CheckedAt: time.UnixMilli(1795000001000), Rows: []play.Row{
	{V: "hevc", Depth: 10, How: "hardware", Encoder: "hevc_vaapi", Error: "no render device at /dev/dri/renderD128"},
	{V: "hevc", Depth: 8, How: "hardware", Encoder: "hevc_vaapi", Error: "no render device at /dev/dri/renderD128"},
	{V: "h264", Depth: 8, How: "hardware", Encoder: "h264_vaapi", Error: "no render device at /dev/dri/renderD128"},
	{V: "h264", Depth: 8, How: "software", Encoder: "libx264", Works: true},
}}

// longFilm is the path of the transcode fixture's minute-long film.
const longFilm = "Long Water (2020)/Long Water (2020).mkv"

// newTranscodes is the browse fixture with a film of a minute, with two
// audio tracks, and a transcoder on this ffmpeg that encodes H.264 in
// software, as this machine's check found.
func newTranscodes(t *testing.T, slots int) (*browse, *play.Transcoder) {
	t.Helper()
	b := newBrowse(t)
	ffmpeg, ffprobe := tm.Tools(t)
	if !tm.HasEncoder(t, "libx264") {
		t.Skip("this ffmpeg has no libx264")
	}
	p := filepath.Join(b.films, longFilm)
	os.MkdirAll(filepath.Dir(p), 0o755)
	tm.Make(t, p, tm.Join([]string{"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=60"},
		tm.Tone("440", "60"), tm.Tone("660", "60"),
		[]string{"-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-preset", "ultrafast", "-g", "50", "-c:a", "aac"})...)
	tm.Settle(t, b.films)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := scan.New(b.db, logger)
	q := tasks.New(b.db, tasks.NewGate(), logger)
	q.Register(scan.NewProbes(b.db, probe.New(ffprobe, 2), logger).Kind())
	s.Built = func(ctx context.Context, id int64, scope db.Scope) error {
		_, err := library.BuildIn(ctx, b.db, id, scope, 1)
		return err
	}
	lib, _ := b.db.Library(ctx, 1)
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	if err := q.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	f := &fakeEncoders{res: softwareH264}
	b.encoders = f
	tr := play.NewTranscoder(play.TranscoderConfig{FFmpeg: ffmpeg, Slots: slots, Log: logger}, f)
	t.Cleanup(tr.Close)
	b.transcodes = tr
	return b, tr
}

// ffmpegsOf counts the processes whose command line holds path.
func ffmpegsOf(path string) int {
	n := 0
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		b, err := os.ReadFile("/proc/" + d.Name() + "/cmdline")
		if err == nil && bytes.Contains(b, []byte(path)) && bytes.Contains(b, []byte("pipe:1")) {
			n++
		}
	}
	return n
}

func TestTranscodeParameters(t *testing.T) {
	b, _ := newTranscodes(t, 1)
	long := b.fileOf(t, "Long Water")
	short := b.fileOf(t, "Paper Comets")
	var e apiError
	for _, c := range []struct {
		file   int64
		query  string
		status int
		code   string
	}{
		{long.ID, "", 400, "bad_request"},
		{long.ID, "v=av1", 400, "bad_request"},
		{long.ID, "v=h264&depth=12", 400, "bad_request"},
		{long.ID, "v=h264&max_h=0", 400, "bad_request"},
		{long.ID, "v=h264&max_h=tall", 400, "bad_request"},
		{long.ID, "v=h264&start_ms=-1", 400, "bad_request"},
		{long.ID, "v=h264&seek=nearest", 400, "bad_request"},
		{long.ID, "v=h264&audio=0", 400, "bad_request"}, // the video stream
		{long.ID, "v=h264&audio=7", 400, "bad_request"},
		{long.ID, "v=h264&subs=some", 400, "bad_request"},
		{long.ID, "v=h264&fonts=yes", 400, "bad_request"},
		{long.ID, "v=h264&session=" + strings.Repeat("s", 65), 400, "bad_request"},
		{long.ID, "v=hevc", 409, "unsupported"},
		{long.ID, "v=h264&depth=10", 409, "unsupported"},
		{99999, "v=h264", 404, "not_found"},
		{short.ID, "v=h264&audio=2", 400, "bad_request"}, // it has one audio stream
	} {
		e = apiError{}
		rec := b.call(t, "GET", "/api/v1/files/"+idStr(c.file)+"/transcode.mkv?"+c.query, b.token, "", nil, &e)
		if rec.Code != c.status || e.Error.Code != c.code {
			t.Errorf("%s: %d %+v, want %d %s", c.query, rec.Code, e, c.status, c.code)
		}
	}
	// 409 says what the server can encode.
	var u struct {
		Supported struct {
			Video   []string `json:"video"`
			Depth10 []string `json:"depth10"`
		} `json:"supported"`
	}
	b.call(t, "GET", "/api/v1/files/"+idStr(long.ID)+"/transcode.mkv?v=hevc", b.token, "", nil, &u)
	if strings.Join(u.Supported.Video, ",") != "h264" || u.Supported.Depth10 == nil || len(u.Supported.Depth10) != 0 {
		t.Errorf("supported %+v", u.Supported)
	}
	if rec := b.call(t, "GET", "/api/v1/files/1/transcode.mkv", "", "", nil, nil); rec.Code != 401 {
		t.Errorf("without a token: %d", rec.Code)
	}
}

// TestATranscodeStreams over a real connection: Matroska as ffmpeg writes
// it, with its headers, and the start-time log gets the server's side.
func TestATranscodeStreams(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	g := &countGate{}
	b.gate = g
	b.firstByteHold = 200 * time.Millisecond

	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&start_ms=50000&audio=2&session=one&t=" + b.token)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	h := resp.Header
	if resp.StatusCode != 200 || h.Get("Content-Type") != "video/x-matroska" || h.Get("Cache-Control") != "no-store" ||
		h.Get("X-Runnel-Encoder") != "libx264" || h.Get("X-Runnel-Warmed") != "0" || resp.ContentLength != -1 || h.Get("Accept-Ranges") != "" {
		t.Fatalf("%d %v, length %d", resp.StatusCode, h, resp.ContentLength)
	}
	if !bytes.HasPrefix(body, []byte{0x1a, 0x45, 0xdf, 0xa3}) || len(body) < 50<<10 {
		t.Fatalf("%d bytes, % x", len(body), body[:min(8, len(body))])
	}
	// The ten seconds from 50 s, with the one audio track asked for.
	_, ffprobe := tm.Tools(t)
	out := filepath.Join(t.TempDir(), "out.mkv")
	os.WriteFile(out, body, 0o644)
	got, err := probe.New(ffprobe, 1).Probe(context.Background(), out)
	if err != nil || len(got.Streams) != 2 || got.Streams[0].Codec != "h264" || got.Streams[1].Kind != "audio" {
		t.Fatalf("the stream's streams: %+v %v", got.Streams, err)
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	waitUntil(t, "the gate is open", func() bool { return g.held() == 0 })

	// The session's first timed report logs the first byte and the encoder.
	b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": "one", "item_id": b.film(t, "Long Water").ID,
		"file_id": long.ID, "position_ms": 52000, "state": "playing", "mode": "transcode",
		"timings": map[string]any{"pressed_to_loaded_ms": 300, "pressed_to_playing_ms": 450}}, nil)
	var log struct {
		Rows []struct {
			Mode            string  `json:"mode"`
			ServerFirstByte *int64  `json:"server_first_byte_ms"`
			Encoder         *string `json:"encoder"`
			Warmed          bool    `json:"warmed"`
		} `json:"rows"`
	}
	b.call(t, "GET", "/api/v1/admin/playlog", b.adminToken, local, nil, &log)
	if len(log.Rows) != 1 || log.Rows[0].ServerFirstByte == nil || *log.Rows[0].ServerFirstByte < 0 ||
		log.Rows[0].Encoder == nil || *log.Rows[0].Encoder != "libx264" || log.Rows[0].Mode != "transcode" || log.Rows[0].Warmed {
		t.Fatalf("playlog %+v", log.Rows)
	}
}

// TestTranscodeSlotsAndDisconnects: a second transcode while the slot is
// held is 503 busy; ffmpeg is gone within a second of its client going,
// in 20 tries, and the slot comes back.
func TestTranscodeSlotsAndDisconnects(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	path := filepath.Join(b.films, longFilm)
	url := srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.token
	for i := 0; i < 20; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, "GET", url+"&start_ms="+idStr(int64(i)*2000), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(resp.Body, make([]byte, 64<<10)); err != nil || resp.StatusCode != 200 {
			t.Fatalf("try %d: %d %v", i, resp.StatusCode, err)
		}
		if i == 0 {
			var e apiError
			noor := b.signIn(t, "noor", false, "tv")
			rec := b.call(t, "GET", "/api/v1/files/"+idStr(long.ID)+"/transcode.mkv?v=h264", noor, "", nil, &e)
			if rec.Code != 503 || e.Error.Code != "busy" || rec.Header().Get("Retry-After") != "5" {
				t.Fatalf("someone else's transcode: %d %+v %v", rec.Code, e, rec.Header())
			}
		}
		if n := ffmpegsOf(path); n != 1 {
			t.Fatalf("try %d: %d ffmpeg children while streaming", i, n)
		}
		cancel()
		resp.Body.Close()
		gone := time.Now()
		for ffmpegsOf(path) > 0 || tr.Running() > 0 {
			if time.Since(gone) > time.Second {
				t.Fatalf("try %d: ffmpeg still there a second after its client went", i)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// gpuThatFails is a check that found the GPU encoding H.264, on a render
// device that is not one: both hardware rungs fail, and software works.
var gpuThatFails = play.Result{CheckedAt: time.UnixMilli(1795000001000), Rows: []play.Row{
	{V: "hevc", Depth: 10, How: "hardware", Encoder: "hevc_vaapi", Error: "this ffmpeg has no hevc_vaapi"},
	{V: "hevc", Depth: 8, How: "hardware", Encoder: "hevc_vaapi", Error: "this ffmpeg has no hevc_vaapi"},
	{V: "h264", Depth: 8, How: "hardware", Encoder: "h264_vaapi", Works: true},
	{V: "h264", Depth: 8, How: "software", Encoder: "libx264", Works: true},
}}

type trippedBody struct {
	Source struct {
		Codec   string `json:"codec"`
		Profile string `json:"profile"`
		Depth   int    `json:"depth"`
	} `json:"source"`
	V        string `json:"v"`
	Depth    int    `json:"depth"`
	Decode   string `json:"decode"`
	Encoder  string `json:"encoder"`
	FailedAt int64  `json:"failed_at"`
	Until    int64  `json:"until"`
	Error    string `json:"error"`
}

// TestTheLadderForgets: a file that went away since the scan answers 503
// and blames no rung, so a healthy file of the same kind plays. The rungs
// that failed on the way are listed in GET /admin/encoders, until a check
// of the encoders clears them.
func TestTheLadderForgets(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	f := b.encoders.(*fakeEncoders)
	f.res, f.device = gpuThatFails, "/dev/null"
	salt, paper := b.fileOf(t, "The Salt Road"), b.fileOf(t, "Paper Comets")
	if err := os.Remove(filepath.Join(b.films, "The Salt Road (2005)/The Salt Road (2005).mkv")); err != nil {
		t.Fatal(err)
	}
	var e apiError
	if rec := b.call(t, "GET", "/api/v1/files/"+idStr(salt.ID)+"/transcode.mkv?v=h264", b.token, "", nil, &e); rec.Code != 503 ||
		e.Error.Code != "unavailable" || e.Error.Message != "the file cannot be opened" {
		t.Fatalf("a file that is not there: %d %+v", rec.Code, e)
	}
	type encoders struct {
		Tripped []trippedBody `json:"tripped"`
	}
	var got encoders
	b.call(t, "GET", "/api/v1/admin/encoders", b.adminToken, local, nil, &got)
	if got.Tripped == nil || len(got.Tripped) != 0 || tr.Running() != 0 {
		t.Fatalf("after a file that is not there: %+v, running %d", got, tr.Running())
	}

	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(paper.ID) + "/transcode.mkv?v=h264&t=" + b.token)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-Runnel-Encoder") != "libx264" || !bytes.HasPrefix(body, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		t.Fatalf("the healthy file of the same kind: %d %v, %d bytes", resp.StatusCode, resp.Header, len(body))
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })

	got = encoders{}
	b.call(t, "GET", "/api/v1/admin/encoders", b.adminToken, local, nil, &got)
	if len(got.Tripped) != 2 {
		t.Fatalf("tripped %+v", got.Tripped)
	}
	for i, decode := range []string{"hardware", "software"} {
		r := got.Tripped[i]
		if r.Source.Codec != "h264" || r.Source.Profile == "" || r.Source.Depth != 8 || r.V != "h264" || r.Depth != 8 ||
			r.Decode != decode || r.Encoder != "h264_vaapi" || r.FailedAt == 0 || r.Until-r.FailedAt != 600000 || r.Error == "" {
			t.Errorf("tripped[%d] %+v", i, r)
		}
	}
	got = encoders{}
	b.call(t, "POST", "/api/v1/admin/encoders/check", b.adminToken, local, nil, &got)
	if got.Tripped == nil || len(got.Tripped) != 0 || len(tr.Failures()) != 0 || f.checks != 1 {
		t.Errorf("after a check: %+v, %+v", got.Tripped, tr.Failures())
	}
	if !strings.Contains(b.log.String(), `msg="the encoders' check clears the rungs that failed" tripped=2`) {
		t.Errorf("log: %s", b.log)
	}
}

type prepareAnswer struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int    `json:"expires_in"`
	Sidecar   *struct {
		Ready bool `json:"ready"`
	} `json:"sidecar"`
}

// TestTranscodeWarmUps: a prepare starts ffmpeg and holds its output for
// the request that brings its ticket; one held at a time, replaced by a
// newer prepare, put aside by a playback that needs its slot, and gone
// after its 30 seconds (docs/04-api.md, section 7.5).
func TestTranscodeWarmUps(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	g := &countGate{}
	b.gate = g
	b.firstByteHold = 100 * time.Millisecond
	long := b.fileOf(t, "Long Water")
	noor := b.signIn(t, "noor", false, "tv")
	body := map[string]any{"mode": "transcode", "v": "h264", "start_ms": 10000, "audio": "all", "subs": "all", "fonts": 1}
	prepare := func(token string, body map[string]any) prepareAnswer {
		t.Helper()
		var a prepareAnswer
		if rec := b.call(t, "POST", "/api/v1/files/"+idStr(long.ID)+"/prepare", token, "", body, &a); rec.Code != 200 {
			t.Fatalf("prepare: %d %s", rec.Code, rec.Body.String())
		}
		return a
	}
	// play reads a transcode to its end, or the first 64 KiB with short,
	// and returns its X-Runnel-Warmed.
	play := func(token, query string, short bool) string {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?" + query + "&t=" + token)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if short {
			_, err = io.ReadFull(resp.Body, make([]byte, 64<<10))
		} else {
			_, err = io.Copy(io.Discard, resp.Body)
		}
		if resp.StatusCode != 200 || err != nil {
			t.Fatalf("transcode %s: %d %v", query, resp.StatusCode, err)
		}
		return resp.Header.Get("X-Runnel-Warmed")
	}
	held := func() int { return tr.Running() }

	a := prepare(b.token, body)
	if len(a.Ticket) != 14 || !strings.HasPrefix(a.Ticket, "p_") || a.ExpiresIn != 30 || a.Sidecar == nil || a.Sidecar.Ready {
		t.Fatalf("prepare's answer %+v", a)
	}
	if held() != 1 || g.held() != 1 {
		t.Fatalf("a warm-up: %d slots, gate held %d times", held(), g.held())
	}
	// Claimed by the request with its ticket and the same parameters.
	if warmed := play(b.token, "v=h264&start_ms=10000&session=w1&ticket="+a.Ticket, false); warmed != "1" {
		t.Fatalf("with the ticket: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })
	waitUntil(t, "the gate is open", func() bool { return g.held() == 0 })
	b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": "w1", "item_id": b.film(t, "Long Water").ID,
		"file_id": long.ID, "position_ms": 11000, "state": "playing", "mode": "transcode",
		"timings": map[string]any{"pressed_to_loaded_ms": 120, "pressed_to_playing_ms": 200}}, nil)
	var log struct {
		Rows []struct {
			Warmed bool `json:"warmed"`
		} `json:"rows"`
	}
	b.call(t, "GET", "/api/v1/admin/playlog", b.adminToken, local, nil, &log)
	if len(log.Rows) != 1 || !log.Rows[0].Warmed {
		t.Fatalf("playlog %+v", log.Rows)
	}

	// The ticket is good once.
	if warmed := play(b.token, "v=h264&start_ms=10000&ticket="+a.Ticket, true); warmed != "0" {
		t.Errorf("the ticket again: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// Other parameters start fresh, and the warm-up goes.
	a = prepare(b.token, body)
	if warmed := play(b.token, "v=h264&start_ms=20000&ticket="+a.Ticket, true); warmed != "0" {
		t.Errorf("other parameters: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// Someone else's playback needs the one slot: the warm-up goes, and
	// the playback is not refused.
	a = prepare(b.token, body)
	if warmed := play(noor, "v=h264", true); warmed != "0" {
		t.Errorf("another's playback: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })
	if warmed := play(b.token, "v=h264&start_ms=10000&ticket="+a.Ticket, true); warmed != "0" {
		t.Errorf("a ticket whose warm-up was put aside: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// One warm-up is held at a time: a newer prepare, of anyone, replaces it.
	first := prepare(b.token, body)
	second := prepare(noor, body)
	if held() != 1 {
		t.Fatalf("two prepares hold %d slots", held())
	}
	if warmed := play(b.token, "v=h264&start_ms=10000&ticket="+first.Ticket, true); warmed != "0" {
		t.Errorf("a replaced warm-up: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })
	_ = second

	// Unclaimed, a warm-up goes after its time.
	b.prepareHold = 300 * time.Millisecond
	a = prepare(b.token, body)
	waitUntil(t, "the warm-up ends", func() bool { return held() == 0 && g.held() == 0 })
	if warmed := play(b.token, "v=h264&start_ms=10000&ticket="+a.Ticket, true); warmed != "0" {
		t.Errorf("an expired ticket: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free and the gate open", func() bool { return held() == 0 && g.held() == 0 })

	var e apiError
	for _, c := range []struct {
		body   map[string]any
		status int
		code   string
	}{
		{map[string]any{"mode": "transcode", "v": "hevc"}, 409, "unsupported"},
		{map[string]any{"mode": "transcode", "v": "h264", "audio": true}, 400, "bad_request"},
		{map[string]any{"mode": "transcode", "v": "h264", "audio": 9}, 400, "bad_request"},
		{map[string]any{"mode": "transcode"}, 400, "bad_request"},
	} {
		e = apiError{}
		if rec := b.call(t, "POST", "/api/v1/files/"+idStr(long.ID)+"/prepare", b.token, "", c.body, &e); rec.Code != c.status || e.Error.Code != c.code {
			t.Errorf("prepare %v: %d %+v", c.body, rec.Code, e)
		}
	}
	if held() != 0 || g.held() != 0 {
		t.Errorf("refused prepares hold %d slots, the gate %d times", held(), g.held())
	}
}

// TestADeviceTakesOverItsOwnStream: a device's new transcode, such as a
// seek, while its old stream still holds the one slot, ends the old one
// and starts, rather than waiting for the old one to notice its client
// went.
func TestADeviceTakesOverItsOwnStream(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	get := func(start string) *http.Response {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&start_ms=" + start + "&t=" + b.token)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	old := get("0")
	defer old.Body.Close()
	if _, err := io.ReadFull(old.Body, make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	seek := get("30000")
	defer seek.Body.Close()
	if seek.StatusCode != 200 {
		t.Fatalf("the seek: %d", seek.StatusCode)
	}
	if _, err := io.ReadFull(seek.Body, make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	// The old stream ended: what is left of it is read to its end.
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, old.Body); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the old stream still runs")
	}
	if tr.Running() != 1 {
		t.Errorf("running %d", tr.Running())
	}
}
