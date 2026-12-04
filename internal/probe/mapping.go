// SPDX-License-Identifier: GPL-3.0-or-later

package probe

import (
	"encoding/json"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/model"
)

// output is the part of ffprobe's JSON that is read.
type output struct {
	Format *struct {
		FormatName flex              `json:"format_name"`
		StartTime  flex              `json:"start_time"`
		Duration   flex              `json:"duration"`
		BitRate    flex              `json:"bit_rate"`
		Tags       map[string]string `json:"tags"`
	} `json:"format"`
	Streams  []stream  `json:"streams"`
	Chapters []chapter `json:"chapters"`
}

type stream struct {
	Index         flex              `json:"index"`
	CodecType     flex              `json:"codec_type"`
	CodecName     flex              `json:"codec_name"`
	Profile       flex              `json:"profile"`
	Level         flex              `json:"level"`
	Width         flex              `json:"width"`
	Height        flex              `json:"height"`
	PixFmt        flex              `json:"pix_fmt"`
	FieldOrder    flex              `json:"field_order"`
	AvgFrameRate  flex              `json:"avg_frame_rate"`
	ColorTransfer flex              `json:"color_transfer"`
	Channels      flex              `json:"channels"`
	ChannelLayout flex              `json:"channel_layout"`
	SampleRate    flex              `json:"sample_rate"`
	BitRate       flex              `json:"bit_rate"`
	ExtradataSize flex              `json:"extradata_size"`
	Disposition   map[string]flex   `json:"disposition"`
	Tags          map[string]string `json:"tags"`
	SideData      []sideData        `json:"side_data_list"`
}

// sideData is one entry of a stream's side_data_list. Which fields are
// there depends on its type.
type sideData struct {
	Type flex `json:"side_data_type"`
	// A display matrix: the matrix as ffprobe prints it, nine numbers in
	// three rows, and the angle it turns the picture counter-clockwise.
	DisplayMatrix string `json:"displaymatrix"`
	Rotation      flex   `json:"rotation"`
	// A Dolby Vision configuration record.
	DVProfile flex `json:"dv_profile"`
	DVCompat  flex `json:"dv_bl_signal_compatibility_id"`
}

type chapter struct {
	StartTime flex              `json:"start_time"`
	EndTime   flex              `json:"end_time"`
	Tags      map[string]string `json:"tags"`
}

// flex is a JSON value that ffprobe prints as a number or as a string,
// depending on the field and its version, kept as text.
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flex(s)
		return nil
	}
	if string(b) == "null" {
		*f = ""
		return nil
	}
	*f = flex(b)
	return nil
}

func (f flex) String() string { return string(f) }

// Int is the value as an integer, and whether it is one. "N/A" is not.
func (f flex) Int() (int64, bool) {
	n, err := strconv.ParseInt(string(f), 10, 64)
	if err != nil {
		// Some counts are printed as decimals.
		x, err := strconv.ParseFloat(string(f), 64)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(x), true
	}
	return n, true
}

// Millis reads seconds, such as "2.008000", as milliseconds.
func (f flex) Millis() (int64, bool) {
	x, err := strconv.ParseFloat(string(f), 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
		return 0, false
	}
	return int64(math.Round(x * 1000)), true
}

// SignedMillis reads seconds as milliseconds, below zero too: a start
// time may be.
func (f flex) SignedMillis() (int64, bool) {
	x, err := strconv.ParseFloat(string(f), 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, false
	}
	return int64(math.Round(x * 1000)), true
}

func (f flex) int() int     { n, _ := f.Int(); return int(n) }
func (f flex) int64() int64 { n, _ := f.Int(); return n }

// tag reads a tag whatever the case of its name: Matroska files often
// carry "LANGUAGE" or "TITLE" where other containers have "language".
func tag(tags map[string]string, name string) string {
	if v, ok := tags[name]; ok {
		return strings.TrimSpace(v)
	}
	for k, v := range tags {
		if strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func disposition(d map[string]flex, name string) bool {
	n, _ := d[name].Int()
	return n == 1
}

// Container names the container. ffprobe names a family, such as
// "matroska,webm" or "mov,mp4,m4a,3gp,3g2,mj2"; the file's extension
// tells WebM from Matroska and QuickTime from MP4. Other formats keep the
// first name ffprobe gives: "avi", "mpegts", "asf", "mpeg".
func Container(formatName, path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case formatName == "":
		return ""
	case strings.HasPrefix(formatName, "matroska"):
		if ext == ".webm" {
			return "webm"
		}
		return "matroska"
	case strings.HasPrefix(formatName, "mov,"):
		if ext == ".mov" {
			return "mov"
		}
		return "mp4"
	}
	first, _, _ := strings.Cut(formatName, ",")
	return first
}

// MediaType is the type a file of this container is served as.
func MediaType(container string) string {
	switch container {
	case "matroska":
		return "video/x-matroska"
	case "webm":
		return "video/webm"
	case "mp4":
		return "video/mp4"
	case "mov":
		return "video/quicktime"
	case "avi":
		return "video/x-msvideo"
	case "mpegts":
		return "video/mp2t"
	case "asf":
		return "video/x-ms-asf"
	case "mpeg":
		return "video/mpeg"
	}
	return "application/octet-stream"
}

// hdr reads the kind of high dynamic range of a video stream. A Dolby
// Vision configuration record wins over the transfer function, which a
// Dolby Vision file may also carry. An HDR10+ file reads as HDR10 here:
// HDR10+ is carried frame by frame, and HDR10Plus says it is there.
func hdr(s stream) string {
	if dolbyVision(s) != nil {
		return "dv"
	}
	switch transfer(s) {
	case "pq":
		return "hdr10"
	case "hlg":
		return "hlg"
	}
	return ""
}

// transfer names a stream's transfer function of high dynamic range: PQ
// (SMPTE ST 2084) or HLG (ARIB STD-B67). Any other is "".
func transfer(s stream) string {
	switch s.ColorTransfer {
	case "smpte2084":
		return "pq"
	case "arib-std-b67":
		return "hlg"
	}
	return ""
}

// dolbyVision reads a stream's Dolby Vision configuration record, which
// ffprobe 6.1 and 8.0 print as side data of the type "DOVI configuration
// record" with dv_profile and dv_bl_signal_compatibility_id among its
// fields; 8.0 adds dv_md_compression, a word, which is not read.
func dolbyVision(s stream) *model.DolbyVision {
	for _, sd := range s.SideData {
		if strings.HasPrefix(strings.ToLower(sd.Type.String()), "dovi configuration") {
			return &model.DolbyVision{Profile: sd.DVProfile.int(), Compat: sd.DVCompat.int()}
		}
	}
	return nil
}

// fieldOrder keeps the field order of interlaced video: "tt" and "bb"
// (the top or the bottom field first, coded and shown), "tb" and "bt"
// (coded in one order, shown in the other). "progressive", "unknown" and
// none are "".
func fieldOrder(s stream) string {
	switch v := s.FieldOrder.String(); v {
	case "tt", "bb", "tb", "bt":
		return v
	}
	return ""
}

// rotation reads a stream's display matrix: the clockwise turn, in whole
// degrees from 0 to 359, that shows the decoded picture upright; 90, 180
// or 270 as phones write it. ffprobe prints the matrix, and beside it its
// angle, counter-clockwise, from -180 to 180, cut to a whole degree. That
// angle alone misleads for a mirrored picture: a matrix that only flips
// the picture prints -180. So the matrix is read when it can be, and a
// mirrored one as a horizontal flip first, then a turn, which is what
// ffmpeg's own rotation of the picture does with it. The flip is not kept.
func rotation(s stream) int {
	for _, sd := range s.SideData {
		if !strings.EqualFold(sd.Type.String(), "display matrix") {
			continue
		}
		cw, _, ok := matrixTurn(sd.DisplayMatrix)
		if !ok {
			ccw, err := strconv.ParseFloat(sd.Rotation.String(), 64)
			if err != nil || math.IsNaN(ccw) || math.IsInf(ccw, 0) {
				return 0
			}
			cw = -ccw
		}
		return wholeDegrees(cw)
	}
	return 0
}

// matrixTurn reads a display matrix as ffprobe prints it, three rows of
// three numbers after a row number ("00000000:  0  65536  0"), into the
// clockwise angle it turns the picture by, in degrees, and whether it
// mirrors the picture first. It computes the angle as libavutil's
// av_display_rotation_get does, with the opposite sign.
func matrixTurn(text string) (cw float64, mirrored, ok bool) {
	var m []float64
	for _, line := range strings.Split(text, "\n") {
		_, nums, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		for _, f := range strings.Fields(nums) {
			n, err := strconv.ParseInt(f, 10, 64)
			if err != nil {
				return 0, false, false
			}
			m = append(m, float64(n))
		}
	}
	if len(m) != 9 {
		return 0, false, false
	}
	// A negative determinant mirrors: undo the flip in the first row,
	// and what is left is a turn.
	if m[0]*m[4]-m[1]*m[3] < 0 {
		mirrored = true
		m[0], m[1] = -m[0], -m[1]
	}
	sx, sy := math.Hypot(m[0], m[3]), math.Hypot(m[1], m[4])
	if sx == 0 || sy == 0 {
		return 0, false, false
	}
	return math.Atan2(m[1]/sy, m[0]/sx) * 180 / math.Pi, mirrored, true
}

// wholeDegrees is an angle in degrees, rounded, from 0 to 359.
func wholeDegrees(a float64) int {
	d := int(math.Round(math.Mod(a, 360)))
	return (d%360 + 360) % 360
}

// mapOutput turns ffprobe's output into what the database keeps.
func mapOutput(raw output, path string, depths map[string]int) model.Probe {
	var p model.Probe
	p.Container = Container(raw.Format.FormatName.String(), path)
	p.DurationMS, _ = raw.Format.Duration.Millis()
	p.BitRate = raw.Format.BitRate.int64()
	p.StartMS, _ = raw.Format.StartTime.SignedMillis()
	// When the video was recorded: the container's creation_time, or else
	// its first video stream's, which phones and cameras write too.
	p.CreatedAt = createdAt(tag(raw.Format.Tags, "creation_time"))
	for _, s := range raw.Streams {
		if p.CreatedAt == 0 && s.CodecType.String() == "video" {
			p.CreatedAt = createdAt(tag(s.Tags, "creation_time"))
		}
	}

	for _, s := range raw.Streams {
		kind := s.CodecType.String()
		switch kind {
		case "video", "audio", "subtitle", "attachment":
		default:
			continue // data streams and anything else ffprobe reports
		}
		if kind == "video" && disposition(s.Disposition, "attached_pic") {
			continue // cover art: a picture, not something to play
		}
		st := model.Stream{
			Index:           s.Index.int(),
			Kind:            kind,
			Codec:           s.CodecName.String(),
			Profile:         s.Profile.String(),
			Lang:            tag(s.Tags, "language"),
			Title:           tag(s.Tags, "title"),
			Default:         disposition(s.Disposition, "default"),
			Forced:          disposition(s.Disposition, "forced"),
			HearingImpaired: disposition(s.Disposition, "hearing_impaired"),
			Comment:         disposition(s.Disposition, "comment"),
			Original:        disposition(s.Disposition, "original"),
			Dub:             disposition(s.Disposition, "dub"),
		}
		switch kind {
		case "video":
			st.Width, st.Height = s.Width.int(), s.Height.int()
			st.PixFmt = s.PixFmt.String()
			st.BitDepth = bitDepth(st.PixFmt, depths)
			if lvl, ok := s.Level.Int(); ok && lvl >= 0 {
				l := int(lvl)
				st.Level = &l // ffprobe prints -99 when it does not know
			}
			if num, den, ok := strings.Cut(s.AvgFrameRate.String(), "/"); ok {
				n, _ := strconv.Atoi(num)
				d, _ := strconv.Atoi(den)
				if n > 0 && d > 0 {
					st.FPSNum, st.FPSDen = n, d
				}
			}
			st.HDR = hdr(s)
			st.Transfer = transfer(s)
			st.DolbyVision = dolbyVision(s)
			st.Rotation = rotation(s)
			st.FieldOrder = fieldOrder(s)
		case "audio":
			st.Channels = s.Channels.int()
			st.ChannelLayout = s.ChannelLayout.String()
			st.SampleRate = s.SampleRate.int()
			st.BitRate = s.BitRate.int64()
		case "attachment":
			st.Filename = tag(s.Tags, "filename")
			st.MIME = tag(s.Tags, "mimetype")
			st.Size = s.ExtradataSize.int64()
			p.AttachmentsBytes += st.Size
		}
		p.Streams = append(p.Streams, st)
	}

	for i, c := range raw.Chapters {
		ch := model.Chapter{Index: i, Title: tag(c.Tags, "title")}
		ch.StartMS, _ = c.StartTime.Millis()
		if end, ok := c.EndTime.Millis(); ok {
			ch.EndMS = &end
		}
		p.Chapters = append(p.Chapters, ch)
	}
	return p
}

// createdAt reads a creation_time tag, as ffprobe prints it
// ("2019-07-04T12:34:56.000000Z"), into milliseconds since 1970 UTC. A
// tag that cannot be read, or that says 1970-01-01 or earlier, as a file
// whose writer left the field at zero does in MP4's epoch of 1904 or in
// 1970's, is 0: not known.
func createdAt(v string) int64 {
	if v == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		if t, err = time.Parse("2006-01-02 15:04:05", v); err != nil {
			return 0
		}
	}
	if ms := t.UnixMilli(); ms >= 24*60*60*1000 {
		return ms
	}
	return 0
}
