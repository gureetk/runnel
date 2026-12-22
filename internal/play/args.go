// SPDX-License-Identifier: GPL-3.0-or-later

// Package play turns a playback request into ffmpeg children and relays
// what they write: the argument builder and its fallback ladder
// (docs/05-playback.md, section 4).
package play

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultDevice is the render device that ffmpeg is left to find by itself
// when it decodes on the GPU, as it did where the hardware form was run
// (docs/05-playback.md, section 12).
const DefaultDevice = "/dev/dri/renderD128"

// Source is what the builder needs to know about the file, as its probe
// found it.
type Source struct {
	Path string
	// Video is the index of the video stream to encode: the probe's first,
	// which is never a cover's picture. ffmpeg's own first video stream,
	// 0:v:0, can be one (docs/05-playback.md, section 4.1).
	Video int
	// The video stream's codec and profile as ffprobe names them, and its
	// bit depth: they key the failures remembered.
	Codec   string
	Profile string
	Depth   int
	// Width and Height are the video's as coded, before Rotation. Zero is
	// unknown.
	Width, Height int
	// Rotation is the clockwise turn that shows the picture upright, in
	// whole degrees from 0 to 359, as the probe keeps it. Every rung makes
	// a quarter turn or a half turn itself, and none makes another.
	Rotation int
	// Interlaced is video whose field order the probe found. Every rung
	// deinterlaces it.
	Interlaced bool
	// Subs are the file's subtitle streams, in the order of their indexes.
	Subs []Sub
	// DurationMS is the file's length as probed, 0 when not known, and
	// Fingerprint the scan's of its content, "" when it could not be read.
	// The command depends on neither.
	DurationMS  int64
	Fingerprint string
}

// Sub is a subtitle stream of a file.
type Sub struct {
	Index int
	Codec string // as ffprobe names it
}

// subtitleCodec is what a transcode does with a subtitle stream of a codec,
// as ffprobe names it: "copy" for one that Matroska holds, "srt" for one it
// converts to SubRip (the name of ffmpeg's encoder of it), and "" for one
// it leaves out (docs/05-playback.md, section 4.1). Matroska's muxer holds
// these, and ffmpeg 6.1.1 and 8.0.1 copied each of them into a transcode's
// stream. It also takes Blu-ray's text subtitles (hdmv_text_subtitle) and
// ARIB captions (arib_caption), which ffmpeg cannot make to try: until a
// run shows that they copy, they are left out, since a stream that fails
// to copy stops the whole transcode.
func subtitleCodec(codec string) string {
	switch codec {
	case "subrip", "ass", "webvtt", "text", "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle":
		return "copy"
	case "mov_text":
		// MP4's timed text, which Matroska cannot hold. As SubRip it keeps
		// its bold, italics and underlining, and leaves the rest of its
		// look to the player.
		return "srt"
	}
	return ""
}

// InTranscode reports whether a transcode with subtitles carries a
// subtitle stream of this codec, as ffprobe names it, copied or converted.
// The others are left out (docs/04-api.md, section 2.2).
func InTranscode(codec string) bool { return subtitleCodec(codec) != "" }

// shownHeight is the height of the picture as it is shown, after its turn:
// the coded width for a quarter turn.
func (s Source) shownHeight() int {
	if s.Rotation == 90 || s.Rotation == 270 {
		return s.Width
	}
	return s.Height
}

// AllAudio and NoAudio are the values of Target.Audio other than a stream
// index.
const (
	AllAudio = -1
	NoAudio  = -2
)

// Target is a transcode request, its parameters already checked and given
// their defaults (docs/04-api.md, section 7.3). Two requests with equal
// targets make the same stream, which is what a warm-up's ticket matches.
type Target struct {
	V     string // "hevc" or "h264"
	Depth int    // 8 or 10
	MaxH  int    // scale down to this height when the source is taller; 0 keeps it
	// StartMS is where to start. Exact decodes forward to it; otherwise
	// the stream starts at the keyframe at or before it.
	StartMS int64
	Exact   bool
	Audio   int // AllAudio, NoAudio or the index of one audio stream
	Subs    bool
	Fonts   bool
}

// Rung is a step of the fallback ladder (docs/05-playback.md, section 4.3).
type Rung int

const (
	// HardwareBoth decodes and encodes on the GPU.
	HardwareBoth Rung = iota + 1
	// HardwareEncode decodes in software and encodes on the GPU.
	HardwareEncode
	// SoftwareH264 decodes in software and encodes H.264 with libx264.
	SoftwareH264
)

// OnGPU reports whether the rung encodes on the GPU.
func (r Rung) OnGPU() bool { return r == HardwareBoth || r == HardwareEncode }

func (r Rung) String() string {
	switch r {
	case HardwareBoth:
		return "hardware decode and encode"
	case HardwareEncode:
		return "software decode, hardware encode"
	case SoftwareH264:
		return "software"
	}
	return "rung " + strconv.Itoa(int(r))
}

// Hardware is the GPU the server encodes on.
type Hardware struct {
	// Device is the VAAPI render device. Empty encodes nothing on a GPU.
	Device string
}

// Ladder is the rungs to try for a target, in order: the hardware ones
// when the GPU can encode the target, then software H.264 when that is
// what was asked for and libx264 works. A client that asks for HEVC gets
// no H.264 in its place: it asks again for what it can take.
func Ladder(t Target, hardware, software bool) []Rung {
	var rungs []Rung
	if hardware {
		rungs = append(rungs, HardwareBoth, HardwareEncode)
	}
	if software && t.V == "h264" && t.Depth == 8 {
		rungs = append(rungs, SoftwareH264)
	}
	return rungs
}

// Encoder names the encoder a rung uses for a target.
func Encoder(t Target, r Rung) string {
	switch {
	case r == SoftwareH264:
		return "libx264"
	case t.V == "hevc":
		return "hevc_vaapi"
	default:
		return "h264_vaapi"
	}
}

// Args is ffmpeg's arguments for one rung, without the program's name, in
// the order of docs/05-playback.md, section 4.1. It is an array: nothing
// here is ever handed to a shell.
func Args(src Source, t Target, hw Hardware, r Rung) []string {
	a := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	switch r {
	case HardwareBoth:
		a = append(a, "-hwaccel", "vaapi")
		if hw.Device != DefaultDevice {
			a = append(a, "-hwaccel_device", hw.Device)
		}
		a = append(a, "-hwaccel_output_format", "vaapi", "-noautorotate")
	case HardwareEncode:
		a = append(a, "-vaapi_device", hw.Device)
	}
	if t.StartMS > 0 {
		a = append(a, "-ss", seconds(t.StartMS))
		if !t.Exact {
			a = append(a, "-noaccurate_seek")
		}
	}
	v := strconv.Itoa(src.Video)
	if src.Rotation != 0 {
		// The filters make the turn, the same on every rung (filters), so
		// the file's own is set aside. Left with it, ffmpeg turns the
		// picture on the software rungs and takes the turn out of the
		// stream, but does not turn frames that are on the GPU, and then
		// writes the turn into the stream for the player to make.
		a = append(a, "-display_rotation:"+v, "0")
	}
	a = append(a, "-i", src.Path, "-map", "0:"+v)
	switch t.Audio {
	case AllAudio:
		// A file may have no audio: without the question mark ffmpeg
		// stops at once.
		a = append(a, "-map", "0:a?")
	case NoAudio:
	default:
		a = append(a, "-map", "0:"+strconv.Itoa(t.Audio))
	}
	// Subtitles one by one, by codec: one that Matroska cannot hold would
	// stop the whole stream. The question mark keeps a stream that is gone
	// from a file replaced since its probe from failing it.
	var convert []string
	if t.Subs {
		n := 0
		for _, s := range src.Subs {
			c := subtitleCodec(s.Codec)
			if c == "" {
				continue
			}
			a = append(a, "-map", "0:"+strconv.Itoa(s.Index)+"?")
			if c != "copy" {
				convert = append(convert, "-c:s:"+strconv.Itoa(n), c)
			}
			n++
		}
	}
	if t.Fonts {
		a = append(a, "-map", "0:t?")
	}
	a = append(a, "-c", "copy")
	a = append(a, convert...)
	a = append(a, video(src, t, r)...)
	// Times are the file's own, less its start time, so that they count
	// from the file's start, as -ss does.
	return append(a, "-copyts", "-start_at_zero", "-max_interleave_delta", "500000",
		"-f", "matroska", "-flush_packets", "1", "pipe:1")
}

// filters are the video's filters ahead of its scaling, on the GPU or in
// software: the deinterlacing, then the turn (docs/05-playback.md, section
// 4.1). The software ones gave the picture of ffmpeg's own turn, to the bit;
// those of the GPU are untested.
func filters(src Source, gpu bool) []string {
	var f []string
	if src.Interlaced {
		if gpu {
			f = append(f, "deinterlace_vaapi")
		} else {
			f = append(f, "yadif")
		}
	}
	switch {
	case src.Rotation == 90 && gpu:
		f = append(f, "transpose_vaapi=dir=clock")
	case src.Rotation == 90:
		f = append(f, "transpose=clock")
	case src.Rotation == 180 && gpu:
		f = append(f, "transpose_vaapi=dir=reversal")
	case src.Rotation == 180:
		f = append(f, "hflip", "vflip")
	case src.Rotation == 270 && gpu:
		f = append(f, "transpose_vaapi=dir=cclock")
	case src.Rotation == 270:
		f = append(f, "transpose=cclock")
	}
	return f
}

// video is the encoder's part of the arguments, with its filters
// (docs/05-playback.md, section 4.2).
func video(src Source, t Target, r Rung) []string {
	scale := 0
	if t.MaxH > 0 && src.shownHeight() > t.MaxH {
		scale = t.MaxH
	}
	if r == SoftwareH264 {
		var a []string
		f := filters(src, false)
		if scale > 0 {
			f = append(f, fmt.Sprintf("scale=-2:%d", scale))
		}
		if len(f) > 0 {
			a = append(a, "-vf", strings.Join(f, ","))
		}
		return append(a, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "23", "-pix_fmt", "yuv420p")
	}
	format := "nv12"
	if t.V == "hevc" && t.Depth == 10 {
		format = "p010"
	}
	f := filters(src, r == HardwareBoth)
	switch {
	case r == HardwareBoth && scale > 0:
		f = append(f, fmt.Sprintf("scale_vaapi=w=-2:h=%d:format=%s", scale, format))
	case r == HardwareBoth:
		f = append(f, "scale_vaapi=format="+format)
	case scale > 0:
		f = append(f, fmt.Sprintf("scale=-2:%d", scale), "format="+format, "hwupload")
	default:
		f = append(f, "format="+format, "hwupload")
	}
	a := []string{"-vf", strings.Join(f, ",")}
	switch {
	case t.V == "hevc" && t.Depth == 10:
		a = append(a, "-c:v", "hevc_vaapi", "-profile:v", "main10", "-rc_mode", "CQP", "-qp", "24")
	case t.V == "hevc":
		a = append(a, "-c:v", "hevc_vaapi", "-profile:v", "main", "-rc_mode", "CQP", "-qp", "24")
	default:
		a = append(a, "-c:v", "h264_vaapi", "-profile:v", "high", "-rc_mode", "CQP", "-qp", "23")
	}
	return append(a, "-bf", "0")
}

// seconds writes milliseconds as ffmpeg's -ss reads them.
func seconds(ms int64) string {
	return fmt.Sprintf("%d.%03d", ms/1000, ms%1000)
}

// FailureMemory is how long a rung's failure is remembered (D63).
const FailureMemory = 10 * time.Minute

// Failures remembers for FailureMemory the rungs that failed for a kind of
// source and a target, so that the next request starts on a rung that
// works (docs/05-playback.md, section 4.3). The transcoder decides what is
// blamed on a rung; this only keeps it.
type Failures struct {
	// Now is the clock: time.Now when nil.
	Now func() time.Time

	mu     sync.Mutex
	failed map[failKey]map[Rung]failure
}

type failKey struct {
	codec, profile string
	depth          int
	v              string
	vdepth         int
}

type failure struct {
	at      time.Time
	message string
}

func keyOf(src Source, t Target) failKey {
	return failKey{src.Codec, src.Profile, src.Depth, t.V, t.Depth}
}

func (f *Failures) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// expire forgets what failed FailureMemory ago or longer. f.mu is held.
func (f *Failures) expire(now time.Time) {
	for k, rungs := range f.failed {
		for r, fl := range rungs {
			if now.Sub(fl.at) >= FailureMemory {
				delete(rungs, r)
			}
		}
		if len(rungs) == 0 {
			delete(f.failed, k)
		}
	}
}

// Skip drops from rungs those that failed for this kind of source and this
// target in the last FailureMemory.
func (f *Failures) Skip(src Source, t Target, rungs []Rung) []Rung {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expire(f.now())
	failed := f.failed[keyOf(src, t)]
	var left []Rung
	for _, r := range rungs {
		if _, ok := failed[r]; !ok {
			left = append(left, r)
		}
	}
	return left
}

// Failed remembers that a rung failed for this kind of source and target,
// and what ffmpeg said.
func (f *Failures) Failed(src Source, t Target, r Rung, message string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failed == nil {
		f.failed = map[failKey]map[Rung]failure{}
	}
	k := keyOf(src, t)
	if f.failed[k] == nil {
		f.failed[k] = map[Rung]failure{}
	}
	f.failed[k][r] = failure{at: f.now(), message: message}
}

// Clear forgets every failure: a check of the encoders found what works
// now (docs/05-playback.md, section 8).
func (f *Failures) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failed = nil
}

// Tripped is a rung that failed for a kind of source and a target, which
// transcodes of that kind skip until Until.
type Tripped struct {
	// The source's video codec, profile and bit depth.
	Codec   string
	Profile string
	Depth   int
	// The target's codec and bit depth.
	V      string
	VDepth int
	Rung   Rung
	// Encoder is the rung's encoder for that target.
	Encoder string
	At      time.Time
	Until   time.Time
	// Error is what ffmpeg said, or why the rung was given up.
	Error string
}

// Tripped lists the failures remembered now, the oldest first.
func (f *Failures) Tripped() []Tripped {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expire(f.now())
	out := []Tripped{}
	for k, rungs := range f.failed {
		for r, fl := range rungs {
			out = append(out, Tripped{Codec: k.codec, Profile: k.profile, Depth: k.depth, V: k.v, VDepth: k.vdepth,
				Rung: r, Encoder: Encoder(Target{V: k.v, Depth: k.vdepth}, r), At: fl.at, Until: fl.at.Add(FailureMemory),
				Error: fl.message})
		}
	}
	slices.SortFunc(out, func(a, b Tripped) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Codec, b.Codec), cmp.Compare(a.Profile, b.Profile),
			cmp.Compare(a.Depth, b.Depth), cmp.Compare(a.V, b.V), cmp.Compare(a.VDepth, b.VDepth), cmp.Compare(a.Rung, b.Rung))
	})
	return out
}
