// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// busyBody is the answer of 503 busy for a transcode (docs/04-api.md,
// section 7.3).
type busyBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Reason  string `json:"reason"`
	Holders []struct {
		User      *string `json:"user"`
		Device    *string `json:"device"`
		StalledMS int64   `json:"stalled_ms"`
	} `json:"holders"`
}

// signInOn signs a person in on a device of that name, making the person
// first when newPerson is set, and returns the token.
func (b *browse) signInOn(t *testing.T, name, device string, newPerson bool) string {
	t.Helper()
	if newPerson {
		b.addUser(t, name, "correct horse", false)
	}
	var a loginAnswer
	body := map[string]any{"name": name, "password": "correct horse",
		"device": map[string]string{"id": strings.ToLower(strings.ReplaceAll(device, " ", "-")), "name": device, "client": "runnel-test/0"}}
	if rec := b.call(t, "POST", "/api/v1/auth/login", "", "", body, &a); rec.Code != 200 {
		t.Fatalf("login %s on %s: %d", name, device, rec.Code)
	}
	return a.Token
}

// pausedStream waits until the one stream that runs has a client that
// takes nothing more: ffmpeg waits on its full pipe, and the stream's write
// waits on its client. It returns that stream.
func pausedStream(t *testing.T, b *browse, path string) *transcodeStream {
	t.Helper()
	waitsOnItsPipe(t, pidOf(t, path))
	var st *transcodeStream
	waitUntil(t, "the stream waits on its client", func() bool {
		streams := b.streams.list()
		if len(streams) != 1 {
			return false
		}
		st = streams[0]
		return st.waiting.Load() != 0
	})
	return st
}

// pidOf waits for the ffmpeg child that transcodes path, and returns its
// process id.
func pidOf(t *testing.T, path string) int {
	t.Helper()
	var pid int
	waitUntil(t, "ffmpeg runs", func() bool {
		pid = ffmpegPID(path)
		return pid != 0
	})
	return pid
}

// busyFor asks for a transcode that is to be refused for want of a slot,
// and returns what the refusal says.
func (b *browse) busyFor(t *testing.T, target string) busyBody {
	t.Helper()
	var got busyBody
	rec := b.call(t, "GET", target, "", "", nil, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 503 || got.Error.Code != "busy" || got.Reason != "slots" || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("%d %.200q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if strings.Contains(rec.Body.String(), "Long Water") {
		t.Errorf("the refusal says what plays: %s", rec.Body.String())
	}
	return got
}

// holderIs checks that the one holder of the slot is a person on a device,
// stalled for so long.
func holderIs(t *testing.T, got busyBody, user, device string, stalledMS int64) {
	t.Helper()
	if len(got.Holders) != 1 {
		t.Fatalf("holders %+v", got.Holders)
	}
	h := got.Holders[0]
	if h.User == nil || *h.User != user || h.Device == nil || *h.Device != device || h.StalledMS != stalledMS {
		t.Errorf("the holder is %v on %v, stalled %d ms; want %s on %s, %d ms", deref(h.User), deref(h.Device), h.StalledMS,
			user, device, stalledMS)
	}
}

// ffmpegPID is the process id of the ffmpeg child that transcodes path, or
// 0.
func ffmpegPID(path string) int {
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		cmd, err := os.ReadFile("/proc/" + d.Name() + "/cmdline")
		if err == nil && bytes.Contains(cmd, []byte(path)) && bytes.Contains(cmd, []byte("pipe:1")) {
			pid, _ := strconv.Atoi(d.Name())
			return pid
		}
	}
	return 0
}

// sessionEnd is why a session's last transcode ended, as GET
// /admin/sessions says, or nil.
func (b *browse) sessionEnd(t *testing.T, session string) *transcodeEndBody {
	t.Helper()
	var page struct {
		Sessions []struct {
			Session        string            `json:"session"`
			TranscodeEnded *transcodeEndBody `json:"transcode_ended"`
		} `json:"sessions"`
	}
	b.call(t, "GET", "/api/v1/admin/sessions", b.adminToken, local, nil, &page)
	for _, r := range page.Sessions {
		if r.Session == session {
			return r.TranscodeEnded
		}
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return "<null>"
	}
	return *s
}

// TestAStalledStreamGivesWayToSomeoneWhoWaits: a client that stops reading,
// as a paused player does, keeps the one slot while it has taken nothing
// for less than a minute, and someone who asks meanwhile is told who holds
// the slot and on which device, and not what plays. Once it has taken
// nothing for a minute, the next request ends it and plays. The paused
// client sees its connection reset, and its session says why. Asking again
// from where it was, it is told who holds the slot now, and plays once the
// slot is free.
func TestAStalledStreamGivesWayToSomeoneWhoWaits(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	// Closed after the clients' connections, which readStream closes when
	// the test ends: a server closed first waits on a paused client.
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	long := b.fileOf(t, "Long Water")
	film := b.film(t, "Long Water").ID
	path := filepath.Join(b.films, longFilm)
	ada := b.signInOn(t, "ada", "Living room TV", false)
	noor := b.signInOn(t, "noor", "Bedroom TV", true)
	target := func(token, query string) string {
		return "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, token) + query
	}

	// Ada's TV plays, and pauses: its player reads no more.
	status, rest := readStream(t, addr, target(ada, "&start_ms=5000&session=tv"), false, 64<<10)
	if status != 200 {
		t.Fatalf("Ada's stream: %d", status)
	}
	b.call(t, "POST", "/api/v1/progress", ada, "", map[string]any{"session": "tv", "item_id": film, "file_id": long.ID,
		"position_ms": 6000, "state": "paused", "mode": "transcode"}, nil)
	pausedStream(t, b, path)

	// Within the minute, Noor is told who holds the slot.
	holderIs(t, b.busyFor(t, target(noor, "")), "ada", "Living room TV", 0)
	b.advance(59 * time.Second)
	holderIs(t, b.busyFor(t, target(noor, "")), "ada", "Living room TV", 59000)
	if tr.Running() != 1 {
		t.Fatalf("running %d", tr.Running())
	}

	// A minute in, Noor's request ends Ada's stream and plays.
	b.advance(time.Second)
	resp, err := http.Get(srv.URL + target(noor, "&session=bedroom"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadFull(resp.Body, make([]byte, 64<<10)); resp.StatusCode != 200 || err != nil {
		t.Fatalf("Noor's stream: %d %v", resp.StatusCode, err)
	}
	err = within(t, 10*time.Second, "the paused stream's end", rest)
	var errno syscall.Errno
	if !errors.As(err, &errno) || errno != syscall.ECONNRESET {
		t.Errorf("Ada's stream ended with %v, not a reset", err)
	}
	waitUntil(t, "Ada's session says why", func() bool {
		e := b.sessionEnd(t, "tv")
		return e != nil && e.Reason == "evicted"
	})
	if !strings.Contains(b.log.String(), "a stalled transcode gave its slot to another request") ||
		!strings.Contains(b.log.String(), "end=evicted") {
		t.Errorf("the log does not say so:\n%s", b.log.String())
	}

	// Ada's TV asks again from where it paused: Noor holds the slot, and
	// is watching, so nothing is ended for Ada.
	b.advance(time.Hour)
	holderIs(t, b.busyFor(t, target(ada, "&start_ms=6000&session=tv")), "noor", "Bedroom TV", 0)

	// Once Noor's stream ends, Ada plays on.
	resp.Body.Close()
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	status, rest = readStream(t, addr, target(ada, "&start_ms=56000&session=tv"), false, 1)
	if err := within(t, 30*time.Second, "the rest of Ada's film", rest); status != 200 || err != nil {
		t.Errorf("Ada again: %d, ended with %v", status, err)
	}
}

// TestAPausedStreamKeepsItsSlotWhileNobodyWaits: with nobody asking for the
// slot, a client that pauses for an hour keeps its stream, and reads on
// from where it paused to the file's end. A warm-up asked for meanwhile
// ends nothing: it is a guess, and is told who holds the slot.
func TestAPausedStreamKeepsItsSlotWhileNobodyWaits(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	// Closed after the clients' connections, which readStream closes when
	// the test ends: a server closed first waits on a paused client.
	t.Cleanup(srv.Close)
	long := b.fileOf(t, "Long Water")
	path := filepath.Join(b.films, longFilm)
	noor := b.signInOn(t, "noor", "Bedroom TV", true)

	status, rest := readStream(t, srv.Listener.Addr().String(),
		"/api/v1/files/"+idStr(long.ID)+"/transcode.mkv?v=h264&start_ms=20000&t="+b.mediaToken(t, b.token), false, 64<<10)
	if status != 200 {
		t.Fatalf("the stream: %d", status)
	}
	st := pausedStream(t, b, path)
	b.advance(time.Hour)
	// A server that looked at its streams from time to time and ended the
	// stalled ones would do it now, and not as the clock is moved: give it
	// the time to.
	time.Sleep(500 * time.Millisecond)
	if tr.Running() != 1 || st.child.Stopped() {
		t.Fatalf("an hour's pause with nobody waiting: running %d, stopped %v", tr.Running(), st.child.Stopped())
	}

	var got busyBody
	rec := b.call(t, "POST", "/api/v1/files/"+idStr(long.ID)+"/prepare", noor, "", map[string]any{"mode": "transcode", "v": "h264"}, &got)
	if rec.Code != 503 || got.Error.Code != "busy" {
		t.Fatalf("a warm-up while the slot is held: %d %s", rec.Code, rec.Body.String())
	}
	holderIs(t, got, "ada", "Test device", time.Hour.Milliseconds())
	if tr.Running() != 1 || st.child.Stopped() {
		t.Fatalf("after the warm-up: running %d, stopped %v", tr.Running(), st.child.Stopped())
	}

	if err := within(t, 60*time.Second, "the rest of the stream", rest); err != nil {
		t.Errorf("after the pause the stream ended with %v, not at the file's end", err)
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
}

// TestASlotIsTakenOverOnce: a request that ends a stream takes its slot
// without the machine being judged again, so a stream is one request's to
// end: of several that ask at once, one gets it, whether it is their own
// device's or a stalled one (docs/04-api.md, section 7.3).
func TestASlotIsTakenOverOnce(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	long := b.fileOf(t, "Long Water")
	path := filepath.Join(b.films, longFilm)
	target := "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, b.token)
	// paused starts a stream whose client takes nothing.
	paused := func() *transcodeStream {
		t.Helper()
		if status, _ := readStream(t, addr, target, false, 64<<10); status != 200 {
			t.Fatalf("the stream: %d", status)
		}
		return pausedStream(t, b, path)
	}
	// together calls take from eight goroutines at once, and counts those
	// it answers true.
	together := func(take func() bool) int {
		var trues atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if take() {
					trues.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		return int(trues.Load())
	}

	for range 3 {
		token := paused().tokenID
		if n := together(func() bool { return b.stopStreamsOf(token, math.MaxInt64) }); n != 1 {
			t.Errorf("the device's own stream was given to %d requests", n)
		}
		waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	}
	for range 10 {
		paused()
		b.advance(stallAfter + time.Second)
		if n := together(b.evictStalled); n != 1 {
			t.Errorf("a stalled stream was given to %d requests", n)
		}
		waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	}
}

// TestARefusedWarmUpDoesNotCount: a prepare refused for want of a slot
// started nothing, so the token may ask again as soon as there is one, and
// is not answered 429 (docs/04-api.md, section 7.5).
func TestARefusedWarmUpDoesNotCount(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	long := b.fileOf(t, "Long Water")
	noor := b.signIn(t, "noor", false, "tv")
	h264 := map[string]any{"mode": "transcode", "v": "h264"}
	target := "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, b.token)
	if status, _ := readStream(t, addr, target, false, 64<<10); status != 200 {
		t.Fatalf("the stream: %d", status)
	}
	pausedStream(t, b, filepath.Join(b.films, longFilm))
	if a := b.prepareTranscode(t, noor, long.ID, h264); a.status != 503 || a.code != "busy" {
		t.Fatalf("a prepare with the slot taken: %+v", a)
	}
	b.EndStreams()
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	if a := b.prepareTranscode(t, noor, long.ID, h264); a.status != 200 {
		t.Errorf("the next prepare, at once: %+v", a)
	}
	// One that did start a warm-up counts.
	if a := b.prepareTranscode(t, noor, long.ID, h264); a.status != 429 {
		t.Errorf("a third: %+v", a)
	}
}
