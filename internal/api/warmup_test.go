// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/play"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
	"github.com/gureetk/runnel/internal/tasks"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// slowWarms is a transcoder whose warm-ups count, and can be made to start
// slowly: with answer set, each warm-up that has its slot and its ffmpeg
// says so on starting, then waits until answer is closed, or until its
// start is put aside, as one waits on a slow first output.
type slowWarms struct {
	*play.Transcoder
	warms    atomic.Int32  // warm-ups that started an ffmpeg
	starting chan struct{} // one value for each warm-up that waits
	answer   chan struct{} // nil: warm-ups answer at once
}

func (s *slowWarms) Warm(ctx context.Context, src play.Source, t play.Target, limit int) (*play.Warm, error) {
	w, err := s.Transcoder.Warm(ctx, src, t, limit)
	if err != nil {
		return nil, err
	}
	s.warms.Add(1)
	if s.answer == nil {
		return w, nil
	}
	s.starting <- struct{}{}
	select {
	case <-s.answer:
		return w, nil
	case <-ctx.Done():
		w.Stop()
		return nil, ctx.Err()
	}
}

// prepareCall is a prepare's answer: its status, its error's code, its
// ticket and its Retry-After.
type prepareCall struct {
	status int
	code   string
	ticket string
	retry  string
}

func (b *browse) prepareTranscode(t *testing.T, token string, fileID int64, body map[string]any) prepareCall {
	t.Helper()
	rec := b.call(t, "POST", "/api/v1/files/"+idStr(fileID)+"/prepare", token, "", body, nil)
	var a struct {
		Ticket string `json:"ticket"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	return prepareCall{rec.Code, a.Error.Code, a.Ticket, rec.Header().Get("Retry-After")}
}

// TestAPlayIsServedWhileAWarmUpStarts: a transcode's warm-up is listed
// before its ffmpeg starts. A playback that needs the slot while the
// warm-up still waits for its first output puts it aside and is served,
// not refused, whether it is the same device's, which moved on to another
// file and pressed Play, or another person's. The prepare is answered
// busy.
func TestAPlayIsServedWhileAWarmUpStarts(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	slow := &slowWarms{Transcoder: tr, starting: make(chan struct{}, 1), answer: make(chan struct{})}
	b.transcodes = slow
	long := b.fileOf(t, "Long Water")
	paper := b.fileOf(t, "Paper Comets")
	noor := b.signIn(t, "noor", false, "tv")
	h264 := map[string]any{"mode": "transcode", "v": "h264"}

	for _, who := range []struct{ name, token string }{{"the same device", b.token}, {"another person", noor}} {
		b.advance(prepareEvery)
		prepared := make(chan prepareCall, 1)
		go func() { prepared <- b.prepareTranscode(t, b.token, paper.ID, h264) }()
		within(t, 10*time.Second, "the warm-up's start", func() struct{} { return <-slow.starting })
		if tr.Running() != 1 {
			t.Fatalf("%s: a starting warm-up holds %d slots", who.name, tr.Running())
		}

		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, who.token))
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s's Play while a warm-up starts: %d %s", who.name, resp.StatusCode, body)
		}
		if _, err := io.ReadFull(resp.Body, make([]byte, 64<<10)); err != nil {
			t.Fatalf("%s's stream: %v", who.name, err)
		}
		if p := within(t, 10*time.Second, "the prepare's answer", func() prepareCall { return <-prepared }); p.status != 503 || p.code != "busy" {
			t.Errorf("%s: the warm-up put aside while it started answered %+v", who.name, p)
		}
		if tr.Running() != 1 || ffmpegsOf(filepath.Join(b.films, "Paper Comets (2019)")) != 0 {
			t.Errorf("%s: %d slots held, %d ffmpegs of the warm-up", who.name, tr.Running(),
				ffmpegsOf(filepath.Join(b.films, "Paper Comets (2019)")))
		}
		resp.Body.Close()
		waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	}
}

// TestPrepareLimits: one token starts one transcode's warm-up every
// prepareEvery, whatever the file, and the rest are answered 429 and start
// nothing, so ten prepares in a second start one ffmpeg. A prepare holds
// the gate for prepareHold, and the warm-up waits for its ticket after
// that. Another device's prepare does not replace it.
func TestPrepareLimits(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	counted := &slowWarms{Transcoder: tr}
	b.transcodes = counted
	g := &countGate{}
	b.gate = g
	b.prepareHold = 300 * time.Millisecond
	b.firstByteHold = 100 * time.Millisecond
	long := b.fileOf(t, "Long Water")
	paper := b.fileOf(t, "Paper Comets")
	noor := b.signIn(t, "noor", false, "tv")
	h264 := map[string]any{"mode": "transcode", "v": "h264"}

	// Ten at once, within a second.
	var wg sync.WaitGroup
	answers := make([]prepareCall, 10)
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = b.prepareTranscode(t, b.token, long.ID, h264)
		}()
	}
	wg.Wait()
	var ticket string
	refused := 0
	for _, a := range answers {
		switch {
		case a.status == 200:
			ticket = a.ticket
		case a.status == 429 && a.code == "too_many" && a.retry == "3":
			refused++
		default:
			t.Errorf("a prepare answered %+v", a)
		}
	}
	if ticket == "" || refused != 9 {
		t.Fatalf("ten prepares: %d refused, ticket %q", refused, ticket)
	}
	if counted.warms.Load() != 1 || tr.Running() != 1 || ffmpegsOf(filepath.Join(b.films, longFilm)) != 1 {
		t.Fatalf("ten prepares in a second started %d warm-ups; %d slots held, %d ffmpegs", counted.warms.Load(),
			tr.Running(), ffmpegsOf(filepath.Join(b.films, longFilm)))
	}
	// Another file is no way around it; another device has its own count,
	// and is told that the server is busy, since one warm-up is held at a
	// time and this one is not its to replace.
	b.advance(2 * time.Second)
	if a := b.prepareTranscode(t, b.token, paper.ID, h264); a.status != 429 || a.retry != "1" {
		t.Errorf("another file a second later: %+v", a)
	}
	if a := b.prepareTranscode(t, noor, paper.ID, h264); a.status != 503 || a.code != "busy" {
		t.Errorf("another device's prepare: %+v", a)
	}
	// The prepare let the gate go after prepareHold; its warm-up stays.
	waitUntil(t, "the prepare lets the gate go", func() bool { return g.held() == 0 })
	if tr.Running() != 1 || counted.warms.Load() != 1 {
		t.Fatalf("after the gate opened: %d slots held, %d warm-ups started", tr.Running(), counted.warms.Load())
	}
	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&fonts=false&ticket=" + ticket + "&t=" + b.mediaToken(t, b.token))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); resp.StatusCode != 200 || err != nil || resp.Header.Get("X-Runnel-Warmed") != "true" {
		t.Errorf("the ticket: %d %v, warmed %q", resp.StatusCode, err, resp.Header.Get("X-Runnel-Warmed"))
	}
	resp.Body.Close()
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })

	// Three seconds after the last that started, the token starts another.
	b.advance(time.Second)
	if a := b.prepareTranscode(t, b.token, paper.ID, h264); a.status != 200 || g.held() != 1 {
		t.Errorf("three seconds later: %+v, gate held %d times", a, g.held())
	}
	if counted.warms.Load() != 2 {
		t.Errorf("%d warm-ups started", counted.warms.Load())
	}
}

// TestAHeadStartsNoTranscode: a HEAD of a transcode's address starts no
// ffmpeg, takes no slot and leaves a warm-up to be claimed. It answers as
// the address would for a file or a parameter that is wrong
// (docs/04-api.md, section 7.3).
func TestAHeadStartsNoTranscode(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	counted := &slowWarms{Transcoder: tr}
	b.transcodes = counted
	long := b.fileOf(t, "Long Water")
	target := "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&fonts=false"
	head := func(address string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Head(srv.URL + address + "&t=" + b.mediaToken(t, b.token))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, body
	}

	resp, _ := head(target)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/x-matroska" || resp.Header.Get("X-Runnel-Encoder") != "" {
		t.Errorf("HEAD: %d, %v", resp.StatusCode, resp.Header)
	}
	if tr.Running() != 0 {
		t.Errorf("after a HEAD: %d slots held", tr.Running())
	}

	a := b.prepareTranscode(t, b.token, long.ID, map[string]any{"mode": "transcode", "v": "h264"})
	if a.status != 200 {
		t.Fatalf("prepare: %+v", a)
	}
	if resp, _ := head(target + "&ticket=" + a.ticket); resp.StatusCode != 200 || tr.Running() != 1 {
		t.Errorf("HEAD with the ticket: %d, %d slots held", resp.StatusCode, tr.Running())
	}
	if resp, _ := head("/api/v1/files/999999/transcode.mkv?v=h264"); resp.StatusCode != 404 {
		t.Errorf("HEAD of a file that is not there: %d", resp.StatusCode)
	}
	if resp, _ := head("/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=mpeg2"); resp.StatusCode != 400 {
		t.Errorf("HEAD with a bad parameter: %d", resp.StatusCode)
	}

	// The warm-up is still the token's to claim.
	get, err := http.Get(srv.URL + target + "&ticket=" + a.ticket + "&t=" + b.mediaToken(t, b.token))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, get.Body); get.StatusCode != 200 || err != nil || get.Header.Get("X-Runnel-Warmed") != "true" {
		t.Errorf("the ticket after the HEADs: %d %v, warmed %q", get.StatusCode, err, get.Header.Get("X-Runnel-Warmed"))
	}
	get.Body.Close()
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
}

// TestAWarmUpOfAReplacedFileIsNotClaimed: a file that is replaced while its
// warm-up is held, and scanned, is another file under the same id, so the
// ticket starts fresh (docs/04-api.md, section 7.5).
func TestAWarmUpOfAReplacedFileIsNotClaimed(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	a := b.prepareTranscode(t, b.token, long.ID, map[string]any{"mode": "transcode", "v": "h264"})
	if a.status != 200 {
		t.Fatalf("prepare: %+v", a)
	}

	// Another file is moved over it, one of another length.
	path := filepath.Join(b.films, longFilm)
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	other := path + ".new"
	if err := os.WriteFile(other, append(whole, make([]byte, 4096)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	tm.Settle(t, b.films)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	_, ffprobe := tm.Tools(t)
	s := scan.New(b.db, logger)
	q := tasks.New(b.db, tasks.NewGate(), logger)
	q.Register(scan.NewProbes(b.db, probe.New(ffprobe, 2), logger).Kind())
	lib, _ := b.db.Library(ctx, 1, db.AllAccess())
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	if err := q.Drain(ctx); err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&fonts=false&ticket=" + a.ticket + "&t=" + b.mediaToken(t, b.token))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-Runnel-Warmed") != "false" {
		t.Errorf("the ticket of a replaced file: %d, warmed %q", resp.StatusCode, resp.Header.Get("X-Runnel-Warmed"))
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Error(err)
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
}
