// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

// The Idempotency-Key of the calls that mark items played or unplayed
// (docs/04-api.md, section 7.7; D75). A mark that is sent again after its
// answer was lost finds nothing left to change, so its own answer would say
// that nothing was replaced, and the Undo that the first answer carried is
// gone. A request with a key that this server has an answer for gets that
// answer again, and marks nothing.
//
// The answers are kept in memory, a few of them for a few minutes, and a
// restart forgets them. The figures are proposed, to confirm in use.
const (
	idempotencyHeader  = "Idempotency-Key"
	idempotencyKeyMax  = 100 // bytes of a key
	idempotencyLife    = 10 * time.Minute
	idempotencyEntries = 256       // keys kept, answered or not
	idempotencyAnswer  = 256 << 10 // the largest answer that is kept
	idempotencyTotal   = 1 << 20   // all the answers kept together
)

// idemKey is a key of one person: two people's keys are not each other's.
type idemKey struct {
	user int64
	key  string
}

// kept is what one key has done. done is closed when the request that made
// it has ended; ok says that it left an answer to give again.
type kept struct {
	id     idemKey
	print  [sha256.Size]byte // of the request: its method, address and body
	at     time.Time
	done   chan struct{}
	ok     bool
	status int
	ctype  string
	body   []byte
}

type idempotency struct {
	mu    sync.Mutex
	by    map[idemKey]*kept
	order []*kept // by arrival, oldest first; may hold entries that were taken out
	bytes int
}

// begin finds the key's entry, or makes one, which first says that this
// request is the one that does the work.
func (ik *idempotency) begin(id idemKey, print [sha256.Size]byte, now time.Time) (e *kept, first bool) {
	ik.mu.Lock()
	defer ik.mu.Unlock()
	ik.purge(now)
	if e, ok := ik.by[id]; ok {
		return e, false
	}
	if ik.by == nil {
		ik.by = map[idemKey]*kept{}
	}
	e = &kept{id: id, print: print, at: now, done: make(chan struct{})}
	ik.by[id] = e
	ik.order = append(ik.order, e)
	for len(ik.by) > idempotencyEntries {
		ik.drop(ik.order[0])
	}
	return e, true
}

// finish ends the work of e's request. With an answer that is worth giving
// again, a success that is not too large, it is kept; with any other, the
// key is forgotten, so that the request can be sent again.
func (ik *idempotency) finish(e *kept, rec *recorder) {
	ik.mu.Lock()
	defer ik.mu.Unlock()
	if rec != nil && rec.status >= 200 && rec.status < 300 && !rec.over {
		e.ok, e.status, e.ctype, e.body = true, rec.status, rec.ctype, rec.buf.Bytes()
		if ik.by[e.id] == e { // it was not let go while it ran
			ik.bytes += len(e.body)
			for ik.bytes > idempotencyTotal && len(ik.order) > 0 {
				ik.drop(ik.order[0])
			}
		}
	} else {
		ik.drop(e)
	}
	close(e.done)
}

// purge takes out what has been kept for longer than idempotencyLife.
func (ik *idempotency) purge(now time.Time) {
	for len(ik.order) > 0 && now.Sub(ik.order[0].at) > idempotencyLife {
		ik.drop(ik.order[0])
	}
}

// drop forgets an entry. A request that is waiting on it, or running for
// it, still has it, and finishes as if it had not been dropped.
func (ik *idempotency) drop(e *kept) {
	if ik.by[e.id] == e {
		delete(ik.by, e.id)
		ik.bytes -= len(e.body)
	}
	for i, o := range ik.order {
		if o == e {
			ik.order[i] = nil
			ik.order = append(ik.order[:i], ik.order[i+1:]...)
			break
		}
	}
}

// recorder copies what a handler answers, up to idempotencyAnswer bytes,
// while it passes it on.
type recorder struct {
	http.ResponseWriter
	status int
	ctype  string
	buf    bytes.Buffer
	over   bool
}

func (rec *recorder) WriteHeader(status int) {
	if rec.status == 0 {
		rec.status, rec.ctype = status, rec.Header().Get("Content-Type")
	}
	rec.ResponseWriter.WriteHeader(status)
}

func (rec *recorder) Write(p []byte) (int, error) {
	if rec.status == 0 {
		rec.WriteHeader(http.StatusOK)
	}
	if rec.buf.Len()+len(p) > idempotencyAnswer {
		rec.over = true
		rec.buf = bytes.Buffer{}
	} else if !rec.over {
		rec.buf.Write(p)
	}
	return rec.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection.
func (rec *recorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

// idempotencyKey reads the header, and answers 400 and reports false when
// it is there and is not a key: 1 to idempotencyKeyMax bytes of visible
// ASCII, once.
func (s *Server) idempotencyKey(w http.ResponseWriter, r *http.Request) (key string, ok bool) {
	vals := r.Header.Values(idempotencyHeader)
	if len(vals) == 0 {
		return "", true
	}
	key = vals[0]
	good := len(vals) == 1 && key != "" && len(key) <= idempotencyKeyMax
	for i := 0; good && i < len(key); i++ {
		good = key[i] > ' ' && key[i] < 0x7f
	}
	if !good {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "Idempotency-Key is once, with 1 to 100 visible ASCII characters")
	}
	return key, good
}

// idempotent wraps a call that takes an Idempotency-Key. Without the header
// it is the call. With it, the first request of a person's key does the
// call, and a later one, while the first runs or after it ended with a
// success, gets what the first answered, with Idempotent-Replayed: true,
// when it is the same request: the same method, address and body. Another
// request under the key is 409 with the code conflict. It sits inside
// signedIn, since a key is a person's.
func (s *Server) idempotent(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := s.idempotencyKey(w, r)
		if !ok {
			return
		}
		if key == "" {
			h(w, r)
			return
		}
		var body []byte
		// A DELETE has no body, and one that is sent is not read
		// (docs/04-api.md, section 1): it is no part of the request that a
		// key stands for.
		if r.Method != http.MethodDelete && r.ContentLength != 0 {
			if r.ContentLength > bodyLimit {
				s.tooLarge(w, r, bodyLimit)
				return
			}
			var err error
			if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit)); err != nil {
				var big *http.MaxBytesError
				if errors.As(err, &big) {
					s.tooLarge(w, r, bodyLimit)
				} else {
					s.fail(w, r, http.StatusBadRequest, "bad_request", "the body could not be read")
				}
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		hash := sha256.New()
		hash.Write([]byte(r.Method + "\x00" + r.URL.Path + "\x00" + r.URL.RawQuery + "\x00"))
		hash.Write(body)
		var print [sha256.Size]byte
		hash.Sum(print[:0])
		id := idemKey{user: callerOf(r.Context()).user.ID, key: key}

		for {
			e, first := s.idem.begin(id, print, s.now())
			if e.print != print {
				s.fail(w, r, http.StatusConflict, "conflict", "this Idempotency-Key was used for another request")
				return
			}
			if first {
				rec := &recorder{ResponseWriter: w}
				finished := false
				defer func() {
					if !finished { // the handler panicked
						s.idem.finish(e, nil)
					}
				}()
				h(rec, r)
				finished = true
				s.idem.finish(e, rec)
				return
			}
			select {
			case <-e.done:
			case <-r.Context().Done():
				return
			}
			if e.ok {
				if e.ctype != "" {
					w.Header().Set("Content-Type", e.ctype)
				}
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Idempotent-Replayed", "true")
				w.WriteHeader(e.status)
				_, _ = w.Write(e.body)
				return
			}
			// The first request did not succeed, and its key was let go:
			// this one is the first now, or another's is.
		}
	}
}
