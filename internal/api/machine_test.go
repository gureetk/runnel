// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/play"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// Transcodes let in while the machine keeps up, with no number set (D76;
// docs/05-playback.md, section 4.4; docs/04-api.md, section 7.3).

// testMachine is a machine whose memory the test sets. Its processors
// are not read, so nothing is refused for them.
type testMachine struct {
	mu     sync.Mutex
	memory int64
}

func (m *testMachine) IdleTicks() (int64, bool)   { return 0, false }
func (m *testMachine) CPUTicks(int) (int64, bool) { return 0, false }
func (m *testMachine) MemAvailable() (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.memory, true
}

func (m *testMachine) set(v int64) {
	m.mu.Lock()
	m.memory = v
	m.mu.Unlock()
}

// refused asks for a transcode that is to be refused as busy, and returns
// what the refusal says and its Retry-After.
func (b *browse) refused(t *testing.T, target, reason string) (busyBody, string) {
	t.Helper()
	var got busyBody
	rec := b.call(t, "GET", target, "", "", nil, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 503 || got.Error.Code != "busy" || got.Reason != reason || got.Error.Message == "" {
		t.Fatalf("want 503 busy, %s: %d %.300s", reason, rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "Long Water") {
		t.Errorf("the refusal says what plays: %s", rec.Body.String())
	}
	return got, rec.Header().Get("Retry-After")
}

// statsNow is what GET /admin/stats says of transcodes.
type statsNow struct {
	Limits struct {
		Slots     int  `json:"slots"`
		SlotsAuto bool `json:"slots_auto"`
	} `json:"limits"`
	InUse struct {
		Slots   int     `json:"slots"`
		Warmups int     `json:"warmups"`
		Full    *string `json:"full"`
	} `json:"in_use"`
}

func (b *browse) stats(t *testing.T) statsNow {
	t.Helper()
	var s statsNow
	if rec := b.call(t, "GET", "/api/v1/admin/stats", b.adminToken, local, nil, &s); rec.Code != 200 {
		t.Fatalf("stats: %d", rec.Code)
	}
	return s
}

// paces are the speed and behind of each transcode that runs, by session,
// as GET /admin/sessions says them.
type paceBody struct {
	Speed  *float64 `json:"speed"`
	Behind bool     `json:"behind"`
}

func (b *browse) paces(t *testing.T) map[string]paceBody {
	t.Helper()
	var page struct {
		Sessions []struct {
			Session   string    `json:"session"`
			Transcode *paceBody `json:"transcode"`
		} `json:"sessions"`
	}
	b.call(t, "GET", "/api/v1/admin/sessions", b.adminToken, local, nil, &page)
	out := map[string]paceBody{}
	for _, r := range page.Sessions {
		if r.Transcode != nil {
			out[r.Session] = *r.Transcode
		}
	}
	return out
}

// TestSeveralStreamsAtOnce: with no number set, three devices each play a
// transcode at once. One asked for while the last is still being judged is
// refused as starting, with the seconds until it has been and who holds
// what, and plays when asked again then. The server says that the machine
// decides, and at most how many; each stream has its speed once judged.
func TestSeveralStreamsAtOnce(t *testing.T) {
	b, tr := newTranscodesWith(t, play.TranscoderConfig{Judging: time.Second, Machine: &testMachine{memory: 1 << 40}})
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	long := b.fileOf(t, "Long Water")
	tokens := []string{b.signInOn(t, "ada", "Living room TV", false), b.signInOn(t, "noor", "Bedroom TV", true),
		b.signInOn(t, "bo", "Kitchen", true)}
	target := func(token, session string) string {
		return "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&session=" + session + "&t=" + b.mediaToken(t, token)
	}
	sessions := []string{"tv", "bedroom", "kitchen"}
	for i, token := range tokens {
		// Each player takes a little and pauses, so that all three run.
		if status, _ := readStream(t, addr, target(token, sessions[i]), false, 64<<10); status != 200 {
			t.Fatalf("stream %d: %d", i+1, status)
		}
		if i == len(tokens)-1 {
			break
		}
		got, retry := b.refused(t, target(tokens[i+1], sessions[i+1]), "starting")
		if retry != "1" || len(got.Holders) != i+1 {
			t.Errorf("while stream %d is judged: Retry-After %q, holders %+v", i+1, retry, got.Holders)
		}
		if s := b.stats(t); s.InUse.Full == nil || *s.InUse.Full != "starting" {
			t.Errorf("stats say full %v", s.InUse.Full)
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if n := tr.Running(); n != 3 {
		t.Fatalf("%d run at once", n)
	}

	var server struct {
		Transcode transcodeBody `json:"transcode"`
	}
	b.call(t, "GET", "/api/v1/server", "", "", nil, &server)
	if server.Transcode.Slots != play.MaxSlots || !server.Transcode.SlotsAuto {
		t.Errorf("GET /server: %+v", server.Transcode)
	}
	time.Sleep(1100 * time.Millisecond)
	s := b.stats(t)
	if s.Limits.Slots != 16 || !s.Limits.SlotsAuto || s.InUse.Slots != 3 || s.InUse.Full != nil {
		t.Errorf("stats %+v", s)
	}
	paces := b.paces(t)
	for _, session := range sessions {
		// Each player is paused, which holds its stream back: it is not
		// behind, whatever its speed.
		if p, ok := paces[session]; !ok || p.Speed == nil || p.Behind {
			t.Errorf("session %s: %+v", session, p)
		}
	}
}

// TestWhenTheMachineIsFull: with no number set, the machine is full, here
// for its memory. A request then frees a place in the order of D63 and
// takes it, whatever the machine says: the device's own stream, then a
// warm-up, then the stream whose client has taken nothing for a minute.
// A stream that is being read is never ended, and with nothing to give
// way the answer is busy, with why and who holds what.
func TestWhenTheMachineIsFull(t *testing.T) {
	m := &testMachine{memory: 1 << 40}
	b, tr := newTranscodesWith(t, play.TranscoderConfig{Judging: 500 * time.Millisecond, Machine: m})
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	long := b.fileOf(t, "Long Water")
	ada := b.signInOn(t, "ada", "Living room TV", false)
	noor := b.signInOn(t, "noor", "Bedroom TV", true)
	bo := b.signInOn(t, "bo", "Kitchen", true)
	target := func(token, query string) string {
		return "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, token) + query
	}
	isReset := func(what string, rest func() error) {
		t.Helper()
		var errno syscall.Errno
		if err := within(t, 10*time.Second, what, rest); !errors.As(err, &errno) || errno != syscall.ECONNRESET {
			t.Errorf("%s ended with %v, not a reset", what, err)
		}
	}

	// Ada plays, and the machine has not the memory for a child more.
	status, rest := readStream(t, addr, target(ada, "&session=tv"), false, 64<<10)
	if status != 200 {
		t.Fatalf("Ada: %d", status)
	}
	// Her session reports progress, so that it keeps why its streams end.
	b.call(t, "POST", "/api/v1/progress", ada, "", map[string]any{"session": "tv", "item_id": b.film(t, "Long Water").ID,
		"file_id": long.ID, "position_ms": 1000, "state": "playing", "mode": "transcode"}, nil)
	m.set(play.DefaultMaxRSS - 1)
	got, retry := b.refused(t, target(noor, "&session=bedroom"), "memory")
	holderIs(t, got, "ada", "Living room TV", 0)
	if retry != "5" {
		t.Errorf("Retry-After %q", retry)
	}
	if s := b.stats(t); s.InUse.Full == nil || *s.InUse.Full != "memory" {
		t.Errorf("stats say full %v", s.InUse.Full)
	}

	// Ada's TV seeks: its own stream gives way, and the seek plays.
	status, rest2 := readStream(t, addr, target(ada, "&start_ms=20000&session=tv"), false, 64<<10)
	if status != 200 {
		t.Fatalf("Ada's seek: %d", status)
	}
	isReset("Ada's first stream", rest)
	if tr.Running() != 1 {
		t.Errorf("running %d", tr.Running())
	}
	// Her player pauses, ten seconds before anyone else's.
	pausedStream(t, b, filepath.Join(b.films, longFilm))
	b.advance(10 * time.Second)

	// With room again, Bo's TV warms a transcode up; with none, Noor's
	// playback takes the warm-up's place.
	m.set(1 << 40)
	time.Sleep(600 * time.Millisecond) // Ada's seek is judged
	if pc := b.prepareTranscode(t, bo, long.ID, map[string]any{"mode": "transcode", "v": "h264"}); pc.status != 200 {
		t.Fatalf("Bo's warm-up: %+v", pc)
	}
	m.set(0)
	status, _ = readStream(t, addr, target(noor, "&session=bedroom"), false, 64<<10)
	if status != 200 {
		t.Fatalf("Noor, with a warm-up held: %d", status)
	}
	if s := b.stats(t); tr.Running() != 2 || s.InUse.Warmups != 0 {
		t.Errorf("running %d, warm-ups %d", tr.Running(), s.InUse.Warmups)
	}

	// Two streams whose players are paused: neither has stalled for a
	// minute, so Bo is told who holds what, and nothing is ended.
	waitUntil(t, "both streams wait on their clients", func() bool {
		n := 0
		for _, st := range b.streams.list() {
			if st.waiting.Load() != 0 {
				n++
			}
		}
		return n == 2
	})
	got, _ = b.refused(t, target(bo, "&session=kitchen"), "memory")
	if len(got.Holders) != 2 || tr.Running() != 2 {
		t.Fatalf("holders %+v, running %d", got.Holders, tr.Running())
	}

	// A minute on, Bo's request ends the stream stalled longest, Ada's,
	// and plays in its place.
	b.advance(time.Minute)
	resp, err := http.Get(srv.URL + target(bo, "&session=kitchen"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadFull(resp.Body, make([]byte, 64<<10)); resp.StatusCode != 200 || err != nil {
		t.Fatalf("Bo: %d %v", resp.StatusCode, err)
	}
	isReset("Ada's paused stream", rest2)
	waitUntil(t, "Ada's session says why", func() bool {
		e := b.sessionEnd(t, "tv")
		return e != nil && e.Reason == "evicted"
	})
	if tr.Running() != 2 {
		t.Errorf("running %d", tr.Running())
	}
}

// halfSpeedFFmpeg is an ffmpeg that reads its input at half its rate, as
// one on a machine that does not keep up would make it.
func halfSpeedFFmpeg(t *testing.T) string {
	t.Helper()
	ffmpeg, _ := tm.Tools(t)
	path := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec '"+ffmpeg+"' -readrate 0.5 \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAStreamBehindFillsTheMachine: a stream that moves at half real time
// while its client takes all it is sent is behind, once it has been
// judged. With no number set, the machine is then full: another device is
// refused as behind, and the admin sees the stream's speed. With a number
// set, nothing is measured: the second slot plays, and the third is
// refused as every slot taken.
func TestAStreamBehindFillsTheMachine(t *testing.T) {
	for _, slots := range []int{0, 2} {
		b, tr := newTranscodesWith(t, play.TranscoderConfig{FFmpeg: halfSpeedFFmpeg(t), Slots: slots,
			Judging: 2 * time.Second, Machine: &testMachine{memory: 1 << 40}})
		srv := streamServer(b.Handler())
		long := b.fileOf(t, "Long Water")
		ada := b.signInOn(t, "ada", "Living room TV", false)
		noor := b.signInOn(t, "noor", "Bedroom TV", true)
		target := func(token, session string) string {
			return "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&session=" + session + "&t=" + b.mediaToken(t, token)
		}
		resp, err := http.Get(srv.URL + target(ada, "tv"))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("slots %d, Ada: %v", slots, err)
		}
		go io.Copy(io.Discard, resp.Body) // all it is sent, as it comes
		deadline := time.Now().Add(10 * time.Second)
		for !b.paces(t)["tv"].Behind && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		p := b.paces(t)["tv"]
		if p.Speed == nil || *p.Speed < 0.3 || *p.Speed > 0.7 || !p.Behind {
			t.Fatalf("slots %d: the stream at half speed %+v", slots, p)
		}
		if slots == 0 {
			got, retry := b.refused(t, target(noor, "bedroom"), "behind")
			holderIs(t, got, "ada", "Living room TV", 0)
			if s := b.stats(t); retry != "5" || s.InUse.Full == nil || *s.InUse.Full != "behind" {
				t.Errorf("Retry-After %q, stats say full %v", retry, s.InUse.Full)
			}
		} else {
			second, err := http.Get(srv.URL + target(noor, "bedroom"))
			if err != nil || second.StatusCode != 200 {
				t.Fatalf("a number set: the second slot: %v", err)
			}
			b.refused(t, target(b.token, "laptop"), "slots")
			second.Body.Close()
			if s := b.stats(t); s.Limits.Slots != 2 || s.Limits.SlotsAuto {
				t.Errorf("stats %+v", s.Limits)
			}
		}
		resp.Body.Close()
		srv.Close()
		waitUntil(t, "every place is free", func() bool { return tr.Running() == 0 })
	}
}

// TestWhatEndingAStreamFrees: a warm-up or a stalled stream is ended for a
// request only when it holds what was lacking, a place, memory or the
// share of the processors it keeps; never for a stream behind or one
// starting, which ending it would not help (D76).
func TestWhatEndingAStreamFrees(t *testing.T) {
	for reason, frees := range map[string]bool{
		play.FullSlots: true, play.FullMemory: true, play.FullCPU: true,
		play.FullBehind: false, play.FullStarting: false, play.FullWarmup: false,
	} {
		if got := freedByEnding(&play.BusyError{Reason: reason}); got != frees {
			t.Errorf("%s: %v, want %v", reason, got, frees)
		}
	}
	if freedByEnding(errors.New("ffmpeg failed")) || freedByEnding(nil) {
		t.Error("an error that is no refusal frees nothing")
	}
}

// slowExitFFmpeg is an ffmpeg whose end is seen a second after it is
// killed: something it started holds its standard error that long, so its
// stream, once stopped, holds its place for that second.
func slowExitFFmpeg(t *testing.T) string {
	t.Helper()
	ffmpeg, _ := tm.Tools(t)
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\nme=$$\n(while kill -0 $me 2>/dev/null; do sleep 0.05; done; sleep 1) >/dev/null </dev/null &\n" +
		"exec '" + ffmpeg + "' \"$@\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestADeviceThatClosesAndAsksAgain: a device that closes its stream and
// asks again at once, as a player that seeks may, takes the place of its
// stream while that stream is still being stopped, as one that asks first
// does: with no number set, where the stream it closed is still starting,
// and with one slot (D63, D76).
func TestADeviceThatClosesAndAsksAgain(t *testing.T) {
	for _, slots := range []int{0, 1} {
		t.Run("slots "+strconv.Itoa(slots), func(t *testing.T) {
			b, tr := newTranscodesWith(t, play.TranscoderConfig{FFmpeg: slowExitFFmpeg(t), Slots: slots,
				Machine: &testMachine{memory: 1 << 40}})
			srv := streamServer(b.Handler())
			t.Cleanup(srv.Close)
			long := b.fileOf(t, "Long Water")
			ada := b.signInOn(t, "ada", "Living room TV", false)
			target := func(query string) string {
				return "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&session=tv&t=" + b.mediaToken(t, ada) + query
			}
			resp, err := http.Get(srv.URL + target(""))
			if err != nil || resp.StatusCode != 200 {
				t.Fatalf("Ada: %v", err)
			}
			if _, err := io.ReadFull(resp.Body, make([]byte, 64<<10)); err != nil {
				t.Fatal(err)
			}
			resp.Body.Close() // before its end: the connection closes
			waitUntil(t, "the server stops the stream", func() bool {
				b.streams.mu.Lock()
				defer b.streams.mu.Unlock()
				for st := range b.streams.running {
					if st.child.Stopped() {
						return true
					}
				}
				return false
			})
			if n := tr.Running(); n != 1 {
				t.Fatalf("%d places held while the stream is stopped", n)
			}
			if status, _ := readStream(t, srv.Listener.Addr().String(), target("&start_ms=20000"), false, 64<<10); status != 200 {
				t.Errorf("asked again at once: %d", status)
			}
		})
	}
}

// TestADevicesOwnWarmUpGivesWay: with no number set and the machine full,
// a device's own warm-up of a film gives way to its playback of the film
// without the ticket, which takes its place unjudged, as it gives way to
// another device's playback; and a device's next warm-up takes its last
// one's place (D63, D76).
func TestADevicesOwnWarmUpGivesWay(t *testing.T) {
	for _, who := range []string{"its own device", "another device", "its own device's next warm-up"} {
		t.Run(who, func(t *testing.T) {
			m := &testMachine{memory: 1 << 40}
			b, tr := newTranscodesWith(t, play.TranscoderConfig{Judging: 500 * time.Millisecond, Machine: m})
			srv := streamServer(b.Handler())
			t.Cleanup(srv.Close)
			addr := srv.Listener.Addr().String()
			long := b.fileOf(t, "Long Water")
			ada := b.signInOn(t, "ada", "Living room TV", false)
			noor := b.signInOn(t, "noor", "Bedroom TV", true)
			bo := b.signInOn(t, "bo", "Kitchen", true)
			target := func(token, query string) string {
				return "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, token) + query
			}
			// Ada plays; once she has been judged, Bo's TV warms the film
			// up, and then the machine has not the memory for another.
			if status, _ := readStream(t, addr, target(ada, "&session=tv"), false, 64<<10); status != 200 {
				t.Fatalf("Ada: %d", status)
			}
			time.Sleep(600 * time.Millisecond)
			if pc := b.prepareTranscode(t, bo, long.ID, map[string]any{"mode": "transcode", "v": "h264"}); pc.status != 200 {
				t.Fatalf("Bo's warm-up: %+v", pc)
			}
			m.set(0)
			switch who {
			case "its own device", "another device":
				asker := bo
				if who == "another device" {
					asker = noor
				}
				if status, _ := readStream(t, addr, target(asker, "&start_ms=20000&session=x"), false, 64<<10); status != 200 {
					t.Errorf("asked without the ticket: %d", status)
				}
			default:
				b.advance(4 * time.Second) // past the 3 s between a token's warm-ups
				if pc := b.prepareTranscode(t, bo, long.ID, map[string]any{"mode": "transcode", "v": "h264", "start_ms": 20000}); pc.status != 200 {
					t.Errorf("Bo's next warm-up: %+v", pc)
				}
			}
			if s := b.stats(t); tr.Running() != 2 {
				t.Errorf("running %d, warm-ups %d", tr.Running(), s.InUse.Warmups)
			}
		})
	}
}
