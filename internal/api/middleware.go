// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/logtail"
)

type ctxKey int

const (
	requestIDKey ctxKey = iota
	callerKey
)

// requestID is the id the base middleware gave this request.
func requestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// base is the middleware every request passes through, outermost first:
// recover, request id, log (docs/02-architecture.md, section 9), and the one
// header that every answer carries. The log
// line has the method, the path, the status and the time taken, and never
// the query string, which can carry a token.
func (s *Server) base(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var b [6]byte
		rand.Read(b[:])
		id := hex.EncodeToString(b[:])
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey, id))
		// A browser takes every answer for what its Content-Type says, and
		// guesses nothing from its bytes: a file of a library, or a name in
		// an error, is never run as a script or shown as a page.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		sw := &statusWriter{ResponseWriter: w}
		// A health check every few seconds would keep the server from
		// ever counting as quiet.
		if r.URL.Path != healthPath {
			defer s.quiet.asked()()
		}

		defer func() {
			v := recover()
			if v != nil && v != http.ErrAbortHandler {
				s.log.Error("panic", "id", id, "method", r.Method, "path", r.URL.Path,
					"panic", v, "stack", string(debug.Stack()))
				if !sw.wrote {
					s.fail(sw, r, http.StatusInternalServerError, "internal", "internal error, logged as "+id)
				}
			}
			status := sw.status
			if !sw.wrote {
				status = http.StatusOK // what net/http sends for a handler that wrote nothing
			}
			// A health check that passes is logged at debug level, so that
			// one every few seconds does not fill the log.
			level := slog.LevelInfo
			if r.URL.Path == healthPath && status == http.StatusOK {
				level = slog.LevelDebug
			}
			// Every request that went well stays out of the lines that an
			// admin reads, which are few (logtail.Routine).
			ctx := r.Context()
			if v == nil && status < http.StatusBadRequest {
				ctx = logtail.Routine(ctx)
			}
			s.log.Log(ctx, level, "request", "id", id, "method", r.Method, "path", r.URL.Path,
				"status", status, "ms", time.Since(start).Milliseconds())
			if v == http.ErrAbortHandler {
				// The handler gave up on a client that went away. Let
				// net/http close the connection quietly.
				panic(v)
			}
		}()

		next.ServeHTTP(sw, r)
	})
}

// refuseOldClient answers 400 with the code client_too_old, and the version
// the client needs, to an official client below the oldest this server
// serves, and reports whether it did (docs/04-api.md, section 1; D61). It
// looks at the calls under /api/v1 and leaves GET /server alone: that is
// how a client learns what it needs. A request that names no client is
// served as before.
func (s *Server) refuseOldClient(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, Prefix+"/") || r.URL.Path == Prefix+"/server" {
		return false
	}
	app, need, old := s.tooOld(r)
	if !old {
		return false
	}
	s.log.Info("client refused as too old", "id", requestID(r.Context()), "client", r.Header.Get(clientHeader), "needs", need)
	var b struct {
		errorBody
		MinClient map[string]string `json:"min_client"`
	}
	b.Error.Code = "client_too_old"
	b.Error.Message = app + " is older than " + need + ", the oldest this server serves: update the app"
	b.MinClient = map[string]string{app: need}
	writeJSON(w, http.StatusBadRequest, b)
	return true
}

// json wraps a handler that answers in JSON: it has jsonDeadline to
// respond, after which its context ends and its writes fail.
func (s *Server) json(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answerWithin(w, r, h, s.deadline, s.deadline)
	})
}

// slow is json for a call of administration that can take longer: its
// context ends after limit, and it then has the time a JSON route has to
// say so. The context ends at once when the client goes away.
func (s *Server) slow(limit time.Duration, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answerWithin(w, r, h, limit, limit+s.deadline)
	})
}

// answerWithin gives h's context work to run, and its answer until answer.
func answerWithin(w http.ResponseWriter, r *http.Request, h http.HandlerFunc, work, answer time.Duration) {
	// Not every ResponseWriter can take a deadline (a test recorder
	// cannot); without one the context still ends.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(answer))
	ctx, cancel := context.WithTimeout(r.Context(), work)
	defer cancel()
	gzipJSON(h).ServeHTTP(w, r.WithContext(ctx))
}

// statusWriter remembers the status a handler sent, for the log line. It
// passes ReadFrom through, so that a file copied to the response still
// goes from disk to socket in the kernel, and Unwrap, so that
// http.ResponseController reaches the connection.
type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote && code >= 200 {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusWriter) ReadFrom(r io.Reader) (int64, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(writerOnly{w.ResponseWriter}, r)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// writerOnly hides every method but Write, so that io.Copy cannot call
// ReadFrom on it and come back here.
type writerOnly struct{ io.Writer }
