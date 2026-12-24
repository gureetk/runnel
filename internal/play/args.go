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

	"github.com/gureetk/runnel/internal/config"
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
	// Subs are the file's subtitle streams, and Audio its audio streams, in
	// the order of their indexes.
	Subs  []Sub
	Audio []Sound
	// Container is the file's, as the probe names it (probe.Container). It
	// decides what a transcode can do with its sound.
	Container string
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

// Sound is an audio stream of a file.
type Sound struct {
	Index    int
	Codec    string // as ffprobe names it, "" for one that it does not know
	Channels int
}

// audioCodec is what a transcode does with an audio stream of a codec, as
// ffprobe names it, in a file of a container: "copy" for one that Matroska
// holds, the name of ffmpeg's encoder for one it encodes again, and "" for
// one it leaves out (docs/05-playback.md, section 4.1). One track that
// cannot be written stops the whole stream, so what is not listed here is
// left out. ffmpeg 6.1.1 copied into a transcode's stream the codecs it
// could make to try; the rest are those Matroska's muxer names.
func audioCodec(codec, container string) string {
	switch codec {
	case "aac":
		// A transport or program stream carries AAC without the description
		// that Matroska's header needs, and it is not known when the header
		// is written: ffmpeg stopped with "unable to determine samplerate",
		// also with the filter that makes it. Encoded again, it starts.
		if container == "mpegts" || container == "mpeg" {
			return "aac"
		}
		return "copy"
	case "aac_latm", "ac3", "eac3", "dts", "truehd", "mlp", "flac", "alac", "opus", "vorbis",
		"mp1", "mp2", "mp3", "wavpack", "tta",
		"pcm_s16le", "pcm_s24le", "pcm_s32le", "pcm_s64le", "pcm_f32le", "pcm_f64le", "pcm_u8",
		"pcm_alaw", "pcm_mulaw", "pcm_s16be", "pcm_s24be", "pcm_s32be",
		"adpcm_ms", "adpcm_ima_wav", "adpcm_swf", "adpcm_yamaha", "adpcm_g722", "adpcm_g726",
		"g723_1", "gsm_ms", "amr_nb", "amr_wb", "speex",
		"wmav1", "wmav2", "wmapro", "wmalossless", "wmavoice",
		"ra_144", "ra_288", "cook", "atrac1", "atrac3", "sipr", "qdm2", "qdmc", "dfpwm":
		return "copy"
	case "gsm", "nellymoser", "mp4als", "atrac3p", "atrac9", "musepack7", "musepack8", "ape",
		"shorten", "mace3", "mace6", "qcelp", "evrc", "s302m":
		return "flac"
	}
	// The PCM and ADPCM that Matroska has no name for, as a Blu-ray's and a
	// DVD's: as FLAC they lose nothing, or nothing more.
	if strings.HasPrefix(codec, "pcm_") || strings.HasPrefix(codec, "adpcm_") {
		return "flac"
	}
	return ""
}

// AudioInTranscode reports whether a transcode carries an audio stream of
// this codec, as ffprobe names it, in a file of this container: copied or
// encoded again. The others are left out (docs/04-api.md, section 2.2).
func AudioInTranscode(codec, container string) bool { return audioCodec(codec, container) != "" }

// aacPerChannel is the bit rate, per channel, of AAC that is encoded again:
// a proposal.
const aacPerChannel = 96_000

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

// shownWidth is the width of the picture as it is shown, after its turn.
func (s Source) shownWidth() int {
	if s.Rotation == 90 || s.Rotation == 270 {
		return s.Height
	}
	return s.Width
}

// largestSoftware is the most pixels the shorter side of a VP9 or AV1
// picture may have for it to be encoded in software within the default
// memory limit of a child: 1080p, which some files code as 1,088 lines.
const largestSoftware = 1088

// roomyRSS is the memory limit of a child, in bytes, from which a larger one
// is encoded in software too. At 4K the two took up to 1,355 MiB
// (docs/05-playback.md, section 4.2).
const roomyRSS = 2048 << 20

// softwareFits reports whether the software encode of a target keeps within
// a child's memory limit of maxRSS bytes, as far as the size tells: that of
// VP9 or AV1 above 1080p does not under 2,048 MiB. A size that is not known
// is taken to fit.
func softwareFits(s Source, t Target, maxRSS int64) bool {
	if t.V != "vp9" && t.V != "av1" || maxRSS >= roomyRSS {
		return true
	}
	w, h := s.shownWidth(), s.shownHeight()
	if w <= 0 || h <= 0 {
		return true
	}
	if t.MaxH > 0 && h > t.MaxH {
		w, h = w*t.MaxH/h, t.MaxH // as the scaling makes it
	}
	return min(w, h) <= largestSoftware
}

// AllAudio and NoAudio are the values of Target.Audio other than a stream
// index.
const (
	AllAudio = -1
	NoAudio  = -2
)

// Codecs are the video codecs a transcode can be asked for, in the order
// GET /server lists the ones that work (docs/04-api.md, section 3.1). The
// order is not a preference: a client picks by what it decodes.
var Codecs = []string{"hevc", "h264", "vp9", "av1"}

// TenBit reports whether a codec can be asked for at 10 bits. H.264 is
// 8-bit only: nothing here encodes it at 10.
func TenBit(v string) bool { return v == "hevc" || v == "vp9" || v == "av1" }

// Target is a transcode request, its parameters already checked and given
// their defaults (docs/04-api.md, section 7.3). Two requests with equal
// targets make the same stream, which is what a warm-up's ticket matches.
type Target struct {
	V     string // one of Codecs
	Depth int    // 8 or 10
	MaxH  int    // scale down to this height when the source is taller; 0 keeps it
	// StartMS is where to start. Exact decodes forward to it; otherwise
	// the stream starts at the keyframe at or before it.
	StartMS int64
	Exact   bool
	Audio   int // AllAudio, NoAudio or the index of one audio stream
	Subs    bool
	Fonts   bool
	// MP4 is a re-encode for a page: the video alone, as fragmented MP4,
	// with no sound, subtitles or fonts (docs/04-api.md, section 7.9).
	MP4 bool
}

// Rung is a step of the fallback ladder (docs/05-playback.md, section 4.3).
type Rung int

const (
	// HardwareBoth decodes and encodes on the GPU.
	HardwareBoth Rung = iota + 1
	// HardwareEncode decodes in software and encodes on the GPU.
	HardwareEncode
	// Software decodes and encodes in software: libx264, libvpx-vp9 or
	// libsvtav1, by the target (SoftwareEncoder).
	Software
)

// OnGPU reports whether the rung encodes on the GPU.
func (r Rung) OnGPU() bool { return r == HardwareBoth || r == HardwareEncode }

func (r Rung) String() string {
	switch r {
	case HardwareBoth:
		return "hardware decode and encode"
	case HardwareEncode:
		return "software decode, hardware encode"
	case Software:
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
// when the GPU can encode the target, then software when the target has a
// software encoder and it works. A client that asks for HEVC gets no
// H.264 in its place, and one that asks for VP9 gets no AV1: it asks again
// for what it can take.
func Ladder(t Target, hardware, software bool) []Rung {
	var rungs []Rung
	if hardware {
		rungs = append(rungs, HardwareBoth, HardwareEncode)
	}
	if software && SoftwareEncoder(t) != "" {
		rungs = append(rungs, Software)
	}
	return rungs
}

// SoftwareEncoder is the encoder of a target's software rung, or "" for a
// target that has none: HEVC, which ran below real time in software
// (docs/05-playback.md, section 4.2), and H.264 at 10 bits, which is not
// offered at all.
func SoftwareEncoder(t Target) string {
	switch {
	case t.V == "h264" && t.Depth == 8:
		return "libx264"
	case t.V == "vp9":
		return "libvpx-vp9"
	case t.V == "av1":
		return "libsvtav1"
	}
	return ""
}

// Encoder names the encoder a rung uses for a target: its software
// encoder, or the GPU's VAAPI encoder of the codec.
func Encoder(t Target, r Rung) string {
	if r == Software {
		return SoftwareEncoder(t)
	}
	return t.V + "_vaapi"
}

// Environ is the environment of an ffmpeg that runs encoder: what every
// child gets (config.ChildEnv), with what the encoder needs. SVT-AV1 prints its
// settings on standard error as it starts, whatever ffmpeg's log level is,
// and the server reads that stream for what went wrong (docs/05-playback.md,
// section 4.2).
func Environ(encoder string) []string {
	env := config.ChildEnv()
	if encoder == "libsvtav1" {
		env = append(env, "SVT_LOG=1")
	}
	return env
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
	start := t.StartMS
	if t.MP4 && !t.Exact {
		start = pageStart(src, start)
	}
	if start > 0 {
		a = append(a, "-ss", seconds(start))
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
	if t.MP4 {
		a = append(a, video(src, t, r)...)
		if t.V == "hevc" {
			a = append(a, "-tag:v", "hvc1")
		}
		return append(a, pageOutput(videoEncodedFragment)...)
	}
	// Sound one by one, by codec, as subtitles are: a track that Matroska
	// cannot hold would stop the whole stream.
	var convert []string
	sounds := src.Audio
	if t.Audio != AllAudio {
		sounds = slices.DeleteFunc(slices.Clone(sounds), func(s Sound) bool { return s.Index != t.Audio })
	}
	switch {
	case t.Audio == NoAudio:
	case len(sounds) == 0 && t.Audio == AllAudio:
		// A probe that found no sound leaves none to choose by. A file may
		// have none: without the question mark ffmpeg stops at once.
		a = append(a, "-map", "0:a?")
	case len(sounds) == 0:
		a = append(a, "-map", "0:"+strconv.Itoa(t.Audio))
	default:
		n := 0
		for _, s := range sounds {
			c := audioCodec(s.Codec, src.Container)
			if c == "" {
				continue
			}
			m := "0:" + strconv.Itoa(s.Index)
			if t.Audio == AllAudio {
				// One that is gone from a file replaced since its probe
				// does not fail the rest.
				m += "?"
			}
			a = append(a, "-map", m)
			switch c {
			case "copy":
			case "aac":
				convert = append(convert, "-c:a:"+strconv.Itoa(n), c,
					"-b:a:"+strconv.Itoa(n), strconv.Itoa(aacPerChannel*max(s.Channels, 1)))
			default:
				convert = append(convert, "-c:a:"+strconv.Itoa(n), c)
			}
			n++
		}
	}
	// Subtitles one by one, by codec: one that Matroska cannot hold would
	// stop the whole stream. The question mark keeps a stream that is gone
	// from a file replaced since its probe from failing it.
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

// PageStream is one stream made for a page with nothing decoded but, for
// sound that the browser cannot decode, the sound: the video as it is, or
// one audio track (docs/04-api.md, section 7.9).
type PageStream struct {
	// Audio is the audio track of the stream of index Track, rather than
	// the video.
	Audio bool
	Track int
	// AAC encodes the track again, for a browser that cannot decode it.
	AAC     bool
	StartMS int64
}

// Fragments of a stream made for a page, in microseconds: a fragment leaves
// ffmpeg only when it is complete. Half a second for what is copied, which
// reads fast, and a fifth of a second for a re-encode
// (docs/05-playback.md, section 13.2).
const (
	copiedFragment       = "500000"
	videoEncodedFragment = "200000"
)

// tsSeekBack is how far before the position asked for a stream for a page
// starts in a transport stream. It has no index, and ffmpeg's seek in one
// lands on the keyframe after the time asked as often as on the one before:
// this far back, a keyframe every few seconds still comes before the
// position (docs/05-playback.md, section 4.1). A proposal.
const tsSeekBack = 5 * time.Second

// pageStart is where ffmpeg is asked to start a stream for a page that
// begins at or before startMS.
func pageStart(src Source, startMS int64) int64 {
	if src.Container == "mpegts" || src.Container == "mpeg" {
		return max(0, startMS-tsSeekBack.Milliseconds())
	}
	return startMS
}

// pageChannels is the most channels of AAC made for a page: browsers took
// 5.1, and more was not tried. A layout that ffmpeg cannot name, such as
// AC-3's 5.1 with side channels, was written as one that Chrome refused.
const pageChannels = 6

// PageArgs is ffmpeg's arguments for a stream made for a page that needs
// no video encoder, without the program's name. channels is the track's,
// for one encoded again.
func PageArgs(src Source, p PageStream) []string {
	a := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if start := pageStart(src, p.StartMS); start > 0 {
		a = append(a, "-ss", seconds(start), "-noaccurate_seek")
	}
	a = append(a, "-i", src.Path)
	switch {
	case !p.Audio:
		a = append(a, "-map", "0:"+strconv.Itoa(src.Video), "-c", "copy")
		if src.Codec == "hevc" {
			// Parameter sets in the header, which Safari asks for.
			a = append(a, "-tag:v", "hvc1")
		}
	case p.AAC:
		channels := 2
		for _, s := range src.Audio {
			if s.Index == p.Track && s.Channels > 0 {
				channels = min(s.Channels, pageChannels)
			}
		}
		a = append(a, "-map", "0:"+strconv.Itoa(p.Track), "-c:a", "aac", "-b:a", strconv.Itoa(aacPerChannel*channels),
			"-af", "aformat=channel_layouts=mono|stereo|5.1")
	default:
		a = append(a, "-map", "0:"+strconv.Itoa(p.Track), "-c", "copy")
		for _, s := range src.Audio {
			// A transport stream's AAC says how it is coded in each frame,
			// and MP4 says it once, in its header.
			if s.Index == p.Track && s.Codec == "aac" && (src.Container == "mpegts" || src.Container == "mpeg") {
				a = append(a, "-bsf:a", "aac_adtstoasc")
			}
		}
	}
	return append(a, pageOutput(copiedFragment)...)
}

// pageOutput are the arguments of a stream made for a page, after its
// codecs: fragmented MP4 whose times are the file's own counted from its
// start, plus BrowserOffset. Each part was tried with ffmpeg 6.1.1 in a
// development sandbox (docs/05-playback.md, section 13.2): delay_moov and
// no edit list, so that a video with B-frames keeps its times; chapters
// left out, since they make a second track that a browser refuses.
func pageOutput(fragment string) []string {
	return []string{
		"-copyts", "-start_at_zero", "-avoid_negative_ts", "disabled",
		"-output_ts_offset", seconds(BrowserOffset.Milliseconds()),
		"-map_chapters", "-1", "-map_metadata", "-1",
		"-movflags", "+frag_keyframe+delay_moov+default_base_moof+frag_discont", "-use_editlist", "0",
		"-frag_duration", fragment, "-f", "mp4", "-flush_packets", "1", "pipe:1",
	}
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
	if r == Software {
		var a []string
		f := filters(src, false)
		if scale > 0 {
			f = append(f, fmt.Sprintf("scale=-2:%d", scale))
		} else if t.V != "vp9" && (src.Width|src.Height)&1 == 1 {
			// x264 and SVT-AV1 need an even width and height: an odd row or
			// column is cut off.
			f = append(f, "crop=trunc(iw/2)*2:trunc(ih/2)*2")
		}
		if len(f) > 0 {
			a = append(a, "-vf", strings.Join(f, ","))
		}
		return append(a, softwareArgs(t)...)
	}
	format := hardwareFormat(t)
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
	return append([]string{"-vf", strings.Join(f, ",")}, hardwareArgs(t)...)
}

// hardwareFormat is the pixel format the GPU's encoder takes for a target:
// 10 bits where the target is, 8 otherwise.
func hardwareFormat(t Target) string {
	if t.Depth == 10 && TenBit(t.V) {
		return "p010"
	}
	return "nv12"
}

// hardwareArgs are the GPU's encoder and its settings for a target
// (docs/05-playback.md, section 4.2), and what the check of the encoders
// runs, so that the two cannot differ. The profile of VP9 and AV1 is not
// named: it follows from the pixel format (Profile 0 or 2 for VP9, Main for
// both depths of AV1), where HEVC names its own.
func hardwareArgs(t Target) []string {
	var a []string
	switch {
	case t.V == "hevc" && t.Depth == 10:
		a = []string{"-c:v", "hevc_vaapi", "-profile:v", "main10", "-rc_mode", "CQP", "-qp", "24"}
	case t.V == "hevc":
		a = []string{"-c:v", "hevc_vaapi", "-profile:v", "main", "-rc_mode", "CQP", "-qp", "24"}
	case t.V == "vp9" || t.V == "av1":
		// These two take their quality as a quantizer index from 0 to 255
		// (-global_quality), not as -qp.
		a = []string{"-c:v", t.V + "_vaapi", "-rc_mode", "CQP", "-global_quality", hardwareQIndex}
	default:
		a = []string{"-c:v", "h264_vaapi", "-profile:v", "high", "-rc_mode", "CQP", "-qp", "23"}
	}
	return append(a, "-bf", "0")
}

// hardwareQIndex is the quantizer index of VP9 and AV1 on the GPU: the
// middle of the 0 to 255 range. A proposal, untested on a GPU (P1).
const hardwareQIndex = "128"

// softwareArgs are the software encoder and its settings for a target, as
// docs/05-playback.md, section 4.2 gives them, for a target that has one
// (SoftwareEncoder). The check of the encoders runs them too.
func softwareArgs(t Target) []string {
	pix := "yuv420p"
	if t.Depth == 10 {
		pix = "yuv420p10le"
	}
	switch t.V {
	case "vp9":
		return []string{"-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-row-mt", "1", "-tile-columns", "2",
			"-lag-in-frames", "0", "-crf", "32", "-b:v", "0", "-pix_fmt", pix}
	case "av1":
		return []string{"-c:v", "libsvtav1", "-preset", "12", "-crf", "35", "-svtav1-params", "pred-struct=1", "-pix_fmt", pix}
	}
	return []string{"-c:v", "libx264", "-preset", "ultrafast", "-crf", "23", "-pix_fmt", "yuv420p"}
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
