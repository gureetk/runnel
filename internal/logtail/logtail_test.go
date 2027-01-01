// SPDX-License-Identifier: GPL-3.0-or-later

package logtail

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestTheRingIsBounded: the newest lines are kept, by number and by size,
// and a long line is cut.
func TestTheRingIsBounded(t *testing.T) {
	r := &Ring{}
	log := slog.New(slog.NewTextHandler(r, nil))
	log.Debug("below the level")
	for i := range maxLines + 20 {
		log.Info("a line", "i", i)
	}
	got := r.Lines()
	if len(got) != maxLines || !strings.HasSuffix(got[0], "i=20") || !strings.HasSuffix(got[maxLines-1], "i=519") {
		t.Fatalf("%d lines, %q to %q", len(got), got[0], got[len(got)-1])
	}
	for range maxLines {
		log.Error("long", "stack", strings.Repeat("é\n", maxLine))
	}
	got = r.Lines()
	total := 0
	for _, l := range got {
		total += len(l)
		if len(l) > maxLine || !utf8.ValidString(l) || strings.Contains(l, "\n") || !strings.HasSuffix(l, "…") {
			t.Fatalf("a long line: %d bytes, %q", len(l), l[len(l)-20:])
		}
	}
	if total > maxBytes || total < maxBytes-maxLine || total != r.bytes || len(got) != len(r.lines) {
		t.Fatalf("%d lines of %d bytes, counted %d", len(got), total, r.bytes)
	}
	got[0] = "changed"
	if r.Lines()[0] == "changed" {
		t.Error("the caller holds the ring's own lines")
	}
}

// TestTheRingLeavesOutWhatIsRoutine: a line marked as routine goes to the
// writer alone, also from a logger with attributes or a group of its own.
func TestTheRingLeavesOutWhatIsRoutine(t *testing.T) {
	r, out := &Ring{}, &bytes.Buffer{}
	log := slog.New(r.Handler(out, nil))
	ctx := Routine(context.Background())
	for _, l := range []*slog.Logger{log, log.With("a", 1), log.WithGroup("g")} {
		l.Warn("kept", "b", 2)
		l.InfoContext(ctx, "routine", "b", 2)
		l.DebugContext(ctx, "below the level")
	}
	kept := strings.Join(r.Lines(), "\n")
	if len(r.Lines()) != 3 || strings.Contains(kept, "routine") || !strings.Contains(kept, "a=1 b=2") || !strings.Contains(kept, "g.b=2") {
		t.Errorf("the ring has\n%s", kept)
	}
	if all := out.String(); strings.Count(all, "msg=kept") != 3 || strings.Count(all, "msg=routine") != 3 || strings.Contains(all, "below") ||
		!strings.Contains(all, "msg=routine a=1 b=2") || !strings.Contains(all, "msg=routine g.b=2") {
		t.Errorf("the writer has\n%s", all)
	}
}

// TestTheRingHoldsNoSecret: tokens, keys and codes are taken out of a line,
// wherever they stand in it.
func TestTheRingHoldsNoSecret(t *testing.T) {
	token := "rn_" + strings.Repeat("a1B", 14) + "c"
	media := "rm_" + strings.Repeat("a-_B", 16)
	r := &Ring{}
	log := slog.New(slog.NewTextHandler(r, nil))
	log.Info("request", "method", "GET", "path", "/api/v1/auth/pair/K7Q2M9", "status", 200)
	log.Info("request", "method", "GET", "path", "/api/v1/auth/pair/K7Q 2M9", "status", 200)
	log.Warn("no person exists yet", "setup_code", "K7Q2-M9XD")
	log.Info("request", "path", "/api/v1/files/1/raw?t="+media+"&token=0123456789abcdef")
	log.Info("request", "path", "/api/v1/"+token+"/x")
	log.Warn("failed", "err", errors.New(`Get "http://192.0.2.7/3/x?api_key=0123456789abcdef&language=en": refused, sent Bearer abc.def`))
	all := strings.Join(r.Lines(), "\n")
	for _, secret := range []string{"K7Q", "2M9", "M9XD", token, token[3:], media[3:], "0123456789abcdef", "abc.def"} {
		if strings.Contains(all, secret) {
			t.Errorf("%q is in the log:\n%s", secret, all)
		}
	}
	for _, kept := range []string{"/auth/pair/… status=200", "setup_code=…", "raw?t=…&token=…", "api_key=…&language=en", "refused"} {
		if !strings.Contains(all, kept) {
			t.Errorf("no %q in the log:\n%s", kept, all)
		}
	}
}
