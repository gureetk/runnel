// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"crypto/sha256"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxKeys bounds the memory a flood of addresses, or of names, can take.
const maxKeys = 10_000

// Limiter counts tries by a key, such as an address, and refuses a key that
// has made too many within a window (docs/04-api.md, section 1, Wrong
// tries). A key is short: what anyone can send at any length is hashed
// first (NameKey).
type Limiter struct {
	max    int
	window time.Duration
	now    func() time.Time

	mu    sync.Mutex
	tries map[string][]time.Time // the tries inside the window, oldest first
}

// NewLimiter allows max tries per key in window. now is
// time.Now outside tests.
func NewLimiter(max int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{max: max, window: window, now: now, tries: map[string][]time.Time{}}
}

// Take counts a try by key and reports true, or reports false and how long
// until key may try again when it has used up its tries. Looking and
// counting are one step, and a try is counted before its secret is checked:
// tries sent at the same moment cannot all find the last place free. A try
// that is refused does not count.
//
// The time Take returns names the try, for GiveBack.
func (l *Limiter) Take(key string) (try time.Time, wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	t := l.recent(key, now)
	if len(t) >= l.max {
		return time.Time{}, t[0].Add(l.window).Sub(now), false
	}
	if _, known := l.tries[key]; !known && len(l.tries) >= maxKeys {
		l.makeRoom(now)
	}
	l.tries[key] = append(t, now)
	return now, 0, true
}

// GiveBack takes a try out of the count again: its secret was right, or the
// server could not look.
func (l *Limiter) GiveBack(key string, try time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.recent(key, l.now())
	i := slices.IndexFunc(t, try.Equal)
	if i < 0 {
		return // it left the window meanwhile
	}
	if t = slices.Delete(t, i, i+1); len(t) == 0 {
		delete(l.tries, key)
		return
	}
	l.tries[key] = t
}

// makeRoom drops the keys with no try left inside the window, and then any
// others, until one more fits. The caller holds mu. A flood of keys can so
// drop the count of one it is after, but only by chance, one key in maxKeys
// for each that it adds, and each of those was a try of its own.
func (l *Limiter) makeRoom(now time.Time) {
	for k := range l.tries {
		l.recent(k, now)
	}
	for k := range l.tries {
		if len(l.tries) < maxKeys {
			return
		}
		delete(l.tries, k)
	}
}

// NameKey is the key that tries at a person's name are counted under. Names
// that the login finds the same person by, which it compares without the
// case of the letters A to Z (SQLite's NOCASE), have the same key. It is a
// hash, so that a long name, which nobody has, takes no more memory than any
// other.
func NameKey(name string) string {
	sum := sha256.Sum256([]byte(strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, name)))
	return string(sum[:])
}

// recent drops the tries of key that are outside the window and returns
// the rest. The caller holds mu.
func (l *Limiter) recent(key string, now time.Time) []time.Time {
	t := l.tries[key]
	i := 0
	for i < len(t) && now.Sub(t[i]) >= l.window {
		i++
	}
	t = t[i:]
	if len(t) == 0 {
		delete(l.tries, key)
		return nil
	}
	l.tries[key] = t
	return t
}
