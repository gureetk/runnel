// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

// fontsFilm is the extraction fixture's film with fonts attached, an ASS
// track and a SubRip track.
const fontsFilm = "Inkwell Harbor (2020)/Inkwell Harbor (2020).mkv"

// fakeFont is a stand-in for a font of n bytes: ffmpeg copies an
// attachment without reading it, so any bytes do, and a seed of its own
// tells one apart from another.
func fakeFont(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// inkwellASS is the ASS track of the fonts film.
const inkwellASS = "[Script Info]\nScriptType: v4.00+\nPlayResX: 640\nPlayResY: 360\n\n" +
	"[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n" +
	"Style: Default,Invented Sans,24,&H00FFFFFF,&H00FFFFFF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1\n\n" +
	"[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
	"Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,{\\b1}A styled invented line\n" +
	"Dialogue: 0,0:00:05.00,0:00:07.00,Default,,0,0,0,,Another invented line\n"

// makeFontsFilm writes a film of the given seconds at 640x360 with an ASS
// track, a SubRip track and three attachments of size bytes each: a
// TrueType font, an OpenType font under an older type's name, and one whose
// type names a page. It returns the three attachments' bytes.
func makeFontsFilm(t *testing.T, path, seconds string, size int, seed int64) [][]byte {
	t.Helper()
	dir := t.TempDir()
	ass := filepath.Join(dir, "lines.ass")
	srt := filepath.Join(dir, "lines.srt")
	os.WriteFile(ass, []byte(inkwellASS), 0o644)
	os.WriteFile(srt, []byte("1\n00:00:02,000 --> 00:00:04,000\nA plain invented line\n"), 0o644)
	var atts [][]byte
	var args []string
	for i, a := range []struct{ name, mime string }{
		{"Invented Sans.ttf", "font/ttf"}, {"Invented Serif.otf", "application/vnd.ms-opentype"}, {"notes.html", "text/html"},
	} {
		b := fakeFont(seed+int64(i), size)
		atts = append(atts, b)
		p := filepath.Join(dir, a.name)
		os.WriteFile(p, b, 0o644)
		args = append(args, "-attach", p, "-metadata:s:t:"+string(rune('0'+i)), "mimetype="+a.mime)
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	tm.Make(t, path, tm.Join([]string{"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=" + seconds},
		tm.Tone("440", seconds), []string{"-i", ass, "-i", srt}, args,
		[]string{"-map", "0", "-map", "1", "-map", "2", "-map", "3", "-c:v", "libx264", "-preset", "ultrafast", "-g", "50",
			"-c:a", "aac", "-c:s:0", "ass", "-c:s:1", "srt"})...)
	return atts
}

// scanFilms scans the films library again and probes what changed.
func (b *browse) scanFilms(t *testing.T) {
	t.Helper()
	_, ffprobe := tm.Tools(t)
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
}

// withExtracts gives the server an extraction cache on this ffmpeg, which
// waits at gate for wait at most, and returns it.
func (b *browse) withExtracts(t *testing.T, gate play.Waiter, wait time.Duration) *play.Extracts {
	t.Helper()
	ffmpeg, _ := tm.Tools(t)
	x, err := play.NewExtracts(play.ExtractsConfig{FFmpeg: ffmpeg, Dir: filepath.Join(t.TempDir(), "subs"), Gate: gate,
		Fingerprint: scan.Fingerprint, Wait: wait})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	b.extracts = x
	return x
}

// callWith asks for target with the fixture's token and more headers.
func (b *browse) callWith(t *testing.T, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", target, nil)
	req.Header.Set("Authorization", "Bearer "+b.token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	b.Handler().ServeHTTP(rec, req)
	return rec
}

// codeOf is an answer's error code, or what it is when it is not JSON.
func codeOf(rec *httptest.ResponseRecorder) string {
	var e apiError
	if json.Unmarshal(rec.Body.Bytes(), &e) != nil {
		return fmt.Sprintf("(%d bytes, not an error)", rec.Body.Len())
	}
	return e.Error.Code
}

func attachmentURL(f fileBody, idx int) string {
	return "/api/v1/files/" + idStr(f.ID) + "/attachments/" + idStr(int64(idx)) + "?fp=" + *f.Fingerprint
}

func subsURL(f fileBody, idx int) string {
	return "/api/v1/files/" + idStr(f.ID) + "/subs/" + idStr(int64(idx)) + ".ass?fp=" + *f.Fingerprint
}

// TestAFontIsFetchedOnce: a file's attachment comes byte for byte as the
// file holds it, under an address that carries the file's fingerprint and
// that a client keeps; ffmpeg copies all of a file's attachments in one
// pass, the first time one is asked for, and never again. An attachment
// whose type is not a font's is sent as bytes.
func TestAFontIsFetchedOnce(t *testing.T) {
	b := newBrowse(t)
	atts := makeFontsFilm(t, filepath.Join(b.films, fontsFilm), "2", 1<<20, 1)
	b.scanFilms(t)
	x := b.withExtracts(t, nil, 0)
	f := b.fileOf(t, "Inkwell Harbor")
	if f.Fingerprint == nil || len(f.Attachments) != 3 {
		t.Fatalf("the file's detail: %+v", f)
	}
	fp, _ := scan.Fingerprint(filepath.Join(b.films, fontsFilm))
	if *f.Fingerprint != fp {
		t.Fatalf("fingerprint %q, the scan's %q", *f.Fingerprint, fp)
	}

	wantType := []string{"font/ttf", "font/otf", "application/octet-stream"}
	for round := 0; round < 2; round++ {
		for i, a := range f.Attachments {
			rec := b.call(t, "GET", attachmentURL(f, a.Idx), b.token, "", nil, nil)
			h := rec.Header()
			if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), atts[i]) {
				t.Fatalf("attachment %d, round %d: %d, %d bytes, equal %v", a.Idx, round, rec.Code, rec.Body.Len(),
					bytes.Equal(rec.Body.Bytes(), atts[i]))
			}
			if h.Get("Content-Type") != wantType[i] || h.Get("Cache-Control") != "private, max-age=31536000, immutable" ||
				h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Accept-Ranges") != "bytes" {
				t.Errorf("attachment %d (%s): headers %v", a.Idx, *a.MIME, h)
			}
		}
	}
	if x.Ran() != 1 {
		t.Errorf("ffmpeg ran %d times for six requests of three attachments", x.Ran())
	}
	// A media address takes a media token in the query, and no device's
	// token (D62), and a range.
	rec := b.call(t, "GET", attachmentURL(f, f.Attachments[0].Idx)+"&t="+b.mediaToken(t, b.token), "", "", nil, nil)
	if rec.Code != 200 || rec.Body.Len() != len(atts[0]) {
		t.Errorf("with a media token as ?t=: %d", rec.Code)
	}
	if rec := b.call(t, "GET", attachmentURL(f, f.Attachments[0].Idx)+"&t="+b.token, "", "", nil, nil); rec.Code != 401 {
		t.Errorf("with the device's token as ?t=: %d, want 401", rec.Code)
	}
	req := map[string]string{"Range": "bytes=100-199"}
	rec = b.callWith(t, attachmentURL(f, f.Attachments[1].Idx), req)
	if rec.Code != 206 || !bytes.Equal(rec.Body.Bytes(), atts[1][100:200]) {
		t.Errorf("a range: %d, %d bytes", rec.Code, rec.Body.Len())
	}

	for _, c := range []struct {
		target string
		token  string
		status int
		code   string
	}{
		{strings.Split(attachmentURL(f, f.Attachments[0].Idx), "?")[0], b.token, 400, "bad_request"},
		{strings.Replace(attachmentURL(f, f.Attachments[0].Idx), "fp=", "fp=1", 1), b.token, 404, "not_found"},
		{attachmentURL(f, 0), b.token, 404, "not_found"}, // the video
		{attachmentURL(f, 99), b.token, 404, "not_found"},
		{"/api/v1/files/99999/attachments/3?fp=" + *f.Fingerprint, b.token, 404, "not_found"},
		{attachmentURL(f, f.Attachments[0].Idx), "", 401, "unauthorized"},
	} {
		if rec := b.call(t, "GET", c.target, c.token, "", nil, nil); rec.Code != c.status || codeOf(rec) != c.code {
			t.Errorf("%s: %d %s, want %d %s", c.target, rec.Code, codeOf(rec), c.status, c.code)
		}
	}
	if x.Ran() != 1 {
		t.Errorf("ffmpeg ran %d times", x.Ran())
	}
}

// TestATextTrackIsFetchedAsASS: a file's text subtitle tracks, each
// written as ASS in one read of the file, with the file's own times less
// its start time, as a transcode's stream has them: an ASS track as the
// file holds it, a SubRip track and an MP4's mov_text converted. The
// Matroska file starts with its sound, AAC's priming 23 ms before its
// picture, so its events are 2 hundredths of a second later than its
// script says, as its picture is.
func TestATextTrackIsFetchedAsASS(t *testing.T) {
	b := newBrowse(t)
	makeFontsFilm(t, filepath.Join(b.films, fontsFilm), "8", 1<<10, 1)
	srt := filepath.Join(t.TempDir(), "lines.srt")
	os.WriteFile(srt, []byte("1\n00:00:01,500 --> 00:00:03,000\nA captioned invented line\n"), 0o644)
	captions := filepath.Join(b.films, movTextFilm)
	os.MkdirAll(filepath.Dir(captions), 0o755)
	tm.Make(t, captions, tm.Join(tm.Video("5"), tm.Tone("440", "5"),
		[]string{"-i", srt, "-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-c:a", "aac", "-c:s", "mov_text"})...)
	b.scanFilms(t)
	x := b.withExtracts(t, nil, 0)

	f := b.fileOf(t, "Inkwell Harbor")
	if len(f.Subtitles) != 2 || *f.Subtitles[0].Codec != "ass" || *f.Subtitles[1].Codec != "subrip" {
		t.Fatalf("subtitles %+v", f.Subtitles)
	}
	rec := b.call(t, "GET", subsURL(f, *f.Subtitles[0].Idx), b.token, "", nil, nil)
	body := strings.ReplaceAll(rec.Body.String(), "\r\n", "\n")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/x-ssa; charset=utf-8" ||
		rec.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Fatalf("the ASS track: %d %v", rec.Code, rec.Header())
	}
	// Copied: the file's own events and styles, at its times.
	for _, line := range []string{"Style: Default,Invented Sans,24,", "Dialogue: 0,0:00:01.02,0:00:03.02,Default,,0,0,0,,{\\b1}A styled invented line",
		"Dialogue: 0,0:00:05.02,0:00:07.02,Default,,0,0,0,,Another invented line"} {
		if !strings.Contains(body, line) {
			t.Errorf("the ASS track lacks %q:\n%s", line, body)
		}
	}
	rec = b.call(t, "GET", subsURL(f, *f.Subtitles[1].Idx), b.token, "", nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "[Events]") ||
		!strings.Contains(rec.Body.String(), "Dialogue: 0,0:00:02.02,0:00:04.02,Default,,0,0,0,,A plain invented line") {
		t.Errorf("the SubRip track as ASS: %d\n%s", rec.Code, rec.Body.String())
	}
	if x.Ran() != 1 {
		t.Errorf("ffmpeg ran %d times for the two tracks of one file", x.Ran())
	}
	// The address takes a media token, as every media call does, and no
	// device's token (D62).
	address := subsURL(f, *f.Subtitles[1].Idx)
	if got := b.call(t, "GET", address+"&t="+b.mediaToken(t, b.token), "", "", nil, nil); got.Code != 200 || got.Body.String() != rec.Body.String() {
		t.Errorf("the track with a media token as ?t=: %d", got.Code)
	}
	if got := b.call(t, "GET", address+"&t="+b.token, "", "", nil, nil); got.Code != 401 {
		t.Errorf("the track with the device's token as ?t=: %d, want 401", got.Code)
	}

	mp4 := b.fileOf(t, "Quiet Captions")
	if len(mp4.Subtitles) != 1 || *mp4.Subtitles[0].Codec != "mov_text" {
		t.Fatalf("the MP4's subtitles %+v", mp4.Subtitles)
	}
	rec = b.call(t, "GET", subsURL(mp4, *mp4.Subtitles[0].Idx), b.token, "", nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Dialogue: 0,0:00:01.50,0:00:03.00,Default,,0,0,0,,A captioned invented line") {
		t.Errorf("mov_text as ASS: %d\n%s", rec.Code, rec.Body.String())
	}

	for _, c := range []struct {
		target string
		status int
	}{
		{strings.Replace(subsURL(f, *f.Subtitles[0].Idx), ".ass", ".srt", 1), 404},
		{subsURL(f, 1), 404}, // the audio
		{subsURL(f, 99), 404},
		{strings.Split(subsURL(f, *f.Subtitles[0].Idx), "?")[0], 400},
	} {
		if rec := b.call(t, "GET", c.target, b.token, "", nil, nil); rec.Code != c.status {
			t.Errorf("%s: %d %s, want %d", c.target, rec.Code, codeOf(rec), c.status)
		}
	}
}

// TestAReplacedFileHasANewAddress: a file replaced by another at the same
// path has a new fingerprint, so new addresses for its fonts. The old ones
// answer 404, and the new ones the new file's fonts. A file replaced on
// disk and not scanned since is not extracted under the old address.
func TestAReplacedFileHasANewAddress(t *testing.T) {
	b := newBrowse(t)
	path := filepath.Join(b.films, fontsFilm)
	first := makeFontsFilm(t, path, "2", 1<<20, 1)
	b.scanFilms(t)
	b.withExtracts(t, nil, 0)
	old := b.fileOf(t, "Inkwell Harbor")
	if rec := b.call(t, "GET", attachmentURL(old, old.Attachments[0].Idx), b.token, "", nil, nil); rec.Code != 200 ||
		!bytes.Equal(rec.Body.Bytes(), first[0]) {
		t.Fatalf("before: %d", rec.Code)
	}

	// Replaced on disk, not scanned yet: the address is the old one, and
	// the file under it is not what was scanned, so nothing more is
	// extracted under it. What was extracted before, the fonts all in one
	// pass, stays under its address.
	second := makeFontsFilm(t, path, "2", 1<<19, 7)
	if rec := b.call(t, "GET", subsURL(old, *old.Subtitles[0].Idx), b.token, "", nil, nil); rec.Code != 404 ||
		codeOf(rec) != "not_found" {
		t.Errorf("a track of a file replaced and not scanned: %d %s", rec.Code, codeOf(rec))
	}
	if rec := b.call(t, "GET", attachmentURL(old, old.Attachments[1].Idx), b.token, "", nil, nil); rec.Code != 200 ||
		!bytes.Equal(rec.Body.Bytes(), first[1]) {
		t.Errorf("what was extracted before: %d", rec.Code)
	}

	b.scanFilms(t)
	now := b.fileOf(t, "Inkwell Harbor")
	if now.ID != old.ID || now.Fingerprint == nil || *now.Fingerprint == *old.Fingerprint {
		t.Fatalf("after the scan: id %d (was %d), fingerprint %v (was %s)", now.ID, old.ID, now.Fingerprint, *old.Fingerprint)
	}
	if attachmentURL(now, now.Attachments[0].Idx) == attachmentURL(old, old.Attachments[0].Idx) {
		t.Fatal("the same address")
	}
	if rec := b.call(t, "GET", attachmentURL(old, old.Attachments[0].Idx), b.token, "", nil, nil); rec.Code != 404 || codeOf(rec) != "not_found" {
		t.Errorf("the old address: %d %s", rec.Code, codeOf(rec))
	}
	if rec := b.call(t, "GET", attachmentURL(now, now.Attachments[0].Idx), b.token, "", nil, nil); rec.Code != 200 ||
		!bytes.Equal(rec.Body.Bytes(), second[0]) {
		t.Errorf("the new address: %d, %d bytes", rec.Code, rec.Body.Len())
	}
}

// TestExtractionWaitsForAPlaybackToStart: an extraction is background work
// that uses the disks, so it waits while a playback starts (D72). One that
// waits too long is answered busy, and the next request, once the gate is
// open, is served.
func TestExtractionWaitsForAPlaybackToStart(t *testing.T) {
	b := newBrowse(t)
	atts := makeFontsFilm(t, filepath.Join(b.films, fontsFilm), "2", 1<<16, 1)
	b.scanFilms(t)
	gate := tasks.NewGate()
	x := b.withExtracts(t, gate, 300*time.Millisecond)
	f := b.fileOf(t, "Inkwell Harbor")

	release := gate.Hold()
	rec := b.call(t, "GET", attachmentURL(f, f.Attachments[0].Idx), b.token, "", nil, nil)
	if rec.Code != 503 || codeOf(rec) != "busy" || rec.Header().Get("Retry-After") != "5" || x.Ran() != 0 {
		t.Fatalf("while a playback starts: %d %s, Retry-After %q, ffmpeg ran %d times", rec.Code, codeOf(rec), rec.Header().Get("Retry-After"), x.Ran())
	}

	// A request that waits is served once the gate opens within its wait.
	got := make(chan int, 1)
	go func() {
		rec := b.call(t, "GET", attachmentURL(f, f.Attachments[0].Idx), b.token, "", nil, nil)
		if !bytes.Equal(rec.Body.Bytes(), atts[0]) {
			got <- -rec.Code
			return
		}
		got <- rec.Code
	}()
	time.Sleep(100 * time.Millisecond)
	if x.Ran() != 0 {
		t.Fatal("ffmpeg ran while the gate was held")
	}
	release()
	if code := within(t, 10*time.Second, "the request after the gate opened", func() int { return <-got }); code != 200 {
		t.Errorf("after the gate opened: %d", code)
	}
}

// TestRequestsAtOnceShareOnePass: requests for one file's tracks that come
// together wait for one ffmpeg.
func TestRequestsAtOnceShareOnePass(t *testing.T) {
	b := newBrowse(t)
	makeFontsFilm(t, filepath.Join(b.films, fontsFilm), "4", 1<<10, 1)
	b.scanFilms(t)
	x := b.withExtracts(t, nil, 0)
	f := b.fileOf(t, "Inkwell Harbor")
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes <- b.call(t, "GET", subsURL(f, *f.Subtitles[i%2].Idx), b.token, "", nil, nil).Code
		}(i)
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != 200 {
			t.Errorf("a request: %d", c)
		}
	}
	if x.Ran() != 1 {
		t.Errorf("ffmpeg ran %d times for eight requests at once", x.Ran())
	}
}

// TestAWarmUpCarriesNoFonts: a warm-up of a file with 30 MB of fonts holds
// 4 MiB of its stream, whatever the prepare said of fonts, and the stream
// it hands over has no attachments (D67). Before, it held the fonts and
// 4 MiB more.
func TestAWarmUpCarriesNoFonts(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	makeFontsFilm(t, filepath.Join(b.films, fontsFilm), "60", 10<<20, 1)
	b.scanFilms(t)
	f := b.fileOf(t, "Inkwell Harbor")
	if f.AttachmentsBytes != 30<<20 {
		t.Fatalf("attachments_bytes %d", f.AttachmentsBytes)
	}
	a := b.prepareTranscode(t, b.token, f.ID, map[string]any{"mode": "transcode", "v": "h264", "fonts": true})
	if a.status != 200 {
		t.Fatalf("prepare: %+v", a)
	}
	var w *play.Warm
	b.warm.mu.Lock()
	for _, wu := range b.warm.by {
		w = wu.warm
		if wu.target.Fonts {
			t.Error("the warm-up's target has fonts")
		}
	}
	b.warm.mu.Unlock()
	waitUntil(t, "the warm-up's buffer is full", func() bool { return w.Held() })
	time.Sleep(200 * time.Millisecond)
	if n := w.Buffered(); n != play.WarmBuffer {
		t.Errorf("a warm-up of a file with 30 MB of fonts holds %d bytes, want %d", n, play.WarmBuffer)
	}
	if tr.Running() != 1 {
		t.Fatalf("running %d", tr.Running())
	}

	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(f.ID) + "/transcode.mkv?v=h264&fonts=false&ticket=" + a.ticket + "&t=" + b.mediaToken(t, b.token))
	if err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 1<<20)
	_, err = io.ReadFull(resp.Body, head)
	resp.Body.Close()
	if resp.StatusCode != 200 || err != nil || resp.Header.Get("X-Runnel-Warmed") != "true" {
		t.Fatalf("the claim: %d %v, warmed %q", resp.StatusCode, err, resp.Header.Get("X-Runnel-Warmed"))
	}
	_, ffprobe := tm.Tools(t)
	out := filepath.Join(t.TempDir(), "head.mkv")
	os.WriteFile(out, head, 0o644)
	got, _ := exec.Command(ffprobe, "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", out).Output()
	if s := strings.Join(strings.Fields(string(got)), ","); s != "video,audio,subtitle,subtitle" {
		t.Errorf("the warmed stream's streams: %s", s)
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
}
