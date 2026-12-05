// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/testmedia"
)

func TestTextSubtitle(t *testing.T) {
	for _, c := range []string{"ass", "ssa", "subrip", "webvtt", "mov_text", "text"} {
		if !TextSubtitle(c) {
			t.Errorf("%s is text", c)
		}
	}
	for _, c := range []string{"hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle", "eia_608", ""} {
		if TextSubtitle(c) {
			t.Errorf("%s is not text that ffmpeg writes as ASS", c)
		}
	}
}

func TestExtractArgs(t *testing.T) {
	f := Extractable{ID: 4, Path: "/films/a b.mkv", Fingerprint: "10-ab", Packets: 0,
		Attachments: map[int]int64{6: 100, 4: 50, 5: 0},
		Texts:       map[int]string{3: "subrip", 2: "ass", 7: "hdmv_pgs_subtitle"}}
	args, names, sizes := extractArgs(f, passFonts, "/tmp/x")
	want := "-hide_banner -loglevel error -nostdin -dump_attachment:4 /tmp/x/a4 -dump_attachment:6 /tmp/x/a6 " +
		"-i /films/a b.mkv -map 0:0 -c copy -frames 1 -f null -"
	if strings.Join(args, " ") != want || !slices.Equal(names, []string{"a4", "a6"}) || !slices.Equal(sizes, []int64{50, 100}) {
		t.Errorf("the fonts' pass:\n%s\n%v %v", strings.Join(args, " "), names, sizes)
	}
	if !slices.Contains(args, "/films/a b.mkv") {
		t.Error("a path is one argument")
	}
	args, names, _ = extractArgs(f, passSubs, "/tmp/x")
	want = "-hide_banner -loglevel error -nostdin -copyts -start_at_zero -i /films/a b.mkv " +
		"-map 0:2 -c copy -f ass /tmp/x/2.ass -map 0:3 -c ass -f ass /tmp/x/3.ass"
	if strings.Join(args, " ") != want || !slices.Equal(names, []string{"2.ass", "3.ass"}) {
		t.Errorf("the tracks' pass:\n%s\n%v", strings.Join(args, " "), names)
	}
}

// withAttachment writes a short file with one attachment of the given
// bytes.
func withAttachment(t *testing.T, path string, b []byte) Extractable {
	t.Helper()
	font := filepath.Join(t.TempDir(), "Invented.ttf")
	os.WriteFile(font, b, 0o644)
	testmedia.Make(t, path, testmedia.Join(testmedia.Tone("440", "1"),
		[]string{"-attach", font, "-metadata:s:t:0", "mimetype=font/ttf", "-c:a", "aac"})...)
	fp := "1-" + strings.Repeat("0", 31) + string("0123456789abcdef"[len(b)%16])
	return Extractable{Path: path, Fingerprint: fp, Packets: 0, Attachments: map[int]int64{1: int64(len(b))}}
}

func newExtracts(t *testing.T, c ExtractsConfig) *Extracts {
	t.Helper()
	ffmpeg, _ := testmedia.Tools(t)
	c.FFmpeg = ffmpeg
	if c.Dir == "" {
		c.Dir = filepath.Join(t.TempDir(), "subs")
	}
	x, err := NewExtracts(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	return x
}

// TestTheCacheKeepsToItsCap: past its cap, the cache removes the files
// used longest ago, and keeps what was just asked for.
func TestTheCacheKeepsToItsCap(t *testing.T) {
	dir := t.TempDir()
	x := newExtracts(t, ExtractsConfig{Cap: 5 << 19}) // 2.5 MiB
	var files []Extractable
	for i := range 3 {
		f := withAttachment(t, filepath.Join(dir, string(rune('a'+i))+".mkv"), bytes.Repeat([]byte{byte(i)}, 1<<20+i))
		f.ID = int64(i + 1)
		files = append(files, f)
	}
	ctx := context.Background()
	got := func(f Extractable) string {
		p, err := x.Attachment(ctx, f, 1)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := got(files[0])
	got(files[1])
	time.Sleep(20 * time.Millisecond)
	got(files[0]) // the first is used again, so the second is the oldest
	got(files[2])
	if _, err := os.Stat(first); err != nil {
		t.Errorf("the file used last but one was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(x.folder(files[1]), "a1")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file used longest ago is kept: %v", err)
	}
	if x.Ran() != 3 {
		t.Errorf("ffmpeg ran %d times", x.Ran())
	}
	// Asked for again, it is extracted again.
	b, _ := os.ReadFile(got(files[1]))
	if !bytes.Equal(b, bytes.Repeat([]byte{1}, 1<<20+1)) || x.Ran() != 4 {
		t.Errorf("extracted again: %d bytes, ffmpeg ran %d times", len(b), x.Ran())
	}
}

// TestWhatIsNotExtracted: a file that changed since it was scanned, one
// that is gone, and a fingerprint that is not one are not extracted; a
// pass left half done is cleared when the cache starts.
func TestWhatIsNotExtracted(t *testing.T) {
	dir := t.TempDir()
	f := withAttachment(t, filepath.Join(dir, "a.mkv"), []byte("an invented font"))
	f.ID = 1
	cache := filepath.Join(t.TempDir(), "subs")
	os.MkdirAll(filepath.Join(cache, ".part-123"), 0o700)
	os.WriteFile(filepath.Join(cache, ".part-123", "a1"), []byte("half"), 0o600)
	fingerprint := "other"
	var fpErr error
	x := newExtracts(t, ExtractsConfig{Dir: cache, Fingerprint: func(string) (string, error) { return fingerprint, fpErr }})
	if _, err := os.Stat(filepath.Join(cache, ".part-123")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a pass left half done: %v", err)
	}
	ctx := context.Background()
	if _, err := x.Attachment(ctx, f, 1); !errors.Is(err, ErrChanged) {
		t.Errorf("a file that changed: %v", err)
	}
	fpErr = os.ErrNotExist
	if _, err := x.Attachment(ctx, f, 1); !errors.Is(err, ErrGone) {
		t.Errorf("a file that is gone: %v", err)
	}
	bad := f
	bad.Fingerprint = "../1-ab"
	if _, err := x.Attachment(ctx, bad, 1); !errors.Is(err, ErrChanged) {
		t.Errorf("a fingerprint that is not one: %v", err)
	}
	if x.Ran() != 0 {
		t.Errorf("ffmpeg ran %d times", x.Ran())
	}
	fingerprint, fpErr = f.Fingerprint, nil
	p, err := x.Attachment(ctx, f, 1)
	if b, _ := os.ReadFile(p); err != nil || string(b) != "an invented font" {
		t.Errorf("the file as scanned: %v %q", err, b)
	}
	// An attachment or a track the file does not hold: ffmpeg is not run.
	var xe *ExtractError
	if _, err := x.Attachment(ctx, f, 7); !errors.As(err, &xe) || x.Ran() != 1 {
		t.Errorf("an attachment not there: %v, ffmpeg ran %d times", err, x.Ran())
	}
	if _, err := x.Subtitle(ctx, f, 0); !errors.As(err, &xe) || x.Ran() != 1 {
		t.Errorf("a track not there: %v, ffmpeg ran %d times", err, x.Ran())
	}
}

// shutGate is a playback gate that stays held.
type shutGate struct{}

func (shutGate) Wait(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestAnExtractionWaitsAtTheGate: a pass waits for the gate as long as it
// may, then is given up; one that waits when the server stops says so.
func TestAnExtractionWaitsAtTheGate(t *testing.T) {
	f := withAttachment(t, filepath.Join(t.TempDir(), "a.mkv"), []byte("an invented font"))
	x := newExtracts(t, ExtractsConfig{Gate: shutGate{}, Wait: 100 * time.Millisecond})
	started := time.Now()
	if _, err := x.Attachment(context.Background(), f, 1); !errors.Is(err, ErrWaited) || x.Ran() != 0 {
		t.Errorf("a gate held: %v, ffmpeg ran %d times", err, x.Ran())
	}
	if d := time.Since(started); d < 100*time.Millisecond || d > 5*time.Second {
		t.Errorf("waited %v", d)
	}

	x = newExtracts(t, ExtractsConfig{Gate: shutGate{}, Wait: time.Minute})
	done := make(chan error, 1)
	go func() {
		_, err := x.Attachment(context.Background(), f, 1)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	x.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Errorf("the server stops: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end the wait")
	}

	// A request that goes leaves its pass to go on.
	x = newExtracts(t, ExtractsConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := x.Attachment(ctx, f, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("a request that went: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(x.folder(f), "a1")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the pass did not go on")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
