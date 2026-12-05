// SPDX-License-Identifier: GPL-3.0-or-later

package testmedia

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// The shapes of files that phones, cameras, broadcasts and taggers write,
// which a transcode has to turn, deinterlace, map and time right
// (docs/05-playback.md, section 4.1). Each is made from ffmpeg's test
// sources, with invented lines.

// Phone writes to out (.mov or .mp4) a phone's video held upright, of
// seconds length: a 640x360 H.264 picture with AAC, coded on its side, and
// a display matrix that turns it a quarter clockwise to be shown, as a
// phone writes it. ffprobe prints the matrix's angle as -90, and the probe
// keeps a rotation of 90. The test picture is not symmetric, so a turn the
// wrong way shows.
func Phone(t testing.TB, out, seconds string) {
	t.Helper()
	plain := filepath.Join(t.TempDir(), "plain.mp4")
	Make(t, plain, Join([]string{"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30:duration=" + seconds}, Tone("440", seconds),
		[]string{"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac"})...)
	Make(t, out, "-display_rotation", "-90", "-i", plain, "-c", "copy")
}

// Interlaced writes to out a broadcast's recording of seconds length, as a
// transport stream: 720x576 MPEG-2 at 25 frames a second, each frame two
// fields a 50th of a second apart, the top field first, with MP2 audio.
// The fields are of a moving picture, so a frame shown without
// deinterlacing is combed, as ffmpeg's idet filter finds. A transport
// stream starts past 0: ffmpeg writes its first picture at about 1.4 s.
func Interlaced(t testing.TB, out, seconds string) {
	t.Helper()
	Make(t, out, Join([]string{"-f", "lavfi", "-i", "testsrc2=size=720x576:rate=50:duration=" + seconds}, Tone("440", seconds),
		[]string{"-vf", "tinterlace=mode=interleave_top,setfield=tff", "-flags", "+ilme+ildct", "-c:v", "mpeg2video", "-top", "1",
			"-b:v", "8M", "-c:a", "mp2", "-f", "mpegts"})...)
}

// Camera writes to out a camera's MP4 of seconds length: 640x360 H.264 at
// 25 frames a second with a keyframe each second, and AAC, whose times
// start at start seconds, as a cut from a longer recording's may. With an
// srt file, its lines come twice: as MP4's timed text (mov_text) in
// English, and as TTML, which ffmpeg reads and Matroska cannot hold.
func Camera(t testing.TB, out, seconds, start, srt string) {
	t.Helper()
	args := Join([]string{"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=" + seconds}, Tone("440", seconds))
	maps := []string{"-map", "0", "-map", "1"}
	codecs := []string{"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-pix_fmt", "yuv420p", "-c:a", "aac"}
	if srt != "" {
		args = append(args, "-i", srt)
		maps = append(maps, "-map", "2", "-map", "2")
		codecs = append(codecs, "-c:s:0", "mov_text", "-c:s:1", "ttml", "-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=eng")
	}
	Make(t, out, Join(args, maps, codecs, []string{"-output_ts_offset", start, "-f", "mp4"})...)
}

// CoverFirst writes to out an MP4 of seconds length, 640x360 H.264 at 30
// frames a second with AAC, tagged with a cover picture whose stream is the
// file's first: its tags come before its tracks, as some taggers write
// them, and ffmpeg reads the cover as stream 0, a video stream marked as
// attached. ffmpeg itself writes the tags after the tracks, so they are
// moved by hand: inside the movie box, which keeps its size, so no offset
// into the media data moves.
func CoverFirst(t testing.TB, out, seconds string) {
	t.Helper()
	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.jpg")
	Make(t, cover, "-f", "lavfi", "-i", "color=c=red:size=300x300", "-frames:v", "1")
	Make(t, out, Join([]string{"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30:duration=" + seconds}, Tone("440", seconds),
		[]string{"-i", cover, "-map", "0", "-map", "1", "-map", "2", "-c:v:0", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
			"-c:v:1", "copy", "-disposition:v:1", "attached_pic", "-c:a", "aac", "-f", "mp4"})...)

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	type box struct {
		off, size int
		kind      string
	}
	children := func(start, end int) []box {
		var out []box
		for i := start; i+8 <= end; {
			size := int(binary.BigEndian.Uint32(data[i:]))
			if size < 8 || i+size > end {
				t.Fatalf("a box at %d does not fit", i)
			}
			out = append(out, box{i, size, string(data[i+4 : i+8])})
			i += size
		}
		return out
	}
	for _, moov := range children(0, len(data)) {
		if moov.kind != "moov" {
			continue
		}
		var trak, udta *box
		for _, b := range children(moov.off+8, moov.off+moov.size) {
			switch {
			case b.kind == "trak" && trak == nil:
				trak = &b
			case b.kind == "udta":
				udta = &b
			}
		}
		if trak == nil || udta == nil || udta.off < trak.off {
			t.Fatalf("%s: no tags after the tracks to move", out)
		}
		// The boxes from the first track to the tags, and the tags: swapped.
		tracks := bytes.Clone(data[trak.off:udta.off])
		tags := bytes.Clone(data[udta.off : udta.off+udta.size])
		copy(data[trak.off:], tags)
		copy(data[trak.off+len(tags):], tracks)
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("%s: no movie box", out)
}
