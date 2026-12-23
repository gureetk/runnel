// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"sync"
	"time"
)

// quietAfter is how long no request is being answered before the memory
// that the last ones freed is handed back (docs/02-architecture.md,
// section 8).
const quietAfter = time.Minute

// quiet calls free once the server has gone quiet: no request being
// answered, for after since the last one ended.
type quiet struct {
	mu    sync.Mutex
	busy  int
	timer *time.Timer
	after time.Duration
	free  func()
}

// asked counts a request in, and returns what counts it out.
func (q *quiet) asked() (answered func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.busy++
	if q.timer != nil {
		q.timer.Stop()
	}
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.busy--; q.busy > 0 {
			return
		}
		if q.timer == nil {
			q.timer = time.AfterFunc(q.after, func() { q.free() })
		} else {
			q.timer.Reset(q.after)
		}
	}
}
