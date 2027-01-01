// SPDX-License-Identifier: GPL-3.0-or-later

// Package probe runs ffprobe on a file and maps what it prints to what the
// database keeps (docs/06-library-and-metadata.md, section 3).
package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/model"
)

// Version is the probe_version written with every result. Raising it
// probes every file again once, after a change to the mapping below. 2
// keeps the start time, rotation, field order, transfer, Dolby Vision
// record and HDR10+, and the commentary, original and dub flags.
const Version = 2

// Timeout is the longest one probe may take. A disk that has to spin up
// takes seconds; a probe that takes longer than this is stopped, and the
// queue tries it again later, as it does a failed task.
const Timeout = time.Minute

// maxOutput is the most of ffprobe's standard output that is kept, and
// maxComplaint the most of its standard error: the end of it, where it
// puts the reason. A file's description is a few kilobytes, with its
// chapters and streams, and a hundred times that is a file ffprobe should
// not be believed about, which the server's memory could not hold for each
// of its children (docs/02-architecture.md, section 8).
const (
	maxOutput    = 4 << 20
	maxComplaint = 64 << 10
)

// errTooMuch is returned by run when ffprobe printed more than maxOutput.
var errTooMuch = errors.New("probe: ffprobe printed too much")

// capped keeps the first max bytes written to it, and takes the rest
// without keeping it: ffprobe is not stopped by a full pipe, and the
// caller learns that something was dropped.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	n := len(p)
	if room := c.max - c.buf.Len(); len(p) > room {
		c.over, p = true, p[:max(room, 0)]
	}
	c.buf.Write(p)
	return n, nil
}

// tail keeps the last max bytes written to it.
type tail struct {
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tail) Bytes() []byte {
	if len(t.buf) > t.max {
		return t.buf[len(t.buf)-t.max:]
	}
	return t.buf
}

// ErrNoFFprobe is returned when ffprobe cannot be run at all. Nothing can
// be probed until that is fixed, so the caller waits before it tries again.
var ErrNoFFprobe = errors.New("probe: ffprobe cannot be run")

// UnreadableError says that ffprobe ran and could not read the file. The
// file keeps the message as its probe_error.
type UnreadableError struct{ Msg string }

func (e *UnreadableError) Error() string { return "probe: " + e.Msg }

// Prober runs ffprobe children, at most a few at once.
type Prober struct {
	ffprobe string
	slots   chan struct{}

	depthsMu sync.Mutex
	depths   map[string]int // pixel format -> bit depth of its first component; nil until read
}

// New makes a prober that runs the ffprobe at path, at most children at a
// time (docs/02-architecture.md, section 5: two).
func New(path string, children int) *Prober {
	return &Prober{ffprobe: path, slots: make(chan struct{}, max(1, children))}
}

// Probe reads one file. It returns an *UnreadableError when ffprobe could
// not read it, ErrNoFFprobe when ffprobe could not be run, and the
// context's error when it was stopped. ffprobe is killed when ctx ends.
func (p *Prober) Probe(ctx context.Context, path string) (model.Probe, error) {
	depths := p.pixelDepths(ctx)

	out, stderr, err := p.run(ctx, Timeout, "-v", "error", "-show_format", "-show_streams", "-show_chapters", "-of", "json", path)
	if errors.Is(err, errTooMuch) {
		return model.Probe{}, &UnreadableError{Msg: "ffprobe printed more than " + strconv.Itoa(maxOutput>>20) + " MiB about the file"}
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
			return model.Probe{}, &UnreadableError{Msg: firstLine(stderr, path)}
		}
		return model.Probe{}, err
	}
	var raw output
	if err := json.Unmarshal(out, &raw); err != nil {
		return model.Probe{}, &UnreadableError{Msg: "ffprobe printed what is not JSON: " + err.Error()}
	}
	if raw.Format == nil || len(raw.Streams) == 0 {
		return model.Probe{}, &UnreadableError{Msg: "ffprobe found no streams"}
	}
	res := mapOutput(raw, path, depths)
	if len(res.Streams) == 0 {
		// Only cover art and data streams: nothing to play, which a file
		// with no stream at all is too.
		return model.Probe{}, &UnreadableError{Msg: "ffprobe found no video, audio or subtitle stream"}
	}
	if v := mainVideo(res); v != nil && v.Transfer == "pq" {
		if v.HDR10Plus, err = p.hdr10Plus(ctx, path, v.Index); err != nil {
			return model.Probe{}, err
		}
	}
	return res, nil
}

// mainVideo is the video stream a file is played by: its first, cover
// art left out, as the detail shows it. nil when it has none.
func mainVideo(p model.Probe) *model.Stream {
	for i := range p.Streams {
		if p.Streams[i].Kind == "video" {
			return &p.Streams[i]
		}
	}
	return nil
}

// hdr10Plus reports whether the first frame of the video stream idx
// carries HDR10+ metadata (SMPTE ST 2094-40). It is carried frame by
// frame, so -show_streams cannot see it: a second ffprobe decodes the
// stream's first packet and lists its frame's side data. It is asked
// only of a stream whose transfer is PQ, the only one HDR10+ is made for.
// A frame that cannot be decoded is not HDR10+; a probe stopped by its
// context or its timeout returns that error, as the first does.
func (p *Prober) hdr10Plus(ctx context.Context, path string, idx int) (bool, error) {
	out, _, err := p.run(ctx, Timeout, "-v", "error", "-select_streams", strconv.Itoa(idx), "-read_intervals", "%+#1",
		"-show_entries", "frame_side_data=side_data_type", "-of", "json", path)
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && ctx.Err() == nil, errors.Is(err, errTooMuch):
		return false, nil
	case err != nil:
		return false, err
	}
	var raw struct {
		Frames []struct {
			SideData []struct {
				Type string `json:"side_data_type"`
			} `json:"side_data_list"`
		} `json:"frames"`
	}
	if json.Unmarshal(out, &raw) != nil {
		return false, nil
	}
	for _, f := range raw.Frames {
		for _, sd := range f.SideData {
			// "HDR Dynamic Metadata SMPTE2094-40 (HDR10+)" in ffprobe 6.1 and 8.0.
			if strings.Contains(strings.ToUpper(sd.Type), "SMPTE2094-40") {
				return true, nil
			}
		}
	}
	return false, nil
}

// run runs ffprobe with args under one of the slots, and returns what it
// printed on standard output and standard error.
func (p *Prober) run(ctx context.Context, timeout time.Duration, args ...string) ([]byte, []byte, error) {
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	defer func() { <-p.slots }()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.ffprobe, args...)
	cmd.Env = config.ChildEnv()
	stdout, stderr := &capped{max: maxOutput}, &tail{max: maxComplaint}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := config.RunChild(cmd)
	var exit *exec.ExitError
	switch {
	case err == nil && stdout.over:
		return nil, stderr.Bytes(), errTooMuch
	case err == nil:
		return stdout.buf.Bytes(), stderr.Bytes(), nil
	case ctx.Err() != nil:
		// Killed: by the caller, or by the timeout.
		return nil, nil, fmt.Errorf("probe: stopped: %w", ctx.Err())
	case config.Killed(err):
		// It says nothing of the file, which is probed again later.
		return nil, nil, errors.New("probe: the system killed ffprobe, as it does when memory runs out")
	case errors.As(err, &exit):
		return nil, stderr.Bytes(), err
	default:
		return nil, nil, fmt.Errorf("%w: %s: %v", ErrNoFFprobe, p.ffprobe, err)
	}
}

// firstLine is ffprobe's first line of complaint, without the file's path,
// which the database already has.
func firstLine(stderr []byte, path string) string {
	msg := strings.TrimSpace(string(stderr))
	if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
		// ffprobe prints the decoder's complaint, then "<path>: <reason>".
		msg = strings.TrimSpace(msg[i+1:])
	}
	msg = strings.TrimSpace(strings.TrimPrefix(msg, path+":"))
	if msg == "" {
		msg = "ffprobe could not read the file"
	}
	// What goes in the database is text: cut at a character, not in the
	// middle of one, and with what is not UTF-8 replaced.
	msg = strings.ToValidUTF8(msg, "\uFFFD")
	if len(msg) > 300 {
		cut := 300
		for cut > 0 && !utf8.RuneStart(msg[cut]) {
			cut--
		}
		msg = msg[:cut]
	}
	return msg
}

// pixelDepths is the table of loadDepths, asked for once. A table that
// could not be had, as when the first probe's context ended before ffprobe
// answered, is not kept: the next probe asks again, and until then the
// depth is read from the format's name, as bitDepth has it.
func (p *Prober) pixelDepths(ctx context.Context) map[string]int {
	p.depthsMu.Lock()
	defer p.depthsMu.Unlock()
	if p.depths == nil {
		p.depths = p.loadDepths(ctx)
	}
	return p.depths
}

// loadDepths asks ffprobe for the bit depth of every pixel format it
// knows, from the BIT_DEPTHS column of -pix_fmts. Without that table the
// depth is read from the format's name. It returns nil when ffprobe did
// not answer.
func (p *Prober) loadDepths(ctx context.Context) map[string]int {
	out, _, err := p.run(ctx, 10*time.Second, "-hide_banner", "-pix_fmts")
	if err != nil {
		return nil
	}
	depths := map[string]int{}
	col := -1
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if col < 0 {
			for i, name := range f {
				if name == "BIT_DEPTHS" {
					col = i
				}
			}
			continue
		}
		if len(f) <= col || len(f) < 2 {
			continue
		}
		first, _, _ := strings.Cut(f[col], "-")
		if d, err := strconv.Atoi(first); err == nil {
			depths[f[1]] = d
		}
	}
	return depths
}

var depthInName = regexp.MustCompile(`(\d+)(le|be)$`)

// bitDepth is the bit depth of a pixel format: from ffprobe's table when
// there is one, otherwise from a name such as yuv420p10le, otherwise 8.
func bitDepth(pixFmt string, depths map[string]int) int {
	if pixFmt == "" {
		return 0
	}
	if d, ok := depths[pixFmt]; ok {
		return d
	}
	if m := depthInName.FindStringSubmatch(pixFmt); m != nil {
		if d, err := strconv.Atoi(m[1]); err == nil && d <= 16 {
			return d
		}
	}
	return 8
}
