// SPDX-License-Identifier: GPL-3.0-or-later

package play

// Fragmented MP4, which a page plays through Media Source Extensions
// (docs/05-playback.md, section 13): a stream's name as a browser asks
// about it, what ffmpeg wrote read back from its boxes, and the times of a
// stream as it passes.

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/model"
)

// BrowserOffset is added to every time of a stream made for a page, and
// taken off again by the page (timestampOffset). A frame that is decoded
// before the file's start, as the first of a video with B-frames is, has a
// time below zero, which a fragment cannot write: ffmpeg then moved the
// picture by the encoder's delay, 83 ms in the file that was tried, and the
// sound ran ahead of it (ffmpeg 6.1.1, checked in a development sandbox).
const BrowserOffset = 10 * time.Second

// MP4Codecs is a stream's name as a browser asks about it, for the codecs
// part of video/mp4; codecs="…", from what the probe found
// (docs/04-api.md, section 2.2). It is "" for a stream that a page cannot
// be given as it is: a codec that MP4 cannot carry, or one whose name
// cannot be told.
func MP4Codecs(s model.Stream) string {
	switch s.Kind {
	case "video":
		return videoCodecs(s)
	case "audio":
		return soundCodecs(s.Codec, s.Profile)
	}
	return ""
}

// soundCodecs names an audio stream. MPEG layers 1 and 2 are left out:
// MP4 carries them, and no browser here said it plays them.
func soundCodecs(codec, profile string) string {
	switch codec {
	case "aac":
		switch profile {
		case "HE-AAC":
			return "mp4a.40.5"
		case "HE-AACv2":
			return "mp4a.40.29"
		case "Main":
			return "mp4a.40.1"
		case "LTP":
			return "mp4a.40.4"
		}
		return "mp4a.40.2"
	case "mp3":
		return "mp3"
	case "opus":
		return "opus"
	case "flac":
		return "flac"
	case "ac3":
		return "ac-3"
	case "eac3":
		return "ec-3"
	case "alac":
		return "alac"
	}
	return ""
}

// h264Profiles are the profile and constraint bytes of an avc1 name.
var h264Profiles = map[string]string{
	"Constrained Baseline": "42E0", "Baseline": "4200", "Main": "4D40", "Extended": "5800",
	"High": "6400", "High 10": "6E00", "High 10 Intra": "6E10", "High 4:2:2": "7A00", "High 4:2:2 Intra": "7A10",
	"High 4:4:4 Predictive": "F400",
}

// hevcProfiles are the profile and compatibility parts of an hvc1 name.
var hevcProfiles = map[string]string{"Main": "1.6", "Main 10": "2.4", "Main Still Picture": "3.E", "Rext": "4.10"}

var av1Profiles = map[string]int{"Main": 0, "High": 1, "Professional": 2}

var vp9Profiles = map[string]int{"Profile 0": 0, "Profile 1": 1, "Profile 2": 2, "Profile 3": 3}

func videoCodecs(s model.Stream) string {
	depth := s.BitDepth
	if depth == 0 {
		depth = 8
	}
	switch s.Codec {
	case "h264":
		p, ok := h264Profiles[s.Profile]
		if !ok {
			return ""
		}
		return fmt.Sprintf("avc1.%s%02X", p, level(s, [4]int{31, 40, 51, 60}))
	case "hevc":
		p, ok := hevcProfiles[s.Profile]
		if !ok {
			return ""
		}
		return fmt.Sprintf("hvc1.%s.L%d.B0", p, level(s, [4]int{93, 120, 150, 180}))
	case "av1":
		p, ok := av1Profiles[s.Profile]
		if !ok {
			return ""
		}
		return fmt.Sprintf("av01.%d.%02dM.%02d", p, level(s, [4]int{5, 8, 12, 16}), depth)
	case "vp9":
		p, ok := vp9Profiles[s.Profile]
		if !ok {
			return ""
		}
		return fmt.Sprintf("vp09.%02d.%02d.%02d", p, level(s, [4]int{31, 40, 50, 60}), depth)
	}
	return ""
}

// level is the level the probe found, or else one by the picture's size,
// from those for up to 720p, 1080p, 4K and above. A browser is asked
// whether it takes a level, not what the file has in it.
func level(s model.Stream, bySize [4]int) int {
	if s.Level != nil && *s.Level > 0 {
		return *s.Level
	}
	switch area := s.Width * s.Height; {
	case area <= 1280*720:
		return bySize[0]
	case area <= 1920*1088:
		return bySize[1]
	case area <= 4096*2304:
		return bySize[2]
	}
	return bySize[3]
}

// mp4Boxes calls f with each whole box of b, in order, until f answers
// false or b ends in one that is not whole.
func mp4Boxes(b []byte, f func(kind string, body []byte) bool) {
	for len(b) >= 8 {
		size, head := int64(binary.BigEndian.Uint32(b)), 8
		if size == 1 && len(b) >= 16 {
			size, head = int64(binary.BigEndian.Uint64(b[8:])), 16
		}
		if size < int64(head) || size > int64(len(b)) {
			return
		}
		if !f(string(b[4:8]), b[head:size]) {
			return
		}
		b = b[size:]
	}
}

// mp4Find is the body of the first box at the end of a path of kinds.
func mp4Find(b []byte, path ...string) (found []byte) {
	mp4Boxes(b, func(kind string, body []byte) bool {
		if kind != path[0] {
			return true
		}
		if len(path) == 1 {
			found = body
		} else {
			found = mp4Find(body, path[1:]...)
		}
		return found == nil
	})
	return found
}

// mp4Media reports whether b, the start of a stream, has come to its first
// media: the header of an mdat box.
func mp4Media(b []byte) bool {
	for len(b) >= 8 {
		if string(b[4:8]) == "mdat" {
			return true
		}
		size := int64(binary.BigEndian.Uint32(b))
		if size < 8 || size > int64(len(b)) {
			return false
		}
		b = b[size:]
	}
	return false
}

// initCodecs names what the header of a stream holds, from the start of
// the stream: the first track's sample entry and its configuration. It is
// "" when that cannot be told.
func initCodecs(start []byte) string {
	stsd := mp4Find(start, "moov", "trak", "mdia", "minf", "stbl", "stsd")
	if len(stsd) < 8 {
		return ""
	}
	var name string
	mp4Boxes(stsd[8:], func(kind string, entry []byte) bool {
		name = sampleEntry(kind, entry)
		return false
	})
	return name
}

// The bytes of a sample entry before the boxes in it, for pictures and for
// sound.
const (
	visualEntry = 78
	soundEntry  = 28
)

// sampleEntry names a sample entry of a kind.
func sampleEntry(kind string, entry []byte) string {
	config := func(skip int, box string) []byte {
		if len(entry) < skip {
			return nil
		}
		return mp4Find(entry[skip:], box)
	}
	switch kind {
	case "avc1", "avc3":
		if c := config(visualEntry, "avcC"); len(c) >= 4 {
			return fmt.Sprintf("%s.%02X%02X%02X", kind, c[1], c[2], c[3])
		}
	case "hvc1", "hev1":
		if c := config(visualEntry, "hvcC"); len(c) >= 13 {
			return hevcName(kind, c)
		}
	case "av01":
		if c := config(visualEntry, "av1C"); len(c) >= 3 {
			depth := 8
			if c[2]&0x40 != 0 {
				depth = 10
				if c[1]>>5 == 2 && c[2]&0x20 != 0 {
					depth = 12
				}
			}
			tier := "M"
			if c[2]&0x80 != 0 {
				tier = "H"
			}
			return fmt.Sprintf("av01.%d.%02d%s.%02d", c[1]>>5, c[1]&0x1f, tier, depth)
		}
	case "vp09":
		// vpcC starts with a version and flags.
		if c := config(visualEntry, "vpcC"); len(c) >= 7 {
			return fmt.Sprintf("vp09.%02d.%02d.%02d", c[4], c[5], c[6]>>4)
		}
	case "mp4a":
		return mp4aName(config(soundEntry, "esds"))
	case "Opus":
		return "opus"
	case "fLaC":
		return "flac"
	case "ac-3", "ec-3", "alac":
		return kind
	}
	return ""
}

// hevcName is the name of an HEVC stream from its configuration record
// (ISO/IEC 14496-15, annex E).
func hevcName(kind string, c []byte) string {
	space := []string{"", "A", "B", "C"}[c[1]>>6]
	tier := "L"
	if c[1]&0x20 != 0 {
		tier = "H"
	}
	constraint := c[6:12]
	for len(constraint) > 0 && constraint[len(constraint)-1] == 0 {
		constraint = constraint[:len(constraint)-1]
	}
	name := []string{kind, space + strconv.Itoa(int(c[1]&0x1f)),
		strings.ToUpper(strconv.FormatUint(uint64(bits.Reverse32(binary.BigEndian.Uint32(c[2:6]))), 16)),
		tier + strconv.Itoa(int(c[12]))}
	for _, b := range constraint {
		name = append(name, strings.ToUpper(strconv.FormatUint(uint64(b), 16)))
	}
	return strings.Join(name, ".")
}

// mp4aName is the name of an MPEG audio sample entry from its esds box:
// the object type of AAC's own configuration, or mp3.
func mp4aName(esds []byte) string {
	if len(esds) < 4 {
		return ""
	}
	// descriptor reads one descriptor's tag and body (ISO/IEC 14496-1).
	descriptor := func(b []byte) (tag byte, body []byte) {
		if len(b) < 2 {
			return 0, nil
		}
		tag, b = b[0], b[1:]
		size := 0
		for i := 0; i < 4 && len(b) > 0; i++ {
			c := b[0]
			b = b[1:]
			size = size<<7 | int(c&0x7f)
			if c&0x80 == 0 {
				break
			}
		}
		return tag, b[:min(size, len(b))]
	}
	tag, es := descriptor(esds[4:])
	if tag != 0x03 || len(es) < 3 {
		return ""
	}
	skip := 3 // ES_ID and flags
	if es[2]&0x80 != 0 {
		skip += 2
	}
	if es[2]&0x40 != 0 && len(es) > skip {
		skip += 1 + int(es[skip])
	}
	if es[2]&0x20 != 0 {
		skip += 2
	}
	if len(es) < skip {
		return ""
	}
	tag, dec := descriptor(es[skip:])
	if tag != 0x04 || len(dec) < 13 {
		return ""
	}
	switch dec[0] {
	case 0x69, 0x6b:
		return "mp3"
	case 0x40:
	default:
		return ""
	}
	tag, asc := descriptor(dec[13:])
	if tag != 0x05 || len(asc) < 2 {
		return ""
	}
	object := int(asc[0] >> 3)
	if object == 31 {
		object = 32 + int(asc[0]&7)<<3 + int(asc[1]>>5)
	}
	return "mp4a.40." + strconv.Itoa(object)
}

// mp4Clock reads a fragmented MP4 stream as it passes, and gives the time
// of each fragment that begins in it, in milliseconds of the file: its
// tfdt over the track's timescale, less BrowserOffset. A stream made for a
// page has one track. It keeps the header and each fragment's own header,
// and passes over the media by its size. It stops for good at what it
// cannot walk.
type mp4Clock struct {
	head   []byte // a box's size and kind, as they arrive
	skip   int64  // bytes of a box left to pass
	box    []byte // a moov or a moof being read, whole
	want   int
	kind   string
	scale  int64 // ticks a second, from the header
	broken bool
}

// maxHeaderBox is the largest moov or moof that is read: far above what a
// stream of one track writes.
const maxHeaderBox = 1 << 20

// feed reads p, and calls tick with the time of each fragment in it.
func (m *mp4Clock) feed(p []byte, tick func(ms int64)) {
	for len(p) > 0 && !m.broken {
		switch {
		case m.skip > 0:
			k := min(int64(len(p)), m.skip)
			m.skip -= k
			p = p[k:]
		case m.want > 0:
			k := min(len(p), m.want)
			m.box = append(m.box, p[:k]...)
			m.want -= k
			p = p[k:]
			if m.want == 0 {
				m.read(tick)
			}
		default:
			need := 8
			if len(m.head) >= 8 && binary.BigEndian.Uint32(m.head) == 1 {
				need = 16
			}
			k := min(len(p), need-len(m.head))
			m.head = append(m.head, p[:k]...)
			p = p[k:]
			if len(m.head) >= 8 && (binary.BigEndian.Uint32(m.head) != 1 || len(m.head) == 16) {
				m.open()
			}
		}
	}
}

// open takes a box whose size and kind have arrived.
func (m *mp4Clock) open() {
	size, head := int64(binary.BigEndian.Uint32(m.head)), int64(8)
	if size == 1 {
		size, head = int64(binary.BigEndian.Uint64(m.head[8:])), 16
	}
	kind := string(m.head[4:8])
	m.head = m.head[:0]
	switch {
	case size < head:
		m.broken = true
	case kind != "moov" && kind != "moof":
		m.skip = size - head
	case size-head > maxHeaderBox:
		m.broken = true
	default:
		m.kind, m.want, m.box = kind, int(size-head), m.box[:0]
		if m.want == 0 {
			m.broken = true
		}
	}
}

// read takes a moov or a moof that is whole.
func (m *mp4Clock) read(tick func(ms int64)) {
	switch m.kind {
	case "moov":
		if h := mp4Find(m.box, "trak", "mdia", "mdhd"); len(h) >= 24 && h[0] == 1 {
			m.scale = int64(binary.BigEndian.Uint32(h[20:]))
		} else if len(h) >= 16 && h[0] == 0 {
			m.scale = int64(binary.BigEndian.Uint32(h[12:]))
		}
	case "moof":
		t := mp4Find(m.box, "traf", "tfdt")
		var ticks int64
		switch {
		case m.scale <= 0:
			m.broken = true
			return
		case len(t) >= 12 && t[0] == 1:
			ticks = int64(binary.BigEndian.Uint64(t[4:]))
		case len(t) >= 8 && t[0] == 0:
			ticks = int64(binary.BigEndian.Uint32(t[4:]))
		default:
			return
		}
		tick(ticks*1000/m.scale - BrowserOffset.Milliseconds())
	}
}
