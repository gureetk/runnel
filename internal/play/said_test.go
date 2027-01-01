// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestLastLines: what the playback log keeps of ffmpeg's text has a fixed
// size, ends with ffmpeg's last line, and holds no path, no address's query
// and nothing that cannot be printed.
func TestLastLines(t *testing.T) {
	path := "/srv/invented/Long Water (2020)/Long Water (2020).mkv"
	for name, c := range map[string]struct {
		raw  string
		cut  bool
		want string
	}{
		"nothing":     {"\n \n", false, ""},
		"the path":    {"[in#0 @ 0x55d0c0ffee00] Error opening input: No such file\n" + path + ": No such file\n", false, "[in#0] Error opening input: No such file\nLong Water (2020).mkv: No such file"},
		"a cut line":  {"vented/Long Water (2020)/Long\nthe last line", true, "the last line"},
		"controls":    {"a\x1b[31m red\x00\tline\u202e\r\nsecond\xff", false, "a[31m red line\nsecond"},
		"an address":  {"cannot open http://192.0.2.7/a?t=rm_invented&b=1 or 'http://192.0.2.7/b#t=x' now?", false, "cannot open http://192.0.2.7/a or 'http://192.0.2.7/b' now?"},
		"not address": {"Who is it? (2011).mkv: failed", false, "Who is it? (2011).mkv: failed"},
	} {
		if got := lastLines(c.raw, c.cut, path); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	var long strings.Builder
	for range 200 {
		long.WriteString("an invented complaint, é\n")
	}
	long.WriteString("the last word")
	got := lastLines(long.String(), false, path)
	if len(got) > lastKept || len(got) < lastKept-60 || !strings.HasSuffix(got, "é\nthe last word") || !strings.HasPrefix(got, "an invented") {
		t.Errorf("%d bytes: %q", len(got), got)
	}
	if got := lastLines(strings.Repeat("é", lastKept), false, path); len(got) > lastKept || !utf8.ValidString(got) || !strings.HasSuffix(got, "é…") {
		t.Errorf("one long line: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

// TestAFallIsKeptWithTheStream: a stream that starts on a lower rung knows
// which rungs failed for it and what their ffmpeg said, blamed or not, and a
// start that fails on every rung names them all.
func TestAFallIsKeptWithTheStream(t *testing.T) {
	src := film(t)
	both := caps{rows: []Row{{V: "h264", Depth: 8, How: "hardware", Works: true}, {V: "h264", Depth: 8, How: "software", Works: true}}, device: "/dev/null"}
	tr, _ := newTranscoder(t, both, 1)
	w, err := tr.Warm(context.Background(), src, h264, WarmBuffer)
	if err != nil {
		t.Fatal(err)
	}
	c := w.Claim()
	defer c.Stop()
	if len(c.Fell) != 2 || c.Fell[0].Rung != HardwareBoth || c.Fell[1].Rung != HardwareEncode || c.Fell[1].Encoder != "h264_vaapi" {
		t.Fatalf("fell %+v", c.Fell)
	}
	for _, f := range c.Fell {
		if f.Text == "" || strings.Contains(f.Text, filepath.Dir(src.Path)) {
			t.Errorf("%v said %q", f.Rung, f.Text)
		}
	}
	c.Stop()

	tr.ClearFailures()
	broken := src
	broken.Path = filepath.Join(t.TempDir(), "Broken (2021).mkv")
	if err := os.WriteFile(broken.Path, []byte("not a film"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = tr.Start(context.Background(), broken, h264)
	input, ok := err.(*InputError)
	if !ok || input.Text == "" || strings.Contains(input.Text, filepath.Dir(broken.Path)) {
		t.Fatalf("a file that is none: %#v", err)
	}
	noSound := h264
	noSound.Audio = 9 // no such stream: every rung stops
	_, err = tr.Start(context.Background(), src, noSound)
	failed, ok := err.(*FailedError)
	if !ok || len(failed.Tried) != 3 || failed.Tried[2].Encoder != "libx264" || failed.Tried[2].Text == "" {
		t.Fatalf("every rung failed: %#v", err)
	}
}
