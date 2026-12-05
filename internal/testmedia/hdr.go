// SPDX-License-Identifier: GPL-3.0-or-later

package testmedia

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PQ is the ffmpeg arguments for 10-bit HEVC whose transfer is PQ
// (SMPTE ST 2084): HDR10 as far as the stream says. It needs libx265.
// The colours are given to x265 itself: ffmpeg 8.0 does not pass
// -color_trc on to it for frames of the test sources, which say nothing
// of their transfer, and 6.1 does.
func PQ() []string {
	return []string{"-c:v", "libx265", "-pix_fmt", "yuv420p10le",
		"-x265-params", "log-level=error:bframes=0:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc",
		"-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc"}
}

// AddDolbyVision gives the first HEVC track of an MP4 file that ffmpeg
// wrote a Dolby Vision configuration record, as a box after its sample
// entry's own: dvcC up to profile 7, dvvC from 8, 24 bytes, laid out as
// ffmpeg reads and writes it (libavformat/dovi_isom.c). ffmpeg's test
// sources cannot make a Dolby Vision stream, and its encoders write one
// only from Dolby Vision metadata on every frame, so the record is
// written by hand. The stream itself stays plain HEVC: what reads the
// record (ffprobe) does not look further. ffmpeg writes the movie box
// after the media data, so no chunk offset moves; a file laid out the
// other way fails the test.
func AddDolbyVision(t testing.TB, path string, profile, compat int) {
	t.Helper()
	data, err := os.ReadFile(path)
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
				t.Fatalf("%s: a box at %d does not fit", path, i)
			}
			out = append(out, box{i, size, string(data[i+4 : i+8])})
			i += size
		}
		return out
	}
	// moov > trak > mdia > minf > stbl > stsd > the first sample entry.
	var chain []box
	var walk func(start, end int) bool
	walk = func(start, end int) bool {
		for _, b := range children(start, end) {
			switch b.kind {
			case "moov", "trak", "mdia", "minf", "stbl":
				if walk(b.off+8, b.off+b.size) {
					chain = append([]box{b}, chain...)
					return true
				}
			case "stsd":
				// A full box: version and flags, the number of entries.
				entry := box{off: b.off + 16, size: int(binary.BigEndian.Uint32(data[b.off+16:])), kind: string(data[b.off+20 : b.off+24])}
				if entry.kind == "hvc1" || entry.kind == "hev1" {
					chain = []box{b, entry}
					return true
				}
			}
		}
		return false
	}
	top := children(0, len(data))
	mdat, moov := -1, -1
	for _, b := range top {
		switch b.kind {
		case "mdat":
			mdat = b.off
		case "moov":
			moov = b.off
		}
	}
	if mdat < 0 || moov < mdat || !walk(0, len(data)) {
		t.Fatalf("%s: want an MP4 with an HEVC track and its movie box after its media data", path)
	}

	kind := "dvcC"
	if profile > 7 {
		kind = "dvvC"
	}
	rec := make([]byte, 32)
	binary.BigEndian.PutUint32(rec, uint32(len(rec)))
	copy(rec[4:], kind)
	rec[8], rec[9] = 1, 0 // dv_version_major, dv_version_minor
	// dv_profile (7 bits), dv_level (6), rpu_present_flag, el_present_flag, bl_present_flag.
	binary.BigEndian.PutUint16(rec[10:], uint16(profile)<<9|6<<3|1<<2|0<<1|1)
	rec[12] = byte(compat) << 4 // dv_bl_signal_compatibility_id (4 bits); the rest is reserved
	entry := chain[len(chain)-1]
	end := entry.off + entry.size
	out := append(append(append([]byte{}, data[:end]...), rec...), data[end:]...)
	for _, b := range chain {
		binary.BigEndian.PutUint32(out[b.off:], uint32(b.size+len(rec)))
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// HDR10Plus writes out, a short 10-bit HEVC file with PQ (see PQ) whose
// first frame carries HDR10+ metadata (SMPTE ST 2094-40): a prefix SEI
// message of the type ITU-T T.35, country 0xB5, provider 0x003C, provider
// code 0x0001, application 4, before the first slice, with one window, a
// target display of 400 nits, MaxSCL 0.5 and an average of 0.1, laid out
// as ffmpeg reads it (libavcodec/h2645_sei.c, then
// libavutil/hdr_dynamic_metadata.c). x265 writes HDR10+ only when it was
// built with it, and the builds of ffmpeg 6.1.1 and 8.0.1 this was
// written with were not, so the message is written by hand, into the raw
// stream, which ffmpeg then copies into out's container.
func HDR10Plus(t testing.TB, out string) {
	t.Helper()
	raw := filepath.Join(t.TempDir(), "pq.hevc")
	Make(t, raw, Join(Video("1"), PQ(), []string{"-f", "hevc"})...)
	stream, err := os.ReadFile(raw)
	if err != nil {
		t.Fatal(err)
	}

	var w bitWriter
	w.put(8, 1)      // application_version
	w.put(2, 1)      // num_windows
	w.put(27, 400)   // targeted_system_display_maximum_luminance
	w.put(1, 0)      // targeted_system_display_actual_peak_luminance_flag
	w.put(17, 50000) // maxscl, three times, in 1/100000
	w.put(17, 50000)
	w.put(17, 50000)
	w.put(17, 10000) // average_maxrgb
	w.put(4, 0)      // num_distribution_maxrgb_percentiles
	w.put(10, 0)     // fraction_bright_pixels
	w.put(1, 0)      // mastering_display_actual_peak_luminance_flag
	w.put(1, 0)      // tone_mapping_flag
	w.put(1, 0)      // color_saturation_mapping_flag
	t35 := append([]byte{0xB5, 0x00, 0x3C, 0x00, 0x01, 0x04}, w.bytes()...)
	payload := append(append([]byte{4, byte(len(t35))}, t35...), 0x80) // payload type and size; rbsp trailing bits
	nal := []byte{0, 0, 0, 1, 39 << 1, 1}                              // a prefix SEI, layer 0, temporal id 0
	zeros := 0
	for _, b := range payload {
		if zeros >= 2 && b <= 3 {
			nal, zeros = append(nal, 3), 0 // emulation prevention
		}
		nal = append(nal, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}

	// Before the first slice: the first NAL unit whose type is below 32.
	at := -1
	for i := 0; i+3 < len(stream); i++ {
		if stream[i] == 0 && stream[i+1] == 0 && stream[i+2] == 1 && (stream[i+3]>>1)&0x3F < 32 {
			at = i
			if i > 0 && stream[i-1] == 0 {
				at = i - 1
			}
			break
		}
	}
	if at < 0 {
		t.Fatal("no slice in the HEVC stream")
	}
	if err := os.WriteFile(raw, bytes.Join([][]byte{stream[:at], nal, stream[at:]}, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"-fflags", "+genpts", "-f", "hevc", "-framerate", "25", "-i", raw, "-c", "copy"}
	if strings.HasSuffix(out, ".mp4") {
		args = append(args, "-tag:v", "hvc1")
	}
	Make(t, out, args...)
}

// bitWriter writes numbers of any width, the first bit highest.
type bitWriter struct {
	b []byte
	n int // bits written
}

func (w *bitWriter) put(bits int, v uint32) {
	for i := bits - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if v>>i&1 == 1 {
			w.b[len(w.b)-1] |= 0x80 >> (w.n % 8)
		}
		w.n++
	}
}

func (w *bitWriter) bytes() []byte { return w.b }
