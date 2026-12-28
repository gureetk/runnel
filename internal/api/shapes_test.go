// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/play"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// The transcode command on files that are not plain Matroska, through the
// server, on a generated library (docs/05-playback.md, section 4.1).

const (
	phoneFilm     = "Upright Phone (2022)/Upright Phone (2022).mov"
	broadcastFilm = "Night Broadcast (1998)/Night Broadcast (1998).ts"
	cameraFilm    = "Harbor Captions (2017)/Harbor Captions (2017).mp4"
	coverFilm     = "Tagged Reel (2016)/Tagged Reel (2016).m4v"
)

// newShapes is the browse fixture with a phone's video, a broadcast's
// interlaced recording, a camera's MP4 that starts 10 s in with its lines
// as timed text and as TTML, and an MP4 whose cover is its first stream,
// scanned and probed; and a transcoder on this ffmpeg that encodes H.264
// in software.
func newShapes(t *testing.T) *browse {
	t.Helper()
	b := newBrowse(t)
	ffmpeg, _ := tm.Tools(t)
	if !tm.HasEncoder(t, "libx264") {
		t.Skip("this ffmpeg has no libx264")
	}
	at := func(rel string) string {
		p := filepath.Join(b.films, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tm.Phone(t, at(phoneFilm), "3")
	tm.Interlaced(t, at(broadcastFilm), "4")
	srt := filepath.Join(t.TempDir(), "lines.srt")
	os.WriteFile(srt, []byte("1\n00:00:02,000 --> 00:00:03,500\nAn invented line\n\n2\n00:00:05,000 --> 00:00:06,000\n<i>A second</i> invented line\n"), 0o644)
	tm.Camera(t, at(cameraFilm), "8", "10", srt)
	tm.CoverFirst(t, at(coverFilm), "3")
	b.scanFilms(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := &fakeEncoders{res: softwareH264}
	b.encoders = f
	tr := play.NewTranscoder(play.TranscoderConfig{FFmpeg: ffmpeg, Slots: 1, Log: logger}, f)
	t.Cleanup(tr.Close)
	b.transcodes = tr
	return b
}

// transcodeAll reads a transcode to its end into a file.
func (b *browse) transcodeAll(t *testing.T, base string, fileID int64, query string) string {
	t.Helper()
	resp, err := http.Get(base + "/api/v1/files/" + idStr(fileID) + "/transcode.mkv?" + query + "&t=" + b.mediaToken(t, b.token))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || err != nil {
		t.Fatalf("file %d, %s: %d %v %.300s", fileID, query, resp.StatusCode, err, body)
	}
	out := filepath.Join(t.TempDir(), "out.mkv")
	if err := os.WriteFile(out, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

// probed is what ffprobe says of a stream.
type probed struct {
	Index      int    `json:"index"`
	Type       string `json:"codec_type"`
	Codec      string `json:"codec_name"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	FieldOrder string `json:"field_order"`
	Rate       string `json:"r_frame_rate"`
	Frames     string `json:"nb_read_frames"`
	SideData   []struct {
		Type string `json:"side_data_type"`
	} `json:"side_data_list"`
	Disposition map[string]int    `json:"disposition"`
	Tags        map[string]string `json:"tags"`
}

// ffprobed runs ffprobe on a file with args and decodes what it prints.
func ffprobed(t *testing.T, path string, out any, args ...string) {
	t.Helper()
	_, ffprobe := tm.Tools(t)
	b, err := exec.Command(ffprobe, append(append([]string{"-v", "error", "-of", "json"}, args...), path)...).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
}

func streamsOf(t *testing.T, path string, args ...string) []probed {
	t.Helper()
	var v struct {
		Streams []probed `json:"streams"`
	}
	ffprobed(t, path, &v, append([]string{"-show_streams"}, args...)...)
	return v.Streams
}

// packetTimes are the times of a file's packets of one kind of stream, in
// seconds.
func packetTimes(t *testing.T, path, kind string) []float64 {
	t.Helper()
	var v struct {
		Packets []struct {
			PTS string `json:"pts_time"`
		} `json:"packets"`
	}
	ffprobed(t, path, &v, "-select_streams", kind, "-show_entries", "packet=pts_time")
	var times []float64
	for _, p := range v.Packets {
		if f, err := strconv.ParseFloat(p.PTS, 64); err == nil {
			times = append(times, f)
		}
	}
	return times
}

// firstPicture is a file's first picture as ffmpeg shows it, turned as its
// display matrix says, written as a PNG of size w×h.
func firstPicture(t *testing.T, path string, w, h int) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "first.png")
	tm.Make(t, out, "-i", path, "-frames:v", "1", "-vf", "scale="+strconv.Itoa(w)+":"+strconv.Itoa(h))
	return out
}

// psnr is the peak signal-to-noise ratio of two pictures of one size, in
// dB.
func psnr(t *testing.T, a, b string) float64 {
	t.Helper()
	ffmpeg, _ := tm.Tools(t)
	out, _ := exec.Command(ffmpeg, "-hide_banner", "-nostdin", "-i", a, "-i", b, "-lavfi", "psnr", "-f", "null", "-").CombinedOutput()
	m := regexp.MustCompile(`average:(inf|[0-9.]+)`).FindStringSubmatch(string(out))
	if m == nil {
		t.Fatalf("psnr: %s", out)
	}
	if m[1] == "inf" {
		return math.Inf(1)
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	return f
}

// TestAPhonesVideoComesOutUpright: a phone's video, coded on its side with
// a display matrix that turns it, is transcoded upright: portrait, the
// picture ffmpeg shows for the file, and with no turn left in the stream
// for a player to make again. max_h counts the height as shown.
func TestAPhonesVideoComesOutUpright(t *testing.T) {
	b := newShapes(t)
	srv := streamServer(b.Handler())
	defer srv.Close()
	f := b.fileOf(t, "Upright Phone")
	d, err := b.db.FileDetailOf(context.Background(), f.ID, db.AllAccess())
	if err != nil || d.Streams[0].Rotation != 90 || d.Streams[0].Width != 640 {
		t.Fatalf("the probe: %v %+v", err, d.Streams)
	}
	out := b.transcodeAll(t, srv.URL, f.ID, "v=h264")
	v := streamsOf(t, out, "-select_streams", "v")
	if len(v) != 1 || v[0].Width != 360 || v[0].Height != 640 || len(v[0].SideData) != 0 {
		t.Fatalf("the stream's video: %+v", v)
	}
	// The picture ffmpeg shows for the file, and not the one turned the
	// other way, which has the same size.
	shown := firstPicture(t, filepath.Join(b.films, phoneFilm), 360, 640)
	if db := psnr(t, firstPicture(t, out, 360, 640), shown); db < 30 {
		t.Errorf("the stream's first picture is %.1f dB from the file's as ffmpeg shows it", db)
	}
	wrong := filepath.Join(t.TempDir(), "wrong.png")
	tm.Make(t, wrong, "-i", shown, "-vf", "hflip,vflip")
	if db := psnr(t, firstPicture(t, out, 360, 640), wrong); db > 20 {
		t.Errorf("the stream's first picture is %.1f dB from the file's turned the wrong way", db)
	}

	// Taller than 480 as shown, though not as coded.
	out = b.transcodeAll(t, srv.URL, f.ID, "v=h264&max_h=480")
	if v := streamsOf(t, out, "-select_streams", "v"); len(v) != 1 || v[0].Width != 270 || v[0].Height != 480 {
		t.Errorf("max_h=480: %+v", v)
	}
}

// idet is what ffmpeg's detector of interlacing finds in a file's frames:
// top field first, bottom field first, progressive.
func idet(t *testing.T, path string) (tff, bff, progressive int) {
	t.Helper()
	ffmpeg, _ := tm.Tools(t)
	said, _ := exec.Command(ffmpeg, "-hide_banner", "-nostdin", "-i", path, "-map", "0:v", "-vf", "idet", "-f", "null", "-").CombinedOutput()
	all := regexp.MustCompile(`Multi frame detection: TFF: *(\d+) BFF: *(\d+) Progressive: *(\d+)`).FindAllStringSubmatch(string(said), -1)
	if all == nil {
		t.Fatalf("idet: %s", said)
	}
	m := all[len(all)-1]
	tff, _ = strconv.Atoi(m[1])
	bff, _ = strconv.Atoi(m[2])
	progressive, _ = strconv.Atoi(m[3])
	return tff, bff, progressive
}

// TestAnInterlacedRecordingComesOutProgressive: a broadcast's interlaced
// recording, its fields a 50th of a second apart, is deinterlaced: a
// picture for each of its frames, at its own rate, which ffprobe and
// ffmpeg's detector of interlacing find progressive, where the file's own
// are found interlaced, top field first. Its transport stream starts past
// 0, and the stream's times count from the file's start.
func TestAnInterlacedRecordingComesOutProgressive(t *testing.T) {
	b := newShapes(t)
	srv := streamServer(b.Handler())
	defer srv.Close()
	f := b.fileOf(t, "Night Broadcast")
	d, err := b.db.FileDetailOf(context.Background(), f.ID, db.AllAccess())
	if err != nil || d.Streams[0].FieldOrder != "tt" || d.StartMS < 1000 {
		t.Fatalf("the probe: %v, start %d ms, %+v", err, d.StartMS, d.Streams)
	}
	if tff, _, progressive := idet(t, filepath.Join(b.films, broadcastFilm)); tff < 90 || progressive > 0 {
		t.Fatalf("the file: %d frames top field first, %d progressive", tff, progressive)
	}
	out := b.transcodeAll(t, srv.URL, f.ID, "v=h264")
	v := streamsOf(t, out, "-select_streams", "v", "-count_frames")
	if len(v) != 1 || v[0].FieldOrder != "progressive" || v[0].Rate != "25/1" || v[0].Frames != "100" {
		t.Fatalf("the stream's video: %+v", v)
	}
	if tff, bff, progressive := idet(t, out); progressive < 9*(tff+bff) {
		t.Errorf("the stream: %d frames top field first, %d bottom field first, %d progressive", tff, bff, progressive)
	}
	if first := packetTimes(t, out, "v"); len(first) == 0 || first[0] > 0.1 {
		t.Errorf("the first picture is at %v s, not at the file's start", first[:min(len(first), 1)])
	}
}

// TestAnMP4sTimedTextComesIn: a camera's MP4 with its lines as timed text
// and as TTML. The timed text comes in as SubRip, its lines with their
// italics; the TTML, which Matroska cannot hold, is left out, and the
// detail says which a transcode carries.
func TestAnMP4sTimedTextComesIn(t *testing.T) {
	b := newShapes(t)
	srv := streamServer(b.Handler())
	defer srv.Close()
	f := b.fileOf(t, "Harbor Captions")
	if len(f.Subtitles) != 2 || *f.Subtitles[0].Codec != "mov_text" || *f.Subtitles[1].Codec != "ttml" ||
		!f.Subtitles[0].InTranscode || f.Subtitles[1].InTranscode {
		t.Fatalf("the detail's subtitles: %+v", f.Subtitles)
	}
	out := b.transcodeAll(t, srv.URL, f.ID, "v=h264")
	var kinds []string
	for _, s := range streamsOf(t, out) {
		kinds = append(kinds, s.Type+":"+s.Codec+":"+s.Tags["language"])
	}
	if got := strings.Join(kinds, ","); got != "video:h264:,audio:aac:,subtitle:subrip:eng" {
		t.Fatalf("the stream's streams: %s", got)
	}
	ffmpeg, _ := tm.Tools(t)
	srt, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-i", out, "-map", "0:s", "-f", "srt", "-").Output()
	if err != nil || !strings.Contains(string(srt), "An invented line") || !strings.Contains(string(srt), "<i>A second</i> invented line") {
		t.Errorf("the stream's lines: %v\n%s", err, srt)
	}

	out = b.transcodeAll(t, srv.URL, f.ID, "v=h264&subs=none")
	if s := streamsOf(t, out, "-select_streams", "s"); len(s) != 0 {
		t.Errorf("subs=none: %+v", s)
	}
}

// TestAFileThatStartsLateIsSoughtFromItsStart: a camera's MP4 whose times
// start at 10 s. start_ms counts from the file's start, and so do the
// stream's times: an exact seek to 4 s gives its first picture at 4 s, not
// at 14, and a line 5 s after the picture's start is at 5 s in the stream,
// as in the file's subtitle track as ASS (docs/04-api.md, section 7.9).
func TestAFileThatStartsLateIsSoughtFromItsStart(t *testing.T) {
	b := newShapes(t)
	b.withExtracts(t, nil, 0)
	srv := streamServer(b.Handler())
	defer srv.Close()
	f := b.fileOf(t, "Harbor Captions")
	d, err := b.db.FileDetailOf(context.Background(), f.ID, db.AllAccess())
	if err != nil || d.StartMS < 9900 || d.StartMS > 10000 {
		t.Fatalf("the probe: %v, start %d ms", err, d.StartMS)
	}
	// The file's start is its audio's, AAC's priming before the picture.
	picture := float64(10000-d.StartMS) / 1000

	out := b.transcodeAll(t, srv.URL, f.ID, "v=h264&start_ms=4000&seek=exact")
	if first := packetTimes(t, out, "v"); len(first) == 0 || first[0] < 4 || first[0] > 4+picture+0.05 {
		t.Errorf("an exact seek to 4 s: the first picture at %v s", first[:min(len(first), 1)])
	}
	// The sound is copied, from the keyframe before: at most a second
	// before.
	if first := packetTimes(t, out, "a"); len(first) == 0 || first[0] < 3 || first[0] > 4.1 {
		t.Errorf("an exact seek to 4 s: the first sound at %v s", first[:min(len(first), 1)])
	}
	var line float64
	for _, at := range packetTimes(t, out, "s") {
		if at > 4 {
			line = at
			break
		}
	}
	if want := 5 + picture; math.Abs(line-want) > 0.011 {
		t.Errorf("the second line is at %.3f s in the stream, want %.3f", line, want)
	}

	out = b.transcodeAll(t, srv.URL, f.ID, "v=h264&start_ms=4000")
	if first := packetTimes(t, out, "v"); len(first) == 0 || first[0] < 3 || first[0] > 4+picture+0.05 {
		t.Errorf("a key seek to 4 s, a keyframe each second: the first picture at %v s", first[:min(len(first), 1)])
	}

	rec := b.call(t, "GET", subsURL(f, *f.Subtitles[0].Idx), b.token, "", nil, nil)
	m := regexp.MustCompile(`Dialogue: 0,0:00:(\d\d\.\d\d),[^\n]*A second`).FindStringSubmatch(rec.Body.String())
	if rec.Code != 200 || m == nil {
		t.Fatalf("the track as ASS: %d %s", rec.Code, rec.Body.String())
	}
	if at, _ := strconv.ParseFloat(m[1], 64); math.Abs(at-line) > 0.011 {
		t.Errorf("the line is at %s s as ASS and at %.3f s in the stream", m[1], line)
	}
}

// TestTheProbesVideoIsTheOneTranscoded: an MP4 whose tags come before its
// tracks has its cover as its first stream, which is ffmpeg's 0:v:0. The
// stream is the file's video, the probe's, and not one picture of the
// cover.
func TestTheProbesVideoIsTheOneTranscoded(t *testing.T) {
	b := newShapes(t)
	srv := streamServer(b.Handler())
	defer srv.Close()
	f := b.fileOf(t, "Tagged Reel")
	whole := streamsOf(t, filepath.Join(b.films, coverFilm))
	if len(whole) != 3 || whole[0].Codec != "mjpeg" || whole[0].Disposition["attached_pic"] != 1 {
		t.Fatalf("the file's first stream is not its cover: %+v", whole)
	}
	if f.Video == nil || f.Video.Idx != 1 {
		t.Fatalf("the probe's video: %+v", f.Video)
	}
	out := b.transcodeAll(t, srv.URL, f.ID, "v=h264")
	if v := streamsOf(t, out, "-select_streams", "v", "-count_frames"); len(v) != 1 || v[0].Width != 640 || v[0].Height != 360 || v[0].Frames != "90" {
		t.Errorf("the stream's video: %+v", v)
	}
}
