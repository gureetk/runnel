// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/testmedia"
)

// fakeFFmpeg writes a shell script that plays ffmpeg for the check: it
// lists the encoders given, writes each encode's arguments into log, and
// fails an encode whose arguments hold fail, or sleeps in one that holds
// slow.
func fakeFFmpeg(t *testing.T, encoders, fail, slow string) (path, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "args")
	path = filepath.Join(dir, "ffmpeg")
	script := `#!/bin/sh
if [ "$2" = -encoders ]; then
  echo "Encoders:"
  echo " V..... = Video"
  echo " ------"
  for e in ` + encoders + `; do echo " V....D $e  an encoder"; done
  exit 0
fi
echo "$*" >> ` + log + `
case "$*" in
  *` + fail + `*) echo "[hevc_vaapi @ 0x1] No usable encoding profile found." >&2; echo "second line" >&2; exit 1 ;;
  *` + slow + `*) exec sleep 5 ;;
esac
exit 0
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, log
}

func errors_(r Result) []string {
	var out []string
	for _, row := range r.Rows {
		out = append(out, row.Error)
	}
	return out
}

// every is a fake ffmpeg's list of encoders: every one the check asks for.
const every = "hevc_vaapi h264_vaapi vp9_vaapi av1_vaapi libx264 libvpx-vp9 libsvtav1"

// TestTheCheckOnAGPU: with a device, each hardware target encodes with the
// arguments a transcode uses, and one that fails says why.
func TestTheCheckOnAGPU(t *testing.T) {
	ffmpeg, log := fakeFFmpeg(t, every, "main10", "no-such-thing")
	at := time.UnixMilli(1795000001000)
	res := Check{FFmpeg: ffmpeg, HWAccel: HWAuto, Device: "/dev/null", Now: func() time.Time { return at }}.Run(context.Background())
	want := []Row{
		{V: "hevc", Depth: 10, How: "hardware", Encoder: "hevc_vaapi", Error: "[hevc_vaapi @ 0x1] No usable encoding profile found."},
		{V: "hevc", Depth: 8, How: "hardware", Encoder: "hevc_vaapi", Works: true},
		{V: "h264", Depth: 8, How: "hardware", Encoder: "h264_vaapi", Works: true},
		{V: "h264", Depth: 8, How: "software", Encoder: "libx264", Works: true},
		{V: "vp9", Depth: 10, How: "hardware", Encoder: "vp9_vaapi", Works: true},
		{V: "vp9", Depth: 8, How: "hardware", Encoder: "vp9_vaapi", Works: true},
		{V: "vp9", Depth: 10, How: "software", Encoder: "libvpx-vp9", Works: true},
		{V: "vp9", Depth: 8, How: "software", Encoder: "libvpx-vp9", Works: true},
		{V: "av1", Depth: 10, How: "hardware", Encoder: "av1_vaapi", Works: true},
		{V: "av1", Depth: 8, How: "hardware", Encoder: "av1_vaapi", Works: true},
		{V: "av1", Depth: 10, How: "software", Encoder: "libsvtav1", Works: true},
		{V: "av1", Depth: 8, How: "software", Encoder: "libsvtav1", Works: true},
	}
	if !reflect.DeepEqual(res.Rows, want) {
		t.Errorf("rows\n got %+v\nwant %+v", res.Rows, want)
	}
	if !res.CheckedAt.Equal(at) || res.HW() != "vaapi" {
		t.Errorf("checked at %v, hw %s", res.CheckedAt, res.HW())
	}
	video, depth10 := res.Video()
	if !reflect.DeepEqual(video, []string{"hevc", "h264", "vp9", "av1"}) || !reflect.DeepEqual(depth10, []string{"vp9", "av1"}) {
		t.Errorf("video %v, depth10 %v", video, depth10)
	}
	if h, s := res.Can("h264", 8); !h || !s {
		t.Errorf("h264: hardware %v, software %v", h, s)
	}
	if h, s := res.Can("av1", 10); !h || !s {
		t.Errorf("av1 at 10 bits: hardware %v, software %v", h, s)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	pattern := "-hide_banner -loglevel error -nostdin -vaapi_device /dev/null -f lavfi -i testsrc2=size=1280x720:rate=24 -t 1 "
	software := "-hide_banner -loglevel error -nostdin -f lavfi -i testsrc2=size=1280x720:rate=24 -t 1 "
	vp9 := "-c:v libvpx-vp9 -deadline realtime -cpu-used 8 -row-mt 1 -tile-columns 2 -lag-in-frames 0 -crf 32 -b:v 0 -pix_fmt "
	av1 := "-c:v libsvtav1 -preset 12 -crf 35 -svtav1-params pred-struct=1 -pix_fmt "
	wantArgs := []string{
		pattern + "-vf format=p010,hwupload -c:v hevc_vaapi -profile:v main10 -rc_mode CQP -qp 24 -bf 0 -f null -",
		pattern + "-vf format=nv12,hwupload -c:v hevc_vaapi -profile:v main -rc_mode CQP -qp 24 -bf 0 -f null -",
		pattern + "-vf format=nv12,hwupload -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0 -f null -",
		software + "-c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p -f null -",
		pattern + "-vf format=p010,hwupload -c:v vp9_vaapi -rc_mode CQP -global_quality 128 -bf 0 -f null -",
		pattern + "-vf format=nv12,hwupload -c:v vp9_vaapi -rc_mode CQP -global_quality 128 -bf 0 -f null -",
		software + vp9 + "yuv420p10le -f null -",
		software + vp9 + "yuv420p -f null -",
		pattern + "-vf format=p010,hwupload -c:v av1_vaapi -rc_mode CQP -global_quality 128 -bf 0 -f null -",
		pattern + "-vf format=nv12,hwupload -c:v av1_vaapi -rc_mode CQP -global_quality 128 -bf 0 -f null -",
		software + av1 + "yuv420p10le -f null -",
		software + av1 + "yuv420p -f null -",
	}
	if !reflect.DeepEqual(lines, wantArgs) {
		t.Errorf("encodes\n got %q\nwant %q", lines, wantArgs)
	}
}

// TestWhatTheCheckLeavesOut: no encode runs for a target that cannot
// work, and each says why.
func TestWhatTheCheckLeavesOut(t *testing.T) {
	// This ffmpeg lacks h264_vaapi, which the cases that follow it show.
	ffmpeg, log := fakeFFmpeg(t, "hevc_vaapi vp9_vaapi av1_vaapi libx264 libvpx-vp9 libsvtav1", "never", "never")
	// What each row says when the GPU's rows (the first, second, third,
	// fifth, sixth, ninth and tenth) say gpu and the software ones nothing.
	rows := func(gpu string) []string {
		out := make([]string, 12)
		for _, i := range []int{0, 1, 2, 4, 5, 8, 9} {
			out[i] = gpu
		}
		return out
	}
	notDevice := log + ".none"
	if err := os.WriteFile(notDevice, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lacks := rows("")
	lacks[2] = "this ffmpeg has no h264_vaapi"
	everyRow := func(say string) []string {
		out := make([]string, 12)
		for i := range out {
			out[i] = say
		}
		return out
	}
	cases := []struct {
		name  string
		check Check
		want  []string
	}{
		{"RUNNEL_HWACCEL=none", Check{FFmpeg: ffmpeg, HWAccel: HWNone, Device: "/dev/null"}, rows("RUNNEL_HWACCEL is none")},
		{"no device", Check{FFmpeg: ffmpeg, HWAccel: HWAuto, Device: "/nonexistent/renderD128"}, rows("no render device at /nonexistent/renderD128")},
		{"a file, not a device", Check{FFmpeg: ffmpeg, HWAccel: HWVAAPI, Device: notDevice}, rows(notDevice + " is not a device")},
		{"an encoder this ffmpeg lacks", Check{FFmpeg: ffmpeg, HWAccel: HWAuto, Device: "/dev/null"}, lacks},
		{"no ffmpeg", Check{HWAccel: HWAuto, Device: "/dev/null"}, everyRow("ffmpeg is not on PATH")},
	}
	for _, c := range cases {
		res := c.check.Run(context.Background())
		if got := errors_(res); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if c.name != "an encoder this ffmpeg lacks" && res.HW() != "none" {
			t.Errorf("%s: hw %s", c.name, res.HW())
		}
	}
}

func TestASlowEncodeIsCut(t *testing.T) {
	ffmpeg, _ := fakeFFmpeg(t, "libx264", "never", "libx264")
	res := Check{FFmpeg: ffmpeg, HWAccel: HWNone, Timeout: 200 * time.Millisecond}.Run(context.Background())
	if got := res.Rows[3].Error; got != "the test encode took longer than 200ms" {
		t.Errorf("error %q", got)
	}
}

// TestAnEncodeKilledForMemoryRunsAgain: an encode whose ffmpeg the system
// kills is made once more, and what the second says counts.
func TestAnEncodeKilledForMemoryRunsAgain(t *testing.T) {
	for _, c := range []struct {
		kills string // how many encodes with libx264 are killed
		want  string
	}{
		{"1", ""},
		{"2", "the system killed ffmpeg, as it does when memory runs out"},
	} {
		ffmpeg, log := fakeFFmpeg(t, "libx264 libsvtav1", "never", "never")
		b, err := os.ReadFile(ffmpeg)
		if err != nil {
			t.Fatal(err)
		}
		script := strings.Replace(string(b), "\nexit 0\n", "\ncase \"$*\" in *libx264*) [ $(grep -c libx264 "+log+") -le "+c.kills+" ] && kill -9 $$ ;; esac\nexit 0\n", 1)
		if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		res := Check{FFmpeg: ffmpeg, HWAccel: HWNone}.Run(context.Background())
		if row := res.Rows[3]; row.Works != (c.want == "") || row.Error != c.want {
			t.Errorf("killed %s times: %+v", c.kills, row)
		}
		if !res.Rows[11].Works {
			t.Errorf("the encoder after it: %+v", res.Rows[11])
		}
		if b, _ := os.ReadFile(log); strings.Count(string(b), "libx264") != 2 {
			t.Errorf("killed %s times, it was asked %d times", c.kills, strings.Count(string(b), "libx264"))
		}
	}
}

// TestAnEncoderThatHangsIsNotAskedAgain: a target that times out keeps the
// other rows of its encoder from being tried, and the GPU's from being
// tried after one of them hung, so that a check with many rows ends soon.
func TestAnEncoderThatHangsIsNotAskedAgain(t *testing.T) {
	cases := []struct {
		slow    string
		encoder string
		tried   int      // encodes of that slow encoder that ran
		others  []string // encoders that still ran
		stuck   []int    // rows that say the encode took too long
	}{
		{"libvpx-vp9", "libvpx-vp9", 1, []string{"libsvtav1", "libx264"}, []int{6, 7}},
		{"vp9_vaapi", "vp9_vaapi", 1, []string{"hevc_vaapi", "h264_vaapi", "libx264"}, []int{4, 5, 8, 9}},
	}
	for _, c := range cases {
		ffmpeg, log := fakeFFmpeg(t, every, "never", c.slow)
		res := Check{FFmpeg: ffmpeg, HWAccel: HWAuto, Device: "/dev/null", Timeout: 200 * time.Millisecond}.Run(context.Background())
		var stuck []int
		for i, row := range res.Rows {
			if row.Error == "the test encode took longer than 200ms" {
				stuck = append(stuck, i)
			} else if row.Error != "" {
				t.Errorf("%s: row %d says %q", c.slow, i, row.Error)
			}
		}
		if !reflect.DeepEqual(stuck, c.stuck) {
			t.Errorf("%s: rows that took too long %v, want %v", c.slow, stuck, c.stuck)
		}
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(b), c.encoder); n != c.tried {
			t.Errorf("%s: %d encodes of it ran, want %d", c.slow, n, c.tried)
		}
		for _, other := range c.others {
			if !strings.Contains(string(b), other) {
				t.Errorf("%s: no encode with %s ran", c.slow, other)
			}
		}
	}
}

// TestTheCheckWithThisFFmpeg runs the check on the ffmpeg on PATH, with no
// render device: the software encoders this ffmpeg has are all there is.
func TestTheCheckWithThisFFmpeg(t *testing.T) {
	ffmpeg, _ := testmedia.Tools(t)
	if !testmedia.HasEncoder(t, "libx264") {
		t.Skip("this ffmpeg has no libx264")
	}
	res := Check{FFmpeg: ffmpeg, HWAccel: HWAuto, Device: filepath.Join(t.TempDir(), "renderD128")}.Run(context.Background())
	sw := res.Rows[3]
	if !sw.Works || sw.Error != "" {
		t.Fatalf("libx264: %+v", sw)
	}
	// The software rows of VP9 and AV1 work where this ffmpeg has the
	// encoder; at 10 bits they may not even so, as a libvpx built without
	// high bit depths does not, and then they say why.
	wantVideo, wantTen := []string{"h264"}, []string{}
	for _, v := range []string{"vp9", "av1"} {
		enc := map[string]string{"vp9": "libvpx-vp9", "av1": "libsvtav1"}[v]
		has := testmedia.HasEncoder(t, enc)
		for _, row := range res.Rows {
			if row.V != v || row.How != "software" {
				continue
			}
			switch {
			case !has && (row.Works || row.Error != "this ffmpeg has no "+enc):
				t.Errorf("%s without %s: %+v", v, enc, row)
			case has && row.Depth == 8 && !row.Works:
				t.Errorf("%s at 8 bits with %s: %+v", v, enc, row)
			case has && !row.Works && row.Error == "":
				t.Errorf("%s at %d bits does not work and says nothing", v, row.Depth)
			}
			if row.Works && row.Depth == 8 && !slices.Contains(wantVideo, v) {
				wantVideo = append(wantVideo, v)
			}
			if row.Works && row.Depth == 10 {
				wantTen = append(wantTen, v)
			}
		}
	}
	video, depth10 := res.Video()
	if !reflect.DeepEqual(video, wantVideo) || !reflect.DeepEqual(depth10, wantTen) || res.HW() != "none" {
		t.Errorf("video %v, depth10 %v, hw %s; want %v and %v", video, depth10, res.HW(), wantVideo, wantTen)
	}
}

func TestACheckWaitsForNoTranscode(t *testing.T) {
	ffmpeg, _ := fakeFFmpeg(t, "libx264", "never", "never")
	e := NewEncoders(Check{FFmpeg: ffmpeg, HWAccel: HWNone, Device: "/dev/null"})
	if got := e.Last(); !got.CheckedAt.IsZero() || len(got.Rows) != 0 {
		t.Fatalf("before any check: %+v", got)
	}
	busy := true
	e.Busy = func() bool { return busy }
	if _, err := e.Check(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("while busy: %v", err)
	}
	busy = false
	res, err := e.Check(context.Background())
	if err != nil || !res.Rows[3].Works || !reflect.DeepEqual(e.Last(), res) {
		t.Fatalf("check: %+v, %v", res, err)
	}
	if e.Hardware().Device != "/dev/null" {
		t.Errorf("hardware %+v", e.Hardware())
	}
}

// TestACheckCutShortIsNotKept: a check whose context ends answers that,
// and nothing of it is kept or called slow.
func TestACheckCutShortIsNotKept(t *testing.T) {
	ffmpeg, _ := fakeFFmpeg(t, "libx264", "never", "libx264")
	check := Check{FFmpeg: ffmpeg, HWAccel: HWNone, Timeout: 10 * time.Second}
	e := NewEncoders(check)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := e.Check(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v", err)
	}
	if last := e.Last(); !last.CheckedAt.IsZero() || len(last.Rows) != 0 {
		t.Errorf("kept %+v", last)
	}
	targets := check.targets()
	if err := check.encode(ctx, targets[len(targets)-1]); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("an encode of a check that has ended: %v", err)
	}
}

// TestACheckAsksForATranscodeOnItsTurn: one that waits for another check
// is refused if a transcode has started by the time it could run.
func TestACheckAsksForATranscodeOnItsTurn(t *testing.T) {
	e := NewEncoders(Check{})
	var transcoding atomic.Bool
	e.Busy = transcoding.Load
	e.running.Lock() // a check runs
	done := make(chan error, 1)
	go func() {
		_, err := e.Check(context.Background())
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	transcoding.Store(true)
	e.running.Unlock()
	if err := <-done; !errors.Is(err, ErrBusy) {
		t.Errorf("%v", err)
	}
}

// TestARenderDeviceThatCannotBeOpened says so, and runs no encode on it.
func TestARenderDeviceThatCannotBeOpened(t *testing.T) {
	ffmpeg, _ := fakeFFmpeg(t, "hevc_vaapi h264_vaapi libx264", "never", "never")
	// Which devices refuse an open depends on who runs the tests, and
	// where.
	for _, dev := range []string{"/dev/tty", "/dev/mem", "/dev/port"} {
		if fi, err := os.Stat(dev); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
			continue
		}
		f, refused := os.OpenFile(dev, os.O_RDWR, 0)
		if refused == nil {
			f.Close()
			continue
		}
		res := Check{FFmpeg: ffmpeg, HWAccel: HWAuto, Device: dev}.Run(context.Background())
		// The GPU's rows say why the device refused; the software rows say what
		// this stand-in ffmpeg has or lacks.
		no, vp9, av1 := refused.Error(), "this ffmpeg has no libvpx-vp9", "this ffmpeg has no libsvtav1"
		want := []string{no, no, no, "", no, no, vp9, vp9, no, no, av1, av1}
		if got := errors_(res); !reflect.DeepEqual(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
		return
	}
	t.Skip("no device here refuses to be opened")
}
