// SPDX-License-Identifier: GPL-3.0-or-later

package api

// Failures in the playback log (docs/04-api.md, section 8.7; D116): a start
// that failed, a transcode refused as busy, a stream that came from a lower
// rung of the encoder ladder, and one that died. A start that plays is
// logged by its client's first report (state.go).

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/play"
)

const (
	// failureEvery is how often one device's failure of one kind, for one
	// file and one reason, is logged: a player that asks again every few
	// seconds makes one row, not hundreds. A proposal.
	failureEvery = 10 * time.Minute
	// failuresAtOnce is how many failures are logged in that time by
	// everyone together: no more than the log keeps.
	failuresAtOnce = db.PlayFailuresKeep
	// failuresWaiting is how many failures wait for the database at once. A
	// proposal.
	failuresWaiting = 16
)

type failureKey struct {
	token, file           int64
	outcome, reason, mode string
}

// loggedFailures is when each failure was last logged.
type loggedFailures struct {
	mu sync.Mutex
	at map[failureKey]int64
}

// due reports whether a failure is to be logged now, and notes it if so.
func (f *loggedFailures) due(k failureKey, now int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at, ok := f.at[k]; ok && now-at < failureEvery.Milliseconds() {
		return false
	}
	for other, at := range f.at {
		if now-at >= failureEvery.Milliseconds() {
			delete(f.at, other)
		}
	}
	if len(f.at) >= failuresAtOnce {
		return false
	}
	if f.at == nil {
		f.at = map[failureKey]int64{}
	}
	f.at[k] = now
	return true
}

// forget has a failure count as not logged.
func (f *loggedFailures) forget(k failureKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.at, k)
}

// triedRungs is the rungs that gave no output, as the playback log has them.
func triedRungs(failed []play.FailedRung) []db.TriedRung {
	var out []db.TriedRung
	for _, f := range failed {
		t := db.TriedRung{Encoder: f.Encoder, Error: f.Text}
		switch f.Rung {
		case play.HardwareBoth:
			t.Decode = "hardware"
		case play.HardwareEncode, play.Software:
			t.Decode = "software"
		}
		out = append(out, t)
	}
	return out
}

// telling is what the playback log was told of one playback's fall down the
// ladder. The streams of a session that follow one another share it
// (transcodeStreams.add).
type telling struct {
	mu   sync.Mutex // held while a row that tells of the fall is written
	told bool       // the playback's start has its row
	row  int64      // the db.PlayFell row that told of it before that, or 0
}

// addRungs is the rungs that failed before in a playback, with those that
// failed for its next stream. One that failed again is there once, with what
// it said last.
func addRungs(before, now []db.TriedRung) []db.TriedRung {
	out := slices.DeleteFunc(slices.Clone(before), func(b db.TriedRung) bool {
		return slices.ContainsFunc(now, func(n db.TriedRung) bool { return n.Decode == b.Decode && n.Encoder == b.Encoder })
	})
	return append(out, now...)
}

// logFailure writes a failure's row, unless one like it was written lately.
// It returns at once: the row waits for the database's one writer, which a
// scan can hold for seconds, and the client's answer, or the last of its
// stream, goes out only when the handler returns. While failuresWaiting rows
// wait, another is dropped. st is the stream that failed, or nil for a start.
func (s *Server) logFailure(r *http.Request, p db.PlayStart, st *transcodeStream) {
	c := callerOf(r.Context())
	p.At, p.UserID, p.TokenID = s.now().UnixMilli(), c.user.ID, c.tokenID
	select {
	case s.failing <- struct{}{}:
	default:
		s.log.Warn("a playback's failure is not logged: too many wait for the database", "file", p.FileID, "outcome", p.Outcome)
		return
	}
	go func() {
		defer func() { <-s.failing }()
		fell := p.Outcome == db.PlayFell
		if st != nil {
			st.telling.mu.Lock()
			defer st.telling.mu.Unlock()
			// The player may have reported a playback that had no stream yet.
			told := st.telling.told || s.sessions.hasRow(st.key, st.fileID)
			switch {
			case told && fell:
				return
			case told:
				p.Tried = nil
			case fell:
				p.InPlaceOf = st.telling.row
			}
		}
		k := failureKey{p.TokenID, p.FileID, p.Outcome, p.Reason, p.Mode}
		if !s.failures.due(k, p.At) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), jsonDeadline)
		defer cancel()
		id, err := s.db.LogPlay(ctx, p)
		if err != nil {
			s.failures.forget(k) // the next one like it is still to be told
			s.log.Warn("a playback's failure could not be logged", "err", err)
		} else if fell {
			st.telling.row = id
		}
	}()
}

// FinishFailures returns once every failure that is being logged has its
// row, and has no more logged. The server's stop calls it before the
// database closes.
func (s *Server) FinishFailures() {
	for range cap(s.failing) {
		s.failing <- struct{}{}
	}
}

// logNoStart logs a stream that did not start, for err of its start: one
// whose ffmpeg failed, or one refused as busy. What the server does not
// make (409), and a client that went, are not failures.
func (s *Server) logNoStart(r *http.Request, file int64, mode string, err error) {
	p := db.PlayStart{FileID: file, Mode: mode}
	var busy *play.BusyError
	var failed *play.FailedError
	var input *play.InputError
	switch {
	case errors.As(err, &busy):
		p.Outcome, p.Reason = db.PlayBusy, busy.Reason
	case errors.As(err, &failed):
		p.Outcome, p.Reason, p.Tried = db.PlayFailed, "encode_failed", triedRungs(failed.Tried)
	case errors.As(err, &input):
		p.Outcome, p.Reason, p.Error = db.PlayFailed, "encode_failed", input.Text
		if input.Missing {
			p.Reason = "unavailable"
		}
	default:
		return
	}
	s.logFailure(r, p, nil)
}

// logEnd logs what a stream that has ended leaves to tell: that its ffmpeg
// died, or that it came from a lower rung while no report of its playback
// has come, which would have told that in its start's row.
func (s *Server) logEnd(r *http.Request, st *transcodeStream, err error) {
	p := db.PlayStart{FileID: st.fileID, Mode: st.mode(), Encoder: st.encoder, Warmed: st.warmed}
	var e *play.Ended
	switch {
	case errors.As(err, &e) && (e.Why == play.EndFailed || e.Why == play.EndMemory):
		p.Outcome, p.Reason, p.Error, p.Tried = db.PlayDied, string(e.Why), e.Text, triedRungs(st.child.Fell)
	case len(st.child.Fell) > 0:
		p.Outcome, p.Tried = db.PlayFell, st.tried
	default:
		return
	}
	s.logFailure(r, p, st)
}

// mode is how the stream's client would report it.
func (st *transcodeStream) mode() string {
	if st.copy {
		return "remux"
	}
	return "transcode"
}
