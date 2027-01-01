// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/config"
)

// encodeTimeout bounds each one-second encode of the check. A target that
// times out is not tried again by another row of its encoder, or by another
// row on the GPU, so that a start is not held up for long: at most four
// timeouts, one for the GPU and one for each software encoder. The call of
// an admin that checks again has room for two whole checks
// (api.EncodersLimit).
const encodeTimeout = 3 * time.Second

// killWait is how long a child that was killed is waited for, when
// something else holds its pipe.
const killWait = time.Second

// Row is one target of the check: whether it encodes here, and how
// (docs/04-api.md, section 8.7).
type Row struct {
	V       string
	Depth   int
	How     string // "hardware" or "software"
	Encoder string
	Works   bool
	// Error says why a target does not work: the reason found before any
	// encode, or ffmpeg's first line of error.
	Error string
}

// Result is what the check found, and when.
type Result struct {
	CheckedAt time.Time
	Rows      []Row
}

// HW is "vaapi" when the GPU encodes anything, and "none" otherwise.
func (r Result) HW() string {
	for _, row := range r.Rows {
		if row.How == "hardware" && row.Works {
			return "vaapi"
		}
	}
	return "none"
}

// Can reports whether a target encodes here on the GPU, and in software.
func (r Result) Can(v string, depth int) (hardware, software bool) {
	for _, row := range r.Rows {
		if row.V == v && row.Depth == depth && row.Works {
			if row.How == "hardware" {
				hardware = true
			} else {
				software = true
			}
		}
	}
	return hardware, software
}

// Video is the codecs that encode here, in any way, in the order of
// Codecs; Depth10 those that encode at 10 bits. GET /server lists them
// (docs/04-api.md, section 3.1).
func (r Result) Video() (video, depth10 []string) {
	video, depth10 = []string{}, []string{}
	for _, v := range Codecs {
		h8, s8 := r.Can(v, 8)
		h10, s10 := r.Can(v, 10)
		if h8 || s8 || h10 || s10 {
			video = append(video, v)
		}
		if h10 || s10 {
			depth10 = append(depth10, v)
		}
	}
	return video, depth10
}

// HWAccel values, as RUNNEL_HWACCEL takes them (D50).
const (
	HWAuto  = "auto"
	HWVAAPI = "vaapi"
	HWNone  = "none"
)

// Check finds out what the server can encode (docs/05-playback.md,
// section 8): which encoders the configured ffmpeg lists, then a
// one-second encode of a test pattern for each target. Hardware decoding
// is not checked: the ladder finds it per file.
type Check struct {
	FFmpeg  string // empty: there is no ffmpeg
	HWAccel string // HWAuto, HWVAAPI or HWNone
	Device  string // the VAAPI render device
	// Now is the clock: time.Now when nil.
	Now func() time.Time
	// Timeout bounds each encode: encodeTimeout when zero.
	Timeout time.Duration
}

func (c Check) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return encodeTimeout
}

// LongestCheck is the longest a check can take: the listing and two encodes
// of each target, the first killed for memory as its time was nearly over,
// each cut at its time and waited a second for.
func LongestCheck() time.Duration {
	return time.Duration(1+2*len(Check{}.targets())) * (encodeTimeout + killWait)
}

type target struct {
	v       string
	depth   int
	how     string
	encoder string
	args    []string // the encode's arguments after the test pattern
}

// targets are the rows of the check, in the order the API lists them. Each
// encodes with the arguments a transcode uses (section 4.2 there), taken
// from the same functions.
func (c Check) targets() []target {
	hw := func(v string, depth int) target {
		t := Target{V: v, Depth: depth}
		return target{v, depth, "hardware", v + "_vaapi",
			append([]string{"-vf", "format=" + hardwareFormat(t) + ",hwupload"}, hardwareArgs(t)...)}
	}
	sw := func(v string, depth int) target {
		t := Target{V: v, Depth: depth}
		return target{v, depth, "software", SoftwareEncoder(t), softwareArgs(t)}
	}
	return []target{
		hw("hevc", 10), hw("hevc", 8), hw("h264", 8), sw("h264", 8),
		hw("vp9", 10), hw("vp9", 8), sw("vp9", 10), sw("vp9", 8),
		hw("av1", 10), hw("av1", 8), sw("av1", 10), sw("av1", 8),
	}
}

// Run checks every target. It never fails: what does not work says why.
func (c Check) Run(ctx context.Context) Result {
	now := c.Now
	if now == nil {
		now = time.Now
	}
	res := Result{}
	listed, listErr := c.encoders(ctx)
	hwReason := ""
	switch {
	case c.HWAccel == HWNone:
		hwReason = "RUNNEL_HWACCEL is none"
	case c.Device == "":
		hwReason = "no render device is set"
	default:
		if fi, err := os.Stat(c.Device); err != nil {
			hwReason = "no render device at " + c.Device
		} else if fi.Mode()&os.ModeCharDevice == 0 {
			hwReason = c.Device + " is not a device"
		} else if f, err := os.OpenFile(c.Device, os.O_RDWR, 0); err != nil {
			// As ffmpeg opens it, and said once rather than by each
			// encode.
			hwReason = err.Error()
		} else {
			f.Close()
		}
	}
	// What timed out: "hardware", or a software encoder. A GPU that hangs
	// on one target hangs on the next, and an encoder that hangs at 10 bits
	// is not asked again at 8.
	slow := map[string]bool{}
	for _, t := range c.targets() {
		row := Row{V: t.v, Depth: t.depth, How: t.how, Encoder: t.encoder}
		group := t.encoder
		if t.how == "hardware" {
			group = "hardware"
		}
		switch {
		case c.FFmpeg == "":
			row.Error = "ffmpeg is not on PATH"
		case listErr != nil:
			row.Error = listErr.Error()
		case t.how == "hardware" && hwReason != "":
			row.Error = hwReason
		case !listed[t.encoder]:
			row.Error = "this ffmpeg has no " + t.encoder
		case slow[group]:
			row.Error = errSlow(c.timeout()).Error()
		default:
			err := c.encode(ctx, t)
			if errors.Is(err, errKilled) {
				// That memory ran out says nothing of the encoder, and it is
				// free again now.
				err = c.encode(ctx, t)
			}
			if err != nil {
				row.Error = err.Error()
				if _, ok := err.(errSlow); ok {
					slow[group] = true
				}
			} else {
				row.Works = true
			}
		}
		res.Rows = append(res.Rows, row)
	}
	res.CheckedAt = now()
	return res
}

// encoders is the set of encoder names this ffmpeg lists.
func (c Check) encoders(ctx context.Context) (map[string]bool, error) {
	if c.FFmpeg == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, c.FFmpeg, "-hide_banner", "-encoders")
	cmd.Env = config.ChildEnv()
	cmd.WaitDelay = killWait
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := config.RunChild(cmd); err != nil {
		return nil, fmt.Errorf("ffmpeg -encoders: %v", err)
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && len(f[0]) == 6 {
			listed[f[1]] = true
		}
	}
	return listed, nil
}

// errSlow is an encode that did not end in its time.
type errSlow time.Duration

func (e errSlow) Error() string {
	return "the test encode took longer than " + time.Duration(e).String()
}

// errKilled is an encode whose ffmpeg the system killed.
var errKilled = errors.New("the system killed ffmpeg, as it does when memory runs out")

// encode makes one second of a 720p test pattern with a target's encoder,
// as docs/05-playback.md, section 8, gives it.
func (c Check) encode(ctx context.Context, t target) error {
	whole := ctx
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if t.how == "hardware" {
		args = append(args, "-vaapi_device", c.Device)
	}
	args = append(args, "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=24", "-t", "1")
	args = append(append(args, t.args...), "-f", "null", "-")
	cmd := exec.CommandContext(ctx, c.FFmpeg, args...)
	cmd.Env = Environ(t.encoder)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// Killed, ffmpeg has nothing left that holds its pipe; this bounds the
	// wait if something else does.
	cmd.WaitDelay = killWait
	err := config.RunChild(cmd)
	if err == nil {
		return nil
	}
	if err := whole.Err(); err != nil {
		// The check was ended, and this encode with it: it was not slow.
		return err
	}
	if ctx.Err() != nil {
		return errSlow(c.timeout())
	}
	if config.Killed(err) {
		return errKilled
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n"); line != "" {
		return errors.New(line)
	}
	return err
}

// ErrBusy is a check asked for while a transcode runs.
var ErrBusy = errors.New("a transcode is running")

// Encoders keeps the last check's result for the process's life.
type Encoders struct {
	check Check
	// Busy reports whether a transcode runs, which a check on request
	// waits for. Nil is never busy.
	Busy func() bool

	running sync.Mutex // one check at a time
	mu      sync.Mutex
	last    Result
}

// NewEncoders keeps the results of c. Nothing is known until the first
// Check.
func NewEncoders(c Check) *Encoders {
	return &Encoders{check: c}
}

// Check runs the check and keeps its result. It is refused with ErrBusy
// while a transcode runs: the encodes would compete with it for the GPU. A
// check whose ctx ends before it does answers ctx's error, and the result
// before it stands.
func (e *Encoders) Check(ctx context.Context) (Result, error) {
	e.running.Lock()
	defer e.running.Unlock()
	// Asked once it is this check's turn: a transcode may have started
	// while it waited for one before it.
	if e.Busy != nil && e.Busy() {
		return Result{}, ErrBusy
	}
	res := e.check.Run(ctx)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	e.mu.Lock()
	e.last = res
	e.mu.Unlock()
	return res, nil
}

// Last is the last check's result.
func (e *Encoders) Last() Result {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.last
}

// Hardware is the GPU transcodes use.
func (e *Encoders) Hardware() Hardware {
	return Hardware{Device: e.check.Device}
}

// RowName names a row as the log prints it: "hevc10", "hevc8", "h264",
// "h264_software", "vp9_10", "vp9_8_software" and "av1_10".
func RowName(r Row) string {
	name := r.V
	switch r.V {
	case "hevc":
		name += strconv.Itoa(r.Depth)
	case "vp9", "av1":
		name += "_" + strconv.Itoa(r.Depth)
	}
	if r.How == "software" {
		name += "_software"
	}
	return name
}
