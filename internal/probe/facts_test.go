// SPDX-License-Identifier: GPL-3.0-or-later

package probe

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/model"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// The facts the second version of the probe keeps, each read from files
// that ffmpeg made with it (docs/06-library-and-metadata.md, section 3).

// firstFrame is the first frame of a file, decoded and turned by ffmpeg's
// own rotation, or, with filters, without it and by those, as a hash of
// its pixels.
func firstFrame(t *testing.T, in string, filters ...string) [32]byte {
	t.Helper()
	ffmpeg, _ := tm.Tools(t)
	full := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-i", in}
	if filters != nil {
		full = []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-noautorotate", "-i", in}
		if len(filters) > 0 {
			full = append(full, "-vf", strings.Join(filters, ","))
		}
	}
	full = append(full, "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	out, err := exec.Command(ffmpeg, full...).Output()
	if err != nil || len(out) == 0 {
		t.Fatalf("ffmpeg %s: %v", strings.Join(full, " "), err)
	}
	return sha256.Sum256(out)
}

// TestRotation reads the display matrix of files whose rotation ffmpeg
// set as a phone does, in MP4, QuickTime and Matroska, with and without a
// mirror, and at angles that are not right ones. Each kept rotation, with
// the mirror that is read and not kept, turns the picture as ffmpeg's own
// rotation of it does: the first frame decoded with ffmpeg's automatic
// rotation is the frame decoded without it and turned by those.
func TestRotation(t *testing.T) {
	p := newProber(t)
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.mp4")
	tm.Make(t, plain, tm.Join(tm.Video("1"), tm.Tone("440", "1"), []string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac"})...)
	cases := []struct {
		name   string
		matrix []string // how ffmpeg is asked to set it
		want   int
		mirror bool
	}{
		// A phone held upright: a landscape picture, turned a quarter
		// clockwise. ffprobe prints its angle as -90.
		{"Phone Clip.mov", []string{"-display_rotation", "-90"}, 90, false},
		{"held the other way.mp4", []string{"-display_rotation", "90"}, 270, false},
		{"upside down.mp4", []string{"-display_rotation", "180"}, 180, false},
		{"in matroska.mkv", []string{"-display_rotation", "-90"}, 90, false},
		// A mirror alone, which ffprobe prints as an angle of -180.
		{"mirrored.mp4", []string{"-display_hflip"}, 0, true},
		{"mirrored and turned.mp4", []string{"-display_rotation", "90", "-display_hflip"}, 90, true},
		{"flipped.mp4", []string{"-display_vflip"}, 180, true},
		// Not a right angle. ffprobe prints this one's angle as 29, cut
		// from the matrix's 29.999.
		{"tilted.mov", []string{"-display_rotation", "45"}, 315, false},
		{"tilted less.mp4", []string{"-display_rotation", "30"}, 330, false},
		{"not turned.mp4", nil, 0, false},
	}
	for _, c := range cases {
		out := filepath.Join(dir, c.name)
		tm.Make(t, out, tm.Join(c.matrix, []string{"-i", plain, "-c", "copy"})...)
		got := probeFile(t, p, out)
		v := byKind(got, "video")
		if len(v) != 1 || v[0].Rotation != c.want || v[0].Width != 320 || v[0].Height != 180 {
			t.Errorf("%s: %+v, want rotation %d of a 320x180 picture", c.name, v, c.want)
			continue
		}

		// The mirror, as the mapping reads it.
		raw, _, err := p.run(context.Background(), Timeout, "-v", "error", "-show_streams", "-of", "json", out)
		if err != nil {
			t.Fatal(err)
		}
		var o output
		json.Unmarshal(raw, &o)
		mirror := false
		for _, sd := range o.Streams[0].SideData {
			if sd.DisplayMatrix != "" {
				_, mirror, _ = matrixTurn(sd.DisplayMatrix)
			}
		}
		if mirror != c.mirror {
			t.Errorf("%s: mirrored %v, want %v", c.name, mirror, c.mirror)
		}

		turn := []string{}
		if mirror {
			turn = append(turn, "hflip")
		}
		switch c.want {
		case 0:
		case 90:
			turn = append(turn, "transpose=clock")
		case 180:
			turn = append(turn, "hflip", "vflip")
		case 270:
			turn = append(turn, "transpose=cclock")
		default:
			turn = append(turn, fmt.Sprintf("rotate=%d*PI/180", c.want))
		}
		if firstFrame(t, out) != firstFrame(t, out, turn...) {
			t.Errorf("%s: ffmpeg turns the picture otherwise than %v", c.name, turn)
		}
	}
}

// TestFieldOrder: interlaced video keeps its field order, as ffprobe
// names it, in the containers of cameras and broadcasts; progressive video
// keeps none. ffmpeg writes "tb" into Matroska for video whose top field
// comes first, so that value is what such a file reads as.
func TestFieldOrder(t *testing.T) {
	p := newProber(t)
	dir := t.TempDir()
	src := []string{"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=1"}
	interlaced := []string{"-flags", "+ilme+ildct"}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"broadcast.mpg", tm.Join(src, []string{"-c:v", "mpeg2video", "-top", "1"}, interlaced), "tt"},
		{"camera.ts", tm.Join(src, []string{"-vf", "setfield=tff", "-c:v", "libx264", "-x264opts", "tff=1", "-pix_fmt", "yuv420p"}, interlaced), "tt"},
		{"camera.mp4", tm.Join(src, []string{"-vf", "setfield=bff", "-c:v", "libx264", "-x264opts", "bff=1", "-pix_fmt", "yuv420p"}, interlaced), "bb"},
		{"broadcast.mkv", tm.Join(src, []string{"-vf", "setfield=tff", "-c:v", "mpeg2video", "-top", "1"}, interlaced), "tb"},
		{"progressive.mkv", tm.Join(src, []string{"-c:v", "libx264", "-pix_fmt", "yuv420p"}), ""},
		{"progressive.mpg", tm.Join(src, []string{"-c:v", "mpeg2video"}), ""},
	}
	for _, c := range cases {
		out := filepath.Join(dir, c.name)
		tm.Make(t, out, c.args...)
		if v := byKind(probeFile(t, p, out), "video"); len(v) != 1 || v[0].FieldOrder != c.want {
			t.Errorf("%s: %+v, want field order %q", c.name, v, c.want)
		}
	}
}

// TestStartTime: a file's start time, past 0 in an MP4 that a camera cut
// or a transport stream, below 0 in a Matroska file, and 0 in a plain
// MP4. The container's start time is its earliest stream's: the audio's,
// in these, as AAC's priming puts it a little before the video's.
func TestStartTime(t *testing.T) {
	p := newProber(t)
	dir := t.TempDir()
	av := tm.Join(tm.Video("1"), tm.Tone("440", "1"), []string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac"})
	cases := []struct {
		name     string
		args     []string
		min, max int64
	}{
		{"camera.mp4", tm.Join(av, []string{"-output_ts_offset", "10"}), 9900, 10000},
		{"recording.ts", av, 1300, 1600},
		{"early.mkv", tm.Join(av, []string{"-avoid_negative_ts", "disabled", "-output_ts_offset", "-0.5"}), -600, -500},
		{"plain.mp4", av, 0, 0},
	}
	for _, c := range cases {
		out := filepath.Join(dir, c.name)
		tm.Make(t, out, c.args...)
		if got := probeFile(t, p, out).StartMS; got < c.min || got > c.max {
			t.Errorf("%s: start %d ms, want %d to %d", c.name, got, c.min, c.max)
		}
	}
}

// TestStreamFlags: a commentary, the original language and a dub, kept
// on audio and subtitles. Matroska carries all three (a dub is its
// original flag set to 0); MP4 carries the commentary and the dub.
func TestStreamFlags(t *testing.T) {
	p := newProber(t)
	dir := t.TempDir()
	srt := filepath.Join(dir, "subs.srt")
	os.WriteFile(srt, []byte("1\n00:00:00,500 --> 00:00:01,500\nHello\n"), 0o644)
	inputs := tm.Join(tm.Video("1"), tm.Tone("440", "1"), tm.Tone("550", "1"), tm.Tone("660", "1"), []string{"-i", srt, "-i", srt})
	maps := []string{"-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:a", "-map", "4:s", "-map", "5:s"}
	flags := []string{"-disposition:a:0", "default+original", "-disposition:a:1", "dub", "-disposition:a:2", "comment",
		"-disposition:s:0", "original", "-disposition:s:1", "comment"}

	mkv := filepath.Join(dir, "Invented Film (2001).mkv")
	tm.Make(t, mkv, tm.Join(inputs, maps, flags, []string{"-c:v", "libx264", "-c:a", "aac", "-c:s", "srt"})...)
	type f struct{ comment, original, dub bool }
	got := func(p model.Probe, kind string) []f {
		var out []f
		for _, s := range byKind(p, kind) {
			out = append(out, f{s.Comment, s.Original, s.Dub})
		}
		return out
	}
	res := probeFile(t, p, mkv)
	if a, want := got(res, "audio"), []f{{false, true, false}, {false, false, true}, {true, false, false}}; !equal(a, want) {
		t.Errorf("matroska audio %+v, want %+v", a, want)
	}
	if s, want := got(res, "subtitle"), []f{{false, true, false}, {true, false, false}}; !equal(s, want) {
		t.Errorf("matroska subtitles %+v, want %+v", s, want)
	}
	if v := got(res, "video"); !equal(v, []f{{}}) {
		t.Errorf("matroska video %+v", v)
	}

	mp4 := filepath.Join(dir, "Invented Film (2001).mp4")
	tm.Make(t, mp4, tm.Join(inputs, maps, flags, []string{"-c:v", "libx264", "-c:a", "aac", "-c:s", "mov_text"})...)
	if a, want := got(probeFile(t, p, mp4), "audio"), []f{{}, {false, false, true}, {true, false, false}}; !equal(a, want) {
		t.Errorf("mp4 audio %+v, want %+v", a, want)
	}
}

func equal[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestDolbyVision reads the Dolby Vision record of profile 8 with an
// HDR10 base layer and of profile 5, which has none, in MP4 and, copied
// there by ffmpeg, in Matroska. The transfer stays the base layer's.
func TestDolbyVision(t *testing.T) {
	p := newProber(t)
	if !tm.HasEncoder(t, "libx265") {
		t.Skip("this ffmpeg has no libx265")
	}
	dir := t.TempDir()
	for _, c := range []struct{ profile, compat int }{{8, 1}, {5, 0}} {
		mp4 := filepath.Join(dir, "dv"+string(rune('0'+c.profile))+".mp4")
		tm.Make(t, mp4, tm.Join(tm.Video("1"), tm.PQ())...)
		tm.AddDolbyVision(t, mp4, c.profile, c.compat)
		mkv := strings.TrimSuffix(mp4, ".mp4") + ".mkv"
		tm.Make(t, mkv, "-i", mp4, "-c", "copy")
		for _, f := range []string{mp4, mkv} {
			v := byKind(probeFile(t, p, f), "video")
			if len(v) != 1 || v[0].HDR != "dv" || v[0].Transfer != "pq" || v[0].DolbyVision == nil ||
				*v[0].DolbyVision != (model.DolbyVision{Profile: c.profile, Compat: c.compat}) || v[0].HDR10Plus {
				t.Errorf("%s: %+v", filepath.Base(f), v)
				continue
			}
		}
	}
}

// TestHDR10Plus: HDR10+ is seen on the first frame of a PQ stream, by a
// second ffprobe, in Matroska and MP4. A PQ stream without it is HDR10.
func TestHDR10Plus(t *testing.T) {
	p := newProber(t)
	if !tm.HasEncoder(t, "libx265") {
		t.Skip("this ffmpeg has no libx265")
	}
	dir := t.TempDir()
	for _, name := range []string{"plus.mkv", "plus.mp4"} {
		out := filepath.Join(dir, name)
		tm.HDR10Plus(t, out)
		v := byKind(probeFile(t, p, out), "video")
		if len(v) != 1 || !v[0].HDR10Plus || v[0].HDR != "hdr10" || v[0].Transfer != "pq" || v[0].DolbyVision != nil {
			t.Errorf("%s: %+v", name, v)
		}
	}
	// The same stream without the message, after an audio stream.
	plain := filepath.Join(dir, "plain.mkv")
	tm.Make(t, plain, tm.Join(tm.Tone("440", "1"), tm.Video("1"), []string{"-map", "0:a", "-map", "1:v", "-c:a", "aac"}, tm.PQ())...)
	if v := byKind(probeFile(t, p, plain), "video"); len(v) != 1 || v[0].HDR10Plus || v[0].HDR != "hdr10" || v[0].Index != 1 {
		t.Errorf("plain: %+v", v)
	}
	withAudio := filepath.Join(dir, "plus-after-audio.mkv")
	tm.Make(t, withAudio, tm.Join(tm.Tone("440", "1"), []string{"-i", filepath.Join(dir, "plus.mkv"), "-map", "0:a", "-map", "1:v", "-c:a", "aac", "-c:v", "copy"})...)
	if v := byKind(probeFile(t, p, withAudio), "video"); len(v) != 1 || !v[0].HDR10Plus || v[0].Index != 1 {
		t.Errorf("after an audio stream: %+v", v)
	}
}

// TestMappingOfBothVersions maps the side data as ffprobe 6.1 and 8.0
// print it, checked on files made by both: 8.0 adds dv_md_compression to
// the Dolby Vision record, as a word. A display matrix that cannot be
// read falls back to the angle printed beside it, counter-clockwise.
func TestMappingOfBothVersions(t *testing.T) {
	for name, c := range map[string]struct {
		sideData string
		rotation int
		dv       *model.DolbyVision
	}{
		"6.1 record": {`[{"side_data_type": "DOVI configuration record", "dv_version_major": 1, "dv_version_minor": 0,
			"dv_profile": 8, "dv_level": 6, "rpu_present_flag": 1, "el_present_flag": 0, "bl_present_flag": 1,
			"dv_bl_signal_compatibility_id": 1}]`, 0, &model.DolbyVision{Profile: 8, Compat: 1}},
		"8.0 record": {`[{"side_data_type": "DOVI configuration record", "dv_version_major": 1, "dv_version_minor": 0,
			"dv_profile": 5, "dv_level": 6, "rpu_present_flag": 1, "el_present_flag": 0, "bl_present_flag": 1,
			"dv_bl_signal_compatibility_id": 0, "dv_md_compression": "none"}]`, 0, &model.DolbyVision{Profile: 5, Compat: 0}},
		"matrix":         {`[{"side_data_type": "Display Matrix", "displaymatrix": "\n00000000:            0       65536           0\n00000001:       -65536           0           0\n00000002:            0           0  1073741824\n", "rotation": -90}]`, 90, nil},
		"mirror":         {`[{"side_data_type": "Display Matrix", "displaymatrix": "\n00000000:       -65536           0           0\n00000001:            0       65536           0\n00000002:            0           0  1073741824\n", "rotation": -180}]`, 0, nil},
		"angle only":     {`[{"side_data_type": "Display Matrix", "rotation": 90}]`, 270, nil},
		"angle as text":  {`[{"side_data_type": "Display Matrix", "displaymatrix": "unreadable", "rotation": "-90.00"}]`, 90, nil},
		"nearly upright": {`[{"side_data_type": "Display Matrix", "rotation": -0.4}]`, 0, nil},
		"tilted":         {`[{"side_data_type": "Display Matrix", "rotation": 29}]`, 331, nil},
	} {
		raw := `{"streams": [{"index": 0, "codec_type": "video", "codec_name": "hevc", "color_transfer": "smpte2084",
		  "field_order": "unknown", "side_data_list": ` + c.sideData + `}], "format": {"format_name": "matroska,webm", "start_time": "N/A"}}`
		var out output
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := mapOutput(out, "/x/a.mkv", nil)
		v := got.Streams[0]
		if v.Rotation != c.rotation || v.FieldOrder != "" || v.Transfer != "pq" || got.StartMS != 0 {
			t.Errorf("%s: %+v, start %d", name, v, got.StartMS)
		}
		if (v.DolbyVision == nil) != (c.dv == nil) || c.dv != nil && *v.DolbyVision != *c.dv {
			t.Errorf("%s: dolby vision %+v, want %+v", name, v.DolbyVision, c.dv)
		}
		if want := map[bool]string{true: "dv", false: "hdr10"}[c.dv != nil]; v.HDR != want {
			t.Errorf("%s: hdr %q, want %q", name, v.HDR, want)
		}
	}
}

// TestStartTimeFromJSON: a start time below 0 is kept; one that is not a
// number is 0.
func TestStartTimeFromJSON(t *testing.T) {
	for in, want := range map[string]int64{`"-0.522000"`: -522, `"1.456778"`: 1457, `"N/A"`: 0, `null`: 0} {
		var out output
		raw := `{"streams": [{"index": 0, "codec_type": "video"}], "format": {"format_name": "mpegts", "start_time": ` + in + `}}`
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		if got := mapOutput(out, "/x/a.ts", nil).StartMS; got != want {
			t.Errorf("start_time %s: %d, want %d", in, got, want)
		}
	}
}
