// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	if c.Encoder != "libx264" || c.Rung != SoftwareH264 || tr.Running() != 1 {
		t.Fatalf("encoder %s, rung %v, running %d", c.Encoder, c.Rung, tr.Running())
	}
	var out bytes.Buffer
	flushes := 0
	if err := c.Relay(&out, func() { flushes++ }); err != nil {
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
	if c.Rung != SoftwareH264 {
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
	if n := strings.Count(logs.String(), "a transcode failed before its first output"); n != 2 || c.Rung != SoftwareH264 {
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
	}{{"software only", softwareOnly, SoftwareH264}, {"a GPU", gpuThatFails, SoftwareH264}} {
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
	if c.Rung != SoftwareH264 || took < time.Second || took > 8*time.Second || tr.Running() != 1 {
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
	if len(got) != 2 || got[0].Rung != HardwareBoth || got[0].Error != "ffmpeg gave no output in 1s, and was killed" ||
		got[1].Rung != HardwareEncode {
		t.Errorf("remembered %+v", got)
	}
	var out bytes.Buffer
	if err := c.Relay(&out, func() {}); err != nil || !bytes.HasPrefix(out.Bytes(), []byte{0x1a, 0x45, 0xdf, 0xa3}) || out.Len() < 100<<10 {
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
	// Under way, the limit drops below what ffmpeg holds: the stream ends.
	tr.maxRSS.Store(4 << 20)
	done := make(chan error, 1)
	go func() { done <- c.Relay(io.Discard, func() {}) }()
	select {
	case <-done:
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
