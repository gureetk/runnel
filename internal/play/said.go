// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// lastKept is the most of ffmpeg's text that the playback log keeps of one
// child, in bytes (docs/04-api.md, section 8.7).
const lastKept = 1000

// FailedRung is a rung that stopped before its first output, or gave none
// in its time.
type FailedRung struct {
	Rung    Rung // 0 for a stream that has no video encoder (Page)
	Encoder string
	// Text is why it was killed, if it was, and ffmpeg's last lines
	// (lastLines).
	Text string
}

// startError is why a child gave no stream, with its text for the playback
// log.
type startError struct {
	error
	text string
}

func (e *startError) Unwrap() error { return e.error }

// textOf is a failed start's text for the playback log.
func textOf(err error) string {
	var s *startError
	if errors.As(err, &s) {
		return s.text
	}
	// ffmpeg that could not be started at all.
	return lastLines(err.Error(), false, "")
}

// text is ffmpeg's last lines. Before them is err, where this server killed
// it and ffmpeg could not say why, and how it exited where it said nothing.
func (c *Child) text(err error) string {
	c.stderr.mu.Lock()
	raw, cut := string(c.stderr.b), c.stderr.cut
	c.stderr.mu.Unlock()
	said := lastLines(raw, cut, c.path)
	var slow errNoOutput
	switch {
	case errors.As(err, &slow) || errors.Is(err, errOverRSS):
		return strings.TrimSuffix(err.Error()+"\n"+said, "\n")
	case said == "" && c.waitErr != nil:
		return c.waitErr.Error()
	}
	return said
}

// address finds an address with a query or a fragment, which can carry a
// token.
var address = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s?#"']*)[?#][^\s"']*`)

// lastLines is the end of what ffmpeg wrote, for the playback log: its last
// whole lines, lastKept bytes at most. The file's path is left as its name,
// an address is left without its query, and what cannot be printed is taken
// out, since a file's own text can be in it. cut is a text that may begin
// within a line: that line is left out, as it could hold a piece of the
// path.
func lastLines(raw string, cut bool, path string) string {
	if cut {
		_, raw, _ = strings.Cut(raw, "\n")
	}
	if path != "" {
		raw = strings.ReplaceAll(raw, path, filepath.Base(path))
	}
	raw = strings.ToValidUTF8(strings.ReplaceAll(raw, "\r", "\n"), "")
	var kept []string
	size := 0
	lines := strings.Split(raw, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(strings.Map(func(r rune) rune {
			switch {
			case r == '\t':
				return ' '
			case !unicode.IsPrint(r):
				return -1
			}
			return r
		}, lines[i]))
		if line == "" {
			continue
		}
		line = address.ReplaceAllString(pointer.ReplaceAllString(line, "]"), "$1")
		if size+len(line)+1 > lastKept {
			if len(kept) == 0 {
				kept = append(kept, strings.ToValidUTF8(line[:lastKept-len("…")], "")+"…")
			}
			break
		}
		kept, size = append([]string{line}, kept...), size+len(line)+1
	}
	return strings.Join(kept, "\n")
}
