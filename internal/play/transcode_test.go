// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/testmedia"
)

// caps is a fixed check result.
type caps struct {
	rows   []Row
	device string
}

func (c caps) Last() Result       { return Result{CheckedAt: time.Now(), Rows: c.rows} }
func (c caps) Hardware() Hardware { return Hardware{Device: c.device} }

var softwareOnly = caps{rows: []Row{{V: "h264", Depth: 8, How: "software", Encoder: "libx264", Works: true}}}

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// film makes a 20-second film with a picture and a tone, once per test.
func film(t *testing.T) Source {
	t.Helper()
	ffmpeg, _ := testmedia.Tools(t)
	_ = ffmpeg
	if !testmedia.HasEncoder(t, "libx264") {
		t.Skip("this ffmpeg has no libx264")
	}
	path := filepath.Join(t.TempDir(), "Invented Film (2022).mkv")
	testmedia.Make(t, path, testmedia.Join(
		[]string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=20"}, testmedia.Tone("440", "20"),
		[]string{"-map", "0", "-map", "1", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "aac"})...)
	return Source{Path: path, Codec: "h264", Profile: "High", Depth: 8, Height: 180}
}

func newTranscoder(t *testing.T, c Capabilities, slots int) (*Transcoder, *logBuf) {
	t.Helper()
	ffmpeg, _ := testmedia.Tools(t)
	logs := &logBuf{}
	tr := NewTranscoder(TranscoderConfig{FFmpeg: ffmpeg, Slots: slots, Log: slog.New(slog.NewTextHandler(logs, nil))}, c)
	t.Cleanup(tr.Close)
	return tr, logs
}

var h264 = Target{V: "h264", Depth: 8, Audio: AllAudio, Subs: true, Fonts: true}

func gone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func TestATranscodeStreamsToTheEnd(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	if c.Encoder != "libx264" || c.Rung != Software || tr.Running() != 1 {
		t.Fatalf("encoder %s, rung %v, running %d", c.Encoder, c.Rung, tr.Running())
	}
	var out bytes.Buffer
	flushes := 0
	if err := c.Relay(&out, func() error { flushes++; return nil }); err != nil {
		t.Fatal(err)
	}
	c.Stop()
	if !bytes.HasPrefix(out.Bytes(), []byte{0x1a, 0x45, 0xdf, 0xa3}) || out.Len() < 100<<10 || flushes < 2 {
		t.Fatalf("%d bytes, %d flushes", out.Len(), flushes)
	}
	if tr.Running() != 0 {
		t.Errorf("running %d after the end", tr.Running())
	}
	c.Stop() // again: nothing
}

// TestSlots: a second transcode while the one slot is held is refused,
// and the slot comes back when the first stops.
func TestSlots(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	first, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Start(context.Background(), src, h264); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("a second: %v", err)
	}
	first.Stop()
	second, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatalf("after the first stopped: %v", err)
	}
	second.Stop()
}

// TestStopKillsAtOnce: ffmpeg blocked on a full pipe, as when a client
// stops reading, is gone as soon as Stop returns (rule 12).
func TestStopKillsAtOnce(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	for i := 0; i < 5; i++ {
		c, err := tr.Start(context.Background(), src, h264)
		if err != nil {
			t.Fatal(err)
		}
		pid := c.PID()
		time.Sleep(100 * time.Millisecond) // ffmpeg fills the pipe and blocks
		start := time.Now()
		c.Stop()
		if took := time.Since(start); took > time.Second || !gone(pid) {
			t.Fatalf("try %d: ffmpeg %d still there %v after Stop began", i, pid, took)
		}
	}
}

// TestTheLadder: a GPU that fails moves the transcode down to software,
// and the next transcode of the same kind starts there.
func TestTheLadder(t *testing.T) {
	src := film(t)
	gpu := caps{device: "/dev/null", rows: append([]Row{{V: "h264", Depth: 8, How: "hardware", Encoder: "h264_vaapi", Works: true}}, softwareOnly.rows...)}
	tr, logs := newTranscoder(t, gpu, 1)
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	c.Stop()
	if c.Rung != Software {
		t.Fatalf("rung %v", c.Rung)
	}
	if n := strings.Count(logs.String(), "a transcode failed before its first output"); n != 2 {
		t.Fatalf("%d rungs failed, want 2:\n%s", n, logs)
	}
	c, err = tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	c.Stop()
	if n := strings.Count(logs.String(), "a transcode failed before its first output"); n != 2 || c.Rung != Software {
		t.Errorf("the second transcode tried again: %d failures, rung %v", n, c.Rung)
	}
	// Another target keeps its own ladder: HEVC has no software rung, and
	// both hardware rungs fail. With no rung below that worked, neither is
	// blamed, so the next request tries both again.
	gpu.rows = append(gpu.rows, Row{V: "hevc", Depth: 8, How: "hardware", Encoder: "hevc_vaapi", Works: true})
	tr2, logs2 := newTranscoder(t, gpu, 1)
	var failed *FailedError
	for i := 1; i <= 2; i++ {
		if _, err := tr2.Start(context.Background(), src, Target{V: "hevc", Depth: 8, Audio: AllAudio}); !errors.As(err, &failed) || failed.Message == "" {
			t.Fatalf("HEVC on a GPU that fails, try %d: %v", i, err)
		}
		if n := strings.Count(logs2.String(), "a transcode failed before its first output"); n != 2*i {
			t.Errorf("try %d: %d rungs tried, want %d", i, n, 2*i)
		}
	}
	if tr2.Running() != 0 || len(tr2.Failures()) != 0 {
		t.Errorf("running %d, remembered %+v", tr2.Running(), tr2.Failures())
	}
	if _, err := tr2.Start(context.Background(), src, Target{V: "hevc", Depth: 10}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("a target the check found nothing for: %v", err)
	}
}

// gpuThatFails is a check that found the GPU encoding H.264, on a render
// device that is not one: both hardware rungs fail, and software works.
var gpuThatFails = caps{device: "/dev/null", rows: append([]Row{{V: "h264", Depth: 8, How: "hardware", Encoder: "h264_vaapi", Works: true}},
	softwareOnly.rows...)}

// TestAFileThatIsNotThereBlamesNoRung: ffmpeg that cannot open its input
// blames the file. A healthy file of the same codec, profile and depth
// then plays, on a ladder of one rung and on one of three.
func TestAFileThatIsNotThereBlamesNoRung(t *testing.T) {
	src := film(t)
	gone := src
	gone.Path = filepath.Join(t.TempDir(), "Moved Away (2021).mkv")
	unreadable := src
	unreadable.Path = filepath.Join(t.TempDir(), "Not A Film (2021).mkv")
	if err := os.WriteFile(unreadable.Path, []byte("not Matroska at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		caps caps
		rung Rung
	}{{"software only", softwareOnly, Software}, {"a GPU", gpuThatFails, Software}} {
		tr, logs := newTranscoder(t, c.caps, 1)
		var input *InputError
		if _, err := tr.Start(context.Background(), gone, h264); !errors.As(err, &input) || !input.Missing ||
			!strings.Contains(input.Message, "No such file or directory") {
			t.Fatalf("%s: a file that is not there: %v", c.name, err)
		}
		if _, err := tr.Start(context.Background(), unreadable, h264); !errors.As(err, &input) || input.Missing ||
			!strings.Contains(input.Message, "Invalid data") {
			t.Fatalf("%s: a file ffmpeg cannot read: %v", c.name, err)
		}
		if len(tr.Failures()) != 0 || tr.Running() != 0 || strings.Contains(logs.String(), "a transcode failed before its first output") {
			t.Fatalf("%s: remembered %+v, running %d, log:\n%s", c.name, tr.Failures(), tr.Running(), logs)
		}
		child, err := tr.Start(context.Background(), src, h264)
		if err != nil {
			t.Fatalf("%s: the healthy file: %v", c.name, err)
		}
		child.Stop()
		if child.Rung != c.rung {
			t.Errorf("%s: rung %v", c.name, child.Rung)
		}
	}
}

// TestAFailureLastsTenMinutes on the transcoder's clock.
func TestAFailureLastsTenMinutes(t *testing.T) {
	src := film(t)
	tr, logs := newTranscoder(t, gpuThatFails, 1)
	now := time.Now()
	var mu sync.Mutex
	tr.failures.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	tried := func() int { return strings.Count(logs.String(), "a transcode failed before its first output") }
	play := func() {
		t.Helper()
		c, err := tr.Start(context.Background(), src, h264)
		if err != nil {
			t.Fatal(err)
		}
		c.Stop()
	}
	play()
	if tried() != 2 || len(tr.Failures()) != 2 {
		t.Fatalf("%d rungs failed, %d remembered", tried(), len(tr.Failures()))
	}
	advance(10*time.Minute - time.Second)
	play()
	if tried() != 2 {
		t.Errorf("before ten minutes, the hardware rungs were tried again")
	}
	advance(time.Second)
	if len(tr.Failures()) != 0 {
		t.Errorf("ten minutes on, still remembered: %+v", tr.Failures())
	}
	play()
	if tried() != 4 {
		t.Errorf("after ten minutes: %d rungs failed in all, want 4", tried())
	}
	tr.ClearFailures()
	play()
	if tried() != 6 {
		t.Errorf("after ClearFailures: %d rungs failed in all, want 6", tried())
	}
}

// TestTheLastRungIsNeverRemembered: a file that fails on every rung for
// its own reason, here an audio stream it does not have, blames none, and
// the next request tries every rung again.
func TestTheLastRungIsNeverRemembered(t *testing.T) {
	src := film(t)
	noSuchAudio := h264
	noSuchAudio.Audio = 7
	for _, c := range []struct {
		name  string
		caps  caps
		rungs int
	}{{"software only", softwareOnly, 1}, {"a GPU", gpuThatFails, 3}} {
		tr, logs := newTranscoder(t, c.caps, 1)
		var failed *FailedError
		for i := 1; i <= 2; i++ {
			if _, err := tr.Start(context.Background(), src, noSuchAudio); !errors.As(err, &failed) {
				t.Fatalf("%s, try %d: %v", c.name, i, err)
			}
			if n := strings.Count(logs.String(), "a transcode failed before its first output"); n != c.rungs*i {
				t.Errorf("%s, try %d: %d rungs tried, want %d", c.name, i, n, c.rungs*i)
			}
		}
		if failed.Message == "" || len(tr.Failures()) != 0 || tr.Running() != 0 {
			t.Errorf("%s: %q, remembered %+v, running %d", c.name, failed.Message, tr.Failures(), tr.Running())
		}
		// The same kind of source, with a target it can take: every rung
		// is still open to it.
		child, err := tr.Start(context.Background(), src, h264)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		child.Stop()
	}
}

// TestARungThatGivesNoOutputIsKilled: ffmpeg stalls before its first
// output, here on an input served over HTTP that does not answer its first
// request, as a disk or a GPU that hangs would hold it. The rung is killed
// when its time is up and the ladder goes on, in the same slot.
func TestARungThatGivesNoOutputIsKilled(t *testing.T) {
	src := film(t)
	if tr := NewTranscoder(TranscoderConfig{}, softwareOnly); tr.firstOutput != 10*time.Second {
		t.Errorf("the default limit is %v", tr.firstOutput)
	}
	var mu sync.Mutex
	requests := 0
	stalled := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		n := requests
		mu.Unlock()
		if n == 1 {
			<-r.Context().Done() // until ffmpeg is gone
			close(stalled)
			return
		}
		http.ServeFile(w, r, src.Path)
	}))
	defer srv.Close()
	remote := src
	remote.Path = srv.URL + "/film.mkv"

	tr, logs := newTranscoder(t, gpuThatFails, 1)
	tr.firstOutput = time.Second
	start := time.Now()
	c, err := tr.Start(context.Background(), remote, h264)
	took := time.Since(start)
	if err != nil {
		t.Fatalf("%v\n%s", err, logs)
	}
	defer c.Stop()
	if c.Rung != Software || took < time.Second || took > 8*time.Second || tr.Running() != 1 {
		t.Fatalf("rung %v after %v, running %d", c.Rung, took, tr.Running())
	}
	select {
	case <-stalled:
	case <-time.After(5 * time.Second):
		t.Fatal("the stalled ffmpeg still holds its request")
	}
	if n := ffmpegsOf(remote.Path); n != 1 {
		t.Errorf("%d ffmpeg children of this input, want the one that plays", n)
	}
	got := tr.Failures()
	if len(got) != 2 || got[0].Rung != HardwareBoth || got[0].Error != "ffmpeg wrote no media in 1s, and was killed" ||
		got[1].Rung != HardwareEncode {
		t.Errorf("remembered %+v", got)
	}
	var out bytes.Buffer
	if err := c.Relay(&out, func() error { return nil }); err != nil || !bytes.HasPrefix(out.Bytes(), []byte{0x1a, 0x45, 0xdf, 0xa3}) || out.Len() < 100<<10 {
		t.Errorf("%d bytes, %v", out.Len(), err)
	}
}

// ffmpegsOf counts the processes whose command line holds s.
func ffmpegsOf(s string) int {
	n := 0
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		b, err := os.ReadFile("/proc/" + d.Name() + "/cmdline")
		if err == nil && bytes.Contains(b, []byte(s)) && bytes.Contains(b, []byte("pipe:1")) {
			n++
		}
	}
	return n
}

func TestTheMemoryLimit(t *testing.T) {
	src := film(t)
	ffmpeg, _ := testmedia.Tools(t)
	logs := &logBuf{}
	tr := NewTranscoder(TranscoderConfig{FFmpeg: ffmpeg, Slots: 1, Log: slog.New(slog.NewTextHandler(logs, nil))}, softwareOnly)
	tr.rssEvery = 20 * time.Millisecond
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	// Under way, the limit drops below what ffmpeg holds: the stream ends,
	// and says why.
	tr.maxRSS.Store(4 << 20)
	done := make(chan error, 1)
	go func() { done <- c.Relay(io.Discard, func() error { return nil }) }()
	select {
	case err := <-done:
		if EndOf(err) != EndMemory {
			t.Errorf("the stream ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not end")
	}
	c.Stop()
	if !strings.Contains(logs.String(), "ffmpeg went past its memory limit and was killed") || c.RSS() <= 4<<20 {
		t.Errorf("rss %d, log:\n%s", c.RSS(), logs)
	}

	// Past the limit before its first output: the rung is not blamed, so
	// the next transcode tries it again.
	logs2 := &logBuf{}
	tr2 := NewTranscoder(TranscoderConfig{FFmpeg: ffmpeg, Slots: 1, MaxRSS: 1 << 20, Log: slog.New(slog.NewTextHandler(logs2, nil))}, softwareOnly)
	defer tr2.Close()
	tr2.rssEvery = 5 * time.Millisecond
	var failed *FailedError
	if _, err := tr2.Start(context.Background(), src, h264); !errors.As(err, &failed) || failed.Message != "ffmpeg went past its memory limit" {
		t.Fatalf("%v", err)
	}
	if strings.Contains(logs2.String(), "a transcode failed before its first output") || tr2.Running() != 0 {
		t.Errorf("running %d, log:\n%s", tr2.Running(), logs2)
	}
	tr2.maxRSS.Store(DefaultMaxRSS)
	c, err = tr2.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatalf("with the limit back: %v", err)
	}
	c.Stop()
}

// TestAClientThatGoesFirst: a context that ends before ffmpeg's first
// output stops it, and frees the slot.
func TestAClientThatGoesFirst(t *testing.T) {
	dir := t.TempDir()
	slow := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tr := NewTranscoder(TranscoderConfig{FFmpeg: slow, Slots: 1}, softwareOnly)
	defer tr.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := tr.Start(ctx, Source{Path: "/nowhere.mkv"}, h264); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
	if took := time.Since(start); took > 2*time.Second || tr.Running() != 0 {
		t.Errorf("took %v, running %d", took, tr.Running())
	}
}

func TestCloseKillsEveryChild(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 2)
	var pids []int
	var children []*Child
	for i := 0; i < 2; i++ {
		c, err := tr.Start(context.Background(), src, h264)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, c.PID())
		children = append(children, c)
	}
	tr.Close()
	for _, pid := range pids {
		if !gone(pid) {
			t.Errorf("ffmpeg %d outlived Close", pid)
		}
	}
	for _, c := range children {
		c.Stop()
	}
	if _, err := tr.Start(context.Background(), src, h264); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

// movText makes an MP4 with a picture, a tone and mov_text subtitles,
// which Matroska cannot hold, and returns it as its probe finds it.
func movText(t *testing.T) Source {
	t.Helper()
	film(t) // ffmpeg, with libx264
	dir := t.TempDir()
	srt := filepath.Join(dir, "lines.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:03,000\nAn invented line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Quiet Captions (2018).mp4")
	testmedia.Make(t, path, testmedia.Join(
		[]string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=10"}, testmedia.Tone("440", "10"),
		[]string{"-i", srt, "-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25",
			"-c:a", "aac", "-c:s", "mov_text"})...)
	return Source{Path: path, Codec: "h264", Profile: "High", Depth: 8, Width: 320, Height: 180, Subs: []Sub{{Index: 2, Codec: "mov_text"}}}
}

// TestAnMP4sTimedTextIsConverted: an MP4's mov_text subtitles, which
// Matroska cannot hold, come into the stream as SubRip.
func TestAnMP4sTimedTextIsConverted(t *testing.T) {
	src := movText(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	child, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Stop()
	out := filepath.Join(t.TempDir(), "out.mkv")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Relay(f, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	f.Close()
	_, ffprobe := testmedia.Tools(t)
	if got := strings.Join(probeStreams(t, ffprobe, out), ","); got != "video:h264,audio:aac,subtitle:subrip" {
		t.Errorf("streams %s", got)
	}
}

// TestAHeaderThatStopsIsAFailedStart: ffmpeg writes a few hundred bytes of
// header when it is asked to copy mov_text subtitles into Matroska, which
// cannot hold them, then stops: as it is for a file replaced, since its
// probe, by one with such a track where the probe found SubRip. That is a
// failed start on every rung, which blames none, and not a stream; without
// the subtitles the file plays.
// movTextRefused is the start of what ffmpeg says of a mov_text track it
// cannot put in Matroska, its first line and then its last: ffmpeg 6.1
// names the codec by its id, and 8.0 by its name and id.
var movTextRefused = regexp.MustCompile(`^\[matroska\] Subtitle codec (mov_text \()?94213\)? is not supported\. … `)

func TestAHeaderThatStopsIsAFailedStart(t *testing.T) {
	src := movText(t)
	src.Subs = []Sub{{Index: 2, Codec: "subrip"}} // a probe of the file this one replaced
	for _, c := range []struct {
		name  string
		caps  caps
		rungs int
	}{{"software only", softwareOnly, 1}, {"a GPU", gpuThatFails, 3}} {
		tr, logs := newTranscoder(t, c.caps, 1)
		var failed *FailedError
		if _, err := tr.Start(context.Background(), src, h264); !errors.As(err, &failed) ||
			!movTextRefused.MatchString(failed.Message) {
			t.Fatalf("%s: %v", c.name, err)
		}
		if n := strings.Count(logs.String(), "a transcode failed before its first output"); n != c.rungs ||
			len(tr.Failures()) != 0 || tr.Running() != 0 {
			t.Errorf("%s: %d rungs failed, remembered %+v, running %d", c.name, n, tr.Failures(), tr.Running())
		}
		noSubs := h264
		noSubs.Subs = false
		child, err := tr.Start(context.Background(), src, noSubs)
		if err != nil {
			t.Fatalf("%s: without subtitles: %v", c.name, err)
		}
		var out bytes.Buffer
		if err := child.Relay(&out, func() error { return nil }); err != nil || out.Len() < 20<<10 {
			t.Errorf("%s: without subtitles: %d bytes, %v", c.name, out.Len(), err)
		}
		child.Stop()
	}
}

// TestReadStart: the start is told by the first Cluster, wherever the reads
// cut it, or by a full buffer; output that ends first says so.
func TestReadStart(t *testing.T) {
	header := bytes.Repeat([]byte{0x42}, 300)
	for _, c := range []struct {
		name   string
		writes [][]byte
		close  bool
		n      int
		ended  bool
	}{
		{"a header, then a Cluster", [][]byte{header, append([]byte{0x1f, 0x43, 0xb6, 0x75}, 1, 2, 3)}, false, 307, false},
		{"a Cluster's ID cut by the reads", [][]byte{append(header, 0x1f, 0x43), {0xb6, 0x75, 9}}, false, 305, false},
		{"a header, then the end", [][]byte{header}, true, 300, true},
		{"nothing", nil, true, 0, true},
		{"a header that fills the buffer", [][]byte{bytes.Repeat([]byte{0x42}, 1000)}, false, 512, false},
	} {
		out, in, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for _, w := range c.writes {
				in.Write(w)
				time.Sleep(10 * time.Millisecond) // one read each
			}
			if c.close {
				in.Close()
			}
		}()
		n, ended := readStart(out, make([]byte, 512), matroskaMedia)
		if n != c.n || ended != c.ended {
			t.Errorf("%s: %d bytes, ended %v", c.name, n, ended)
		}
		out.Close()
		in.Close()
	}
}

// TestRelaySaysWhyAStreamEnded: only ffmpeg's own clean exit, with all of
// its output relayed, is the file's end. Every other end is an *Ended with
// its reason.
func TestRelaySaysWhyAStreamEnded(t *testing.T) {
	src := film(t)
	slow := func(c *Child, w io.Writer) chan error {
		done := make(chan error, 1)
		go func() { done <- c.Relay(w, func() error { return nil }) }()
		return done
	}
	wait := func(t *testing.T, done chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("the stream did not end")
		}
		return nil
	}
	for _, c := range []struct {
		name string
		end  func(tr *Transcoder, c *Child)
		want End
	}{
		{"ffmpeg killed by something else", func(_ *Transcoder, c *Child) { syscall.Kill(c.PID(), syscall.SIGKILL) }, EndFailed},
		{"an admin's stop", func(_ *Transcoder, c *Child) { c.Stop() }, EndStopped},
		{"its device's next request", func(_ *Transcoder, c *Child) { c.StopFor(EndReplaced) }, EndReplaced},
		{"the server stopping", func(tr *Transcoder, _ *Child) { tr.Close() }, EndShutdown},
		{"a client that went", func(_ *Transcoder, c *Child) { c.StopFor(EndClient) }, EndClient},
	} {
		tr, _ := newTranscoder(t, softwareOnly, 1)
		child, err := tr.Start(context.Background(), src, h264)
		if err != nil {
			t.Fatal(err)
		}
		pr, pw := io.Pipe()
		done := slow(child, pw)
		if _, err := io.ReadFull(pr, make([]byte, 32<<10)); err != nil {
			t.Fatal(err)
		}
		go io.Copy(io.Discard, pr)
		c.end(tr, child)
		err = wait(t, done)
		child.Stop()
		var ended *Ended
		if !errors.As(err, &ended) || ended.Why != c.want || EndOf(err) != c.want {
			t.Errorf("%s: %v", c.name, err)
		}
		if c.want == EndFailed && !strings.Contains(ended.Said, "signal: killed") {
			t.Errorf("%s: said %q", c.name, ended.Said)
		}
		pw.Close()
	}

	// A write that fails is a client that went.
	tr, _ := newTranscoder(t, softwareOnly, 1)
	child, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	pr.Close()
	err = child.Relay(pw, func() error { return nil })
	child.Stop()
	if EndOf(err) != EndClient || !errors.Is(err.(*Ended).Err, io.ErrClosedPipe) {
		t.Errorf("a write that fails: %v", err)
	}
	// So is a flush that fails: a short write waits in a buffer until then.
	child, err = tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	err = child.Relay(io.Discard, func() error { return syscall.EPIPE })
	child.Stop()
	if EndOf(err) != EndClient || !errors.Is(err.(*Ended).Err, syscall.EPIPE) {
		t.Errorf("a flush that fails: %v", err)
	}
	// The file's end.
	child, err = tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Relay(io.Discard, func() error { return nil }); err != nil || EndOf(err) != EndEOF {
		t.Errorf("the file's end: %v", err)
	}
	child.Stop()
}

// probeVideo is what ffprobe says of a file's first video stream: its
// codec, its profile and its pixel format.
func probeVideo(t *testing.T, ffprobe, path string) (codec, profile, pixFmt string) {
	t.Helper()
	b, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=codec_name,profile,pix_fmt", "-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	var v struct {
		Streams []struct {
			Codec   string `json:"codec_name"`
			Profile string `json:"profile"`
			PixFmt  string `json:"pix_fmt"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &v); err != nil || len(v.Streams) != 1 {
		t.Fatalf("ffprobe said %s (%v)", b, err)
	}
	return v.Streams[0].Codec, v.Streams[0].Profile, v.Streams[0].PixFmt
}

// TestVP9AndAV1Stream: a transcode to VP9 and to AV1 in software, at each
// depth this ffmpeg encodes, streams a Matroska file whose video is that
// codec at that depth with the audio copied as it was, and leaves nothing on
// the child's standard error, which SVT-AV1 would fill with its settings
// where it is not told to be quiet (docs/05-playback.md, section 4.2).
func TestVP9AndAV1Stream(t *testing.T) {
	src := film(t)
	ffmpeg, ffprobe := testmedia.Tools(t)
	res := Check{FFmpeg: ffmpeg, HWAccel: HWNone}.Run(context.Background())
	for _, row := range res.Rows {
		if row.How != "software" || (row.V != "vp9" && row.V != "av1") {
			continue
		}
		t.Run(RowName(row), func(t *testing.T) {
			if !row.Works {
				t.Skip(row.Error)
			}
			tr, _ := newTranscoder(t, caps{rows: res.Rows}, 1)
			tg := Target{V: row.V, Depth: row.Depth, Audio: AllAudio, Subs: true, Fonts: true}
			c, err := tr.Start(context.Background(), src, tg)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			if c.Encoder != row.Encoder || c.Rung != Software {
				t.Errorf("encoder %s, rung %v", c.Encoder, c.Rung)
			}
			out := filepath.Join(t.TempDir(), "out.mkv")
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Relay(f, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			f.Close()
			c.Stop()
			if said := c.stderr.String(); said != "" {
				t.Errorf("ffmpeg said %q", said)
			}
			pix := map[int]string{8: "yuv420p", 10: "yuv420p10le"}[row.Depth]
			profile := map[string]string{"vp9/8": "Profile 0", "vp9/10": "Profile 2", "av1/8": "Main", "av1/10": "Main"}[row.V+"/"+strconv.Itoa(row.Depth)]
			if codec, prof, got := probeVideo(t, ffprobe, out); codec != row.V || prof != profile || got != pix {
				t.Errorf("video is %s %q %s, want %s %q %s", codec, prof, got, row.V, profile, pix)
			}
			if got := strings.Join(probeStreams(t, ffprobe, out), ","); got != "video:"+row.V+",audio:aac" {
				t.Errorf("streams %s", got)
			}
		})
	}
}

// TestALargeSoftwareEncodeIsNotTried: above 1080p, an AV1 transcode has no
// software rung. Without a GPU nothing is left to try and no slot is taken;
// where the GPU's rungs fail, the message says what was left out
// (docs/05-playback.md, section 4.2).
func TestALargeSoftwareEncodeIsNotTried(t *testing.T) {
	src := film(t)
	src.Width, src.Height = 3840, 2160 // what the probe would say of a 4K file
	av1 := h264
	av1.V = "av1"
	software := Row{V: "av1", Depth: 8, How: "software", Encoder: "libsvtav1", Works: true}

	tr, _ := newTranscoder(t, caps{rows: []Row{software}}, 1)
	if !tr.TooLarge(src, av1) {
		t.Fatal("4K is not too large")
	}
	if _, err := tr.Start(context.Background(), src, av1); !errors.Is(err, ErrUnsupported) || tr.Running() != 0 {
		t.Errorf("software only: %v, running %d", err, tr.Running())
	}

	// A GPU the check found, on a machine that has none: both its rungs
	// fail.
	gpu := Row{V: "av1", Depth: 8, How: "hardware", Encoder: "av1_vaapi", Works: true}
	tr, _ = newTranscoder(t, caps{rows: []Row{gpu, software}, device: "/dev/dri/no-such-device"}, 1)
	var failed *FailedError
	if _, err := tr.Start(context.Background(), src, av1); !errors.As(err, &failed) || !strings.Contains(failed.Message, "max_h=1080") {
		t.Errorf("the GPU's rungs failing: %v", err)
	}
	if tr.Running() != 0 {
		t.Errorf("running %d", tr.Running())
	}
}

// TestFFmpegIsNotGivenTheServersSettings: the server's own environment
// holds its keys, and ffmpeg is started without any of it
// (docs/02-architecture.md, section 10).
func TestFFmpegIsNotGivenTheServersSettings(t *testing.T) {
	t.Setenv("RUNNEL_TMDB_KEY", "an-invented-key")
	t.Setenv("LIBVA_DRIVER_NAME", "invented")
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	w, err := tr.Warm(context.Background(), src, h264, 96<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", w.Child().PID()))
	if err != nil {
		t.Skip("the child's environment cannot be read:", err)
	}
	got := strings.Split(string(env), "\x00")
	if !slices.Contains(got, "LIBVA_DRIVER_NAME=invented") {
		t.Error("ffmpeg does not get the rest of the environment")
	}
	for _, kv := range got {
		if strings.HasPrefix(kv, "RUNNEL_") {
			name, _, _ := strings.Cut(kv, "=")
			t.Error("ffmpeg was given", name)
		}
	}
}

// stuck relays c to a player that takes one byte and no more, as a paused
// one does: the write waits until drain is called, which returns how the
// stream ended.
func stuck(t *testing.T, c *Child) (drain func() error) {
	t.Helper()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- c.Relay(pw, func() error { return nil }) }()
	if _, err := pr.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	return func() error {
		t.Helper()
		go io.Copy(io.Discard, pr)
		defer pw.Close()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("the stream did not end")
		}
		return nil
	}
}

// TestAStreamWhoseFFmpegFailedHoldsNoSlot: one that is killed while a
// write waits on a paused player runs no more, and its slot is free before
// the player reads again. One that ended well keeps its slot until its
// stream is over.
func TestAStreamWhoseFFmpegFailedHoldsNoSlot(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	drain := stuck(t, c)
	if err := syscall.Kill(c.PID(), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); tr.Running() != 0; {
		if time.Now().After(deadline) {
			t.Fatal("the slot is still held")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !c.Slotless() {
		t.Error("the child is not marked")
	}
	if err := drain(); EndOf(err) != EndFailed {
		t.Errorf("it ended with %v", err)
	}
	c.Stop()

	short := h264
	short.MaxH, short.StartMS = 90, 19500
	c, err = tr.Start(context.Background(), src, short)
	if err != nil {
		t.Fatal(err)
	}
	drain = stuck(t, c)
	select {
	case <-c.Ended():
	case <-time.After(5 * time.Second):
		t.Fatal("ffmpeg did not end by itself")
	}
	time.Sleep(100 * time.Millisecond)
	if tr.Running() != 1 || c.Slotless() {
		t.Errorf("after ffmpeg ended well: running %d", tr.Running())
	}
	if err := drain(); err != nil {
		t.Errorf("it ended with %v", err)
	}
	c.Stop()
}

// TestNothingIsStartedForARequestThatHasEnded: a client that has gone, as
// one can between two rungs, has no ffmpeg started for it.
func TestNothingIsStartedForARequestThatHasEnded(t *testing.T) {
	// Starting this ffmpeg would fail, and say so.
	tr := NewTranscoder(TranscoderConfig{FFmpeg: filepath.Join(t.TempDir(), "ffmpeg"), Slots: 1}, softwareOnly)
	defer tr.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tr.Start(ctx, Source{Path: "/nowhere.mkv"}, h264); !errors.Is(err, context.Canceled) || tr.Running() != 0 {
		t.Errorf("%v, running %d", err, tr.Running())
	}
}

// TestAChildThatCloseKilledBlamesNoRung: the server stopping while a rung
// starts is not the rung failing.
func TestAChildThatCloseKilledBlamesNoRung(t *testing.T) {
	slow := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	logs := &logBuf{}
	tr := NewTranscoder(TranscoderConfig{FFmpeg: slow, Slots: 1, Log: slog.New(slog.NewTextHandler(logs, nil))}, gpuThatFails)
	done := make(chan error, 1)
	go func() {
		_, err := tr.Start(context.Background(), Source{Path: "/nowhere.mkv", Codec: "h264", Depth: 8}, h264)
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); ; {
		tr.mu.Lock()
		n := len(tr.children)
		tr.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no ffmpeg started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	tr.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Errorf("%v", err)
	}
	if len(tr.Failures()) != 0 || strings.Contains(logs.String(), "a transcode failed before its first output") {
		t.Errorf("remembered %+v, log:\n%s", tr.Failures(), logs)
	}
}

// TestAFileThatMayNotBeLookedAtIsThere: a folder the server is not allowed
// into does not make its files missing.
func TestAFileThatMayNotBeLookedAtIsThere(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "closed")
	path := filepath.Join(dir, "Invented Film (2022).mkv")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Child{stderr: &tail{}}
	if missing, failed := c.inputFailed(Source{Path: path + ".none"}); !missing || !failed {
		t.Errorf("a file that is not there: missing %v, failed %v", missing, failed)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if _, err := os.Stat(path); err == nil {
		t.Skip("this user may look anywhere, as root may")
	}
	if missing, failed := c.inputFailed(Source{Path: path}); missing || !failed {
		t.Errorf("missing %v, failed %v", missing, failed)
	}
}

// TestARungTheSystemKilledIsNotBlamed: an ffmpeg that is killed from
// outside before its first output, as the kernel kills one when memory runs
// out, leaves its rung in use for the next start, and the next rung plays.
func TestARungTheSystemKilledIsNotBlamed(t *testing.T) {
	src := film(t)
	tr, logs := newTranscoder(t, gpuThatFails, 1)
	script := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncase \"$*\" in *vaapi*) echo 'a passing complaint' >&2; kill -9 $$;; esac\nexec '"+
		tr.ffmpeg+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tr.ffmpeg = script
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if c.Rung != Software || len(tr.Failures()) != 0 {
		t.Errorf("played on %s, remembered %+v", c.Rung, tr.Failures())
	}
	if n := strings.Count(logs.String(), "signal: killed: the system killed ffmpeg, as it does when memory runs out"); n != 2 {
		t.Errorf("the log says so %d times, want 2:\n%s", n, logs)
	}
}

// TestATranscodeIsTheFirstToGo: a transcode's ffmpeg is the process the
// kernel takes first when memory runs out.
func TestATranscodeIsTheFirstToGo(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("oom_score_adj is Linux's")
	}
	tr, _ := newTranscoder(t, softwareOnly, 1)
	c, err := tr.Start(context.Background(), film(t), h264)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/oom_score_adj", c.PID())); err != nil || strings.TrimSpace(string(b)) != "1000" {
		t.Errorf("oom_score_adj is %q, %v", b, err)
	}
}
