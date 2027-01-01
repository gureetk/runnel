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

// logFailure writes a failure's row, unless one like it was written lately,
// and returns its id, or 0. The client has had its answer, or may be gone.
func (s *Server) logFailure(r *http.Request, p db.PlayStart) int64 {
	c := callerOf(r.Context())
	p.At, p.UserID, p.TokenID = s.now().UnixMilli(), c.user.ID, c.tokenID
	if !s.failures.due(failureKey{p.TokenID, p.FileID, p.Outcome, p.Reason, p.Mode}, p.At) {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), jsonDeadline)
	defer cancel()
	id, err := s.db.LogPlay(ctx, p)
	if err != nil {
		s.log.Warn("a playback's failure could not be logged", "err", err)
	}
	return id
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
	s.logFailure(r, p)
}

// logEnd logs what a stream that has ended leaves to tell: that its ffmpeg
// died, or that it came from a lower rung while no report of it has come,
// which would have told that in its start's row.
func (s *Server) logEnd(r *http.Request, st *transcodeStream, err error) {
	p := db.PlayStart{FileID: st.fileID, Mode: st.mode(), Encoder: st.encoder, Warmed: st.warmed}
	st.telling.Lock()
	defer st.telling.Unlock()
	if !st.told {
		p.Tried = triedRungs(st.child.Fell)
	}
	var e *play.Ended
	switch {
	case errors.As(err, &e) && (e.Why == play.EndFailed || e.Why == play.EndMemory):
		p.Outcome, p.Reason, p.Error = db.PlayDied, string(e.Why), e.Text
		s.logFailure(r, p)
	case len(p.Tried) > 0:
		p.Outcome = db.PlayFell
		st.fellRow = s.logFailure(r, p)
	}
}

// mode is how the stream's client would report it.
func (st *transcodeStream) mode() string {
	if st.copy {
		return "remux"
	}
	return "transcode"
}
