// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gureetk/runnel/internal/config"
)

// Defaults of docs/05-playback.md, section 4.4.
const (
	DefaultMaxRSS = 1024 << 20
	// DefaultFirstOutput is how long a rung has to give its first output
	// before it is killed and the next is tried (D63).
	DefaultFirstOutput = 10 * time.Second
	// rssEvery is how often a child's memory is read.
	rssEvery = 2 * time.Second
	// readSize is how much of ffmpeg's output is read at once.
	readSize = 64 << 10
	// MaxSlots is the most transcodes that run at once: the highest
	// number RUNNEL_TRANSCODE_SLOTS takes, and the ceiling of those let in
	// by measure (D76).
	MaxSlots = 16
)

var (
	// ErrNoSlot is a transcode asked for while every slot is in use, or
	// while the machine is full (*BusyError).
	ErrNoSlot = errors.New("every transcode slot is in use")
	// ErrUnsupported is a target that nothing here encodes.
	ErrUnsupported = errors.New("this server cannot encode that")
	// ErrClosed is a transcode asked for while the server stops.
	ErrClosed = errors.New("the server is stopping")

	errOverRSS = errors.New("ffmpeg went past its memory limit")
)

// Why the server takes no more transcodes now (D76;
// docs/05-playback.md, section 4.4): the first of these that holds.
const (
	// FullSlots: the number set in RUNNEL_TRANSCODE_SLOTS, or MaxSlots,
	// hold a place.
	FullSlots = "slots"
	// FullMemory: the machine has less memory available than one ffmpeg
	// child may hold.
	FullMemory = "memory"
	// FullStarting: a transcode began to stream less than the time judged
	// ago, and the machine has not shown yet that it keeps up with it.
	FullStarting = "starting"
	// FullBehind: a transcode moves slower than real time, and its client
	// is not what holds it back.
	FullBehind = "behind"
	// FullCPU: the processors were idle for less time than one running
	// transcode took.
	FullCPU = "cpu"
	// FullWarmup: another device's transcode warm-up is held, and one is
	// held at a time (P2). Only a warm-up's prepare is refused for it.
	FullWarmup = "warmup"
)

// BusyError is a transcode refused because no place is free: every slot
// of a number set is held, or the machine is full (D76). It is ErrNoSlot
// to errors.Is.
type BusyError struct {
	// Reason is one of the Full… values.
	Reason string
	// RetryAfter is when the next try may be let in, for FullStarting;
	// zero otherwise.
	RetryAfter time.Duration
}

func (e *BusyError) Error() string {
	switch e.Reason {
	case FullSlots:
		return "every transcode slot is in use"
	case FullMemory:
		return "the machine has not the memory for another transcode"
	case FullStarting:
		return "a transcode has just started, and the machine has not shown yet that it keeps up with it"
	case FullBehind:
		return "a transcode runs slower than real time: the machine is full"
	case FullCPU:
		return "the processors have no time for another transcode"
	case FullWarmup:
		return "another device's transcode warm-up is held, and one is held at a time"
	}
	return "no transcode can start now"
}

// Is makes a BusyError ErrNoSlot.
func (e *BusyError) Is(target error) bool { return target == ErrNoSlot }

// FailedError is a transcode that stopped before its first output on
// every rung of the ladder left to try.
type FailedError struct {
	// Message is what ffmpeg said last, or why nothing was tried.
	Message string
	// Tried are the rungs that were, in order.
	Tried []FailedRung
}

func (e *FailedError) Error() string { return "ffmpeg stopped before its first output: " + e.Message }

// InputError is a transcode whose ffmpeg could not open the file: the
// file is to blame, not the rung, and no rung below is tried.
type InputError struct {
	// Missing is a file that the server cannot find or read either.
	Missing bool
	// Message is what ffmpeg said.
	Message string
	// Text is its last lines, for the playback log (lastLines).
	Text string
}

func (e *InputError) Error() string { return "ffmpeg could not open the file: " + e.Message }

// End is why a transcode's stream ended (docs/05-playback.md, section 5).
type End string

const (
	// EndEOF is the file's end: ffmpeg exited with status 0, and all it
	// wrote was relayed. The only end that is not an error.
	EndEOF End = "eof"
	// EndClient is a client that went, or whose write failed.
	EndClient End = "client"
	// EndFailed is ffmpeg that exited with an error, or was killed by
	// something other than this server.
	EndFailed End = "failed"
	// EndMemory is ffmpeg killed above its memory limit.
	EndMemory End = "memory"
	// EndStopped is a stream an admin stopped, or that the server stopped
	// for no reason of the stream's own.
	EndStopped End = "stopped"
	// EndReplaced is a stream ended by its own device's next request, a
	// seek or a change of track, which took its slot.
	EndReplaced End = "replaced"
	// EndEvicted is a stream whose client had taken nothing for a while,
	// ended for another request that found every slot taken (D63).
	EndEvicted End = "evicted"
	// EndShutdown is the server stopping.
	EndShutdown End = "shutdown"
)

// Ended is a stream that ended before the file's end: Relay's error.
type Ended struct {
	Why End
	// Said is what ffmpeg said, when it failed.
	Said string
	// Text is its last lines, when it failed or went past its memory
	// limit, for the playback log (lastLines).
	Text string
	// Err is the write's error, for a client that went.
	Err error
}

func (e *Ended) Error() string {
	switch {
	case e.Said != "":
		return "the stream ended early (" + string(e.Why) + "): " + e.Said
	case e.Err != nil:
		return "the stream ended early (" + string(e.Why) + "): " + e.Err.Error()
	}
	return "the stream ended early (" + string(e.Why) + ")"
}

// EndOf is why a stream ended, from Relay's error: EndEOF for none.
func EndOf(err error) End {
	var e *Ended
	switch {
	case err == nil:
		return EndEOF
	case errors.As(err, &e):
		return e.Why
	}
	return EndFailed
}

// Capabilities is what the last check found, and the GPU to use.
type Capabilities interface {
	Last() Result
	Hardware() Hardware
}

// Transcoder runs ffmpeg children for transcodes: one place each, down
// the fallback ladder until one produces output, killed above the memory
// limit (docs/05-playback.md, section 4). It lets in a fixed number at
// once, or, by default, as many as the machine keeps up with (D76).
type Transcoder struct {
	ffmpeg string
	caps   Capabilities
	log    *slog.Logger
	maxRSS atomic.Int64
	// limit is the most that hold a place at once: the number set, or
	// MaxSlots when auto.
	limit int
	// auto lets in a transcode beyond the first only while the machine
	// keeps up (D76).
	auto bool
	// rssEvery is how often a child's memory is read: rssEvery outside
	// tests.
	rssEvery time.Duration
	// firstOutput is how long each rung has to give its first output.
	firstOutput time.Duration
	// judging is how long a stream is watched before it is judged
	// (DefaultJudging).
	judging time.Duration

	// The clock and the machine, replaced in tests.
	now        func() time.Time
	readIdle   func() (int64, bool)
	readCPU    func(pid int) (int64, bool)
	readMemory func() (int64, bool)
	// idle is the time the processors were idle, read as children run.
	idle ticks

	failures Failures

	mu       sync.Mutex
	places   map[*place]bool
	children map[*Child]bool
	closed   bool
}

// place is what one transcode, or one transcode's warm-up, holds while it
// runs: a slot of a number set, or a place among those let in by measure.
type place struct {
	// since is when it began to stream: when its first byte was relayed.
	// Before that, when it was taken, or for a warm-up when it was
	// claimed; zero while a warm-up is held, which streams nothing.
	since time.Time
	// child is the ffmpeg child that holds it now: nil between rungs.
	child *Child
}

// TranscoderConfig is what a Transcoder is made with.
type TranscoderConfig struct {
	FFmpeg string
	// Slots is how many transcodes run at once, 1 to MaxSlots; 0 lets in
	// as many as the machine keeps up with, at most MaxSlots (D76).
	Slots  int
	MaxRSS int64 // bytes; DefaultMaxRSS when zero
	// FirstOutput is how long a rung has to give its first output:
	// DefaultFirstOutput when zero.
	FirstOutput time.Duration
	// Judging is how long a stream is watched before it is judged:
	// DefaultJudging when zero.
	Judging time.Duration
	// Machine is what the machine has to spare: read from /proc when nil.
	Machine Machine
	Log     *slog.Logger
}

// Machine is what the machine has to spare, for the transcodes let in by
// measure (D76). Each reading answers false where it cannot be read, and
// nothing is refused for it.
type Machine interface {
	// IdleTicks is the time the processors the server may run on have
	// been idle, in clock ticks, as /proc/stat counts it.
	IdleTicks() (int64, bool)
	// CPUTicks is the time a process has run, in the same ticks.
	CPUTicks(pid int) (int64, bool)
	// MemAvailable is the memory that can be had without swapping, in
	// bytes, within the limit the server runs under when there is one.
	MemAvailable() (int64, bool)
}

// NewTranscoder makes a transcoder that encodes what caps says works.
func NewTranscoder(c TranscoderConfig, caps Capabilities) *Transcoder {
	if c.MaxRSS <= 0 {
		c.MaxRSS = DefaultMaxRSS
	}
	if c.FirstOutput <= 0 {
		c.FirstOutput = DefaultFirstOutput
	}
	if c.Judging <= 0 {
		c.Judging = DefaultJudging
	}
	if c.Log == nil {
		c.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	var set map[int]bool
	if c.Machine == nil {
		set = cpus()
	}
	t := &Transcoder{
		ffmpeg:      c.FFmpeg,
		caps:        caps,
		log:         c.Log,
		limit:       min(max(c.Slots, 1), MaxSlots),
		auto:        c.Slots <= 0,
		rssEvery:    rssEvery,
		firstOutput: c.FirstOutput,
		judging:     c.Judging,
		now:         time.Now,
		readIdle:    func() (int64, bool) { return idleTicks(set) },
		readCPU:     cpuTicks,
		readMemory:  memAvailable,
		places:      map[*place]bool{},
		children:    map[*Child]bool{},
	}
	if t.auto {
		t.limit = MaxSlots
	}
	if m := c.Machine; m != nil {
		t.readIdle, t.readCPU, t.readMemory = m.IdleTicks, m.CPUTicks, m.MemAvailable
	}
	t.maxRSS.Store(c.MaxRSS)
	return t
}

// Slots is the most transcodes that run at once: the number set, or
// MaxSlots when the machine decides (Auto).
func (t *Transcoder) Slots() int { return t.limit }

// Auto reports whether a transcode beyond the first is let in by measure,
// while the machine keeps up, and not by a number set (D76).
func (t *Transcoder) Auto() bool { return t.auto }

// Running is how many transcodes hold a place now, warm-ups among them.
func (t *Transcoder) Running() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.places)
}

// Full is why a transcode asked for now would find no place: one of the
// Full… values, or "" when it would be let in. A request that ends another
// takes its place all the same (StartInPlace).
func (t *Transcoder) Full() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.full(t.now()).why
}

// headroom is how many average streams the processors must have room for
// to let one more in: the one, and one more for what the others do while
// it fills its player's buffer as fast as it can. In a development sandbox
// four processors held eleven software encodes at 1080p, and twelve at the
// edge: with room for one or for one and a half, twelve were let in, and
// the streams fell behind in two runs of three; with two, eleven, and
// twelve once, and none fell behind (D76). A proposal, to confirm on real
// hardware.
const headroom = 2.0

// streamsWithin is how lately a stream's last Cluster passed for it to be
// streaming now, and what it takes to be measured. ffmpeg writes a Cluster
// a frame at 1080p, and one a second at a low bitrate (meter.go).
const streamsWithin = 2 * time.Second

// minMoved is the least media, in milliseconds, that a stream must have
// moved over the span its processor time was read for, for what it takes
// at real time to be worked out from them.
const minMoved = 1000

// measuredWithin is for how many times the time judged, from when it began,
// a stream that is not yet measured holds the next one back, where no other
// is measured either. One that is still not measured by then, such as one
// whose client takes it a trickle at a time, holds nothing back.
const measuredWithin = 2

// verdict is what the machine was judged to have room for, and why it had
// none. The processors' figures are in processors, over the time judged:
// idle is what was idle, need what the streams that were judged take at
// real time, spare what the faster of them would give up, and kept what
// paused streams and warm-ups keep for when they stream; judged is how
// many streams were judged.
type verdict struct {
	why                     string
	after                   time.Duration
	idle, need, spare, kept float64
	judged                  int
}

// full judges whether a transcode can be let in now. t.mu is held.
func (t *Transcoder) full(now time.Time) verdict {
	if len(t.places) >= t.limit {
		return verdict{why: FullSlots}
	}
	if !t.auto || len(t.places) == 0 {
		return verdict{}
	}
	if avail, ok := t.readMemory(); ok && avail < t.maxRSS.Load() {
		return verdict{why: FullMemory}
	}
	// A stream that began less than the time judged ago is still filling
	// its player's buffer as fast as it can, and what the others did
	// meanwhile is not yet seen: one is let in at a time.
	var youngest time.Time
	for p := range t.places {
		if !p.since.IsZero() && now.Sub(p.since) < t.judging && p.since.After(youngest) {
			youngest = p.since
		}
	}
	if !youngest.IsZero() {
		return verdict{why: FullStarting, after: t.judging - now.Sub(youngest)}
	}
	// The processors. What a stream takes at real time is what it took,
	// divided by the media it moved over the same span: one that fills
	// its player's buffer faster would give the rest up to a newcomer, as
	// the scheduler shares the processors out. It is measured only while
	// the stream streams. A paused stream takes nothing now, and keeps
	// what it took when it last streamed, for when its player plays on;
	// so does a warm-up, which streams once it is claimed, at what the
	// others take on average.
	var v verdict
	var kept float64
	paused, unknown := 0, 0
	// soon is a stream that is measured within a few readings, and is not
	// yet.
	soon := false
	for p := range t.places {
		c := p.child
		if p.since.IsZero() {
			unknown++
			continue
		}
		if c == nil {
			continue
		}
		pace := c.meter.pace(now, t.judging)
		if pace.Behind {
			return verdict{why: FullBehind}
		}
		var r, at float64
		ok := pace.Judged && now.Sub(pace.Last) < streamsWithin
		if ok {
			r, at, ok = c.takes(now, t.judging)
		}
		switch {
		case ok:
			c.need = at
			v.need += at / ticksPerSecond
			v.spare += (r - at) / ticksPerSecond
			v.judged++
		case c.need > 0:
			kept += c.need / ticksPerSecond
			paused++
		default:
			unknown++
			// It streams, and its ffmpeg and the idle processors are read.
			// Its first processor readings are older than its first
			// Cluster, so what it takes is not known until one taken after
			// that Cluster is the time judged old.
			soon = soon || now.Sub(p.since) < measuredWithin*t.judging &&
				(pace.Last.IsZero() || now.Sub(pace.Last) < streamsWithin) &&
				c.cpu.some() && t.idle.some()
		}
	}
	n := v.judged + paused
	if n == 0 && soon {
		// With no stream measured there is nothing to judge the processors
		// by, and there is about to be.
		return verdict{why: FullStarting, after: t.rssEvery}
	}
	if n > 0 {
		idle, ok := t.idle.rate(now, t.judging)
		v.idle = idle / ticksPerSecond
		each := (v.need + kept) / float64(n)
		v.kept = kept + float64(unknown)*each
		if ok && v.idle+v.spare-v.kept < headroom*each {
			v.why = FullCPU
		}
	}
	return v
}

// admit takes a place for a transcode, or answers a *BusyError. A place
// taken inPlace is one that a request has just freed by ending another,
// and the machine is not judged for it: it does what the one ended would
// have done. A warm-up's place streams nothing until it is claimed.
func (t *Transcoder) admit(inPlace, warm bool) (*place, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if inPlace {
		if len(t.places) >= t.limit {
			return nil, &BusyError{Reason: FullSlots}
		}
	} else if v := t.full(now); v.why != "" {
		if v.why == FullCPU {
			t.log.Info("a transcode was refused: the processors have no room for another", "running", len(t.places),
				"idle_cpus", round2(v.idle), "spare_cpus", round2(v.spare), "kept_cpus", round2(v.kept),
				"need_cpus", round2(v.need), "judged", v.judged)
		}
		return nil, &BusyError{Reason: v.why, RetryAfter: v.after}
	} else if t.auto && (v.judged > 0 || v.kept > 0) {
		t.log.Info("a transcode was let in", "running", len(t.places),
			"idle_cpus", round2(v.idle), "spare_cpus", round2(v.spare), "kept_cpus", round2(v.kept),
			"need_cpus", round2(v.need), "judged", v.judged)
	}
	p := &place{}
	if !warm {
		p.since = now
	}
	t.places[p] = true
	return p, nil
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// leave frees a place.
func (t *Transcoder) leave(p *place) {
	t.mu.Lock()
	delete(t.places, p)
	t.mu.Unlock()
}

// holds reports whether p is still one of the places taken.
func (t *Transcoder) holds(p *place) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.places[p]
}

// others reports whether another transcode than p holds a place.
func (t *Transcoder) others(p *place) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.places) > 1 || len(t.places) == 1 && !t.places[p]
}

// othersOnGPU reports whether another transcode than p runs on a rung of
// the GPU, warm-ups among them.
func (t *Transcoder) othersOnGPU(p *place) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for q := range t.places {
		if q != p && q.child != nil && q.child.Rung.OnGPU() {
			return true
		}
	}
	return false
}

// excused reports whether rung r, which failed before its first output in
// place p, is not to be blamed for it, since what another transcode held
// may be what failed (D76; docs/05-playback.md, section 4.3): a rung that
// gave no output in its time while another transcode ran, as on a machine
// too full to give one; or a rung on the GPU that stopped while another
// transcode was on the GPU, as one whose encoder takes no more sessions,
// or whose memory is taken, makes it stop. A rung that stopped beside
// streams that are not on the GPU is blamed as when it is alone. crowded
// and onGPU are what others and othersOnGPU said as the rung started.
func (t *Transcoder) excused(p *place, r Rung, err error, crowded, onGPU bool) bool {
	var slow errNoOutput
	if errors.As(err, &slow) {
		return crowded || t.others(p)
	}
	return r.OnGPU() && (onGPU || t.othersOnGPU(p))
}

// MaxRSS is the memory limit of one child, in bytes.
func (t *Transcoder) MaxRSS() int64 { return t.maxRSS.Load() }

// Start takes a place and starts ffmpeg on the first rung of the ladder
// that produces output, skipping the rungs that failed lately for this
// kind of source and target (docs/05-playback.md, section 4.3). A rung
// fails when its ffmpeg stops before its first output, or gives none in
// firstOutput; the next is then tried. The first output is the first that
// holds media (readStart), not the start of a header alone. A failure is
// remembered only when a rung below it then works, so the last rung is
// never remembered, and nothing is when every rung fails or when ffmpeg
// cannot open the file: the file is to blame then, not the rungs. Nor is
// it when another transcode held what may be what failed (excused): the
// machine, for a rung that gave no output in its time, or the GPU, for a
// rung on it that stopped (D76). It answers a *BusyError
// (ErrNoSlot), ErrUnsupported, ErrClosed, a *FailedError, an *InputError,
// or ctx's error when ctx ends first.
func (t *Transcoder) Start(ctx context.Context, src Source, tg Target) (*Child, error) {
	return t.begin(ctx, src, tg, false, false)
}

// StartInPlace is Start for a request that has just ended another
// transcode to free its place (D63): the machine is not judged, since the
// new one does what the one ended would have done, and only the number of
// places holds (D76).
func (t *Transcoder) StartInPlace(ctx context.Context, src Source, tg Target) (*Child, error) {
	return t.begin(ctx, src, tg, true, false)
}

func (t *Transcoder) begin(ctx context.Context, src Source, tg Target, inPlace, warm bool) (*Child, error) {
	hw, sw := t.caps.Last().Can(tg.V, tg.Depth)
	// A software encode that would be killed for its memory is not tried.
	tooLarge := sw && !softwareFits(src, tg, t.maxRSS.Load())
	ladder := Ladder(tg, hw, sw && !tooLarge)
	if len(ladder) == 0 || t.ffmpeg == "" {
		return nil, ErrUnsupported
	}
	p, err := t.admit(inPlace, warm)
	if err != nil {
		return nil, err
	}
	release := func() { t.leave(p) }
	type blamed struct {
		r       Rung
		message string
	}
	var failed []blamed
	// tried are the rungs that failed, blamed or not.
	var tried []FailedRung
	// remember keeps the failures of this request's rungs: a rung below
	// worked, or the request ended before it could tell.
	remember := func() {
		for _, f := range failed {
			t.failures.Failed(src, tg, f.r, f.message)
		}
	}
	var last error
	// Something is always tried. The last rung of a ladder is never
	// remembered, but it can be off this one: what failed for a small file
	// was remembered while software stood below it, and for a large one
	// software is not on the ladder. Then the whole ladder is tried.
	rungs := t.failures.Skip(src, tg, ladder)
	if len(rungs) == 0 {
		rungs = ladder
	}
	for _, r := range rungs {
		crowded, onGPU := t.others(p), t.othersOnGPU(p)
		c, err := t.start(ctx, src, tg, r, release, p)
		if err == nil {
			remember()
			c.Fell = tried
			return c, nil
		}
		tried = append(tried, FailedRung{Rung: r, Encoder: Encoder(tg, r), Text: textOf(err)})
		var input *InputError
		switch {
		case ctx.Err() != nil || errors.Is(err, ErrClosed):
			remember()
			release()
			return nil, err
		case errors.Is(err, errOverRSS):
			// Memory is not the rung's fault, and the next would hold as
			// much.
			remember()
			release()
			return nil, &FailedError{Message: err.Error(), Tried: tried}
		case errors.As(err, &input):
			release()
			t.log.Warn("ffmpeg could not open the file; no rung is blamed", "rung", r.String(),
				"missing", input.Missing, "err", input.Message)
			return nil, input
		}
		last = err
		var taken errTaken
		if errors.As(err, &taken) {
			// The machine's memory ran out, which is not the rung's fault
			// either. The memory is free again for the next.
			t.log.Warn("the system killed ffmpeg before its first output; the rung is not blamed, and the next is tried",
				"rung", r.String(), "encoder", Encoder(tg, r), "err", err)
			continue
		}
		if t.excused(p, r, err, crowded, onGPU) {
			// What another transcode held may be what failed, and not the
			// rung (D76).
			t.log.Warn("a transcode failed before its first output while another held what it needed; the rung is not blamed, and the next is tried",
				"rung", r.String(), "encoder", Encoder(tg, r), "codec", src.Codec, "profile", src.Profile, "depth", src.Depth, "err", err)
			continue
		}
		t.log.Warn("a transcode failed before its first output; the next is tried", "rung", r.String(),
			"encoder", Encoder(tg, r), "codec", src.Codec, "profile", src.Profile, "depth", src.Depth, "err", err)
		failed = append(failed, blamed{r, err.Error()})
	}
	release()
	if len(failed) > 1 {
		t.log.Warn("every rung failed for this file; none is blamed", "codec", src.Codec, "profile", src.Profile,
			"depth", src.Depth, "v", tg.V, "vdepth", tg.Depth)
	}
	message := last.Error()
	if tooLarge {
		message += " (software was not tried: above 1080p it needs a memory limit of 2048 MB; ask for max_h=1080)"
	}
	return nil, &FailedError{Message: message, Tried: tried}
}

// CopyEncoder is the Encoder of a child that has no video encoder: it
// copies, or encodes sound alone.
const CopyEncoder = "copy"

// Page starts ffmpeg for a stream made for a page that needs no video
// encoder (PageArgs). It takes no slot: a copy costs little, and sound
// little more (docs/05-playback.md, section 13.1). It answers ErrClosed,
// ErrUnsupported where there is no ffmpeg, a *FailedError, an *InputError,
// or ctx's error when ctx ends first.
func (t *Transcoder) Page(ctx context.Context, src Source, ps PageStream) (*Child, error) {
	if t.ffmpeg == "" {
		return nil, ErrUnsupported
	}
	// A place of its own, which is none of those counted.
	c := &Child{t: t, Encoder: CopyEncoder, release: func() {}, place: &place{}}
	c.slotless.Store(true)
	c, err := t.run(ctx, src, c, PageArgs(src, ps), true)
	var input *InputError
	switch {
	case err == nil:
		return c, nil
	case ctx.Err() != nil || errors.Is(err, ErrClosed) || errors.As(err, &input):
		return nil, err
	}
	return nil, &FailedError{Message: err.Error(), Tried: []FailedRung{{Encoder: CopyEncoder, Text: textOf(err)}}}
}

// Codecs names what a stream made for a page holds, from the header it
// starts with: "" for one whose header cannot be read. It is for a child
// that has not been relayed yet.
func (c *Child) Codecs() string {
	if len(c.first) == 0 {
		return ""
	}
	return initCodecs(c.first[0])
}

// TooLarge reports whether a transcode of src to tg would be made in
// software only if it were smaller: VP9 or AV1 above 1080p, with a child's
// memory limit under 2,048 MiB. On the GPU it is made whatever its size.
func (t *Transcoder) TooLarge(src Source, tg Target) bool {
	return !softwareFits(src, tg, t.maxRSS.Load())
}

// Failures lists the rungs that transcodes skip now, and why.
func (t *Transcoder) Failures() []Tripped { return t.failures.Tripped() }

// ClearFailures forgets every rung that failed: the next transcode of any
// kind starts at the top of its ladder.
func (t *Transcoder) ClearFailures() { t.failures.Clear() }

// errNoOutput is a rung that gave no media in its time: no output, or a
// header alone.
type errNoOutput time.Duration

func (e errNoOutput) Error() string {
	return "ffmpeg wrote no media in " + time.Duration(e).String() + ", and was killed"
}

// start runs ffmpeg for one rung in place p and reads its first output,
// for at most t.firstOutput.
func (t *Transcoder) start(ctx context.Context, src Source, tg Target, r Rung, release func(), p *place) (*Child, error) {
	// Nothing is started for a request that has ended, as one has whose
	// client went while the rung before failed.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A pipe of our own, not StdoutPipe: Wait closes that one, and a
	// child is waited for while its output is still being read.
	c := &Child{t: t, Rung: r, Encoder: Encoder(tg, r), Target: tg, release: release, place: p}
	return t.run(ctx, src, c, Args(src, tg, t.caps.Hardware(), r), tg.MP4)
}

// run starts c's ffmpeg with args and reads its first output, for at most
// t.firstOutput. mp4 is a stream made for a page.
func (t *Transcoder) run(ctx context.Context, src Source, c *Child, args []string, mp4 bool) (*Child, error) {
	out, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(t.ffmpeg, args...)
	cmd.Env = Environ(c.Encoder)
	cmd.Stdout = in
	stderr := &tail{}
	cmd.Stderr = stderr
	c.cmd, c.out, c.stderr, c.path = cmd, out, stderr, src.Path
	c.exited, c.started = make(chan struct{}), time.Now()
	if mp4 {
		c.meter.mp4 = &mp4Clock{}
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		out.Close()
		in.Close()
		return nil, ErrClosed
	}
	err = config.StartChild(cmd)
	if err == nil {
		t.children[c] = true
		c.place.child = c
	}
	t.mu.Unlock()
	in.Close()
	if err != nil {
		out.Close()
		return nil, err
	}
	go func() {
		c.waitErr = cmd.Wait()
		close(c.exited)
	}()
	go c.watch()

	// The start is told by media, not by any output: ffmpeg that cannot
	// write a stream writes part of the header first, then stops.
	type told struct {
		n     int
		ended bool
	}
	buf := make([]byte, readSize)
	first := make(chan told, 1)
	media := matroskaMedia
	if mp4 {
		media = mp4Media
	}
	go func() {
		n, ended := readStart(out, buf, media)
		first <- told{n, ended}
	}()
	limit := time.NewTimer(t.firstOutput)
	defer limit.Stop()
	fail := func(err error) (*Child, error) {
		c.kill(EndFailed)
		<-c.exited
		c.forget()
		return nil, &startError{error: err, text: c.text(err)}
	}
	var got told
	select {
	case got = <-first:
	case <-limit.C:
		return fail(errNoOutput(t.firstOutput))
	case <-ctx.Done():
		return fail(ctx.Err())
	}
	if !got.ended {
		c.buf, c.first = buf, [][]byte{buf[:got.n]}
		return c, nil
	}
	// The output ended before any media: ffmpeg stops.
	select {
	case <-c.exited:
	case <-limit.C:
		return fail(errNoOutput(t.firstOutput))
	case <-ctx.Done():
		return fail(ctx.Err())
	}
	if c.waitErr != nil && t.isClosed() {
		// Close killed it: the rung did not fail.
		return fail(ErrClosed)
	}
	if got.n > 0 && c.waitErr == nil {
		// All there is, and ffmpeg ended well: relayed, it ends cleanly.
		c.buf, c.first = buf, [][]byte{buf[:got.n]}
		return c, nil
	}
	switch missing, input := c.inputFailed(src); {
	case c.overRSS.Load():
		return fail(errOverRSS)
	case input:
		return fail(&InputError{Missing: missing, Message: c.said(), Text: c.text(nil)})
	}
	if c.taken() {
		return fail(errTaken(c.said()))
	}
	return fail(errors.New(c.said()))
}

// clusterID is the EBML ID of a Matroska Cluster, the element that holds
// the media.
var clusterID = []byte{0x1f, 0x43, 0xb6, 0x75}

// matroskaMedia reports whether b, the start of a Matroska stream, has come
// to its first media.
func matroskaMedia(b []byte) bool { return bytes.Contains(b, clusterID) }

// readStart reads ffmpeg's first output into buf until it shows that the
// media has begun (media), or buf is full, or the output ends. n is what
// it holds, and ended whether the output ended before the media.
func readStart(out *os.File, buf []byte, media func([]byte) bool) (n int, ended bool) {
	for n < len(buf) {
		m, err := out.Read(buf[n:])
		n += m
		if media(buf[:n]) {
			return n, false
		}
		if err != nil {
			return n, true
		}
	}
	return n, false
}

// Close kills every child, and refuses transcodes from now on. Each
// child's slot is freed when its stream stops it.
func (t *Transcoder) Close() {
	t.mu.Lock()
	t.closed = true
	children := make([]*Child, 0, len(t.children))
	for c := range t.children {
		children = append(children, c)
	}
	t.mu.Unlock()
	for _, c := range children {
		c.kill(EndShutdown)
	}
	for _, c := range children {
		<-c.exited
	}
}

func (t *Transcoder) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

// Child is one ffmpeg child of a transcode, with its first output read.
type Child struct {
	t       *Transcoder
	Rung    Rung
	Encoder string
	Target  Target
	// Fell are the rungs above this one that failed for this request.
	Fell []FailedRung

	cmd     *exec.Cmd
	path    string // the file it reads
	out     *os.File
	buf     []byte
	first   [][]byte // ffmpeg's output read ahead, not relayed yet
	stderr  *tail
	release func()
	started time.Time
	place   *place
	// ahead is a child whose first output is what a warm-up held.
	ahead bool

	// meter is how its stream moves, and cpu the time it has run, read
	// with its memory. need is what it took at real time when it last
	// streamed, in ticks a second, kept for while it is paused; t.mu
	// guards it (D76).
	meter meter
	cpu   ticks
	need  float64

	exited  chan struct{}
	waitErr error

	killOnce sync.Once
	stopOnce sync.Once
	stopped  atomic.Bool
	slotless atomic.Bool
	rss      atomic.Int64
	overRSS  atomic.Bool

	// why is the first reason given for ending the stream, before ffmpeg
	// was killed for it.
	whyMu sync.Mutex
	why   End
}

// PID is ffmpeg's process id.
func (c *Child) PID() int { return c.cmd.Process.Pid }

// RSS is ffmpeg's resident memory when it was last read, in bytes.
func (c *Child) RSS() int64 { return c.rss.Load() }

// Reached is how far into the media the relayed stream has come, in
// milliseconds, by its furthest Cluster; false when none has passed, or
// they could not be followed.
func (c *Child) Reached() (ms int64, ok bool) {
	c.meter.mu.Lock()
	defer c.meter.mu.Unlock()
	return c.meter.newest.ms, !c.meter.newest.at.IsZero() && !c.meter.lost()
}

// Pace is how its stream moved over the time judged, up to now (D76).
func (c *Child) Pace() Pace { return c.meter.pace(c.t.now(), c.t.judging) }

// takes is what its ffmpeg took over the last w, and what it takes at real
// time, in ticks a second: its processor time over the span its readings
// cover, divided by the span, and by the seconds of media its stream moved
// over that same span. false when the readings do not cover w, or the
// stream moved too little over it to tell.
func (c *Child) takes(now time.Time, w time.Duration) (r, at float64, ok bool) {
	from, to, rise, ok := c.cpu.span(now, w)
	if !ok {
		return 0, 0, false
	}
	ms, ok := c.meter.moved(from, to)
	if !ok || ms < minMoved {
		return 0, 0, false
	}
	return float64(rise) / to.Sub(from).Seconds(), float64(rise) * 1000 / ms, true
}

// streaming marks its place as streaming from now: a warm-up that is
// claimed, and any transcode as its first byte is relayed (D76).
func (c *Child) streaming() {
	c.t.mu.Lock()
	c.place.since = c.t.now()
	c.t.mu.Unlock()
}

// Relay writes ffmpeg's output to w as it comes, and calls flush after
// every write. It returns nil only when ffmpeg exited with status 0 and
// everything it wrote was relayed: the stream reached the file's end.
// Otherwise it returns an *Ended that says why the stream ended early: the
// reason given when ffmpeg was killed, EndClient for a write or a flush
// that failed, or EndFailed. An ffmpeg that fails or is killed while its
// output is still being relayed gives its slot up at once, also while a
// write waits on a player that is paused.
func (c *Child) Relay(w io.Writer, flush func() error) error {
	relayed := make(chan struct{})
	defer close(relayed)
	go func() {
		select {
		case <-c.exited:
			// One that ended well has its player read the rest, and keeps
			// its slot for it. One that Stop killed has the slot freed there,
			// and is counted as freed by that.
			if c.waitErr != nil && !c.stopped.Load() {
				c.vacate()
			}
		case <-relayed:
		}
	}()
	keep := c.t.judging + 2*time.Second
	began := false
	write := func(p []byte) error {
		if !began {
			// It begins to stream now: the others are judged with it
			// from here (D76).
			began = true
			c.streaming()
		}
		now := c.t.now()
		c.meter.relayed(now, p, keep)
		c.meter.waits(now)
		defer func() { c.meter.done(c.t.now()) }()
		_, err := w.Write(p)
		if err == nil {
			// A short write waits in a buffer, and fails only here.
			err = flush()
		}
		if err != nil {
			// The client went, or the write was cut off because the
			// stream was stopped: the reason given first stands.
			c.because(EndClient)
			return c.ended(err)
		}
		return nil
	}
	for len(c.first) > 0 {
		chunk := c.first[0]
		c.first[0], c.first = nil, c.first[1:] // what is sent can go
		if err := write(chunk); err != nil {
			return err
		}
	}
	if c.ahead {
		c.meter.restart(c.t.now())
	}
	var rerr error
	for {
		n, err := c.out.Read(c.buf)
		if n > 0 {
			if werr := write(c.buf[:n]); werr != nil {
				return werr
			}
		}
		if err != nil {
			rerr = err
			break
		}
	}
	<-c.exited
	// The pipe read to its end, not closed by a kill: everything ffmpeg
	// wrote was relayed.
	if errors.Is(rerr, io.EOF) && c.waitErr == nil {
		return nil
	}
	c.because(EndFailed)
	return c.ended(nil)
}

// ended is the stream's end, for the reason given first. err is the write's
// error, for one that failed.
func (c *Child) ended(err error) *Ended {
	e := &Ended{Why: c.reason(), Err: err}
	switch e.Why {
	case EndFailed:
		if err == nil {
			e.Said = c.said()
		}
		e.Text = c.text(nil)
	case EndMemory:
		e.Text = c.text(errOverRSS)
	}
	return e
}

// Stop kills ffmpeg with SIGKILL, never SIGTERM, which can hang flushing
// into a pipe nobody reads (rule 12), waits for it and frees its slot.
// What ffmpeg said on its way is logged. Calling Stop again does nothing.
// A stream that had not ended ends as EndStopped.
func (c *Child) Stop() { c.StopFor(EndStopped) }

// StopFor is Stop, for a reason: the stream's end, unless it had ended
// already.
func (c *Child) StopFor(why End) {
	c.because(why)
	c.stopped.Store(true)
	c.stopOnce.Do(func() {
		c.kill(why)
		<-c.exited
		c.forget()
		c.release()
		if c.overRSS.Load() {
			return
		}
		if s := c.stderr.String(); s != "" {
			c.t.log.Warn("ffmpeg said", "encoder", c.Encoder, "err", s)
		}
	})
}

// because gives the reason the stream ends, unless one was given first.
func (c *Child) because(why End) {
	c.whyMu.Lock()
	defer c.whyMu.Unlock()
	if c.why == "" {
		c.why = why
	}
}

func (c *Child) reason() End {
	c.whyMu.Lock()
	defer c.whyMu.Unlock()
	return c.why
}

// Slotless reports a child whose slot was given up because its ffmpeg was
// gone before its stream was stopped: one that failed or was killed, or a
// warm-up's that exited before it was claimed. Ending its stream frees no
// slot.
func (c *Child) Slotless() bool { return c.slotless.Load() }

// vacate gives up the slot of an ffmpeg that has exited.
func (c *Child) vacate() {
	c.slotless.Store(true)
	c.release()
}

// Stopped reports whether Stop was called: the transcode is over, though
// its request may still be writing what was read before.
func (c *Child) Stopped() bool { return c.stopped.Load() }

// Ended is closed once ffmpeg has exited.
func (c *Child) Ended() <-chan struct{} { return c.exited }

// kill kills ffmpeg for a reason, given before the kill so that whoever
// sees ffmpeg gone finds it.
func (c *Child) kill(why End) {
	c.because(why)
	c.killOnce.Do(func() {
		_ = c.cmd.Process.Kill()
		_ = c.out.Close()
	})
}

func (c *Child) forget() {
	c.t.mu.Lock()
	delete(c.t.children, c)
	if c.place.child == c {
		c.place.child = nil
	}
	c.t.mu.Unlock()
}

// inputFailed reports whether ffmpeg stopped because it could not open its
// input, and whether the file is not there, as far as the server can see:
// one it is not permitted to look at is there, and cannot be read. ffmpeg
// 6.1 and later say "Error opening input"; earlier versions begin the line
// with the input's name (fftools' print_error).
func (c *Child) inputFailed(src Source) (missing, failed bool) {
	if filepath.IsAbs(src.Path) {
		switch _, err := os.Stat(src.Path); {
		case errors.Is(err, fs.ErrPermission):
			return false, true
		case err != nil:
			return true, true
		}
	}
	for _, line := range strings.Split(c.stderr.String(), "\n") {
		if strings.Contains(line, "Error opening input") || strings.HasPrefix(line, src.Path+": ") {
			return false, true
		}
	}
	return false, false
}

// said is ffmpeg's first and last lines of error, or how it ended. The
// cause is in one of them: ffmpeg ends with a line that sums up, which
// can mislead alone, and may begin with a passing complaint.
func (c *Child) said() string {
	lines := c.lines()
	switch {
	case len(lines) == 0 || c.taken():
		return c.how()
	case len(lines) == 1 || lines[0] == lines[len(lines)-1]:
		return lines[0]
	}
	return lines[0] + " … " + lines[len(lines)-1]
}

func (c *Child) how() string {
	if c.taken() {
		return c.waitErr.Error() + ": the system killed ffmpeg, as it does when memory runs out"
	}
	if c.waitErr != nil {
		return c.waitErr.Error()
	}
	return "ffmpeg wrote nothing"
}

// errTaken is a rung whose ffmpeg the system killed.
type errTaken string

func (e errTaken) Error() string { return string(e) }

// taken reports whether ffmpeg, which has exited and which the server did
// not kill, was killed with SIGKILL. The kernel does that when memory runs
// out, to a child of the server's first (config.StartChild).
func (c *Child) taken() bool { return config.Killed(c.waitErr) }

// pointer is the address ffmpeg puts in the name of what speaks, which
// says nothing to a reader.
var pointer = regexp.MustCompile(` @ 0x[0-9a-f]+\]`)

// lines are ffmpeg's lines of error, without addresses.
func (c *Child) lines() []string {
	var lines []string
	for _, line := range strings.Split(c.stderr.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, pointer.ReplaceAllString(line, "]"))
		}
	}
	return lines
}

// watch reads the child's resident memory every rssEvery, and kills it
// above the limit. GPU memory is not seen (docs/05-playback.md, section
// 4.4). With the memory it reads the time the child has run, and the time
// the processors were idle, for the transcodes let in by measure (D76).
func (c *Child) watch() {
	tick := time.NewTicker(c.t.rssEvery)
	defer tick.Stop()
	t := c.t
	keep := t.judging + 2*t.rssEvery
	for {
		now := t.now()
		if v, ok := t.readCPU(c.cmd.Process.Pid); ok {
			c.cpu.add(now, v, 0, keep)
		}
		if t.idle.due(now, t.rssEvery/2) {
			if v, ok := t.readIdle(); ok {
				t.idle.add(now, v, t.rssEvery/2, keep)
			}
		}
		rss, ok := residentOf(c.cmd.Process.Pid)
		if ok {
			c.rss.Store(rss)
			if limit := c.t.maxRSS.Load(); rss > limit {
				c.overRSS.Store(true)
				c.t.log.Warn("ffmpeg went past its memory limit and was killed", "encoder", c.Encoder,
					"rss_mb", rss>>20, "limit_mb", limit>>20)
				c.kill(EndMemory)
				return
			}
		}
		select {
		case <-c.exited:
			return
		case <-tick.C:
		}
	}
}

var pageSize = int64(os.Getpagesize())

// residentOf reads a process's resident memory from /proc/<pid>/statm.
func residentOf(pid int) (int64, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
	if err != nil {
		return 0, false
	}
	f := bytes.Fields(b)
	if len(f) < 2 {
		return 0, false
	}
	pages, err := strconv.ParseInt(string(f[1]), 10, 64)
	if err != nil {
		return 0, false
	}
	return pages * pageSize, true
}

// tail keeps the last 4 KiB written to it: ffmpeg's errors.
type tail struct {
	mu  sync.Mutex
	b   []byte
	cut bool // more was written than is kept: b may begin within a line
}

const tailSize = 4 << 10

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > tailSize {
		t.b, t.cut = t.b[len(t.b)-tailSize:], true
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

// String names a child for the log.
func (c *Child) String() string {
	return fmt.Sprintf("ffmpeg %d (%s)", c.PID(), c.Encoder)
}
