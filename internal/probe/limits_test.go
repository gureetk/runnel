// SPDX-License-Identifier: GPL-3.0-or-later

package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// stand makes a program that stands in for ffprobe: a shell script with the
// body given.
func stand(t *testing.T, body string) *Prober {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ffprobe")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return New(p, 1)
}

func TestWhatIsKeptOfAChildsOutput(t *testing.T) {
	c := &capped{max: 10}
	for _, s := range []string{"01234", "56789", "abc"} {
		if n, err := c.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v: a write that is dropped must still be taken, or the child stops", s, n, err)
		}
	}
	if c.buf.String() != "0123456789" || !c.over {
		t.Errorf("capped kept %q, over %v", c.buf.String(), c.over)
	}
	exact := &capped{max: 10}
	exact.Write([]byte("0123456789"))
	if exact.over {
		t.Error("ten bytes into ten is over")
	}

	tl := &tail{max: 8}
	for i := 0; i < 100; i++ {
		tl.Write([]byte("line of text\n"))
	}
	tl.Write([]byte("the end\n"))
	if got := string(tl.Bytes()); got != "the end\n" {
		t.Errorf("tail kept %q", got)
	}
	if len(tl.buf) > 3*tl.max+16 {
		t.Errorf("tail holds %d bytes of its 8", len(tl.buf))
	}
}

// ffprobe that prints more than the limit is not believed: the file is
// unreadable, and what it printed is not kept.
func TestTooMuchOutputIsUnreadable(t *testing.T) {
	p := stand(t, `head -c 5000000 /dev/zero | tr '\0' ' '`)
	_, err := p.Probe(context.Background(), "/media/Film (2020).mkv")
	var u *UnreadableError
	if !errors.As(err, &u) || !strings.Contains(u.Msg, "more than 4 MiB") {
		t.Fatalf("%v, want an UnreadableError about the size", err)
	}
}

// What it complains of at the end of a long complaint is the reason, and a
// complaint is cut at a character.
func TestTheLastLineOfALongComplaint(t *testing.T) {
	p := stand(t, `if [ "$1" = "-hide_banner" ]; then exit 0; fi
yes 'a decoder said something long' | head -c 300000 >&2
printf '\nthe-last-path.mkv: Invalid data found when processing input\n' >&2
exit 1`)
	_, err := p.Probe(context.Background(), "the-last-path.mkv")
	var u *UnreadableError
	if !errors.As(err, &u) || u.Msg != "Invalid data found when processing input" {
		t.Fatalf("%v", err)
	}
}

func TestAComplaintIsCutAtACharacter(t *testing.T) {
	long := strings.Repeat("é", 400)
	got := firstLine([]byte(long), "x.mkv")
	if !utf8.ValidString(got) || len(got) > 300 || len(got) < 298 {
		t.Errorf("%d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	// What is not UTF-8 is replaced, not stored.
	if got := firstLine([]byte("bad \xff\xfe bytes"), "x.mkv"); !utf8.ValidString(got) {
		t.Errorf("%q", got)
	}
}

// TestAProbeTheSystemKilled: an ffprobe that is killed from outside, as the
// kernel kills one when memory runs out, does not make its file unreadable:
// the error is one that the queue tries again after.
func TestAProbeTheSystemKilled(t *testing.T) {
	_, err := stand(t, `kill -9 $$`).Probe(context.Background(), "/media/Film (2020).mkv")
	var u *UnreadableError
	if err == nil || errors.As(err, &u) || errors.Is(err, ErrNoFFprobe) || !strings.Contains(err.Error(), "the system killed ffprobe") {
		t.Errorf("%T %v", err, err)
	}
}
