// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gureetk/runnel/internal/play"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// TestSoundThatMatroskaCannotCopy: a file whose sound cannot be copied into
// the stream plays all the same (docs/05-playback.md, section 4.1): AAC of
// a transport stream is encoded again, a Blu-ray's and a DVD's PCM, and
// signed 8-bit PCM, become FLAC, and the rest is copied. A picture of an
// odd size is cut to an even one.
func TestSoundThatMatroskaCannotCopy(t *testing.T) {
	const (
		transport = "Aerial Recording (2019)/Aerial Recording (2019).ts"
		disc      = "Disc Copy (2011)/Disc Copy (2011).m2ts"
		old       = "Old Clip (2004)/Old Clip (2004).mov"
		odd       = "Odd Frame (2014)/Odd Frame (2014).mkv"
	)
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
	picture := []string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=3"}
	h264In := []string{"-map", "0", "-map", "1", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-pix_fmt", "yuv420p"}
	tm.Make(t, at(transport), tm.Join(picture, tm.Tone("440", "3"), h264In, []string{"-c:a", "aac", "-f", "mpegts"})...)
	tm.Make(t, at(disc), tm.Join(picture, tm.Tone("440", "3"), tm.Tone("660", "3"), h264In,
		[]string{"-map", "2", "-ar", "48000", "-ac", "2", "-c:a:0", "pcm_bluray", "-c:a:1", "ac3", "-f", "mpegts", "-mpegts_m2ts_mode", "1"})...)
	tm.Make(t, at(old), tm.Join(picture, tm.Tone("440", "3"), h264In, []string{"-c:a", "pcm_s8"})...)
	tm.Make(t, at(odd), tm.Join([]string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=3,format=yuv444p,crop=319:179"},
		tm.Tone("440", "3"), []string{"-map", "0", "-map", "1", "-c:v", "ffv1", "-pix_fmt", "yuv420p", "-c:a", "aac"})...)
	b.scanFilms(t)
	f := &fakeEncoders{res: softwareH264}
	b.encoders = f
	tr := play.NewTranscoder(play.TranscoderConfig{FFmpeg: ffmpeg, Slots: 1, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, f)
	t.Cleanup(tr.Close)
	b.transcodes = tr
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)

	for _, c := range []struct {
		title string
		want  []string
	}{
		{"Aerial Recording", []string{"h264", "aac"}},
		{"Disc Copy", []string{"h264", "flac", "ac3"}},
		{"Old Clip", []string{"h264", "flac"}},
		{"Odd Frame", []string{"h264", "aac"}},
	} {
		t.Run(c.title, func(t *testing.T) {
			file := b.fileOf(t, c.title)
			for _, a := range file.Audio {
				if !a.InTranscode {
					t.Errorf("track %s is said to be left out", *a.Codec)
				}
			}
			out := b.transcodeAll(t, srv.URL, file.ID, "v=h264")
			var got []string
			for _, s := range streamsOf(t, out) {
				got = append(got, s.Codec)
				if s.Type == "video" && (s.Width%2 != 0 || s.Height%2 != 0) {
					t.Errorf("the picture is %dx%d", s.Width, s.Height)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("streams %v, want %v", got, c.want)
			}
			waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
		})
	}
}
