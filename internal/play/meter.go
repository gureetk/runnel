// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"sync"
	"time"
)

// How fast a transcode's stream moves, read from the stream itself as it
// is relayed: the time of each Matroska Cluster, and how long each write
// waited on the client (D76; docs/05-playback.md, section 4.4). ffmpeg's
// own report, -progress, is the average since the child started, and
// printed N/A on real hardware with ffmpeg 8.1 (docs/05-playback.md,
// section 12); the stream is the same on every ffmpeg and every encoder.

// DefaultJudging is how long the server watches a transcode before it
// counts what it sees. A stream is behind when, over the last this long,
// its media advanced less than this long while its client held it back for
// less than a tenth of the time; and beyond the first, a transcode is let in
// only once every other that streams began to stream at least this long
// ago (D76).
const DefaultJudging = 10 * time.Second

// heldBack is the share of the time judged that a stream's writes must
// wait on its client for the client to be what holds it back. A player
// that reads at real time holds back an encoder that is faster than real
// time for most of the time: 96 to 99% in the sandbox (D76).
const heldBack = 0.1

// sampleEvery is how close two of the samples kept of a stream's place may
// be. ffmpeg writes a Cluster a frame at 1080p: one within it of the last
// kept is not kept, and only ends the span judged.
const sampleEvery = 250 * time.Millisecond

// mkvClock reads a Matroska stream as it passes, and gives the time of each
// Cluster that begins in it, in milliseconds. It walks the elements by
// their sizes, so that four bytes inside a frame are never taken for a
// Cluster. It stops for good at what it cannot walk: an element of unknown
// size other than the Segment or a Cluster, or bytes that are no element.
// ffmpeg writes a Cluster of known size for each frame at 1080p, and one a
// second at a low bitrate, on a pipe (6.1.1 and 8.0.1, checked in a
// development sandbox).
type mkvClock struct {
	head   [12]byte // an element's ID and size, as they arrive
	n      int      // bytes of head read
	skip   int64    // bytes of an element's body left to pass
	value  [8]byte  // a number being read: a Cluster's time, or the scale
	want   int      // bytes of it left to read
	have   int
	of     uint32 // the element whose number it is
	off    int64  // bytes read
	open   []frame
	scale  int64 // TimestampScale, in nanoseconds
	broken bool
}

// frame is an element walked into, with the offset where it ends, or -1
// for an unknown size.
type frame struct {
	id  uint32
	end int64
}

// The elements walked into or read.
const (
	idEBML      = 0x1a45dfa3
	idSegment   = 0x18538067
	idInfo      = 0x1549a966
	idScale     = 0x2ad7b1
	idCluster   = 0x1f43b675
	idTimestamp = 0xe7
)

// topLevel are the IDs that end a Cluster of unknown size.
var topLevel = map[uint32]bool{idCluster: true, 0x1c53bb6b: true, 0x1254c367: true, 0x1941a469: true,
	0x1043a770: true, 0x114d9b74: true, idInfo: true, 0x1654ae6b: true}

// feed reads p, and calls tick with the time of each Cluster in it.
func (m *mkvClock) feed(p []byte, tick func(ms int64)) {
	for len(p) > 0 && !m.broken {
		switch {
		case m.skip > 0:
			k := min(int64(len(p)), m.skip)
			m.skip -= k
			m.off += k
			p = p[k:]
		case m.want > 0:
			k := min(len(p), m.want)
			copy(m.value[m.have:], p[:k])
			m.have += k
			m.want -= k
			m.off += int64(k)
			p = p[k:]
			if m.want == 0 {
				m.number(tick)
			}
		default:
			m.head[m.n] = p[0]
			m.n++
			m.off++
			p = p[1:]
			m.element()
		}
	}
}

// vintLen is the length of an EBML number from its first byte: 1 to 8, or
// 0 for a byte that begins none.
func vintLen(b byte) int {
	for n := 1; n <= 8; n++ {
		if b&(0x80>>(n-1)) != 0 {
			return n
		}
	}
	return 0
}

// element reads an element's ID and size once both have arrived, and
// decides what to do with its body.
func (m *mkvClock) element() {
	idLen := vintLen(m.head[0])
	if idLen == 0 || idLen > 4 {
		m.broken = true
		return
	}
	if m.n <= idLen {
		return
	}
	sizeLen := vintLen(m.head[idLen])
	if sizeLen == 0 {
		m.broken = true
		return
	}
	if m.n < idLen+sizeLen {
		return
	}
	var id uint32
	for _, b := range m.head[:idLen] {
		id = id<<8 | uint32(b)
	}
	size := int64(m.head[idLen] & (0xff >> sizeLen))
	unknown := size == int64(0xff>>sizeLen)
	for _, b := range m.head[idLen+1 : idLen+sizeLen] {
		size = size<<8 | int64(b)
		unknown = unknown && b == 0xff
	}
	start := m.off - int64(m.n)
	m.n = 0
	// Close what ends here: a container of known size at its end, and a
	// Cluster of unknown size at the next element of the top level.
	for len(m.open) > 0 {
		f := m.open[len(m.open)-1]
		if f.end >= 0 && f.end <= start || f.end < 0 && f.id == idCluster && topLevel[id] {
			m.open = m.open[:len(m.open)-1]
			continue
		}
		break
	}
	in := uint32(0)
	if len(m.open) > 0 {
		in = m.open[len(m.open)-1].id
	}
	end := m.off + size
	if unknown {
		end = -1
	}
	switch {
	case id == idSegment || id == idCluster && in == idSegment || id == idInfo && in == idSegment:
		m.open = append(m.open, frame{id, end})
	case unknown:
		m.broken = true
	case (id == idTimestamp && in == idCluster || id == idScale && in == idInfo) && size >= 1 && size <= 8:
		m.of, m.want, m.have = id, int(size), 0
	default:
		m.skip = size
	}
}

// number takes a number that has been read: a Cluster's time, or the
// scale of every time.
func (m *mkvClock) number(tick func(ms int64)) {
	var v int64
	for _, b := range m.value[:m.have] {
		v = v<<8 | int64(b)
	}
	switch m.of {
	case idScale:
		if v > 0 {
			m.scale = v
		}
	case idTimestamp:
		scale := m.scale
		if scale == 0 {
			scale = 1_000_000 // Matroska's default: a millisecond
		}
		tick(v * scale / 1_000_000)
	}
}

// meter keeps how a stream moves: when its Clusters passed, and how long
// its writes waited on its client.
type meter struct {
	mu    sync.Mutex
	clock mkvClock  // of a Matroska stream
	mp4   *mp4Clock // of a stream made for a page, nil for Matroska
	began time.Time // the first byte relayed; zero before
	// samples are its place when Clusters passed, oldest first, at least
	// sampleEvery apart, from the last before the time kept. newest is
	// its place at its last Cluster, which ends the span judged; its time
	// is zero before the first.
	samples []sample
	newest  sample
	waited  time.Duration
	writing time.Time // when the write under way began; zero when none is
}

// sample is a stream's place when a Cluster passed: the time in the media,
// and how long its writes had waited on the client by then.
type sample struct {
	at     time.Time
	ms     int64
	waited time.Duration
}

// relayed reads what is about to be written to the client.
func (m *meter) relayed(now time.Time, p []byte, keep time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.began.IsZero() {
		m.began = now
	}
	m.feed(p, func(ms int64) {
		// A Cluster can begin before the one written just before it: with
		// ffmpeg 8.0.1, audio's by up to about half a second, the
		// interleaving the command allows. The stream has come as far as
		// the furthest.
		if !m.newest.at.IsZero() && ms < m.newest.ms {
			ms = m.newest.ms
		}
		m.newest = sample{at: now, ms: ms, waited: m.waited}
		if n := len(m.samples); n > 0 && now.Sub(m.samples[n-1].at) < sampleEvery {
			// Not kept: the samples stay apart, so that one is always
			// found a window ago, however close the Clusters come.
			return
		}
		m.samples = append(m.samples, m.newest)
		// Keep one sample from before the window, as its start.
		drop := 0
		for drop+1 < len(m.samples) && now.Sub(m.samples[drop+1].at) >= keep {
			drop++
		}
		if drop > 0 {
			m.samples = append(m.samples[:0], m.samples[drop:]...)
		}
	})
}

// feed reads p with the clock of the stream's container. m.mu is held.
func (m *meter) feed(p []byte, tick func(ms int64)) {
	if m.mp4 != nil {
		m.mp4.feed(p, tick)
		return
	}
	m.clock.feed(p, tick)
}

// lost is a stream whose times could not be followed. m.mu is held.
func (m *meter) lost() bool { return m.clock.broken || m.mp4 != nil && m.mp4.broken }

// restart follows the stream from now on. What a warm-up held goes out at
// once, and says nothing of how fast the stream moves.
func (m *meter) restart(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.newest.at.IsZero() {
		return
	}
	m.began = now
	m.newest = sample{at: now, ms: m.newest.ms, waited: m.waited}
	m.samples = append(m.samples[:0], m.newest)
}

// moved is how much media the stream moved from one time to another, in
// milliseconds, by where it was at each (placeAt); false when it was not
// followed at both.
func (m *meter) moved(from, to time.Time) (float64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lost() {
		return 0, false
	}
	a, ok := m.placeAt(from)
	b, ok2 := m.placeAt(to)
	return b - a, ok && ok2
}

// placeAt is where the stream was at a time, in milliseconds of media: by
// the place kept at or before it and the next after it, as though it moved
// evenly between the two, and by its newest Cluster after that. false
// before the first sample kept. m.mu is held.
func (m *meter) placeAt(at time.Time) (float64, bool) {
	n := len(m.samples)
	if n == 0 || at.Before(m.samples[0].at) {
		return 0, false
	}
	i := 0
	for i+1 < n && !m.samples[i+1].at.After(at) {
		i++
	}
	p, q := m.samples[i], m.newest
	if i+1 < n {
		q = m.samples[i+1]
	}
	if !q.at.After(at) {
		return float64(q.ms), true
	}
	if !q.at.After(p.at) {
		return float64(p.ms), true
	}
	return float64(p.ms) + float64(q.ms-p.ms)*float64(at.Sub(p.at))/float64(q.at.Sub(p.at)), true
}

// waits marks a write to the client as begun, and done marks it as ended.
func (m *meter) waits(now time.Time) {
	m.mu.Lock()
	m.writing = now
	m.mu.Unlock()
}

func (m *meter) done(now time.Time) {
	m.mu.Lock()
	if !m.writing.IsZero() {
		m.waited += now.Sub(m.writing)
		m.writing = time.Time{}
	}
	m.mu.Unlock()
}

// Pace is how a stream moved over the time judged (D76).
type Pace struct {
	// Judged is a stream that has streamed for the time judged: Speed and
	// Behind say something only then.
	Judged bool
	// Speed is how many seconds of media it moved a second.
	Speed float64
	// Held is the share of the time its writes waited on its client.
	Held float64
	// Behind is a stream that moved slower than real time while its
	// client held it back for less than a tenth of the time: its encoder,
	// or the machine, does not keep up.
	Behind bool
	// Last is when its last Cluster passed: zero for none.
	Last time.Time
}

// pace judges the stream over the last w at now: from the last sample
// kept at least w before now, to where its newest Cluster put it. A stream
// is judged only once a Cluster has passed that long ago.
func (m *meter) pace(now time.Time, w time.Duration) Pace {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := Pace{Last: m.newest.at}
	if m.began.IsZero() || now.Sub(m.began) < w || m.lost() || w <= 0 {
		return p
	}
	from := -1
	for i, s := range m.samples {
		if now.Sub(s.at) < w {
			break
		}
		from = i
	}
	if from < 0 {
		// No Cluster had passed a window ago: what moved since is too
		// short a time to say how fast it moves.
		return p
	}
	s0, s1 := m.samples[from], m.newest
	span := now.Sub(s0.at)
	waited := m.waited
	if !m.writing.IsZero() {
		waited += now.Sub(m.writing)
	}
	p.Judged = true
	p.Speed = float64(s1.ms-s0.ms) / (float64(span) / float64(time.Millisecond))
	p.Held = float64(waited-s0.waited) / float64(span)
	p.Behind = p.Speed < 1 && p.Held < heldBack
	return p
}
