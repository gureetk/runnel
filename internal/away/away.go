// SPDX-License-Identifier: GPL-3.0-or-later

// Package away bounds what the server does with folders that may never
// answer, as on a network mount whose server is gone. An open there cannot be
// ended: it holds a thread until the mount answers. So whoever waits for one
// gives up with their context, and how many are left behind has a limit
// (docs/02-architecture.md, section 9).
package away

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Most is how many pieces of work run at once, and so how many threads dead
// mounts can hold. It is twice the folders that a library may have
// (db.MaxRoots), so that the folders of a server that is gone do not take the
// place of one that is well.
const Most = 64

// again is how long a piece of work must have been left by everyone before the
// next who asks begins another beside it, and attempts how many there can be
// for one folder. A call that hangs on a mount goes on hanging after another
// mount has taken its place, and would answer for it for ever.
const (
	again    = time.Minute
	attempts = 3
)

// ErrFull is Do's answer when the time ran out before the work could begin,
// because as much as may run was running: nothing is known of the folder.
var ErrFull = errors.New("as many folders as may be waited for do not answer")

// Folders is the work on folders that is running. The zero value is not
// ready: use New.
type Folders struct {
	room chan struct{} // one for each that runs

	mu sync.Mutex
	by map[string]*work // what runs or waits for room, the newest of each key

	again time.Duration // again, shorter in tests
}

type work struct {
	ctx     context.Context // ends when nobody waits any more
	leave   context.CancelFunc
	waiting int       // how many wait for it
	began   bool      // it had room
	left    time.Time // when the last who waited left
	attempt int       // 1 for the first of its key
	done    chan struct{}
	value   any
	err     error
}

// New is a Folders with nothing running.
func New() *Folders {
	return &Folders{room: make(chan struct{}, Most), by: map[string]*work{}, again: again}
}

// Do runs fn and returns its answer, or ctx's error, or ErrFull, once ctx
// ends. key says what is done and to which folder: whoever asks for the same
// while it runs waits for the one that runs, so that trying a dead mount again
// holds no more than the first try did, or the first few of them (again). The
// context that fn is given ends when
// the last who waited has left.
func Do[T any](ctx context.Context, f *Folders, key string, fn func(context.Context) (T, error)) (T, error) {
	var none T
	for {
		w := f.join(key, func(ctx context.Context) (any, error) { return fn(ctx) })
		select {
		case <-w.done:
			if w.ctx.Err() != nil && ctx.Err() == nil {
				continue // everyone had left it before this one came
			}
			f.part(w)
			if err := ctx.Err(); err != nil {
				return none, err
			}
			if w.err != nil {
				return none, w.err
			}
			return w.value.(T), nil
		case <-ctx.Done():
			if began := f.part(w); !began && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return none, ErrFull
			}
			return none, ctx.Err()
		}
	}
}

// join finds the work under key, or begins it, and counts one more who waits.
func (f *Folders) join(key string, fn func(context.Context) (any, error)) *work {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.by[key]
	if w == nil || (w.waiting == 0 && w.attempt < attempts && time.Since(w.left) > f.again) {
		n := 1
		if w != nil {
			n = w.attempt + 1
		}
		w = &work{done: make(chan struct{}), attempt: n}
		w.ctx, w.leave = context.WithCancel(context.Background())
		f.by[key] = w
		go f.run(key, w, fn)
	}
	w.waiting++
	return w
}

// part counts one fewer who waits, and says whether the work had begun.
func (f *Folders) part(w *work) (began bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if w.waiting--; w.waiting == 0 {
		w.leave()
		w.left = time.Now()
	}
	return w.began
}

func (f *Folders) run(key string, w *work, fn func(context.Context) (any, error)) {
	select {
	case f.room <- struct{}{}:
		f.mu.Lock()
		w.began = true
		f.mu.Unlock()
		w.value, w.err = fn(w.ctx)
		<-f.room
	case <-w.ctx.Done():
	}
	f.mu.Lock()
	if f.by[key] == w {
		delete(f.by, key)
	}
	f.mu.Unlock()
	close(w.done)
}
