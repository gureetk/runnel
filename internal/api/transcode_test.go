// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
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

// longFilm is the path of the transcode fixture's minute-long film, and
// movTextFilm that of its MP4 with mov_text subtitles, which a transcode
// converts.
const (
	longFilm    = "Long Water (2020)/Long Water (2020).mkv"
	movTextFilm = "Quiet Captions (2018)/Quiet Captions (2018).mp4"
)

// newTranscodes is the browse fixture with a film of a minute, with two
// audio tracks, and a transcoder on this ffmpeg that encodes H.264 in
// software, as this machine's check found.
func newTranscodes(t *testing.T, slots int) (*browse, *play.Transcoder) {
	t.Helper()
	return newTranscodesWith(t, play.TranscoderConfig{Slots: slots})
}

// newTranscodesWith is newTranscodes with the transcoder's configuration
// given: its ffmpeg is this one when c names none, and Slots 0 lets the
// machine decide, at the server too (D76).
func newTranscodesWith(t *testing.T, c play.TranscoderConfig) (*browse, *play.Transcoder) {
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
	// An MP4 whose mov_text subtitles Matroska cannot hold.
	captions := filepath.Join(b.films, movTextFilm)
	os.MkdirAll(filepath.Dir(captions), 0o755)
	srt := filepath.Join(t.TempDir(), "lines.srt")
	os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:03,000\nAn invented line\n"), 0o644)
	tm.Make(t, captions, tm.Join([]string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=10"}, tm.Tone("440", "10"),
		[]string{"-i", srt, "-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25",
			"-c:a", "aac", "-c:s", "mov_text"})...)
	tm.Settle(t, b.films)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := scan.New(b.db, logger)
	q := tasks.New(b.db, tasks.NewGate(), logger)
	q.Register(scan.NewProbes(b.db, probe.New(ffprobe, 2), logger).Kind())
	s.Built = func(ctx context.Context, id int64, scope db.Scope, _ db.Allowed) error {
		_, err := library.BuildIn(ctx, b.db, id, scope, 1)
		return err
	}
	lib, _ := b.db.Library(ctx, 1, db.AllAccess())
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	if err := q.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	f := &fakeEncoders{res: softwareH264}
	b.encoders = f
	if c.FFmpeg == "" {
		c.FFmpeg = ffmpeg
	}
	if c.Log == nil {
		c.Log = logger
	}
	tr := play.NewTranscoder(c, f)
	t.Cleanup(tr.Close)
	b.transcodes = tr
	b.slots, b.autoSlots = max(c.Slots, 1), c.Slots == 0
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
		{long.ID, "v=mpeg2", 400, "bad_request"},
		{long.ID, "v=AV1", 400, "bad_request"}, // the names are lower case
		{long.ID, "v=h264&depth=12", 400, "bad_request"},
		{long.ID, "v=h264&max_h=0", 400, "bad_request"},
		{long.ID, "v=h264&max_h=tall", 400, "bad_request"},
		{long.ID, "v=h264&start_ms=-1", 400, "bad_request"},
		{long.ID, "v=h264&start_ms=61000", 400, "bad_request"}, // the file is a minute long
		{long.ID, "v=h264&start_ms=999000&seek=exact", 400, "bad_request"},
		{long.ID, "v=h264&seek=nearest", 400, "bad_request"},
		{long.ID, "v=h264&audio=0", 400, "bad_request"}, // the video stream
		{long.ID, "v=h264&audio=7", 400, "bad_request"},
		{long.ID, "v=h264&subs=some", 400, "bad_request"},
		{long.ID, "v=h264&fonts=yes", 400, "bad_request"},
		{long.ID, "v=h264&session=" + strings.Repeat("s", 65), 400, "bad_request"},
		{long.ID, "v=hevc", 409, "unsupported"},
		// This server has libx264 only, so VP9 and AV1 are asked for and
		// refused, as HEVC is.
		{long.ID, "v=vp9", 409, "unsupported"},
		{long.ID, "v=av1&depth=10", 409, "unsupported"},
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

// TestWhatAnUnknownCodecIsToldAndTheDefaultDepth: a bad v lists the codecs
// that can be asked for, and the depth of a request that names none is 10
// for a 10-bit source in a codec that has 10 bits, and 8 for the rest
// (docs/04-api.md, section 7.3).
func TestWhatAnUnknownCodecIsToldAndTheDefaultDepth(t *testing.T) {
	q := func(s string) url.Values { v, _ := url.ParseQuery(s); return v }
	if _, msg := transcodeTarget(q("v=vp8"), play.Source{}, nil); msg != "v is hevc, h264, vp9 or av1" {
		t.Errorf("an unknown v: %q", msg)
	}
	if _, msg := transcodeTarget(q(""), play.Source{}, nil); msg != "v is needed: hevc, h264, vp9 or av1" {
		t.Errorf("no v: %q", msg)
	}
	for _, c := range []struct {
		query string
		src   int // the source's bit depth
		want  int
	}{
		{"v=hevc", 10, 10}, {"v=vp9", 10, 10}, {"v=av1", 10, 10},
		{"v=h264", 10, 8}, // H.264 is 8-bit only here
		{"v=hevc", 8, 8}, {"v=vp9", 8, 8}, {"v=av1", 8, 8},
		{"v=vp9&depth=8", 10, 8}, {"v=av1&depth=8", 12, 8}, {"v=vp9&depth=10", 8, 10},
	} {
		got, msg := transcodeTarget(q(c.query), play.Source{Depth: c.src}, nil)
		if msg != "" || got.Depth != c.want {
			t.Errorf("%s from %d bits: depth %d (%q), want %d", c.query, c.src, got.Depth, msg, c.want)
		}
	}
}

// TestATranscodeToVP9AndAV1: a request for VP9 or AV1, which this machine's
// check found it encodes in software, streams a Matroska file in that codec
// with the audio copied, and says which encoder made it.
func TestATranscodeToVP9AndAV1(t *testing.T) {
	b, _ := newTranscodes(t, 2)
	ffmpeg, ffprobe := tm.Tools(t)
	res := play.Check{FFmpeg: ffmpeg, HWAccel: play.HWNone}.Run(context.Background())
	b.encoders.(*fakeEncoders).res = res
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	for _, c := range []struct{ v, encoder string }{{"vp9", "libvpx-vp9"}, {"av1", "libsvtav1"}} {
		if h, s := res.Can(c.v, 8); h || !s {
			t.Logf("this ffmpeg does not encode %s in software: %+v", c.v, res.Rows)
			continue
		}
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=" + c.v + "&start_ms=50000&max_h=180&t=" + b.mediaToken(t, b.token))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || resp.Header.Get("X-Runnel-Encoder") != c.encoder {
			t.Fatalf("%s: %d, encoder %q, %v", c.v, resp.StatusCode, resp.Header.Get("X-Runnel-Encoder"), err)
		}
		out := filepath.Join(t.TempDir(), c.v+".mkv")
		if err := os.WriteFile(out, body, 0o644); err != nil {
			t.Fatal(err)
		}
		pr, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "stream=codec_name,codec_type,height", "-of", "csv=p=0", out).Output()
		if err != nil {
			t.Fatal(err)
		}
		// The video is made again, at the height asked for, and both
		// audio streams are copied.
		if got := strings.Join(strings.Fields(string(pr)), " "); got != c.v+",video,180 aac,audio aac,audio" {
			t.Errorf("%s: streams %q", c.v, got)
		}
	}
}

// TestATranscodeStreams over a real connection: Matroska as ffmpeg writes
// it, with its headers, and the start-time log gets the server's side.
func TestATranscodeStreams(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	g := &countGate{}
	b.gate = g
	b.firstByteHold = 200 * time.Millisecond

	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&start_ms=50000&audio=2&session=one&t=" + b.mediaToken(t, b.token))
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
		h.Get("X-Runnel-Encoder") != "libx264" || h.Get("X-Runnel-Warmed") != "false" || resp.ContentLength != -1 || h.Get("Accept-Ranges") != "" {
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

	// A session's last transcode is not the server's side of a playback
	// that is not it: of the same file played as it is, or of another file.
	for _, c := range []struct {
		session, title, mode string
	}{
		{"then-direct", "Long Water", "direct"},
		{"then-another", "Paper Comets", "transcode"},
	} {
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&start_ms=58000&session=" + c.session + "&t=" + b.mediaToken(t, b.token))
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %d %v", c.session, resp.StatusCode, err)
		}
		waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
		b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": c.session, "item_id": b.film(t, c.title).ID,
			"file_id": b.fileOf(t, c.title).ID, "position_ms": 1000, "state": "playing", "mode": c.mode,
			"timings": map[string]any{"pressed_to_loaded_ms": 300, "pressed_to_playing_ms": 450}}, nil)
		b.call(t, "GET", "/api/v1/admin/playlog", b.adminToken, local, nil, &log)
		if row := log.Rows[0]; row.Mode != c.mode || row.ServerFirstByte != nil || row.Encoder != nil {
			t.Errorf("%s: %+v", c.session, row)
		}
	}
}

// TestAFailedStreamHoldsNoSlot: a stream whose ffmpeg was killed while its
// player was paused gives the slot to the next request, and is not named
// as a holder.
func TestAFailedStreamHoldsNoSlot(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	long := b.fileOf(t, "Long Water")
	path := filepath.Join(b.films, longFilm)
	stream := "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, b.token)

	status, first := readStream(t, addr, stream, false, 64<<10)
	if status != 200 {
		t.Fatalf("%d", status)
	}
	var pid int
	waitUntil(t, "ffmpeg runs", func() bool {
		dirs, _ := os.ReadDir("/proc")
		for _, d := range dirs {
			cmd, err := os.ReadFile("/proc/" + d.Name() + "/cmdline")
			if err == nil && bytes.Contains(cmd, []byte(path)) && bytes.Contains(cmd, []byte("pipe:1")) {
				pid, _ = strconv.Atoi(d.Name())
				return true
			}
		}
		return false
	})
	waitsOnItsPipe(t, pid)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })

	status, second := readStream(t, addr, stream+"&session=next", false, 64<<10)
	if status != 200 {
		t.Fatalf("the next request: %d", status)
	}
	var busy struct {
		Holders []holderBody `json:"holders"`
	}
	noor := b.signIn(t, "noor", false, "tv")
	rec := b.call(t, "GET", "/api/v1/files/"+idStr(long.ID)+"/transcode.mkv?v=h264", noor, "", nil, &busy)
	if rec.Code != 503 || len(busy.Holders) != 1 {
		t.Errorf("%d, holders %+v", rec.Code, busy.Holders)
	}
	b.call(t, "DELETE", "/api/v1/admin/sessions/next", b.adminToken, local, nil, nil)
	first()
	second()
}

// TestTranscodeSlotsAndDisconnects: a second transcode while the slot is
// held is 503 busy; ffmpeg is gone within a second of its client going,
// in 20 tries, and the slot comes back.
func TestTranscodeSlotsAndDisconnects(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	path := filepath.Join(b.films, longFilm)
	url := srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, b.token)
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

	srv := streamServer(b.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(paper.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, b.token))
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
	ExpiresIn int    `json:"expires_in_ms"`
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
	srv := streamServer(b.Handler())
	defer srv.Close()
	g := &countGate{}
	b.gate = g
	b.firstByteHold = 100 * time.Millisecond
	long := b.fileOf(t, "Long Water")
	noor := b.signIn(t, "noor", false, "tv")
	body := map[string]any{"mode": "transcode", "v": "h264", "start_ms": 10000, "audio": "all", "subs": "all", "fonts": true}
	prepare := func(token string, body map[string]any) prepareAnswer {
		t.Helper()
		b.advance(prepareEvery) // a token starts one every prepareEvery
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
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?" + query + "&t=" + b.mediaToken(t, token))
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
	if len(a.Ticket) != 14 || !strings.HasPrefix(a.Ticket, "p_") || a.ExpiresIn != 30_000 || a.Sidecar == nil || a.Sidecar.Ready {
		t.Fatalf("prepare's answer %+v", a)
	}
	if held() != 1 || g.held() != 1 {
		t.Fatalf("a warm-up: %d slots, gate held %d times", held(), g.held())
	}
	// Claimed by the request with its ticket and the same parameters.
	if warmed := play(b.token, "v=h264&start_ms=10000&fonts=false&session=w1&ticket="+a.Ticket, false); warmed != "true" {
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
	if warmed := play(b.token, "v=h264&start_ms=10000&fonts=false&ticket="+a.Ticket, true); warmed != "false" {
		t.Errorf("the ticket again: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// A warm-up carries no fonts, whatever its prepare said (D67): a
	// request that asks for them starts fresh, with them, and the warm-up
	// goes.
	a = prepare(b.token, body)
	if warmed := play(b.token, "v=h264&start_ms=10000&ticket="+a.Ticket, true); warmed != "false" {
		t.Errorf("fonts=true with the ticket: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// Other parameters start fresh, and the warm-up goes.
	a = prepare(b.token, body)
	if warmed := play(b.token, "v=h264&start_ms=20000&fonts=false&ticket="+a.Ticket, true); warmed != "false" {
		t.Errorf("other parameters: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// Someone else's playback needs the one slot: the warm-up goes, and
	// the playback is not refused.
	a = prepare(b.token, body)
	if warmed := play(noor, "v=h264", true); warmed != "false" {
		t.Errorf("another's playback: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })
	if warmed := play(b.token, "v=h264&start_ms=10000&fonts=false&ticket="+a.Ticket, true); warmed != "false" {
		t.Errorf("a ticket whose warm-up was put aside: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// One warm-up is held at a time, and only its own token's next prepare
	// replaces it: another device's is told that the server is busy.
	first := prepare(b.token, body)
	var e apiError
	if rec := b.call(t, "POST", "/api/v1/files/"+idStr(long.ID)+"/prepare", noor, "", body, &e); rec.Code != 503 || e.Error.Code != "busy" {
		t.Fatalf("another device's prepare: %d %+v", rec.Code, e)
	}
	if held() != 1 {
		t.Fatalf("two prepares hold %d slots", held())
	}
	if warmed := play(b.token, "v=h264&start_ms=10000&fonts=false&ticket="+first.Ticket, true); warmed != "true" {
		t.Errorf("a warm-up after another device's prepare: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })
	first = prepare(b.token, body)
	prepare(b.token, map[string]any{"mode": "transcode", "v": "h264", "start_ms": 20000})
	if held() != 1 {
		t.Fatalf("a token's two prepares hold %d slots", held())
	}
	if warmed := play(b.token, "v=h264&start_ms=10000&fonts=false&ticket="+first.Ticket, true); warmed != "false" {
		t.Errorf("a replaced warm-up: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free", func() bool { return held() == 0 })

	// Unclaimed, a warm-up goes after its time.
	b.warmLife = 300 * time.Millisecond
	a = prepare(b.token, body)
	waitUntil(t, "the warm-up ends", func() bool { return held() == 0 && g.held() == 0 })
	if warmed := play(b.token, "v=h264&start_ms=10000&fonts=false&ticket="+a.Ticket, true); warmed != "false" {
		t.Errorf("an expired ticket: warmed %q", warmed)
	}
	waitUntil(t, "the slot is free and the gate open", func() bool { return held() == 0 && g.held() == 0 })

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
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	get := func(start string) *http.Response {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&start_ms=" + start + "&t=" + b.mediaToken(t, b.token))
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

// readStream asks for a transcode over HTTP/1.1, or over HTTP/1.0 when
// old, and reads n bytes of it. It returns the status and a function that
// reads the rest and says how the body ended.
func readStream(t *testing.T, addr, target string, old bool, n int) (int, func() error) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	// A small window, as a player's that reads at its own pace, so that
	// the server's writes soon wait on the client.
	conn.(*net.TCPConn).SetReadBuffer(64 << 10)
	proto := "HTTP/1.1"
	if old {
		proto = "HTTP/1.0"
	}
	fmt.Fprintf(conn, "GET %s %s\r\nHost: runnel.test\r\n\r\n", target, proto)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode == 200 {
		if old != (len(resp.TransferEncoding) == 0) || resp.ContentLength != -1 {
			t.Fatalf("framing: %v, length %d", resp.TransferEncoding, resp.ContentLength)
		}
		if _, err := io.ReadFull(resp.Body, make([]byte, n)); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, func() error {
		_, err := io.Copy(io.Discard, resp.Body)
		return err
	}
}

// streamServer serves h as the server does, with each connection in its
// requests' context, so that a transcode can reset its own.
func streamServer(h http.Handler) *httptest.Server {
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ConnContext = ConnContext
	srv.Start()
	return srv
}

// waitsOnItsPipe waits until ffmpeg's CPU time stops, as it does when its
// pipe is full: the stream's write waits on its client.
func waitsOnItsPipe(t *testing.T, pid int) {
	t.Helper()
	ticks := func() string {
		stat, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		f := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(f) < 13 {
			return ""
		}
		return f[11] + " " + f[12] // utime, stime
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		before := ticks()
		time.Sleep(300 * time.Millisecond)
		if before != "" && ticks() == before {
			return
		}
	}
	t.Fatal("ffmpeg never waited on its pipe")
}

// within runs f, and fails when it takes more than d.
func within[T any](t *testing.T, d time.Duration, what string, f func() T) T {
	t.Helper()
	got := make(chan T, 1)
	go func() { got <- f() }()
	select {
	case v := <-got:
		return v
	case <-time.After(d):
		t.Fatalf("%s took more than %v", what, d)
	}
	var zero T
	return zero
}

// TestAStreamEndsCleanlyOnlyAtTheFilesEnd: a transcode read to the file's
// end ends its body as HTTP says, over HTTP/1.1 (chunked) and HTTP/1.0
// (until the connection closes). Every other end resets the connection, so
// that the client reads an error and not an end: ffmpeg killed part way, an
// admin's stop, the device's own next request, and the server stopping.
// The session keeps why its last transcode ended.
func TestAStreamEndsCleanlyOnlyAtTheFilesEnd(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	long := b.fileOf(t, "Long Water")
	film := b.film(t, "Long Water").ID
	path := filepath.Join(b.films, longFilm)
	stream := func(query string) string {
		return "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, b.token) + query
	}
	sessionEnd := func(session string) *transcodeEndBody {
		t.Helper()
		var page struct {
			Sessions []struct {
				Session        string            `json:"session"`
				TranscodeEnded *transcodeEndBody `json:"transcode_ended"`
			} `json:"sessions"`
		}
		b.call(t, "GET", "/api/v1/admin/sessions", b.adminToken, local, nil, &page)
		for _, r := range page.Sessions {
			if r.Session == session {
				return r.TranscodeEnded
			}
		}
		t.Fatalf("no session %s in %+v", session, page.Sessions)
		return nil
	}
	pidOf := func() int {
		t.Helper()
		var pid int
		waitUntil(t, "ffmpeg runs", func() bool {
			dirs, _ := os.ReadDir("/proc")
			for _, d := range dirs {
				cmd, err := os.ReadFile("/proc/" + d.Name() + "/cmdline")
				if err == nil && bytes.Contains(cmd, []byte(path)) && bytes.Contains(cmd, []byte("pipe:1")) {
					pid, _ = strconv.Atoi(d.Name())
					return true
				}
			}
			return false
		})
		return pid
	}

	// The file's end.
	for _, old := range []bool{false, true} {
		status, rest := readStream(t, addr, stream("&start_ms=56000"), old, 1)
		if err := within(t, 30*time.Second, "the file's end", rest); status != 200 || err != nil {
			t.Errorf("HTTP/1.0 %v: %d, the body ended with %v", old, status, err)
		}
		waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	}

	for i, c := range []struct {
		name string
		end  func(session string)
		want string
	}{
		{"ffmpeg killed part way", func(string) { syscall.Kill(pidOf(), syscall.SIGKILL) }, "failed"},
		{"an admin's stop", func(session string) {
			if rec := b.call(t, "DELETE", "/api/v1/admin/sessions/"+session, b.adminToken, local, nil, nil); rec.Code != 204 {
				t.Fatalf("stop: %d", rec.Code)
			}
		}, "stopped"},
		{"the device's next request", func(string) {
			status, rest := readStream(t, addr, stream("&start_ms=30000&session=tv-next"), false, 64<<10)
			if status != 200 {
				t.Fatalf("the next request: %d", status)
			}
			t.Cleanup(func() { rest() })
		}, "replaced"},
		{"the server stopping", func(string) { tr.Close(); b.EndStreams() }, "shutdown"},
	} {
		for _, old := range []bool{false, true} {
			if c.want == "shutdown" && old {
				continue // once is all a server stops
			}
			session := "tv" + strconv.Itoa(i)
			status, rest := readStream(t, addr, stream("&start_ms=5000&session="+session), old, 64<<10)
			if status != 200 {
				t.Fatalf("%s: %d", c.name, status)
			}
			b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": session, "item_id": film, "file_id": long.ID,
				"position_ms": 6000, "state": "playing", "mode": "transcode"}, nil)
			// The end comes while a write waits on the client, as it does
			// for a player that keeps a few seconds ahead.
			waitsOnItsPipe(t, pidOf())
			c.end(session)
			err := within(t, 10*time.Second, c.name, rest)
			var errno syscall.Errno
			if !errors.As(err, &errno) || errno != syscall.ECONNRESET {
				t.Errorf("%s, HTTP/1.0 %v: the body ended with %v, not a reset", c.name, old, err)
			}
			waitUntil(t, "the stream is over", func() bool {
				e := sessionEnd(session)
				return e != nil && e.At > 0
			})
			if e := sessionEnd(session); e.Reason != c.want {
				t.Errorf("%s: the session says it ended %+v", c.name, e)
			}
			if c.want == "replaced" {
				b.call(t, "DELETE", "/api/v1/admin/sessions/tv-next", b.adminToken, local, nil, nil)
			}
			waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
		}
	}
	for _, want := range []string{`end=failed`, `end=stopped`, `end=replaced`, `end=shutdown`} {
		if !strings.Contains(b.log.String(), "its connection is reset") || !strings.Contains(b.log.String(), want) {
			t.Errorf("the log has no %s", want)
		}
	}
}

// TestAHeaderThatStopsAnswersAnError: ffmpeg that is asked to copy
// mov_text subtitles into Matroska writes a few hundred bytes of header and
// stops, which is a failed start: 500 encode_failed with what ffmpeg said,
// not 200 and a stream that ends at once. The command converts such a
// track, so this is a file replaced since its probe, which found SubRip
// where the new file has mov_text. Without the subtitles it plays, and the
// MP4 its probe read as it is plays with them.
func TestAHeaderThatStopsAnswersAnError(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	replaced := filepath.Join(b.films, "Replaced Captions (2019)", "Replaced Captions (2019).mkv")
	os.MkdirAll(filepath.Dir(replaced), 0o755)
	srt := filepath.Join(t.TempDir(), "lines.srt")
	os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:03,000\nAn invented line\n"), 0o644)
	tm.Make(t, replaced, tm.Join(tm.Video("10"), tm.Tone("440", "10"),
		[]string{"-i", srt, "-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-c:s", "srt"})...)
	b.scanFilms(t)
	f := b.fileOf(t, "Replaced Captions")
	if len(f.Subtitles) != 1 || *f.Subtitles[0].Codec != "subrip" {
		t.Fatalf("the probe: %+v", f.Subtitles)
	}
	mp4, err := os.ReadFile(filepath.Join(b.films, movTextFilm))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(replaced, mp4, 0o644); err != nil {
		t.Fatal(err)
	}

	srv := streamServer(b.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(f.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, b.token))
	if err != nil {
		t.Fatal(err)
	}
	var e apiError
	json.NewDecoder(resp.Body).Decode(&e)
	resp.Body.Close()
	if resp.StatusCode != 500 || e.Error.Code != "encode_failed" ||
		!regexp.MustCompile(`^\[matroska\] Subtitle codec (mov_text \()?94213\)? is not supported\. … `).MatchString(e.Error.Message) {
		t.Fatalf("%d %+v", resp.StatusCode, e)
	}
	if tr.Running() != 0 || len(tr.Failures()) != 0 {
		t.Errorf("running %d, remembered %+v", tr.Running(), tr.Failures())
	}
	for _, c := range []struct {
		file  int64
		query string
	}{{f.ID, "subs=none"}, {b.fileOf(t, "Quiet Captions").ID, "subs=all"}} {
		resp, err = http.Get(srv.URL + "/api/v1/files/" + idStr(c.file) + "/transcode.mkv?v=h264&" + c.query + "&t=" + b.mediaToken(t, b.token))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || err != nil || len(body) < 20<<10 {
			t.Errorf("file %d, %s: %d, %d bytes, %v", c.file, c.query, resp.StatusCode, len(body), err)
		}
	}
}

// TestAStopAfterTheEndLeavesTheConnectionAlone: once its handler is done
// with the response, a stream's stop must not reach the connection, which
// may carry the client's next request by then.
func TestAStopAfterTheEndLeavesTheConnectionAlone(t *testing.T) {
	b, tr := newTranscodes(t, 2)
	src := play.Source{Path: filepath.Join(b.films, longFilm), Codec: "h264", Profile: "High", Depth: 8}
	for _, finished := range []bool{false, true} {
		child, err := tr.Start(context.Background(), src, play.Target{V: "h264", Depth: 8, Audio: play.AllAudio})
		if err != nil {
			t.Fatal(err)
		}
		aborted := 0
		st := &transcodeStream{child: child, abort: func() { aborted++ }}
		if finished {
			st.finish(play.EndEOF)
		}
		st.stop(play.EndStopped)
		if want := map[bool]int{false: 1, true: 0}[finished]; aborted != want {
			t.Errorf("finished %v: aborted %d times, want %d", finished, aborted, want)
		}
	}
}

// tooLargeAV1 is a transcoder for which AV1 is too large for software
// unless max_h brings it to 1080.
type tooLargeAV1 struct{ *play.Transcoder }

func (tooLargeAV1) TooLarge(src play.Source, t play.Target) bool {
	return t.V == "av1" && src.Height > 0 && t.MaxH != 1080
}

// TestATooLargeSoftwareEncodeIsRefused: a transcode and its prepare that
// only software could make, and only at 1080p, are answered 409 at once,
// saying what to ask for instead. The prepare does not count against the
// token's next (docs/04-api.md, section 7.3).
func TestATooLargeSoftwareEncodeIsRefused(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	b.encoders.(*fakeEncoders).res = play.Result{CheckedAt: softwareH264.CheckedAt, Rows: append(slices.Clone(softwareH264.Rows),
		play.Row{V: "av1", Depth: 8, How: "software", Encoder: "libsvtav1", Works: true})}
	b.transcodes = tooLargeAV1{tr}
	long := b.fileOf(t, "Long Water")
	address := "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=av1&t=" + b.mediaToken(t, b.token)

	rec := b.call(t, "GET", address, "", "", nil, nil)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"unsupported"`) || !strings.Contains(rec.Body.String(), "max_h=1080") ||
		!strings.Contains(rec.Body.String(), `"max_h":1080`) {
		t.Errorf("too large: %d %s", rec.Code, rec.Body.String())
	}
	if a := b.prepareTranscode(t, b.token, long.ID, map[string]any{"mode": "transcode", "v": "av1"}); a.status != 409 || a.code != "unsupported" {
		t.Errorf("its prepare: %+v", a)
	}
	if a := b.prepareTranscode(t, b.token, long.ID, map[string]any{"mode": "transcode", "v": "h264"}); a.status != 200 {
		t.Errorf("another at once: %+v", a)
	}
	if n := tr.Running(); n != 1 {
		t.Errorf("%d slots held, want the warm-up's one", n)
	}
}

// TestAStreamThatEndsShortIsLogged: ffmpeg ends well where a file is cut
// off, and the stream ends cleanly, so the log says when a stream stopped
// well before the file's length (docs/04-api.md, section 7.3).
func TestAStreamThatEndsShortIsLogged(t *testing.T) {
	b, _ := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	path := filepath.Join(b.films, longFilm)
	const said = "a transcode ended well short of the file's length"
	play := func() {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&max_h=90&t=" + b.mediaToken(t, b.token))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); resp.StatusCode != 200 || err != nil {
			t.Fatalf("the stream: %d, %v", resp.StatusCode, err)
		}
	}

	play()
	if strings.Contains(b.log.String(), said) {
		t.Fatalf("a whole file is said to be short:\n%s", b.log.String())
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, fi.Size()/2); err != nil {
		t.Fatal(err)
	}
	play()
	waitUntil(t, "the log says the stream ended short", func() bool { return strings.Contains(b.log.String(), said) })
}
