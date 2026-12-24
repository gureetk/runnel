// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"slices"
	"strings"
	"testing"
)

// TestSoundByCodec: a transcode maps sound one stream at a time, by codec:
// what Matroska holds is copied, what it cannot is encoded again, and what
// cannot be read is left out, since one such stream stops the whole
// transcode (docs/05-playback.md, section 4.1).
func TestSoundByCodec(t *testing.T) {
	src := Source{Path: "in", Container: "matroska", Audio: []Sound{
		{Index: 1, Codec: "aac", Channels: 2}, {Index: 2, Codec: ""}, {Index: 3, Codec: "pcm_bluray", Channels: 6},
		{Index: 4, Codec: "ac3", Channels: 6}, {Index: 5, Codec: "ac4", Channels: 2}, {Index: 6, Codec: "adpcm_ima_qt", Channels: 1}}}
	transport := Source{Path: "in", Container: "mpegts", Audio: []Sound{
		{Index: 1, Codec: "aac", Channels: 6}, {Index: 2, Codec: "aac_latm", Channels: 2}, {Index: 3, Codec: "pcm_s8"}}}
	for _, c := range []struct {
		name  string
		src   Source
		audio int
		want  string
	}{
		{"all", src, AllAudio, "-map 0:1? -map 0:3? -map 0:4? -map 0:6? -c copy -c:a:1 flac -c:a:3 flac"},
		{"one that is copied", src, 4, "-map 0:4 -c copy"},
		{"one that is encoded", src, 6, "-map 0:6 -c copy -c:a:0 flac"},
		{"none", src, NoAudio, "-c copy"},
		{"AAC of a transport stream", transport, AllAudio,
			"-map 0:1? -map 0:2? -map 0:3? -c copy -c:a:0 aac -b:a:0 576000 -c:a:2 flac"},
		{"a probe that found none", Source{Path: "in"}, AllAudio, "-map 0:a? -c copy"},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := Args(c.src, Target{V: "h264", Depth: 8, Audio: c.audio}, Hardware{}, Software)
			i, j := slices.Index(args, "-i")+4, slices.Index(args, "-c:v")
			if got := strings.Join(args[i:j], " "); got != c.want {
				t.Errorf("%s\nwant %s", got, c.want)
			}
		})
	}
}

// TestAnOddSizeIsCutToAnEvenOne: x264 and SVT-AV1 take no odd width or
// height; libvpx-vp9 takes both.
func TestAnOddSizeIsCutToAnEvenOne(t *testing.T) {
	const crop = "crop=trunc(iw/2)*2:trunc(ih/2)*2"
	for _, c := range []struct {
		name string
		w, h int
		t    Target
		want string
	}{
		{"odd height, H.264", 1280, 535, Target{V: "h264", Depth: 8}, crop},
		{"odd width, AV1", 853, 480, Target{V: "av1", Depth: 8}, crop},
		{"odd, VP9", 853, 481, Target{V: "vp9", Depth: 8}, ""},
		{"even", 1280, 536, Target{V: "h264", Depth: 8}, ""},
		{"scaled down, which makes both even", 1280, 535, Target{V: "h264", Depth: 8, MaxH: 240}, "scale=-2:240"},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := Args(Source{Path: "in", Width: c.w, Height: c.h}, c.t, Hardware{}, Software)
			got := ""
			if i := slices.Index(args, "-vf"); i >= 0 {
				got = args[i+1]
			}
			if got != c.want {
				t.Errorf("-vf %q, want %q", got, c.want)
			}
		})
	}
}
