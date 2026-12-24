// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/model"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

func TestMP4Codecs(t *testing.T) {
	level := func(n int) *int { return &n }
	for _, c := range []struct {
		s    model.Stream
		want string
	}{
		{model.Stream{Kind: "video", Codec: "h264", Profile: "High", Level: level(40)}, "avc1.640028"},
		{model.Stream{Kind: "video", Codec: "h264", Profile: "Constrained Baseline", Width: 640, Height: 360}, "avc1.42E01F"},
		{model.Stream{Kind: "video", Codec: "h264", Profile: "Main", Width: 1920, Height: 1080}, "avc1.4D4028"},
		{model.Stream{Kind: "video", Codec: "h264", Profile: "unheard of"}, ""},
		{model.Stream{Kind: "video", Codec: "hevc", Profile: "Main 10", Level: level(153), BitDepth: 10}, "hvc1.2.4.L153.B0"},
		{model.Stream{Kind: "video", Codec: "hevc", Profile: "Main", Width: 1280, Height: 720}, "hvc1.1.6.L93.B0"},
		{model.Stream{Kind: "video", Codec: "av1", Profile: "Main", Level: level(8), BitDepth: 10}, "av01.0.08M.10"},
		{model.Stream{Kind: "video", Codec: "vp9", Profile: "Profile 2", Width: 3840, Height: 2160, BitDepth: 10}, "vp09.02.50.10"},
		{model.Stream{Kind: "video", Codec: "mpeg2video", Profile: "Main"}, ""},
		{model.Stream{Kind: "audio", Codec: "aac", Profile: "LC"}, "mp4a.40.2"},
		{model.Stream{Kind: "audio", Codec: "aac", Profile: "HE-AAC"}, "mp4a.40.5"},
		{model.Stream{Kind: "audio", Codec: "aac_latm"}, ""},
		{model.Stream{Kind: "audio", Codec: "opus"}, "opus"},
		{model.Stream{Kind: "audio", Codec: "eac3"}, "ec-3"},
		{model.Stream{Kind: "audio", Codec: "dts"}, ""},
		{model.Stream{Kind: "audio", Codec: "mp2"}, ""},
		{model.Stream{Kind: "subtitle", Codec: "ass"}, ""},
	} {
		if got := MP4Codecs(c.s); got != c.want {
			t.Errorf("%+v: %q, want %q", c.s, got, c.want)
		}
	}
}

// pageChild runs ffmpeg for a stream made for a page and reads all of it.
func pageChild(t *testing.T, ffmpeg string, src Source, p PageStream) []byte {
	t.Helper()
	cmd := exec.Command(ffmpeg, PageArgs(src, p)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %v", PageArgs(src, p), err)
	}
	return out
}

// firstPacket is the time of the first packet of an MP4, by ffprobe, as
// shown and as decoded.
func firstPacket(t *testing.T, ffprobe string, mp4 []byte) (pts, dts float64) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.mp4")
	os.WriteFile(p, mp4, 0o600)
	out, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "packet=pts_time,dts_time", "-of", "csv=p=0", p).Output()
	if err != nil {
		t.Fatal(err)
	}
	a, b, _ := strings.Cut(strings.TrimRight(strings.SplitN(string(out), "\n", 2)[0], ",\r"), ",")
	pts, err1 := strconv.ParseFloat(a, 64)
	dts, err2 := strconv.ParseFloat(b, 64)
	if err1 != nil || err2 != nil {
		t.Fatalf("a packet %q", out[:min(80, len(out))])
	}
	return pts, dts
}

// TestAPagesStreamKeepsTheFilesTimes: the first frame of a video with
// B-frames is decoded before it is shown, before time 0 at the file's
// start. The stream keeps both times, offset, so that the picture does not
// run behind the sound.
func TestAPagesStreamKeepsTheFilesTimes(t *testing.T) {
	ffmpeg, ffprobe := tm.Tools(t)
	if !tm.HasEncoder(t, "libx264") {
		t.Skip("this ffmpeg has no libx264")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "v.mp4")
	tm.Make(t, path, "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=6", "-c:v", "libx264", "-preset", "medium",
		"-bf", "3", "-g", "50")
	src := Source{Path: path, Video: 0, Codec: "h264", Container: "mov"}
	mp4 := pageChild(t, ffmpeg, src, PageStream{})
	pts, dts := firstPacket(t, ffprobe, mp4)
	if pts < 9.999 || pts > 10.001 || dts >= pts || dts < 0 {
		t.Errorf("shown at %v, decoded at %v: want 10, offset, and the decoding before it", pts, dts)
	}
}

// TestPageStreamsOfEachCodec: the codecs a page is given are copied into
// fragmented MP4 that ffprobe reads, with its header named as the browser
// is asked, and its fragments' times followed.
func TestPageStreamsOfEachCodec(t *testing.T) {
	ffmpeg, _ := tm.Tools(t)
	dir := t.TempDir()
	for _, c := range []struct {
		name, encoder string
		args          []string
		video         bool
		container     string
		ext, codecs   string
	}{
		{"h264", "libx264", []string{"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p"}, true, "matroska", ".mkv", "avc1."},
		{"hevc", "libx265", []string{"-c:v", "libx265", "-x265-params", "log-level=error", "-pix_fmt", "yuv420p10le"}, true, "matroska", ".mkv", "hvc1.2."},
		{"vp9", "libvpx-vp9", []string{"-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8"}, true, "matroska", ".mkv", "vp09.00."},
		{"av1", "libsvtav1", []string{"-c:v", "libsvtav1", "-preset", "12"}, true, "matroska", ".mkv", "av01.0."},
		{"aac", "aac", []string{"-c:a", "aac"}, false, "matroska", ".mkv", "mp4a.40.2"},
		{"aac in a transport stream", "aac", []string{"-c:a", "aac"}, false, "mpegts", ".ts", "mp4a.40.2"},
		{"opus", "libopus", []string{"-c:a", "libopus"}, false, "matroska", ".mkv", "opus"},
		{"mp3", "libmp3lame", []string{"-c:a", "libmp3lame"}, false, "matroska", ".mkv", "mp3"},
		{"flac", "flac", []string{"-c:a", "flac"}, false, "matroska", ".mkv", "flac"},
		{"ac3", "ac3", []string{"-c:a", "ac3"}, false, "matroska", ".mkv", "ac-3"},
		{"eac3", "eac3", []string{"-c:a", "eac3"}, false, "matroska", ".mkv", "ec-3"},
	} {
		if !tm.HasEncoder(t, c.encoder) {
			t.Logf("%s: no encoder here", c.name)
			continue
		}
		path := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "-")+c.ext)
		in := []string{"-f", "lavfi", "-i", "sine=frequency=440:duration=4:sample_rate=48000"}
		if c.video {
			in = []string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=4", "-g", "25"}
		}
		tm.Make(t, path, slices.Concat(in, c.args)...)
		src := Source{Path: path, Video: 0, Codec: c.name, Container: c.container, Audio: []Sound{{Index: 0, Codec: strings.Fields(c.name)[0], Channels: 1}}}
		ps := PageStream{Audio: !c.video, Track: 0, StartMS: 2000}
		mp4 := pageChild(t, ffmpeg, src, ps)
		if !mp4Media(mp4) {
			t.Errorf("%s: no media", c.name)
		}
		if got := initCodecs(mp4); !strings.HasPrefix(got, c.codecs) {
			t.Errorf("%s: named %q, want %s…", c.name, got, c.codecs)
		}
		var clock mp4Clock
		var times []int64
		for rest := mp4; len(rest) > 0; rest = rest[min(len(rest), 7):] {
			clock.feed(rest[:min(len(rest), 7)], func(ms int64) { times = append(times, ms) })
		}
		// The times are the file's, without the offset: a stream from 2 s
		// starts there, or for a transport stream 5 s earlier, at 0.
		from := int64(2000)
		if c.container == "mpegts" {
			from = 0
		}
		if clock.broken || len(times) == 0 || times[0] < from-1100 || times[0] > from+100 || !slices.IsSorted(times) {
			t.Errorf("%s: fragments at %v (broken %v)", c.name, times, clock.broken)
		}
	}
}

// TestAACForAPageIsMixedDownTo51: more than six channels become 5.1, in a
// layout that says so.
func TestAACForAPageIsMixedDownTo51(t *testing.T) {
	ffmpeg, ffprobe := tm.Tools(t)
	path := filepath.Join(t.TempDir(), "s.mkv")
	tm.Make(t, path, "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-ac", "8", "-c:a", "flac")
	src := Source{Path: path, Container: "matroska", Audio: []Sound{{Index: 0, Codec: "flac", Channels: 8}}}
	mp4 := pageChild(t, ffmpeg, src, PageStream{Audio: true, Track: 0, AAC: true})
	p := filepath.Join(t.TempDir(), "s.mp4")
	os.WriteFile(p, mp4, 0o600)
	out, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "stream=channels,channel_layout", "-of", "csv=p=0", p).Output()
	if err != nil || strings.TrimSpace(string(out)) != "6,5.1" {
		t.Errorf("%q, %v", out, err)
	}
}

// TestAPagesCopyRunsWithoutASlot: Page starts a child that holds no place,
// and its output reads to the file's end.
func TestAPagesCopyRunsWithoutASlot(t *testing.T) {
	ffmpeg, _ := tm.Tools(t)
	path := filepath.Join(t.TempDir(), "s.mkv")
	tm.Make(t, path, "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", "aac")
	tr := NewTranscoder(TranscoderConfig{FFmpeg: ffmpeg, Slots: 1}, nil)
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := tr.Page(ctx, Source{Path: path, Audio: []Sound{{Index: 0, Codec: "aac", Channels: 1}}}, PageStream{Audio: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if tr.Running() != 0 || !c.Slotless() || !strings.HasPrefix(c.Codecs(), "mp4a.40.2") {
		t.Errorf("running %d, slotless %v, codecs %q", tr.Running(), c.Slotless(), c.Codecs())
	}
	if err := c.Relay(io.Discard, func() error { return nil }); err != nil {
		t.Error(err)
	}
	if _, err := tr.Page(ctx, Source{Path: filepath.Join(t.TempDir(), "none.mkv")}, PageStream{Audio: true}); err == nil {
		t.Error("a file that is not there started")
	}
}
