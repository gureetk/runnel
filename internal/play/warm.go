// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"context"
	"sync"
	"sync/atomic"
)

// WarmBuffer is the most a warm-up holds of ffmpeg's output, whatever the
// file. A warm-up carries no attachments, so that what it holds does not
// grow with a file's fonts (D67; docs/05-playback.md, section 6).
const WarmBuffer = 4 << 20

// Warm is a transcode started ahead of its request. Its output is read
// into a buffer until the buffer is full; then ffmpeg blocks on its pipe
// and uses no CPU. The request that claims it gets the buffer first, then
// the live output.
type Warm struct {
	c     *Child
	limit int

	mu       sync.Mutex
	chunks   [][]byte // what it read, as it read it: no copy grows
	held     int      // bytes in chunks
	stopping atomic.Bool
	done     chan struct{} // closed when the filling stops
	claim    sync.Once
	claimed  chan struct{} // closed when a request claims it
}

// Warm starts a transcode as Start does, without the file's attachments
// whatever tg says, and holds its output up to limit bytes, and never more
// than WarmBuffer. Its place streams nothing, and is not judged, until it
// is claimed (D76).
func (t *Transcoder) Warm(ctx context.Context, src Source, tg Target, limit int) (*Warm, error) {
	return t.warm(ctx, src, tg, limit, false)
}

// WarmInPlace is Warm for a device's warm-up that has just ended its own
// warm-up before to take its place: the machine is not judged, and only the
// number of places holds (D76).
func (t *Transcoder) WarmInPlace(ctx context.Context, src Source, tg Target, limit int) (*Warm, error) {
	return t.warm(ctx, src, tg, limit, true)
}

func (t *Transcoder) warm(ctx context.Context, src Source, tg Target, limit int, inPlace bool) (*Warm, error) {
	tg.Fonts = false
	limit = min(limit, WarmBuffer)
	c, err := t.begin(ctx, src, tg, inPlace, true)
	if err != nil {
		return nil, err
	}
	w := &Warm{c: c, limit: limit, done: make(chan struct{}), claimed: make(chan struct{})}
	for _, chunk := range c.first {
		w.chunks, w.held = append(w.chunks, append([]byte(nil), chunk...)), w.held+len(chunk)
	}
	c.first = nil
	go w.fill()
	go w.leaveWhenGone()
	return w, nil
}

// leaveWhenGone gives the warm-up's slot up when its ffmpeg exits while no
// request has claimed it: it is done, having written all there is, or it
// failed or was killed. What it wrote stays to be claimed.
func (w *Warm) leaveWhenGone() {
	select {
	case <-w.claimed:
	case <-w.c.exited:
		w.c.slotless.Store(true)
		w.c.release()
	}
}

// fill reads ffmpeg's output into the buffer until it is full, the warm-up
// is claimed or stopped, or the output ends.
func (w *Warm) fill() {
	defer close(w.done)
	for !w.stopping.Load() {
		w.mu.Lock()
		room := w.limit - w.held
		w.mu.Unlock()
		if room <= 0 {
			return
		}
		n, err := w.c.out.Read(w.c.buf[:min(room, len(w.c.buf))])
		if n > 0 {
			chunk := append([]byte(nil), w.c.buf[:n]...)
			w.mu.Lock()
			w.chunks, w.held = append(w.chunks, chunk), w.held+n
			w.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// Held reports whether the buffer is full, so that ffmpeg waits.
func (w *Warm) Held() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.held >= w.limit
}

// Buffered is how many bytes the warm-up holds.
func (w *Warm) Buffered() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.held
}

// Child is the warm-up's ffmpeg child.
func (w *Warm) Child() *Child { return w.c }

// Claim stops the filling and hands over the child, with what was held as
// its first output. A read under way ends first, with what ffmpeg writes
// next, which the client would have waited for anyway.
func (w *Warm) Claim() *Child {
	w.claim.Do(func() { close(w.claimed) })
	w.stopping.Store(true)
	<-w.done
	w.mu.Lock()
	w.c.first, w.chunks = w.chunks, nil
	w.mu.Unlock()
	// It streams from now, and is judged from now (D76).
	w.c.streaming()
	return w.c
}

// Stop kills the warm-up's ffmpeg and frees its slot. It reports whether
// the warm-up still held one: one whose ffmpeg had exited does not.
func (w *Warm) Stop() (held bool) {
	held = w.c.t.holds(w.c.place)
	w.stopping.Store(true)
	w.c.Stop()
	<-w.done
	return held
}
