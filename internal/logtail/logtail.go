// SPDX-License-Identifier: GPL-3.0-or-later

// Package logtail keeps the server's last log lines in memory, for an admin
// to read in the web interface (docs/04-api.md, section 8.7).
package logtail

import (
	"context"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
)

// What is kept: the newest lines, as many as fit within all three.
const (
	maxLines = 500
	maxBytes = 128 << 10
	maxLine  = 2 << 10 // a longer one is cut
)

// Ring is the last log lines. It is a writer for a slog.TextHandler, which
// writes one line a call, its values quoted wherever they hold what cannot
// be printed, a line's end among them.
type Ring struct {
	mu    sync.Mutex
	lines []string
	bytes int
}

// Handler writes every line to w, and keeps it in the ring too unless its
// context is Routine's. The ring has it first: a w that cannot be written to
// does not lose it. w takes writes from several goroutines at once, as an
// os.File does.
func (r *Ring) Handler(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
	return handler{Handler: slog.NewTextHandler(io.MultiWriter(r, w), opts), passing: slog.NewTextHandler(w, opts)}
}

type routineKey struct{}

// Routine is the context for a line that the ring leaves out: one of many
// that say that all is well, such as a request's that was answered. They
// would push out what an admin comes to read, and the Overview page alone
// asks three things every five seconds.
func Routine(ctx context.Context) context.Context {
	return context.WithValue(ctx, routineKey{}, true)
}

// handler gives a record to the handler it embeds, which writes to the ring
// as well, or to passing, which does not.
type handler struct {
	slog.Handler
	passing slog.Handler
}

func (h handler) Handle(ctx context.Context, rec slog.Record) error {
	if ctx.Value(routineKey{}) != nil {
		return h.passing.Handle(ctx, rec)
	}
	return h.Handler.Handle(ctx, rec)
}

func (h handler) WithAttrs(as []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(as), h.passing.WithAttrs(as)}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{h.Handler.WithGroup(name), h.passing.WithGroup(name)}
}

// Write keeps p as one line. It never fails, and never keeps p itself.
func (r *Ring) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), "\n")
	if len(line) > 2*maxLine {
		// As a panic's stack is: what is cut off is not looked through. What
		// stands at the cut below is, with as much again after it.
		line = line[:2*maxLine]
	}
	line = clean(line)
	if len(line) > maxLine {
		line = line[:maxLine-len("…")] + "…"
	}
	// The cut may fall within a letter. It is also what frees the longer
	// string the line was cut from.
	line = strings.Clone(strings.ToValidUTF8(line, ""))

	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines, r.bytes = append(r.lines, line), r.bytes+len(line)
	drop := 0
	for len(r.lines)-drop > maxLines || r.bytes > maxBytes {
		r.bytes -= len(r.lines[drop])
		drop++
	}
	if drop > 0 {
		n := copy(r.lines, r.lines[drop:])
		clear(r.lines[n:])
		r.lines = r.lines[:n]
	}
	return len(p), nil
}

// Lines are the lines kept, the newest last.
func (r *Ring) Lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.lines...)
}

// Secrets that could stand in a line. The server logs no token, no key, no
// request's query and no header. What it does log is the first run's setup
// code, and the path of a request, which holds a pairing code as it is
// looked up; the rest is for what a mistaken client puts in a path, and for
// an error's text that names an address.
//
// hint is what a line holds wherever the expression could match, and cheap
// to look for: next to no line has one.
var secrets = []struct {
	hint string
	find *regexp.Regexp
	put  string
}{
	{"rn_", regexp.MustCompile(`\brn_[0-9A-Za-z]{16,}`), "rn_…"},
	{"rm_", regexp.MustCompile(`\brm_[0-9A-Za-z_-]{16,}`), "rm_…"},
	{"setup_code=", regexp.MustCompile(`(setup_code=)[^\s"]+`), "$1…"},
	{"/auth/pair/", regexp.MustCompile(`("[^"]*/auth/pair/)[^"]+`), "$1…"},
	{"/auth/pair/", regexp.MustCompile(`(/auth/pair/)[^\s"]+`), "$1…"},
	{"?", regexp.MustCompile(`(?i)([?&](?:t|token|key|api_?key|secret|password)=)[^\s"&]+`), "$1…"},
	{"earer ", regexp.MustCompile(`\b([Bb]earer )[^\s"]+`), "$1…"},
}

func clean(line string) string {
	for _, s := range secrets {
		if strings.Contains(line, s.hint) {
			line = s.find.ReplaceAllString(line, s.put)
		}
	}
	return line
}
