// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/testmedia"
)

var av1 = Source{Path: "/media/films/Invented Film (2020)/Invented Film (2020).mkv",
	Codec: "av1", Profile: "Main", Depth: 10, Width: 1920, Height: 1080,
	Subs: []Sub{{Index: 3, Codec: "ass"}, {Index: 4, Codec: "subrip"}}}

func all(t Target) Target {
	t.Audio, t.Subs, t.Fonts = AllAudio, true, true
	return t
}

// TestArgs holds the builder to docs/05-playback.md, sections 4.1 to 4.3:
// a request in, an argument array out.
func TestArgs(t *testing.T) {
	vaapi := Hardware{Device: DefaultDevice}
	head := "-hide_banner -loglevel error -nostdin "
	in := "-i " + av1.Path + " -map 0:0 "
	tail := " -copyts -start_at_zero -max_interleave_delta 500000 -f matroska -flush_packets 1 pipe:1"
	cases := []struct {
		name string
		src  Source
		t    Target
		hw   Hardware
		r    Rung
		want string
	}{
		{"HEVC 10-bit on the GPU, as run on real hardware", av1,
			all(Target{V: "hevc", Depth: 10, StartMS: 65000}), vaapi, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -ss 65.000 -noaccurate_seek " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=format=p010 -c:v hevc_vaapi -profile:v main10 -rc_mode CQP -qp 24 -bf 0" + tail},
		{"HEVC 8-bit on the GPU", av1,
			all(Target{V: "hevc", Depth: 8}), vaapi, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=format=nv12 -c:v hevc_vaapi -profile:v main -rc_mode CQP -qp 24 -bf 0" + tail},
		{"H.264 on the GPU", av1,
			all(Target{V: "h264", Depth: 8}), vaapi, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=format=nv12 -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"another render device is named", av1,
			all(Target{V: "hevc", Depth: 10}), Hardware{Device: "/dev/dri/renderD129"}, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_device /dev/dri/renderD129 -hwaccel_output_format vaapi -noautorotate " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=format=p010 -c:v hevc_vaapi -profile:v main10 -rc_mode CQP -qp 24 -bf 0" + tail},
		{"software decode, hardware encode", av1,
			all(Target{V: "hevc", Depth: 10, StartMS: 65000}), vaapi, HardwareEncode,
			head + "-vaapi_device /dev/dri/renderD128 -ss 65.000 -noaccurate_seek " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf format=p010,hwupload -c:v hevc_vaapi -profile:v main10 -rc_mode CQP -qp 24 -bf 0" + tail},
		{"software H.264, the tested form", av1,
			all(Target{V: "h264", Depth: 8, StartMS: 65000}), vaapi, Software,
			head + "-ss 65.000 -noaccurate_seek " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"an exact seek has no -noaccurate_seek", av1,
			all(Target{V: "h264", Depth: 8, StartMS: 1234567, Exact: true}), vaapi, Software,
			head + "-ss 1234.567 " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"one audio stream, no subtitles, no fonts", av1,
			Target{V: "h264", Depth: 8, Audio: 3}, vaapi, Software,
			head + in + "-map 0:3 -c copy -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"no audio, for the sidecar", av1,
			Target{V: "h264", Depth: 8, Audio: NoAudio, Subs: false, Fonts: false}, vaapi, Software,
			head + in + "-c copy -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"max_h on the GPU", av1,
			all(Target{V: "hevc", Depth: 10, MaxH: 720}), vaapi, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=w=-2:h=720:format=p010 -c:v hevc_vaapi -profile:v main10 -rc_mode CQP -qp 24 -bf 0" + tail},
		{"max_h, software decode, hardware encode", av1,
			all(Target{V: "h264", Depth: 8, MaxH: 720}), vaapi, HardwareEncode,
			head + "-vaapi_device /dev/dri/renderD128 " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale=-2:720,format=nv12,hwupload -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"max_h in software", av1,
			all(Target{V: "h264", Depth: 8, MaxH: 720}), vaapi, Software,
			head + in + "-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale=-2:720 -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"max_h at or above the source's height scales nothing", av1,
			all(Target{V: "h264", Depth: 8, MaxH: 1080}), vaapi, Software,
			head + in + "-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"VP9 10-bit on the GPU", av1,
			all(Target{V: "vp9", Depth: 10, StartMS: 65000}), vaapi, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -ss 65.000 -noaccurate_seek " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=format=p010 -c:v vp9_vaapi -rc_mode CQP -global_quality 128 -bf 0" + tail},
		{"VP9 8-bit on the GPU", av1,
			all(Target{V: "vp9", Depth: 8}), vaapi, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=format=nv12 -c:v vp9_vaapi -rc_mode CQP -global_quality 128 -bf 0" + tail},
		{"AV1 10-bit on the GPU", av1,
			all(Target{V: "av1", Depth: 10}), vaapi, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale_vaapi=format=p010 -c:v av1_vaapi -rc_mode CQP -global_quality 128 -bf 0" + tail},
		{"AV1 8-bit, software decode, hardware encode, scaled", av1,
			all(Target{V: "av1", Depth: 8, MaxH: 720}), vaapi, HardwareEncode,
			head + "-vaapi_device /dev/dri/renderD128 " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale=-2:720,format=nv12,hwupload -c:v av1_vaapi -rc_mode CQP -global_quality 128 -bf 0" + tail},
		{"software VP9 at 10 bits", av1,
			all(Target{V: "vp9", Depth: 10, StartMS: 65000}), vaapi, Software,
			head + "-ss 65.000 -noaccurate_seek " + in +
				"-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -c:v libvpx-vp9 -deadline realtime -cpu-used 8 -row-mt 1 -tile-columns 2 -lag-in-frames 0 -crf 32 -b:v 0 -pix_fmt yuv420p10le" + tail},
		{"software VP9 at 8 bits, scaled", av1,
			all(Target{V: "vp9", Depth: 8, MaxH: 720}), vaapi, Software,
			head + in + "-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale=-2:720 -c:v libvpx-vp9 -deadline realtime -cpu-used 8 -row-mt 1 -tile-columns 2 -lag-in-frames 0 -crf 32 -b:v 0 -pix_fmt yuv420p" + tail},
		{"software AV1 at 10 bits", av1,
			all(Target{V: "av1", Depth: 10}), vaapi, Software,
			head + in + "-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -c:v libsvtav1 -preset 12 -crf 35 -svtav1-params pred-struct=1 -pix_fmt yuv420p10le" + tail},
		{"software AV1 at 8 bits, scaled", av1,
			all(Target{V: "av1", Depth: 8, MaxH: 720}), vaapi, Software,
			head + in + "-map 0:a? -map 0:3? -map 0:4? -map 0:t? -c copy -vf scale=-2:720 -c:v libsvtav1 -preset 12 -crf 35 -svtav1-params pred-struct=1 -pix_fmt yuv420p" + tail},
	}
	for _, c := range cases {
		got := Args(c.src, c.t, c.hw, c.r)
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, strings.Join(got, " "), c.want)
		}
	}
}

// TestArgsForFilesThatAreNotMatroska holds the builder to
// docs/05-playback.md, section 4.1, for what a phone, a camera or a
// broadcast writes: the probe's video stream by its index, a turn made by
// filters on every rung with the file's own set aside, deinterlacing ahead
// of the turn, max_h on the height as shown, and subtitles mapped by codec.
func TestArgsForFilesThatAreNotMatroska(t *testing.T) {
	vaapi := Hardware{Device: DefaultDevice}
	head := "-hide_banner -loglevel error -nostdin "
	tail := " -copyts -start_at_zero -max_interleave_delta 500000 -f matroska -flush_packets 1 pipe:1"
	phone := Source{Path: "/media/videos/Clip.mov", Codec: "h264", Profile: "High", Depth: 8, Width: 1920, Height: 1080, Rotation: 90}
	field := Source{Path: "/media/recordings/Night.ts", Video: 1, Codec: "mpeg2video", Profile: "Main", Depth: 8, Width: 720, Height: 576,
		Interlaced: true, Subs: []Sub{{Index: 3, Codec: "dvb_subtitle"}, {Index: 4, Codec: "dvb_teletext"}}}
	turned := func(src Source, deg int) Source { src.Rotation = deg; return src }
	captions := Source{Path: "/media/videos/Harbor.mp4", Video: 1, Codec: "h264", Profile: "High", Depth: 8, Width: 640, Height: 360,
		Subs: []Sub{{Index: 3, Codec: "ttml"}, {Index: 4, Codec: "mov_text"}, {Index: 5, Codec: "eia_608"}, {Index: 6, Codec: "mov_text"}}}
	h264 := Target{V: "h264", Depth: 8, Audio: AllAudio, Subs: true}
	cases := []struct {
		name string
		src  Source
		t    Target
		r    Rung
		want string
	}{
		{"a phone's video, turned a quarter clockwise, on the GPU", phone, h264, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-vf transpose_vaapi=dir=clock,scale_vaapi=format=nv12 -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"the same, software decode, hardware encode", phone, h264, HardwareEncode,
			head + "-vaapi_device /dev/dri/renderD128 -display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-vf transpose=clock,format=nv12,hwupload -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"the same in software", phone, h264, Software,
			head + "-display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-vf transpose=clock -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"a half turn on the GPU", turned(phone, 180), h264, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-vf transpose_vaapi=dir=reversal,scale_vaapi=format=nv12 -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"a half turn in software", turned(phone, 180), h264, Software,
			head + "-display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-vf hflip,vflip -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"a quarter turn the other way on the GPU", turned(phone, 270), h264, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-vf transpose_vaapi=dir=cclock,scale_vaapi=format=nv12 -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"a quarter turn the other way in software", turned(phone, 270), h264, Software,
			head + "-display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-vf transpose=cclock -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"a turn that is not a quarter is set aside and not made", turned(phone, 315), h264, Software,
			head + "-display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -map 0:a? -c copy " +
				"-c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"max_h counts the height as shown, on the GPU", phone, Target{V: "hevc", Depth: 8, MaxH: 720, Audio: NoAudio}, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -c copy " +
				"-vf transpose_vaapi=dir=clock,scale_vaapi=w=-2:h=720:format=nv12 -c:v hevc_vaapi -profile:v main -rc_mode CQP -qp 24 -bf 0" + tail},
		{"max_h counts the height as shown, software decode", phone, Target{V: "h264", Depth: 8, MaxH: 720, Audio: NoAudio}, HardwareEncode,
			head + "-vaapi_device /dev/dri/renderD128 -display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -c copy " +
				"-vf transpose=clock,scale=-2:720,format=nv12,hwupload -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"max_h counts the height as shown, in software", phone, Target{V: "h264", Depth: 8, MaxH: 1280, Audio: NoAudio}, Software,
			head + "-display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -c copy " +
				"-vf transpose=clock,scale=-2:1280 -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"max_h above the height as shown scales nothing", phone, Target{V: "h264", Depth: 8, MaxH: 1920, Audio: NoAudio}, Software,
			head + "-display_rotation:0 0 -i /media/videos/Clip.mov -map 0:0 -c copy " +
				"-vf transpose=clock -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"an interlaced broadcast on the GPU, its teletext left out", field, h264, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -i /media/recordings/Night.ts -map 0:1 -map 0:a? -map 0:3? -c copy " +
				"-vf deinterlace_vaapi,scale_vaapi=format=nv12 -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"the same, software decode, hardware encode", field, h264, HardwareEncode,
			head + "-vaapi_device /dev/dri/renderD128 -i /media/recordings/Night.ts -map 0:1 -map 0:a? -map 0:3? -c copy " +
				"-vf yadif,format=nv12,hwupload -c:v h264_vaapi -profile:v high -rc_mode CQP -qp 23 -bf 0" + tail},
		{"the same in software, from 10 s in", field, Target{V: "h264", Depth: 8, StartMS: 10000, Audio: AllAudio, Subs: true}, Software,
			head + "-ss 10.000 -noaccurate_seek -i /media/recordings/Night.ts -map 0:1 -map 0:a? -map 0:3? -c copy " +
				"-vf yadif -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"interlaced and turned: the fields first, then the turn, then the scale", turned(field, 90), Target{V: "hevc", Depth: 8, MaxH: 480, Audio: NoAudio}, HardwareBoth,
			head + "-hwaccel vaapi -hwaccel_output_format vaapi -noautorotate -display_rotation:1 0 -i /media/recordings/Night.ts -map 0:1 -c copy " +
				"-vf deinterlace_vaapi,transpose_vaapi=dir=clock,scale_vaapi=w=-2:h=480:format=nv12 -c:v hevc_vaapi -profile:v main -rc_mode CQP -qp 24 -bf 0" + tail},
		{"the same in software", turned(field, 90), Target{V: "h264", Depth: 8, MaxH: 480, Audio: NoAudio}, Software,
			head + "-display_rotation:1 0 -i /media/recordings/Night.ts -map 0:1 -c copy " +
				"-vf yadif,transpose=clock,scale=-2:480 -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"an MP4's timed text converted, by its place among the subtitles kept", captions, h264, Software,
			head + "-i /media/videos/Harbor.mp4 -map 0:1 -map 0:a? -map 0:4? -map 0:6? -c copy -c:s:0 srt -c:s:1 srt " +
				"-c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
		{"no subtitles asked for", captions, Target{V: "h264", Depth: 8, Audio: AllAudio}, Software,
			head + "-i /media/videos/Harbor.mp4 -map 0:1 -map 0:a? -c copy -c:v libx264 -preset ultrafast -crf 23 -pix_fmt yuv420p" + tail},
	}
	for _, c := range cases {
		got := Args(c.src, c.t, vaapi, c.r)
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, strings.Join(got, " "), c.want)
		}
	}
}

// TestSubtitlesByCodec: what Matroska holds is copied, MP4's timed text is
// converted, and the rest is left out, as the detail says.
func TestSubtitlesByCodec(t *testing.T) {
	copied := []string{"subrip", "ass", "webvtt", "text", "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle"}
	left := []string{"ttml", "eia_608", "dvb_teletext", "hdmv_text_subtitle", "arib_caption", "xsub", ""}
	ways := map[string]string{"mov_text": "srt"}
	for _, c := range copied {
		ways[c] = "copy"
	}
	for _, c := range left {
		ways[c] = ""
	}
	for codec, want := range ways {
		if got := subtitleCodec(codec); got != want || InTranscode(codec) != (want != "") {
			t.Errorf("%q: %q, in a transcode %v", codec, got, InTranscode(codec))
		}
	}
}

// TestAPathIsOneArgument: a path with spaces, quotes and a leading dash
// stays one argument, after -i.
func TestAPathIsOneArgument(t *testing.T) {
	src := av1
	src.Path = `/media/films/-it's "odd" (2020)/a b.mkv`
	a := Args(src, all(Target{V: "h264", Depth: 8}), Hardware{}, Software)
	for i, s := range a {
		if s == "-i" {
			if a[i+1] != src.Path {
				t.Fatalf("after -i: %q", a[i+1])
			}
			return
		}
	}
	t.Fatal("no -i")
}

func TestLadder(t *testing.T) {
	cases := []struct {
		t                  Target
		hardware, software bool
		want               []Rung
	}{
		{Target{V: "hevc", Depth: 10}, true, true, []Rung{HardwareBoth, HardwareEncode}},
		{Target{V: "h264", Depth: 8}, true, true, []Rung{HardwareBoth, HardwareEncode, Software}},
		{Target{V: "h264", Depth: 8}, false, true, []Rung{Software}},
		{Target{V: "hevc", Depth: 8}, false, true, nil},
		{Target{V: "h264", Depth: 8}, true, false, []Rung{HardwareBoth, HardwareEncode}},
		{Target{V: "h264", Depth: 8}, false, false, nil},
		// VP9 and AV1 have a software encoder at both depths, and a GPU's
		// first when it has one.
		{Target{V: "vp9", Depth: 10}, false, true, []Rung{Software}},
		{Target{V: "vp9", Depth: 8}, true, true, []Rung{HardwareBoth, HardwareEncode, Software}},
		{Target{V: "av1", Depth: 10}, true, false, []Rung{HardwareBoth, HardwareEncode}},
		{Target{V: "av1", Depth: 8}, false, true, []Rung{Software}},
		{Target{V: "av1", Depth: 8}, false, false, nil},
	}
	for _, c := range cases {
		if got := Ladder(c.t, c.hardware, c.software); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Ladder(%+v, %v, %v) = %v, want %v", c.t, c.hardware, c.software, got, c.want)
		}
	}
	for _, c := range []struct {
		t    Target
		r    Rung
		want string
	}{
		{Target{V: "hevc", Depth: 10}, HardwareEncode, "hevc_vaapi"},
		{Target{V: "h264", Depth: 8}, HardwareBoth, "h264_vaapi"},
		{Target{V: "h264", Depth: 8}, Software, "libx264"},
		{Target{V: "vp9", Depth: 10}, HardwareBoth, "vp9_vaapi"},
		{Target{V: "vp9", Depth: 8}, Software, "libvpx-vp9"},
		{Target{V: "av1", Depth: 10}, HardwareEncode, "av1_vaapi"},
		{Target{V: "av1", Depth: 8}, Software, "libsvtav1"},
		// No software encoder: HEVC, and H.264 above 8 bits.
		{Target{V: "hevc", Depth: 8}, Software, ""},
		{Target{V: "h264", Depth: 10}, Software, ""},
	} {
		if got := Encoder(c.t, c.r); got != c.want {
			t.Errorf("Encoder(%+v, %v) = %q, want %q", c.t, c.r, got, c.want)
		}
	}
}

// TestCodecs: the codecs a transcode can be asked for, and which of them
// can be asked for at 10 bits.
func TestCodecs(t *testing.T) {
	if !reflect.DeepEqual(Codecs, []string{"hevc", "h264", "vp9", "av1"}) {
		t.Errorf("Codecs %v", Codecs)
	}
	for v, want := range map[string]bool{"hevc": true, "h264": false, "vp9": true, "av1": true, "": false} {
		if TenBit(v) != want {
			t.Errorf("TenBit(%q) = %v", v, !want)
		}
	}
}

// TestSVTAV1IsToldToBeQuiet: SVT-AV1 prints its settings on standard
// error whatever ffmpeg's log level is, and the server reads that stream
// for what went wrong, so its child is started with SVT_LOG set. No other
// encoder's child is given more than every child is.
func TestSVTAV1IsToldToBeQuiet(t *testing.T) {
	every := config.ChildEnv()
	for _, encoder := range []string{"libx264", "av1_vaapi", "libvpx-vp9"} {
		if !slices.Equal(Environ(encoder), every) {
			t.Errorf("%s got an environment of its own", encoder)
		}
	}
	env := Environ("libsvtav1")
	if len(env) != len(every)+1 || env[len(env)-1] != "SVT_LOG=1" {
		t.Errorf("libsvtav1's environment is every child's and SVT_LOG: %d entries, every child's %d", len(env), len(every))
	}
}

// TestFailuresAreRemembered by the source's codec, profile and depth and
// the target, so that the next request starts on the rung that works.
func TestFailuresAreRemembered(t *testing.T) {
	var f Failures
	h264 := Target{V: "h264", Depth: 8}
	rungs := Ladder(h264, true, true)
	f.Failed(av1, h264, HardwareBoth, "said")
	if got := f.Skip(av1, h264, rungs); !reflect.DeepEqual(got, []Rung{HardwareEncode, Software}) {
		t.Errorf("after rung 1 failed: %v", got)
	}
	other := av1
	other.Path = "/media/another.mkv" // the same kind of source
	f.Failed(other, h264, HardwareEncode, "said")
	if got := f.Skip(av1, h264, rungs); !reflect.DeepEqual(got, []Rung{Software}) {
		t.Errorf("after rung 2 failed too: %v", got)
	}
	eightBit := av1
	eightBit.Depth = 8
	if got := f.Skip(eightBit, h264, rungs); !reflect.DeepEqual(got, rungs) {
		t.Errorf("another bit depth: %v", got)
	}
	if got := f.Skip(av1, Target{V: "hevc", Depth: 10}, Ladder(Target{V: "hevc", Depth: 10}, true, true)); len(got) != 2 {
		t.Errorf("another target: %v", got)
	}
}

// TestAFailureIsForgotten after ten minutes, and at once when cleared.
func TestAFailureIsForgotten(t *testing.T) {
	now := time.UnixMilli(1795200000000)
	f := Failures{Now: func() time.Time { return now }}
	h264 := Target{V: "h264", Depth: 8}
	rungs := Ladder(h264, true, true)
	f.Failed(av1, h264, HardwareBoth, "Device creation failed")
	now = now.Add(4 * time.Minute)
	f.Failed(av1, h264, HardwareEncode, "Failed to upload frame")
	got := f.Tripped()
	if len(got) != 2 || got[0].Rung != HardwareBoth || got[0].Encoder != "h264_vaapi" || got[0].Codec != "av1" ||
		got[0].Profile != av1.Profile || got[0].Depth != 10 || got[0].V != "h264" || got[0].VDepth != 8 ||
		got[0].Error != "Device creation failed" || !got[0].Until.Equal(got[0].At.Add(10*time.Minute)) ||
		got[1].Rung != HardwareEncode {
		t.Fatalf("tripped %+v", got)
	}
	now = now.Add(6*time.Minute - time.Millisecond)
	if got := f.Skip(av1, h264, rungs); !reflect.DeepEqual(got, []Rung{Software}) {
		t.Errorf("a moment before ten minutes: %v", got)
	}
	now = now.Add(time.Millisecond)
	if got := f.Skip(av1, h264, rungs); !reflect.DeepEqual(got, []Rung{HardwareBoth, Software}) {
		t.Errorf("ten minutes after the first failed: %v", got)
	}
	if got := f.Tripped(); len(got) != 1 || got[0].Rung != HardwareEncode {
		t.Errorf("tripped %+v", got)
	}
	f.Clear()
	if got := f.Skip(av1, h264, rungs); !reflect.DeepEqual(got, rungs) || len(f.Tripped()) != 0 {
		t.Errorf("after Clear: %v, %+v", got, f.Tripped())
	}
}

// TestTheSoftwareRungStreams runs the software rung on a generated file
// with two audio tracks, an ASS track and a font: the output is Matroska
// from a keyframe at or before the start, with the file's own timestamps
// less its start time, the streams asked for, and H.264 video.
func TestTheSoftwareRungStreams(t *testing.T) {
	ffmpeg, ffprobe := testmedia.Tools(t)
	if !testmedia.HasEncoder(t, "libx264") {
		t.Skip("this ffmpeg has no libx264")
	}
	dir := t.TempDir()
	ass := filepath.Join(dir, "subs.ass")
	writeASS(t, ass)
	font := filepath.Join(dir, "font.ttf")
	if err := writeFile(font, bytes.Repeat([]byte{0}, 4096)); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "Invented Film (2021).mkv")
	testmedia.Make(t, src, testmedia.Join(
		[]string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=12"},
		testmedia.Tone("440", "12"), testmedia.Tone("660", "12"),
		[]string{"-i", ass, "-attach", font, "-metadata:s:t", "mimetype=font/ttf",
			"-map", "0", "-map", "1", "-map", "2", "-map", "3",
			"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "aac", "-c:s", "ass"},
	)...)

	run := func(tg Target) (string, []byte) {
		out := filepath.Join(dir, "out.mkv")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, ffmpeg, Args(Source{Path: src, Width: 320, Height: 180, Subs: []Sub{{Index: 3, Codec: "ass"}}}, tg, Hardware{}, Software)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("ffmpeg: %v: %s", err, stderr.String())
		}
		if err := writeFile(out, stdout.Bytes()); err != nil {
			t.Fatal(err)
		}
		return out, stdout.Bytes()
	}

	out, b := run(all(Target{V: "h264", Depth: 8, StartMS: 5000}))
	if !bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		t.Fatalf("the output is not Matroska: % x", b[:min(len(b), 8)])
	}
	streams := probeStreams(t, ffprobe, out)
	if got := strings.Join(streams, ","); got != "video:h264,audio:aac,audio:aac,subtitle:ass,attachment:" {
		t.Errorf("streams %s", got)
	}
	// A keyframe at or before 5 s, where the demuxer's seek lands, and the
	// file's own time rather than zero. Keyframes are a second apart. The
	// file starts with its sound, 23 ms before its picture.
	first := firstVideoTime(t, ffprobe, out)
	if first < 3.9 || first > 5.001 {
		t.Errorf("the first frame is at %.3f s, not at a keyframe at or before 5 s", first)
	}

	out, _ = run(Target{V: "h264", Depth: 8, Audio: 2, StartMS: 0})
	if got := strings.Join(probeStreams(t, ffprobe, out), ","); got != "video:h264,audio:aac" {
		t.Errorf("one audio stream: %s", got)
	}
}

func writeFile(path string, b []byte) error {
	return os.WriteFile(path, b, 0o644)
}

func writeASS(t *testing.T, path string) {
	t.Helper()
	s := "[Script Info]\nScriptType: v4.00+\nPlayResX: 320\nPlayResY: 180\n\n" +
		"[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n" +
		"Style: Default,Sans,20,&H00FFFFFF,&H00FFFFFF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1\n\n" +
		"[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:06.00,0:00:08.00,Default,,0,0,0,,An invented line\n"
	if err := writeFile(path, []byte(s)); err != nil {
		t.Fatal(err)
	}
}

func probeStreams(t *testing.T, ffprobe, path string) []string {
	t.Helper()
	b, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "stream=codec_type,codec_name", "-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	var v struct {
		Streams []struct {
			Type string `json:"codec_type"`
			Name string `json:"codec_name"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range v.Streams {
		out = append(out, s.Type+":"+s.Name)
	}
	return out
}

func firstVideoTime(t *testing.T, ffprobe, path string) float64 {
	t.Helper()
	b, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts_time",
		"-read_intervals", "%+#1", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	var f float64
	if _, err := fmt.Sscan(strings.TrimSpace(string(b)), &f); err != nil {
		t.Fatalf("pts %q: %v", b, err)
	}
	return f
}

// TestSoftwareFitsUpTo1080p: VP9 and AV1 above 1080p are encoded in
// software only where a child may take 2,048 MiB (docs/05-playback.md,
// section 4.2). The size is that of the picture as it would be made: turned
// and scaled.
func TestSoftwareFitsUpTo1080p(t *testing.T) {
	uhd := Source{Width: 3840, Height: 2160}
	for _, c := range []struct {
		name   string
		src    Source
		v      string
		maxH   int
		maxRSS int64
		want   bool
	}{
		{"4K to AV1", uhd, "av1", 0, DefaultMaxRSS, false},
		{"4K to VP9", uhd, "vp9", 0, DefaultMaxRSS, false},
		{"4K to H.264", uhd, "h264", 0, DefaultMaxRSS, true},
		{"4K scaled to 1080", uhd, "av1", 1080, DefaultMaxRSS, true},
		{"4K scaled to 1440", uhd, "av1", 1440, DefaultMaxRSS, false},
		{"4K with a raised limit", uhd, "av1", 0, 2048 << 20, true},
		{"4K with a limit just under", uhd, "av1", 0, 2047 << 20, false},
		{"1080p", Source{Width: 1920, Height: 1080}, "av1", 0, DefaultMaxRSS, true},
		{"1080p coded as 1088 lines", Source{Width: 1920, Height: 1088}, "vp9", 0, DefaultMaxRSS, true},
		{"1440p", Source{Width: 2560, Height: 1440}, "vp9", 0, DefaultMaxRSS, false},
		{"a wide 4K film", Source{Width: 3840, Height: 1600}, "av1", 0, DefaultMaxRSS, false},
		{"a wide 4K film scaled", Source{Width: 3840, Height: 1600}, "av1", 1080, DefaultMaxRSS, true},
		{"an upright 1080p phone video", Source{Width: 1920, Height: 1080, Rotation: 90}, "av1", 0, DefaultMaxRSS, true},
		{"an upright 4K phone video", Source{Width: 3840, Height: 2160, Rotation: 270}, "av1", 0, DefaultMaxRSS, false},
		{"an upright 4K phone video scaled", Source{Width: 3840, Height: 2160, Rotation: 90}, "av1", 1080, DefaultMaxRSS, true},
		{"a size not known", Source{}, "av1", 0, DefaultMaxRSS, true},
	} {
		if got := softwareFits(c.src, Target{V: c.v, Depth: 8, MaxH: c.maxH}, c.maxRSS); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
