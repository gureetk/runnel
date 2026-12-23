// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/testmedia"
)

// The transcodes let in by measure (D76; docs/05-playback.md, section
// 4.4).

// element is an EBML element of known size, its size written in eight
// bytes.
func element(id uint32, body ...[]byte) []byte {
	var b []byte
	for shift := 24; shift >= 0; shift -= 8 {
		if v := byte(id >> shift); v != 0 || len(b) > 0 {
			b = append(b, v)
		}
	}
	n := len(slices.Concat(body...))
	b = append(b, 0x01, 0, 0, 0, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	return append(b, slices.Concat(body...)...)
}

// unknownSize is the head of an element of unknown size.
func unknownSize(id uint32) []byte {
	b := element(id)
	return append(b[:len(b)-8], 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
}

// uintElement is an element holding a number.
func uintElement(id uint32, v uint64) []byte {
	var b []byte
	for shift := 56; shift >= 0; shift -= 8 {
		if x := byte(v >> shift); x != 0 || len(b) > 0 || shift == 0 {
			b = append(b, x)
		}
	}
	return element(id, b)
}

// streamHead is the start of a Matroska stream as ffmpeg pipes one: its
// header, and a Segment of unknown size.
func streamHead() []byte {
	return slices.Concat(element(idEBML, []byte{0x42, 0x86, 0x81, 0x01}), unknownSize(idSegment))
}

// cluster is a Cluster at ms, with a frame whose data holds what looks
// like another Cluster.
func cluster(ms int64) []byte {
	frame := []byte{0x81, 0x00, 0x00, 0x80, 0x1f, 0x43, 0xb6, 0x75, 0x81, 0xe7, 0x81, 0x09}
	return element(idCluster, uintElement(idTimestamp, uint64(ms)), element(0xa3, frame))
}

// times feeds p to a clock in pieces of n bytes, and returns the times it
// read.
func times(p []byte, n int) (ms []int64, broken bool) {
	var c mkvClock
	for len(p) > 0 {
		k := min(n, len(p))
		c.feed(p[:k], func(v int64) { ms = append(ms, v) })
		p = p[k:]
	}
	return ms, c.broken
}

// TestTheClusterClockWalksTheStream: the clock walks elements by their
// sizes, so four bytes of a frame that look like a Cluster are not one; it
// takes the scale of the times from the Segment's Info, Clusters of unknown
// size too, and stops for good at an element it cannot walk.
func TestTheClusterClockWalksTheStream(t *testing.T) {
	info := element(idInfo, uintElement(idScale, 2_000_000)) // two milliseconds a tick
	stream := slices.Concat(streamHead(), info, element(0x1654ae6b, []byte{0xae, 0x80}), cluster(0), cluster(500),
		unknownSize(idCluster), uintElement(idTimestamp, 1000), element(0xa3, []byte{0x1f, 0x43, 0xb6, 0x75}),
		cluster(1500), unknownSize(0x1254c367), cluster(2000))
	want := []int64{0, 1000, 2000, 3000}
	for _, n := range []int{1, 2, 3, 5, 7, 64, len(stream)} {
		got, broken := times(stream, n)
		if !slices.Equal(got, want) || !broken {
			t.Errorf("in pieces of %d: %v, broken %v; want %v, broken", n, got, broken, want)
		}
	}
}

// TestTheClusterClockOnFFmpegsStream: what the software command writes,
// read in pieces of any size, gives the same times, from where the stream
// starts to the film's end. A Cluster may begin a little before the one
// before it, as ffmpeg 8.0.1 writes audio's, but never by more than the
// interleaving the command allows and a frame; the meter takes the
// furthest.
func TestTheClusterClockOnFFmpegsStream(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	from := h264
	from.StartMS = 4000
	c, err := tr.Start(context.Background(), src, from)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := c.Relay(&out, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	c.Stop()
	all, broken := times(out.Bytes(), out.Len())
	if broken || len(all) < 10 || all[0] > 4000 || all[0] < 3000 || all[len(all)-1] < 18000 || all[len(all)-1] > 20500 {
		t.Fatalf("%d times from %v to %v, broken %v", len(all), all[0], all[len(all)-1], broken)
	}
	furthest := all[0]
	for _, ms := range all {
		if ms < furthest-1000 {
			t.Errorf("a time goes back more than a second: %d after %d, in %v", ms, furthest, all)
		}
		furthest = max(furthest, ms)
	}
	var m meter
	at := time.Unix(1_800_000_000, 0)
	for i, b := 0, out.Bytes(); i < len(b); i += 64 << 10 {
		at = at.Add(sampleEvery)
		m.relayed(at, b[i:min(i+64<<10, len(b))], time.Hour)
	}
	for i := 1; i < len(m.samples); i++ {
		if m.samples[i].ms < m.samples[i-1].ms || m.samples[i].at.Sub(m.samples[i-1].at) < sampleEvery {
			t.Errorf("the meter went back, or kept two samples too close: %+v", m.samples)
			break
		}
	}
	// Its newest Cluster, which ends the span judged, is the furthest.
	if n := len(m.samples); n == 0 || m.newest.ms != furthest || m.newest.ms < m.samples[n-1].ms {
		t.Errorf("the meter's newest %+v, the stream's furthest %d", m.newest, furthest)
	}
	for _, n := range []int{1, 333, 64 << 10} {
		if got, broken := times(out.Bytes(), n); !slices.Equal(got, all) || broken {
			t.Errorf("in pieces of %d: %d times, broken %v", n, len(got), broken)
		}
	}
}

// clock is a time that tests move by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// moves feeds a meter for d from at: a Cluster every quarter of a second,
// speed seconds of media a second, each write waiting held of its quarter
// on the client.
func moves(m *meter, at time.Time, from int64, d time.Duration, speed, held float64) int64 {
	_, ms := steady(m, at, from, d, sampleEvery, speed, held)
	return ms
}

// steady feeds a meter for d from at: a Cluster every step, speed seconds
// of media a second, each write waiting held of its step on the client. It
// returns when it ended, and where in the media.
func steady(m *meter, at time.Time, from int64, d, step time.Duration, speed, held float64) (time.Time, int64) {
	ms := float64(from)
	for t := time.Duration(0); t < d; t += step {
		now := at.Add(t)
		m.relayed(now, cluster(int64(ms)), 12*time.Second)
		m.waits(now)
		m.done(now.Add(time.Duration(held * float64(step))))
		ms += speed * float64(step.Milliseconds())
	}
	return at.Add(d), int64(ms)
}

// TestTheWindowWithAClusterAFrame: a stream is judged over the last time
// judged, however close its Clusters come: ffmpeg writes one a frame at
// 1080p. Its samples stay a quarter of a second apart, and its newest
// Cluster ends the span. One that ran at real time for five minutes and
// then at half speed for one is behind; one that filled its player's
// buffer at nine times real time and then ran at real time for two minutes
// is judged at real time.
func TestTheWindowWithAClusterAFrame(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	for _, step := range []time.Duration{40 * time.Millisecond, 100 * time.Millisecond, 240 * time.Millisecond,
		sampleEvery, time.Second} {
		var m meter
		m.relayed(t0, streamHead(), 12*time.Second)
		at, ms := steady(&m, t0, 0, 5*time.Minute, step, 1, 0.9)
		at, _ = steady(&m, at, ms, time.Minute, step, 0.5, 0)
		// A Cluster a second apart is judged up to its last: 9 of the 10
		// seconds moved at half speed.
		if p := m.pace(at, DefaultJudging); !p.Judged || p.Speed < 0.44 || p.Speed > 0.52 || p.Held > 0.01 || !p.Behind {
			t.Errorf("a Cluster every %v, five minutes at real time then one at half speed: %+v", step, p)
		}
		if n := len(m.samples); n > int(12*time.Second/sampleEvery)+2 {
			t.Errorf("a Cluster every %v: %d samples kept", step, n)
		}

		var f meter
		f.relayed(t0, streamHead(), 12*time.Second)
		at, ms = steady(&f, t0, 0, 10*time.Second, step, 9, 0)
		at, _ = steady(&f, at, ms, 2*time.Minute, step, 1, 0.95)
		if p := f.pace(at, DefaultJudging); !p.Judged || p.Speed < 0.89 || p.Speed > 1.01 || p.Held < 0.85 || p.Behind {
			t.Errorf("a Cluster every %v, ten seconds at nine times real time then two minutes at real time: %+v", step, p)
		}
	}
}

// TestPaceAfterALateFirstCluster: a stream whose first Cluster passes more
// than the time judged after its first byte, as a large header to a slow
// client may make it, is judged only once a Cluster has passed the time
// judged ago: never from one sample, never as a speed JSON cannot write,
// and never behind for the time its first Cluster took (D76).
func TestPaceAfterALateFirstCluster(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	var m meter
	m.relayed(t0, streamHead(), 12*time.Second)
	m.waits(t0)
	late := t0.Add(11 * time.Second)
	m.done(late)
	steady(&m, late, 0, 12*time.Second, sampleEvery, 1, 0.9)
	for _, d := range []time.Duration{0, 300 * time.Microsecond, time.Millisecond, 5 * time.Second, 9900 * time.Millisecond} {
		if p := m.pace(late.Add(d), DefaultJudging); p.Judged || p.Behind || p.Speed != 0 {
			t.Errorf("%v after its first Cluster: %+v", d, p)
		}
	}
	p := m.pace(late.Add(12*time.Second), DefaultJudging)
	if _, err := json.Marshal(p.Speed); err != nil || !p.Judged || p.Behind || p.Speed < 0.95 || p.Speed > 1.05 {
		t.Errorf("12 s after its first Cluster: %+v, %v", p, err)
	}
}

// TestAStreamThatFellBehindAfterAGoodStart: a stream that filled its
// player's buffer for a minute at three times real time, and has since run
// for a minute at 0.8, read as it comes, is behind, with a Cluster a frame
// or one a quarter of a second: the next transcode is refused for it.
func TestAStreamThatFellBehindAfterAGoodStart(t *testing.T) {
	for _, step := range []time.Duration{40 * time.Millisecond, sampleEvery} {
		clk := &clock{now: time.Unix(1_800_000_000, 0)}
		tr := NewTranscoder(TranscoderConfig{FFmpeg: "ffmpeg", Machine: plenty()}, softwareOnly)
		tr.now = clk.Now
		t0 := clk.Now()
		a := tr.stand(t0)
		at, ms := steady(&a.meter, t0, 0, time.Minute, step, 3, 0)
		at, _ = steady(&a.meter, at, ms, time.Minute, step, 0.8, 0)
		clk.advance(at.Sub(t0))
		p := a.Pace()
		if why, _ := busy(t, tr, false); why != FullBehind || !p.Behind || p.Speed > 0.85 {
			t.Errorf("a Cluster every %v: %+v, and the next transcode: %q", step, p, why)
		}
	}
}

// TestPace: a stream is judged once it has streamed for the time judged.
// It is behind when it moved slower than real time while its client did
// not hold it back; one that its client holds back, as a player that reads
// at real time or a paused one does, is not, whatever its speed.
func TestPace(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	w := DefaultJudging
	for _, c := range []struct {
		name    string
		speed   float64
		held    float64
		pausing bool
		behind  bool
	}{
		{"below real time, read as it comes", 0.5, 0, false, true},
		{"just below real time", 0.95, 0.05, false, true},
		{"filling the player's buffer", 3, 0, false, false},
		{"at real time, held back by its player", 1, 0.9, false, false},
		{"a little under, held back by a slow network", 0.9, 0.5, false, false},
		{"paused", 1, 0.9, true, false},
	} {
		var m meter
		m.relayed(t0, streamHead(), 12*time.Second)
		if p := m.pace(t0.Add(5*time.Second), w); p.Judged {
			t.Errorf("%s: judged after 5 s: %+v", c.name, p)
		}
		end := t0.Add(15 * time.Second)
		if c.pausing {
			moves(&m, t0, 0, 4*time.Second, c.speed, c.held)
			m.waits(t0.Add(4 * time.Second)) // a write that waits from then on
		} else {
			moves(&m, t0, 0, 15*time.Second, c.speed, c.held)
		}
		p := m.pace(end, w)
		if !p.Judged || p.Behind != c.behind {
			t.Errorf("%s: %+v, want behind %v", c.name, p, c.behind)
		}
		// Judged up to now, from the last Cluster before it, a quarter of
		// a second at most here.
		if !c.pausing && math.Abs(p.Speed-c.speed) > 0.05*c.speed {
			t.Errorf("%s: speed %.2f, want %.2f", c.name, p.Speed, c.speed)
		}
	}
}

// machine is a machine the test sets.
type machine struct {
	mu     sync.Mutex
	idle   int64
	cpu    map[int]int64
	memory int64
}

func (m *machine) IdleTicks() (int64, bool) { m.mu.Lock(); defer m.mu.Unlock(); return m.idle, true }
func (m *machine) CPUTicks(pid int) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cpu[pid], true
}
func (m *machine) MemAvailable() (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.memory, true
}

// plenty is a machine with room for anything.
func plenty() *machine { return &machine{idle: 1 << 40, memory: 1 << 40, cpu: map[int]int64{}} }

// stand is a transcode that streams from since, with nothing behind it but
// its meter: what is judged.
func (t *Transcoder) stand(since time.Time) *Child {
	p := &place{since: since}
	c := &Child{t: t, place: p}
	p.child = c
	t.mu.Lock()
	t.places[p] = true
	t.mu.Unlock()
	c.meter.relayed(since, streamHead(), 12*time.Second)
	return c
}

// busy is why admit refused, or "" when it let the transcode in.
func busy(t *testing.T, tr *Transcoder, inPlace bool) (string, time.Duration) {
	t.Helper()
	p, err := tr.admit(inPlace, false)
	var b *BusyError
	switch {
	case err == nil:
		tr.leave(p)
		return "", 0
	case errors.As(err, &b) && errors.Is(err, ErrNoSlot):
		return b.Reason, b.RetryAfter
	}
	t.Fatalf("admit: %v", err)
	return "", 0
}

// TestTheMachineDecides: with no number set, one transcode is always let
// in. Beyond it, one is let in only once every other that streams has
// streamed for the time judged; while none is behind; while the processors
// have room for two of what a stream takes at real time,
// counting what a faster one would give up and what a paused one or a
// warm-up keeps; while the machine has the memory a child may take; and
// while fewer than 16 hold a place.
// A request that ended another to free its place takes it whatever the
// machine says, but never a seventeenth. A number set is a number of slots,
// and nothing is measured (D76).
func TestTheMachineDecides(t *testing.T) {
	clk := &clock{now: time.Unix(1_800_000_000, 0)}
	m := plenty()
	tr := NewTranscoder(TranscoderConfig{FFmpeg: "ffmpeg", Machine: m}, softwareOnly)
	tr.now = clk.Now
	if !tr.Auto() || tr.Slots() != MaxSlots {
		t.Fatalf("auto %v, slots %d", tr.Auto(), tr.Slots())
	}
	expect := func(what, want string) {
		t.Helper()
		if got, _ := busy(t, tr, false); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
		if got := tr.Full(); got != want {
			t.Errorf("%s: Full %q, want %q", what, got, want)
		}
	}

	// The first, whatever the machine has.
	m.memory = 0
	expect("none running, no memory", "")
	m.memory = 1 << 40

	a := tr.stand(clk.Now())
	clk.advance(3 * time.Second)
	if why, after := busy(t, tr, false); why != FullStarting || after != 7*time.Second {
		t.Errorf("3 s after the first: %q, retry after %v", why, after)
	}
	moves(&a.meter, clk.Now().Add(-3*time.Second), 0, 15*time.Second, 1, 0.9)
	clk.advance(12 * time.Second)
	expect("the first at real time, held back by its player", "")

	// The processors: what one transcode took, against the idle time.
	keep := 12 * time.Second
	for i := 0; i <= 6; i++ {
		at := clk.Now().Add(time.Duration(i-6) * 2 * time.Second)
		a.cpu.add(at, int64(i*100), 0, keep)  // 50 ticks a second
		tr.idle.add(at, int64(i*80), 0, keep) // 40 ticks a second
	}
	expect("idle for less than one transcode took", FullCPU)
	tr.idle = ticks{}
	for i := 0; i <= 6; i++ {
		tr.idle.add(clk.Now().Add(time.Duration(i-6)*2*time.Second), int64(i*240), 0, keep)
	}
	expect("idle for more than twice what one transcode took", "")

	// A stream that fills its player's buffer at three times real time,
	// on three processors, needs one at real time: the two it would give
	// up and a fifth of one idle make room for two more.
	again := func(speed, held float64) {
		a.meter = meter{}
		a.meter.relayed(clk.Now().Add(-15*time.Second), streamHead(), keep)
		moves(&a.meter, clk.Now().Add(-15*time.Second), 0, 15*time.Second, speed, held)
	}
	again(3, 0)
	a.cpu, tr.idle = ticks{}, ticks{}
	for i := 0; i <= 6; i++ {
		at := clk.Now().Add(time.Duration(i-6) * 2 * time.Second)
		a.cpu.add(at, int64(i*600), 0, keep)
		tr.idle.add(at, int64(i*40), 0, keep)
	}
	expect("a stream three times real time on three processors", "")
	again(1.2, 0)
	expect("the same at 1.2 times real time", FullCPU)
	again(1, 0.9)
	idle := func(perSecond int64) {
		tr.idle = ticks{}
		for i := int64(0); i <= 6; i++ {
			tr.idle.add(clk.Now().Add(time.Duration(i-6)*2*time.Second), i*2*perSecond, 0, keep)
		}
	}
	a.cpu = ticks{}
	for i := 0; i <= 6; i++ {
		a.cpu.add(clk.Now().Add(time.Duration(i-6)*2*time.Second), int64(i*100), 0, keep)
	}
	idle(110)
	expect("idle for twice what one took", "")
	idle(90)
	expect("idle for less than twice", FullCPU)

	// A paused stream keeps what it took for when its player plays on.
	idle(200)
	paused := tr.stand(clk.Now().Add(-time.Minute))
	moves(&paused.meter, clk.Now().Add(-time.Minute), 0, 20*time.Second, 1, 0.9)
	paused.meter.waits(clk.Now().Add(-40 * time.Second))
	setNeed := func(n float64) {
		tr.mu.Lock()
		paused.need = n
		tr.mu.Unlock()
	}
	setNeed(100)
	expect("a paused stream that keeps a processor", FullCPU)
	setNeed(20)
	expect("a paused stream that keeps a fifth of one", "")
	tr.mu.Lock()
	delete(tr.places, paused.place)
	tr.mu.Unlock()
	idle(400)

	m.memory = DefaultMaxRSS - 1
	expect("less memory than a child may take", FullMemory)
	m.memory = 1 << 40

	// A second, below real time while read as it comes.
	b := tr.stand(clk.Now().Add(-15 * time.Second))
	moves(&b.meter, clk.Now().Add(-15*time.Second), 0, 15*time.Second, 0.6, 0)
	expect("a stream behind", FullBehind)
	if why, _ := busy(t, tr, true); why != "" {
		t.Errorf("in the place of one ended: %q", why)
	}

	// A warm-up streams nothing until it is claimed, and is not judged.
	tr.mu.Lock()
	delete(tr.places, b.place)
	tr.mu.Unlock()
	warm, err := tr.admit(false, true)
	if err != nil {
		t.Fatal(err)
	}
	expect("a warm-up held", "")
	idle(100)
	expect("a warm-up held, which keeps what a stream takes", FullCPU)
	idle(400)
	w := &Child{t: tr, place: warm}
	w.streaming()
	expect("a warm-up just claimed", FullStarting)
	tr.leave(warm)

	// Sixteen at most, in place or not.
	for tr.Running() < MaxSlots {
		tr.stand(clk.Now().Add(-time.Minute))
	}
	expect("sixteen", FullSlots)
	if why, _ := busy(t, tr, true); why != FullSlots {
		t.Errorf("a seventeenth in place: %q", why)
	}

	// A number set: two places, and the machine is not judged.
	fixed := NewTranscoder(TranscoderConfig{FFmpeg: "ffmpeg", Slots: 2, Machine: m}, softwareOnly)
	fixed.now = clk.Now
	m.memory = 0
	behind := fixed.stand(clk.Now().Add(-15 * time.Second))
	moves(&behind.meter, clk.Now().Add(-15*time.Second), 0, 15*time.Second, 0.5, 0)
	if why, _ := busy(t, fixed, false); why != "" || fixed.Auto() || fixed.Slots() != 2 {
		t.Errorf("a number set, with a stream behind and no memory: %q", why)
	}
	fixed.stand(clk.Now())
	if why, _ := busy(t, fixed, false); why != FullSlots {
		t.Errorf("both slots held: %q", why)
	}
}

// TestABusyRefusalSaysWhy: each reason has its own message. Every slot
// taken says so as before D76, and neither it nor another device's warm-up
// says that the machine is full, which a number set never judges.
func TestABusyRefusalSaysWhy(t *testing.T) {
	seen := map[string]bool{}
	for _, why := range []string{FullSlots, FullMemory, FullStarting, FullBehind, FullCPU, FullWarmup, "a reason to come"} {
		e := &BusyError{Reason: why}
		msg := e.Error()
		if seen[msg] || !errors.Is(e, ErrNoSlot) {
			t.Errorf("%s: %q, said before or not ErrNoSlot", why, msg)
		}
		seen[msg] = true
		if (why == FullSlots || why == FullWarmup) && strings.Contains(msg, "machine") {
			t.Errorf("%s: %q", why, msg)
		}
	}
	if msg := (&BusyError{Reason: FullSlots}).Error(); msg != ErrNoSlot.Error() {
		t.Errorf("every slot taken: %q", msg)
	}
}

// relayTo reads a child's stream to its end into w, and says how it ended.
func relayTo(c *Child, w io.Writer) chan error {
	done := make(chan error, 1)
	go func() {
		err := c.Relay(w, func() error { return nil })
		c.Stop()
		done <- err
	}()
	return done
}

// slowly is a client that takes 250 KB a second, slower than ffmpeg
// writes the film here and faster than real time.
type slowly struct{}

func (slowly) Write(p []byte) (int, error) {
	time.Sleep(time.Duration(len(p)) * time.Second / 250_000)
	return len(p), nil
}

// TestSeveralTranscodesAtOnce: with no number set, three transcodes of a
// generated film run at once, each let in once the one before it has
// streamed for the time judged, and each reaches the film's end. One asked
// for sooner is refused as starting, with when to try again.
func TestSeveralTranscodesAtOnce(t *testing.T) {
	src := film(t)
	ffmpeg, _ := testmedia.Tools(t)
	tr := NewTranscoder(TranscoderConfig{FFmpeg: ffmpeg, Judging: 500 * time.Millisecond, Machine: plenty()}, softwareOnly)
	t.Cleanup(tr.Close)
	var ends []chan error
	for i := 0; i < 3; i++ {
		c, err := tr.Start(context.Background(), src, h264)
		if err != nil {
			t.Fatalf("transcode %d: %v", i+1, err)
		}
		ends = append(ends, relayTo(c, slowly{}))
		if i == 2 {
			break
		}
		var b *BusyError
		if _, err := tr.Start(context.Background(), src, h264); !errors.As(err, &b) || b.Reason != FullStarting ||
			b.RetryAfter <= 0 || b.RetryAfter > 500*time.Millisecond {
			t.Fatalf("right after transcode %d: %v", i+1, err)
		}
		// No processor time is read in so short a time, so the stream is
		// not measured, and holds the next one back twice the time judged.
		time.Sleep(1100 * time.Millisecond)
	}
	if n := tr.Running(); n != 3 {
		t.Errorf("%d run at once", n)
	}
	for i, end := range ends {
		if err := <-end; err != nil {
			t.Errorf("transcode %d ended with %v, not at the film's end", i+1, err)
		}
	}
	if n := tr.Running(); n != 0 {
		t.Errorf("%d still hold a place", n)
	}
}

// TestAStreamIsStartingFromItsFirstByte: the time judged before another is
// let in runs from the first byte a transcode relays, when it begins to
// stream, and not from when it was let in: ffmpeg can take seconds to give
// its first output (D76).
func TestAStreamIsStartingFromItsFirstByte(t *testing.T) {
	src := film(t)
	ffmpeg, _ := testmedia.Tools(t)
	clk := &clock{now: time.Unix(1_800_000_000, 0)}
	tr := NewTranscoder(TranscoderConfig{FFmpeg: ffmpeg, Machine: plenty()}, softwareOnly)
	tr.now = clk.Now
	t.Cleanup(tr.Close)
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	clk.advance(4 * time.Second) // what its first output took
	if err := c.Relay(io.Discard, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	clk.advance(8 * time.Second)
	if why, after := busy(t, tr, false); why != FullStarting || after != 2*time.Second {
		t.Errorf("12 s after it was let in, 8 s after its first byte: %q, retry after %v", why, after)
	}
}

// halfSpeed is an ffmpeg that reads its input at half its rate, as one
// on a machine that does not keep up would make it.
func halfSpeed(t *testing.T) string {
	t.Helper()
	ffmpeg, _ := testmedia.Tools(t)
	path := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec '"+ffmpeg+"' -readrate 0.5 \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAStreamBelowRealTimeFillsTheMachine: a stream that moves at half
// real time, read as fast as it comes, is behind once it has been judged,
// and the machine is full: a new transcode is refused as behind, and one
// that takes the place of one ended is let in.
func TestAStreamBelowRealTimeFillsTheMachine(t *testing.T) {
	src := film(t)
	tr := NewTranscoder(TranscoderConfig{FFmpeg: halfSpeed(t), Judging: 2 * time.Second, Machine: plenty()}, softwareOnly)
	t.Cleanup(tr.Close)
	a, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	end := relayTo(a, io.Discard)
	deadline := time.Now().Add(10 * time.Second)
	for tr.Full() != FullBehind && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	p := a.Pace()
	if !p.Judged || !p.Behind || p.Speed < 0.3 || p.Speed > 0.7 || p.Held > 0.1 {
		t.Fatalf("the stream at half speed: %+v, full %q", p, tr.Full())
	}
	var b *BusyError
	if _, err := tr.Start(context.Background(), src, h264); !errors.As(err, &b) || b.Reason != FullBehind || b.RetryAfter != 0 {
		t.Fatalf("a second while it is behind: %v", err)
	}
	c, err := tr.StartInPlace(context.Background(), src, h264)
	if err != nil {
		t.Fatalf("in the place of one ended: %v", err)
	}
	c.Stop()
	a.Stop()
	<-end
}

// TestARungIsBlamedUnlessAnotherHeldWhatFailed: a rung on the GPU that
// stops before its first output while another transcode is on the GPU is
// not remembered, since a GPU whose encoder takes no more sessions, or
// whose memory is taken, fails a start that way; beside streams that are
// not on the GPU it is blamed as when it is alone, so a rung broken for a
// kind of source is tried once and not at every start. A rung that gives
// no output in its time while another runs is not remembered either: the
// machine may be what was full. The next rung plays all the same (D63,
// D76).
func TestARungIsBlamedUnlessAnotherHeldWhatFailed(t *testing.T) {
	src := film(t)
	tr, logs := newTranscoder(t, gpuThatFails, 4)
	tries := func() int { return strings.Count(logs.String(), "failed before its first output") }
	excused := func() int { return strings.Count(logs.String(), "the rung is not blamed") }
	first, err := tr.Start(context.Background(), src, h264)
	if err != nil || first.Rung != SoftwareH264 {
		t.Fatal(err)
	}
	defer first.Stop()
	if len(tr.Failures()) != 2 {
		t.Fatalf("alone, remembered %+v", tr.Failures())
	}

	// Beside a stream on the software rung: blamed, once.
	tr.ClearFailures()
	before := tries()
	for i := 0; i < 5; i++ {
		c, err := tr.Start(context.Background(), src, h264)
		if err != nil || c.Rung != SoftwareH264 {
			t.Fatalf("start %d beside a software stream: %v", i+1, err)
		}
		c.Stop()
	}
	if n := tries() - before; n != 2 || len(tr.Failures()) != 2 || excused() != 0 {
		t.Errorf("five starts beside a software stream: %d tries of the GPU's rungs, remembered %+v, %d excused",
			n, tr.Failures(), excused())
	}

	// Beside a stream on the GPU: not blamed.
	tr.ClearFailures()
	onGPU := tr.stand(time.Now())
	onGPU.Rung = HardwareEncode
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil || c.Rung != SoftwareH264 {
		t.Fatalf("beside a stream on the GPU: %v", err)
	}
	c.Stop()
	if got := tr.Failures(); len(got) != 0 || excused() != 2 {
		t.Errorf("beside a stream on the GPU: remembered %+v, %d excused\n%s", got, excused(), logs.String())
	}
	tr.leave(onGPU.place)

	// A rung that gives no output in its time beside another: not blamed;
	// the next, which stops, is.
	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		n := requests
		mu.Unlock()
		if n == 1 {
			<-r.Context().Done() // until ffmpeg is gone
			return
		}
		http.ServeFile(w, r, src.Path)
	}))
	defer srv.Close()
	remote := src
	remote.Path = srv.URL + "/film.mkv"
	tr.firstOutput = time.Second
	c, err = tr.Start(context.Background(), remote, h264)
	if err != nil || c.Rung != SoftwareH264 {
		t.Fatalf("a rung that hangs beside another: %v", err)
	}
	c.Stop()
	if got := tr.Failures(); len(got) != 1 || got[0].Rung != HardwareEncode {
		t.Errorf("a rung that hangs beside another, then one that stops: remembered %+v", got)
	}

	// Alone again, both are remembered.
	first.Stop()
	tr.ClearFailures()
	third, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	third.Stop()
	if len(tr.Failures()) != 2 {
		t.Errorf("alone again, remembered %+v", tr.Failures())
	}
}

// TestWhatAPausedStreamKeeps: a stream at real time that takes a third of
// a processor, its Clusters a quarter of a second or a second apart and
// its processor time read every 2 s at any phase, keeps a third of one
// once its player pauses, whenever it is judged: what it takes is set only
// while it streams, from its processor time and the media it moved over
// the same span (D76). A Cluster's place is where it begins, so Clusters a
// second apart read up to a tenth more.
func TestWhatAPausedStreamKeeps(t *testing.T) {
	for _, step := range []time.Duration{sampleEvery, time.Second} {
		for _, phase := range []time.Duration{0, 700 * time.Millisecond, 1500 * time.Millisecond} {
			clk := &clock{now: time.Unix(1_800_000_000, 0)}
			tr := NewTranscoder(TranscoderConfig{FFmpeg: "ffmpeg", Machine: plenty()}, softwareOnly)
			tr.now = clk.Now
			t0 := clk.Now()
			a := tr.stand(t0)
			// Thirty seconds streaming, read by a player that holds it
			// back, then a pause.
			pause := t0.Add(30 * time.Second)
			steady(&a.meter, t0, 0, 30*time.Second, step, 1, 0.9)
			a.meter.waits(pause)
			var readings []time.Time
			for at := t0.Add(phase); at.Before(pause.Add(15 * time.Second)); at = at.Add(2 * time.Second) {
				readings = append(readings, at)
			}
			lo, hi := math.Inf(1), math.Inf(-1)
			next := 0
			for d := -2 * time.Second; d <= 12*time.Second; d += 100 * time.Millisecond {
				now := pause.Add(d)
				clk.mu.Lock()
				clk.now = now
				clk.mu.Unlock()
				// The readings taken by now: 33 ticks a second while it
				// streams.
				for ; next < len(readings) && !readings[next].After(now); next++ {
					run := min(readings[next].Sub(t0), 30*time.Second)
					a.cpu.add(readings[next], int64(run.Seconds()*33), 0, 14*time.Second)
				}
				tr.Full()
				tr.mu.Lock()
				need := a.need / ticksPerSecond
				tr.mu.Unlock()
				if d >= 0 {
					lo, hi = min(lo, need), max(hi, need)
				}
			}
			if lo < 0.32 || hi > 0.375 {
				t.Errorf("Clusters %v apart, readings from %v: after the pause it keeps %.2f to %.2f of a processor, not 0.33",
					step, phase, lo, hi)
			}
		}
	}
}

// TestALoneStreamNotYetMeasured: a stream's ffmpeg is first read as it
// starts, before its first Cluster has passed, so for a while after the
// time judged it cannot be told what it takes. With no other stream
// measured the next one waits, and is not let in unjudged. A stream that
// has stopped streaming, or is still not measured after twice the time
// judged, holds nothing back (D76).
func TestALoneStreamNotYetMeasured(t *testing.T) {
	keep := 14 * time.Second
	// stream is a lone transcode whose first byte comes 1.25 s after its
	// ffmpeg starts. to takes the clock to d after that start, with the
	// stream held back by its player and moving speed seconds of media a
	// second until until. Its ffmpeg takes a processor and a half, half of
	// one is idle, and both are read from the start on.
	stream := func(speed float64, until time.Duration) (tr *Transcoder, to func(time.Duration)) {
		clk := &clock{now: time.Unix(1_800_000_000, 0)}
		tr = NewTranscoder(TranscoderConfig{FFmpeg: "ffmpeg", Machine: plenty()}, softwareOnly)
		tr.now = clk.Now
		began := clk.Now()
		clk.advance(1250 * time.Millisecond)
		a := tr.stand(clk.Now())
		fed, ms, read := clk.Now(), int64(0), began
		return tr, func(d time.Duration) {
			now := began.Add(d)
			if end := began.Add(min(d, until)); end.After(fed) {
				ms = moves(&a.meter, fed, ms, end.Sub(fed), speed, 0.9)
				fed = end
				if end.Equal(began.Add(until)) {
					// Its player pauses: the next write is not taken.
					a.meter.waits(end)
				}
			}
			for ; !read.After(now); read = read.Add(rssEvery) {
				s := int64(read.Sub(began) / time.Second)
				a.cpu.add(read, s*150, 0, keep)
				tr.idle.add(read, s*50, 0, keep)
			}
			clk.advance(now.Sub(clk.Now()))
		}
	}

	tr, to := stream(1, time.Hour)
	// Ten seconds after its first byte, the reading ten seconds old is the
	// one taken before that byte.
	to(11750 * time.Millisecond)
	if why, after := busy(t, tr, false); why != FullStarting || after != rssEvery {
		t.Errorf("not yet measured: %q, retry after %v, want %q after %v", why, after, FullStarting, rssEvery)
	}
	to(12500 * time.Millisecond)
	if why, _ := busy(t, tr, false); why != FullCPU {
		t.Errorf("measured: %q, want %q", why, FullCPU)
	}

	// Paused before it was ever measured: it takes nothing now, and
	// nothing says what it took.
	tr, to = stream(1, 5*time.Second)
	to(30 * time.Second)
	if why, _ := busy(t, tr, false); why != "" {
		t.Errorf("paused before it was measured: %q", why)
	}

	// A trickle too thin to measure by holds the next back for a while,
	// and not for good.
	tr, to = stream(0.05, time.Hour)
	to(16 * time.Second)
	if why, _ := busy(t, tr, false); why != FullStarting {
		t.Errorf("a trickle, 15 s in: %q, want %q", why, FullStarting)
	}
	to(30 * time.Second)
	if why, _ := busy(t, tr, false); why != "" {
		t.Errorf("a trickle, 29 s in: %q", why)
	}
}

// TestWhatAWarmUpHeldIsNotSpeed: the seconds a warm-up held go out at
// once. A stream that then runs at half real time is judged behind, not
// fast, once it has been watched for the time judged from there.
func TestWhatAWarmUpHeldIsNotSpeed(t *testing.T) {
	var m meter
	t0 := time.UnixMilli(1795000000000)
	m.relayed(t0, streamHead(), 12*time.Second)
	for i := range 161 {
		m.relayed(t0.Add(time.Duration(i)*250*time.Microsecond), cluster(int64(i)*100), 12*time.Second)
	}
	after := t0.Add(50 * time.Millisecond)
	m.restart(after)
	if p := m.pace(t0.Add(10_020*time.Millisecond), DefaultJudging); p.Judged {
		t.Errorf("judged before it was watched for the time judged: %+v", p)
	}
	moves(&m, after.Add(sampleEvery), 16125, 10*time.Second, 0.5, 0)
	p := m.pace(after.Add(10*time.Second+sampleEvery), DefaultJudging)
	if !p.Judged || !p.Behind || p.Speed < 0.4 || p.Speed > 0.6 {
		t.Errorf("%+v", p)
	}
}

// slowFirst is a writer whose first write takes a while.
type slowFirst struct{ done time.Time }

func (w *slowFirst) Write(p []byte) (int, error) {
	if w.done.IsZero() {
		time.Sleep(200 * time.Millisecond)
		w.done = time.Now()
	}
	return len(p), nil
}

// TestAClaimedWarmUpIsFollowedFromAfterWhatItHeld.
func TestAClaimedWarmUpIsFollowedFromAfterWhatItHeld(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	w, err := tr.Warm(context.Background(), src, h264, 96<<10)
	if err != nil {
		t.Fatal(err)
	}
	c := w.Claim()
	defer c.Stop()
	var out slowFirst
	if err := c.Relay(&out, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if c.meter.began.Before(out.done) {
		t.Errorf("followed from %v before what was held had gone", out.done.Sub(c.meter.began))
	}
}
