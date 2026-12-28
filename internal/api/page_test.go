// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/scan"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// pageStream is a stream a page asked for, read to its end.
type pageStream struct {
	status int
	header http.Header
	body   []byte
	err    error // of reading the body: a reset is not the file's end
}

// pagePackets are the times of the packets of a page's stream, by ffprobe,
// as presentation and decoding times.
func pagePackets(t *testing.T, body []byte) (pts, dts []float64) {
	t.Helper()
	_, ffprobe := tm.Tools(t)
	p := filepath.Join(t.TempDir(), "stream.mp4")
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "packet=pts_time,dts_time", "-of", "csv=p=0", p).Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(out)) {
		a, b, _ := strings.Cut(strings.TrimRight(strings.TrimSpace(line), ","), ",")
		x, err1 := strconv.ParseFloat(a, 64)
		y, err2 := strconv.ParseFloat(b, 64)
		if err1 != nil || err2 != nil {
			t.Fatalf("a packet %q", line)
		}
		pts, dts = append(pts, x), append(dts, y)
	}
	return pts, dts
}

// pageGet asks a live server for a page's stream and reads all of it.
func pageGet(t *testing.T, srv *httptest.Server, token, target string) pageStream {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return pageStream{res.StatusCode, res.Header, body, err}
}

// TestPageStreams: video.mp4 and audio.mp4 are fragmented MP4 whose times
// are the file's plus the offset, copied from the file or re-encoded
// (docs/04-api.md, section 7.9).
func TestPageStreams(t *testing.T) {
	b, _ := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close) // after the bodies' own cleanups
	long := b.fileOf(t, "Long Water")
	if long.Video.MP4Codecs == nil || !strings.HasPrefix(*long.Video.MP4Codecs, "avc1.") || *long.Audio[0].MP4Codecs != "mp4a.40.2" {
		t.Fatalf("mp4_codecs: %+v, %+v", long.Video, long.Audio)
	}
	url := func(name, query string) string { return "/api/v1/files/" + idStr(long.ID) + "/" + name + "?" + query }

	for _, c := range []struct {
		name, query, media, codecs string
		from                       float64 // the first packet's time, about, without the offset
	}{
		{"video.mp4", "v=copy", "video/mp4", "avc1.", 0},
		{"video.mp4", "v=copy&start_ms=31000", "video/mp4", "avc1.", 30},
		{"video.mp4", "v=h264", "video/mp4", "avc1.", 0},
		{"video.mp4", "v=h264&start_ms=31000&seek=exact&max_h=180", "video/mp4", "avc1.", 31},
		{"audio.mp4", "track=1", "audio/mp4", "mp4a.40.2", 0},
		{"audio.mp4", "track=2&start_ms=31000", "audio/mp4", "mp4a.40.2", 30},
		{"audio.mp4", "track=2&a=aac&start_ms=31000", "audio/mp4", "mp4a.40.2", 30},
	} {
		got := pageGet(t, srv, b.token, url(c.name, c.query))
		if got.status != 200 || got.err != nil {
			t.Fatalf("%s?%s: %d, %v: %s", c.name, c.query, got.status, got.err, got.body)
		}
		h := got.header
		if h.Get("Content-Type") != c.media || h.Get("Cache-Control") != "no-store" || h.Get("X-Runnel-Offset-Ms") != "10000" ||
			!strings.HasPrefix(h.Get("X-Runnel-Codecs"), c.codecs) {
			t.Errorf("%s?%s: headers %v", c.name, c.query, h)
		}
		if (c.name == "video.mp4" && strings.Contains(c.query, "v=h264")) != (h.Get("X-Runnel-Encoder") != "") {
			t.Errorf("%s?%s: encoder %q", c.name, c.query, h.Get("X-Runnel-Encoder"))
		}
		if len(got.body) < 8 || string(got.body[4:8]) != "ftyp" {
			t.Fatalf("%s?%s: not MP4", c.name, c.query)
		}
		pts, dts := pagePackets(t, got.body)
		if len(pts) == 0 {
			t.Fatalf("%s?%s: no packets", c.name, c.query)
		}
		// The offset keeps the decoding times of the first frames, which
		// come before what they show, from going below zero.
		first := pts[0]
		if first < c.from+10-2.1 || first > c.from+10+0.2 || dts[0] < 0 {
			t.Errorf("%s?%s: starts at %v, decoded at %v", c.name, c.query, first, dts[0])
		}
		if last := pts[len(pts)-1]; last < 69 {
			t.Errorf("%s?%s: ends at %v", c.name, c.query, last)
		}
	}

	// Refusals.
	for _, c := range []struct {
		name, query string
		status      int
		code        string
	}{
		{"video.mp4", "", 400, "bad_request"},
		{"video.mp4", "v=copy&start_ms=-1", 400, "bad_request"},
		{"video.mp4", "v=copy&start_ms=61000", 400, "bad_request"},
		{"video.mp4", "v=mpeg2", 400, "bad_request"},
		{"audio.mp4", "", 400, "bad_request"},
		{"audio.mp4", "track=0", 400, "bad_request"},
		{"audio.mp4", "track=9", 400, "bad_request"},
		{"audio.mp4", "track=1&a=opus", 400, "bad_request"},
		{"audio.mp4", "track=1&session=" + strings.Repeat("x", 65), 400, "bad_request"},
		{"video.mp4", "v=hevc", 409, "unsupported"},
	} {
		got := pageGet(t, srv, b.token, url(c.name, c.query))
		var e apiError
		_ = json.Unmarshal(got.body, &e)
		if got.status != c.status || e.Error.Code != c.code {
			t.Errorf("%s?%s: %d %+v, want %d %s", c.name, c.query, got.status, e, c.status, c.code)
		}
	}

	// A warm-up made for a page is claimed by video.mp4, and by no
	// transcode.mkv of the same parameters.
	var ready struct {
		Ticket string `json:"ticket"`
	}
	rec := b.call(t, "POST", url("prepare", ""), b.token, "", map[string]any{"mode": "transcode", "v": "h264", "container": "mp4",
		"start_ms": 4000, "extract": true}, &ready)
	if rec.Code != 200 || ready.Ticket == "" {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
	}
	got := pageGet(t, srv, b.token, url("video.mp4", "v=h264&start_ms=4000&ticket="+ready.Ticket))
	if got.status != 200 || got.header.Get("X-Runnel-Warmed") != "true" || got.err != nil {
		t.Errorf("claimed: %d, warmed %q, %v", got.status, got.header.Get("X-Runnel-Warmed"), got.err)
	}
	if rec := b.call(t, "POST", url("prepare", ""), b.token, "", map[string]any{"mode": "transcode", "v": "h264", "container": "mkv"}, nil); rec.Code != 400 {
		t.Errorf("an unknown container: %d", rec.Code)
	}

	// HEAD starts no ffmpeg.
	req, _ := http.NewRequest("HEAD", srv.URL+url("video.mp4", "v=copy"), nil)
	req.Header.Set("Authorization", "Bearer "+b.token)
	res, err := srv.Client().Do(req)
	if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("HEAD: %v %v", res, err)
	}
	res.Body.Close()
}

// openPage asks for a page's stream and reads its first bytes, leaving the
// rest to be read.
func openPage(t *testing.T, srv *httptest.Server, token, target string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != 200 {
		t.Fatalf("%s: %d", target, res.StatusCode)
	}
	if _, err := io.ReadFull(res.Body, make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	return res
}

// narrowServer is streamServer with small buffers on both sides of every
// connection, so that a stream that is not read cannot have been sent in
// full: these files' sound is small enough to fit in the buffers Linux
// gives a connection.
func narrowServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		_ = c.(*net.TCPConn).SetWriteBuffer(4096)
		return ConnContext(ctx, c)
	}
	srv.Start()
	tr := srv.Client().Transport.(*http.Transport)
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err == nil {
			_ = c.(*net.TCPConn).SetReadBuffer(4096)
		}
		return c, err
	}
	t.Cleanup(srv.Close) // after the bodies' own cleanups
	return srv
}

// TestAPagesNewStreamEndsItsSessionsOneBefore: a token has one video and
// one audio stream for a session, a re-encode gives its slot to the next,
// and an admin's stop ends a session's copies.
func TestAPagesNewStreamEndsItsSessionsOneBefore(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := narrowServer(t, b.Handler())
	long := b.fileOf(t, "Long Water")
	url := func(name, query string) string { return "/api/v1/files/" + idStr(long.ID) + "/" + name + "?" + query }
	cut := func(res *http.Response, what string) {
		t.Helper()
		err := within(t, 30*time.Second, what, func() error { _, err := io.Copy(io.Discard, res.Body); return err })
		if err == nil {
			t.Errorf("%s: ended as at the file's end", what)
		}
	}

	// A stream read so slowly that it cannot end by itself.
	video := openPage(t, srv, b.token, url("video.mp4", "v=copy&session=one"))
	audio := openPage(t, srv, b.token, url("audio.mp4", "track=1&session=one"))
	other := openPage(t, srv, b.token, url("audio.mp4", "track=1&session=two"))
	switched := openPage(t, srv, b.token, url("audio.mp4", "track=2&session=one"))
	cut(audio, "the audio track switched from")
	seek := openPage(t, srv, b.token, url("video.mp4", "v=copy&start_ms=30000&session=one"))
	cut(video, "the video sought from")

	// An admin stops the session: its streams end, and the other's do not.
	rec := b.call(t, "DELETE", "/api/v1/admin/sessions/one", b.adminToken, local, nil, nil)
	if rec.Code != 204 {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	cut(seek, "the video an admin stopped")
	cut(switched, "the audio an admin stopped")
	if rest, err := io.ReadAll(other.Body); err != nil || len(rest) == 0 {
		t.Errorf("the other session's audio: %d bytes, %v", len(rest), err)
	}

	// The one slot passes from a session's re-encode to its next, and from
	// one session to none.
	first := openPage(t, srv, b.token, url("video.mp4", "v=h264&session=one"))
	if tr.Running() != 1 {
		t.Fatalf("%d run", tr.Running())
	}
	next := openPage(t, srv, b.token, url("video.mp4", "v=h264&start_ms=20000&session=one"))
	cut(first, "the re-encode sought from")
	if tr.Running() != 1 {
		t.Fatalf("%d run after the seek", tr.Running())
	}
	// Audio of a re-encoded video holds no slot and ends nothing.
	sound := openPage(t, srv, b.token, url("audio.mp4", "track=1&a=aac&session=one"))
	if tr.Running() != 1 {
		t.Fatalf("%d run with the sound", tr.Running())
	}
	_, _ = next, sound
}

// TestAPagesStreamsHaveABound: a client that makes a new session for every
// request has maxPageStreams at most: the oldest end.
func TestAPagesStreamsHaveABound(t *testing.T) {
	b, _ := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close) // after the bodies' own cleanups
	long := b.fileOf(t, "Long Water")
	var open []*http.Response
	for i := range maxPageStreams + 1 {
		open = append(open, openPage(t, srv, b.token, "/api/v1/files/"+idStr(long.ID)+"/video.mp4?v=copy&session=s"+strconv.Itoa(i)))
	}
	err := within(t, 30*time.Second, "the oldest stream", func() error { _, err := io.Copy(io.Discard, open[0].Body); return err })
	if err == nil {
		t.Error("the oldest stream was not ended")
	}
	if _, err := io.Copy(io.Discard, open[1].Body); err != nil {
		t.Errorf("the second: %v", err)
	}
}

// TestASubtitleFileAsASS: a text track beside the video is read as ASS,
// UTF-8 or not, and one that is pictures is refused.
func TestASubtitleFileAsASS(t *testing.T) {
	b := newBrowse(t)
	b.withExtracts(t, nil, 0)
	dir := filepath.Join(b.films, "Paper Comets (2019)")
	srt := []byte("1\n00:00:00,500 --> 00:00:02,000\nAn invented caf\xe9\n") // Windows-1252
	os.WriteFile(filepath.Join(dir, "Paper Comets (2019).eng.srt"), srt, 0o644)
	os.WriteFile(filepath.Join(dir, "Paper Comets (2019).fr.ass"), []byte("[Script Info]\nScriptType: v4.00+\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "Paper Comets (2019).de.sup"), []byte("PG"), 0o644)
	ctx := context.Background()
	s := scan.New(b.db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Built = func(ctx context.Context, id int64, scope db.Scope, _ db.Allowed) error {
		_, err := library.BuildIn(ctx, b.db, id, scope, 2)
		return err
	}
	lib, _ := b.db.Library(ctx, 1, db.AllAccess())
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	f := b.fileOf(t, "Paper Comets")
	byLang := map[string]int64{}
	for _, sub := range f.Subtitles {
		if sub.ExternalID != nil && sub.Lang != nil {
			byLang[*sub.Lang] = *sub.ExternalID
		}
	}
	get := func(lang string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/files/"+idStr(f.ID)+"/external/"+idStr(byLang[lang])+".ass", nil)
		req.Header.Set("Authorization", "Bearer "+b.token)
		rec := httptest.NewRecorder()
		b.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := get("eng")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/x-ssa; charset=utf-8" || rec.Header().Get("ETag") == "" ||
		!bytes.Contains(rec.Body.Bytes(), []byte("Dialogue:")) || !bytes.Contains(rec.Body.Bytes(), []byte("An invented café")) {
		t.Fatalf("srt: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := get("fre"); rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "[Script Info]") {
		t.Errorf("ass: %d %s", rec.Code, rec.Body)
	}
	if rec := get("ger"); rec.Code != 409 {
		t.Errorf("sup: %d %s", rec.Code, rec.Body)
	}
}
