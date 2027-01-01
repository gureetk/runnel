// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
)

type failureRow struct {
	ID              int64   `json:"id"`
	Device          *string `json:"device"`
	ItemID          *int64  `json:"item_id"`
	Title           *string `json:"title"`
	Mode            string  `json:"mode"`
	ServerFirstByte *int64  `json:"server_first_byte_ms"`
	ClientPlaying   *int64  `json:"client_playing_ms"`
	Encoder         *string `json:"encoder"`
	Outcome         string  `json:"outcome"`
	Reason          *string `json:"reason"`
	Error           *string `json:"error"`
	Tried           []struct {
		Decode  string `json:"decode"`
		Encoder string `json:"encoder"`
		Error   string `json:"error"`
	} `json:"tried"`
}

// playlog reads the playback log, newest first, once the failures that
// requests have left to be logged are in it.
func (b *browse) playlog(t *testing.T) []failureRow {
	t.Helper()
	waitUntil(t, "the failures are logged", func() bool { return len(b.failing) == 0 })
	var page struct {
		Rows []failureRow `json:"rows"`
	}
	if rec := b.call(t, "GET", "/api/v1/admin/playlog", b.adminToken, local, nil, &page); rec.Code != 200 {
		t.Fatalf("playlog %d", rec.Code)
	}
	return page.Rows
}

// TestABusyServerIsLoggedOnce: a transcode refused for want of a slot is a
// row of the playback log, and a player that asks again every few seconds
// makes no other until ten minutes have passed. Another device's is a row
// of its own. Neither has a time that a median could take.
func TestABusyServerIsLoggedOnce(t *testing.T) {
	b, _ := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	target := "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264"
	_, rest := readStream(t, srv.Listener.Addr().String(), target+"&t="+b.mediaToken(t, b.token), false, 64<<10)
	defer rest()
	pausedStream(t, b, filepath.Join(b.films, longFilm))

	kitchen, attic := b.signInOn(t, "noor", "Kitchen tablet", true), b.signInOn(t, "noor", "Attic tablet", false)
	for range 5 {
		b.busyFor(t, target+"&t="+b.mediaToken(t, kitchen))
	}
	rows := b.playlog(t)
	if len(rows) != 1 {
		t.Fatalf("five refusals made %d rows: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Outcome != "busy" || deref(r.Reason) != "slots" || deref(r.Device) != "Kitchen tablet" || deref(r.Title) != "Long Water" || r.ItemID == nil ||
		r.Mode != "transcode" || r.Tried == nil || r.Error != nil || r.ClientPlaying != nil || r.ServerFirstByte != nil {
		t.Fatalf("the row of a refusal: %+v", r)
	}
	b.busyFor(t, target+"&t="+b.mediaToken(t, attic))
	if rows = b.playlog(t); len(rows) != 2 || deref(rows[0].Device) != "Attic tablet" {
		t.Fatalf("another device's refusal: %+v", rows)
	}
	// Ten minutes on, it is worth saying again. A paused stream would give
	// way by then, so its client is taken to have read a moment ago.
	b.advance(failureEvery)
	for _, st := range b.streams.list() {
		st.waiting.Store(b.now().UnixMilli())
	}
	b.busyFor(t, target+"&t="+b.mediaToken(t, kitchen))
	if rows = b.playlog(t); len(rows) != 3 {
		t.Fatalf("ten minutes later: %+v", rows)
	}
}

// TestManyFailuresAreNotAllLogged: what is remembered of failures, and so
// how many are logged in ten minutes, has a limit.
func TestManyFailuresAreNotAllLogged(t *testing.T) {
	var f loggedFailures
	logged := 0
	for i := range int64(3 * failuresAtOnce) {
		if f.due(failureKey{token: 1, file: i, outcome: "busy"}, 1000+i) {
			logged++
		}
	}
	if logged != failuresAtOnce || len(f.at) != failuresAtOnce {
		t.Fatalf("%d logged, %d remembered", logged, len(f.at))
	}
	if !f.due(failureKey{token: 1, file: 1, outcome: "busy"}, 1000+int64(3*failuresAtOnce)+failureEvery.Milliseconds()) || len(f.at) != 1 {
		t.Fatalf("ten minutes later: %d remembered", len(f.at))
	}
}

// TestAStartThatFailsIsLogged: a start whose ffmpeg stops is a row, with
// what ffmpeg said and no path. A prepare that fails is none: nobody
// pressed Play.
func TestAStartThatFailsIsLogged(t *testing.T) {
	b, _ := newTranscodes(t, 1)
	long := b.fileOf(t, "Long Water")
	if err := os.WriteFile(filepath.Join(b.films, longFilm), []byte("no longer a film"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := "/api/v1/files/" + idStr(long.ID)
	b.call(t, "POST", target+"/prepare", b.token, "", map[string]any{"mode": "transcode", "v": "h264"}, nil)
	if rows := b.playlog(t); len(rows) != 0 {
		t.Fatalf("a prepare that failed: %+v", rows)
	}
	for range 2 {
		if rec := b.call(t, "GET", target+"/transcode.mkv?v=h264&session=one", b.token, "", nil, nil); rec.Code != 500 {
			t.Fatalf("%d", rec.Code)
		}
	}
	rows := b.playlog(t)
	if len(rows) != 1 || rows[0].Outcome != "start_failed" || deref(rows[0].Reason) != "encode_failed" || deref(rows[0].Title) != "Long Water" {
		t.Fatalf("%+v", rows)
	}
	if said := deref(rows[0].Error); !strings.Contains(said, "Long Water (2020).mkv") || strings.Contains(said, b.films) {
		t.Errorf("ffmpeg said %q", said)
	}
	// A stream that copies for a page says so.
	if rec := b.call(t, "GET", target+"/video.mp4?v=copy&session=two", b.token, "", nil, nil); rec.Code != 500 {
		t.Fatalf("a copy: %d", rec.Code)
	}
	if rows = b.playlog(t); len(rows) != 2 || rows[0].Mode != "remux" || rows[0].Outcome != "start_failed" {
		t.Fatalf("a copy's row: %+v", rows)
	}
}

// TestAFallDownTheLadderHasOneRow: a stream that came from a lower rung
// tells that in its start's row, and not in a row beside it, whether its
// report comes while it runs or after; and where no report comes, in a row
// of its own.
func TestAFallDownTheLadderHasOneRow(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	f := b.encoders.(*fakeEncoders)
	f.res, f.device = gpuThatFails, "/dev/null"
	srv := streamServer(b.Handler())
	defer srv.Close()
	film := b.film(t, "Paper Comets").ID
	file := b.fileOf(t, "Paper Comets")
	play := func(session string) {
		t.Helper()
		tr.ClearFailures()
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(file.ID) + "/transcode.mkv?v=h264&session=" + session + "&t=" + b.mediaToken(t, b.token))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil || resp.StatusCode != 200 || resp.Header.Get("X-Runnel-Encoder") != "libx264" {
			t.Fatalf("%d %v %v", resp.StatusCode, resp.Header, err)
		}
	}
	play("quick")
	waitUntil(t, "the fall's row", func() bool { return len(b.playlog(t)) == 1 })
	r := b.playlog(t)[0]
	if r.Outcome != "fell_back" || deref(r.Encoder) != "libx264" || len(r.Tried) != 2 || r.Tried[0].Decode != "hardware" || r.Tried[1].Decode != "software" ||
		r.Tried[0].Encoder != "h264_vaapi" || r.Tried[0].Error == "" || r.ServerFirstByte != nil || r.ClientPlaying != nil {
		t.Fatalf("a fall that no report followed: %+v", r)
	}
	report := func(session string) {
		t.Helper()
		if rec := b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": session, "item_id": film, "file_id": file.ID,
			"position_ms": 0, "state": "playing", "mode": "transcode", "timings": map[string]any{"pressed_to_playing_ms": 900}}, nil); rec.Code != 204 {
			t.Fatalf("report: %d", rec.Code)
		}
	}
	report("quick")
	rows := b.playlog(t)
	if len(rows) != 1 || rows[0].Outcome != "played" || rows[0].ID == r.ID || len(rows[0].Tried) != 2 || deref(rows[0].Encoder) != "libx264" ||
		rows[0].ClientPlaying == nil || rows[0].ServerFirstByte == nil {
		t.Fatalf("once it is reported: %+v", rows)
	}

	// With the report first, the stream's end adds nothing.
	tr.ClearFailures()
	long := b.fileOf(t, "Long Water")
	addr := srv.Listener.Addr().String()
	_, rest := readStream(t, addr, "/api/v1/files/"+idStr(long.ID)+"/transcode.mkv?v=h264&session=slow&t="+b.mediaToken(t, b.token), false, 64<<10)
	film, file = b.film(t, "Long Water").ID, long
	report("slow")
	b.call(t, "DELETE", "/api/v1/admin/sessions/slow", b.adminToken, local, nil, nil)
	rest()
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	time.Sleep(50 * time.Millisecond)
	if rows = b.playlog(t); len(rows) != 2 || rows[0].Outcome != "played" || len(rows[0].Tried) != 2 {
		t.Fatalf("a fall that was reported while it ran: %+v", rows)
	}
}

// TestAPlaybackOfSeveralStreamsHasOneRow: a seek or another track asks for
// another stream of the same session. Whichever of them fell down the ladder,
// the playback has one row: its start's once it is reported, and no row of a
// fall after that.
func TestAPlaybackOfSeveralStreamsHasOneRow(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	f := b.encoders.(*fakeEncoders)
	f.res, f.device = gpuThatFails, "/dev/null"
	srv := streamServer(b.Handler())
	defer srv.Close()
	film := b.film(t, "Paper Comets").ID
	file := b.fileOf(t, "Paper Comets")
	token := b.mediaToken(t, b.token)
	// play plays a stream to its end, which falls unless the rungs that
	// failed are remembered. Each comes long enough after the last for its
	// failure to be worth a row.
	play := func(session string, falls bool) {
		t.Helper()
		b.advance(failureEvery)
		if falls {
			tr.ClearFailures()
		}
		resp, err := http.Get(srv.URL + "/api/v1/files/" + idStr(file.ID) + "/transcode.mkv?v=h264&session=" + session + "&t=" + token)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil || resp.StatusCode != 200 {
			t.Fatalf("%d %v", resp.StatusCode, err)
		}
		waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
		time.Sleep(50 * time.Millisecond) // for its handler to end
	}
	report := func(session, mode string) {
		t.Helper()
		if rec := b.call(t, "POST", "/api/v1/progress", b.token, "", map[string]any{"session": session, "item_id": film, "file_id": file.ID,
			"position_ms": 0, "state": "playing", "mode": mode, "timings": map[string]any{"pressed_to_playing_ms": 900}}, nil); rec.Code != 204 {
			t.Fatalf("report: %d", rec.Code)
		}
	}
	want := func(when string, outcomes ...string) []failureRow {
		t.Helper()
		rows := b.playlog(t)
		got := []string{}
		for _, r := range rows {
			got = append(got, r.Outcome)
		}
		if !slices.Equal(got, outcomes) {
			t.Fatalf("%s: %v, want %v", when, got, outcomes)
		}
		return rows
	}

	play("one", true)
	first := want("the first stream fell", "fell_back")[0]
	play("one", false)
	if r := want("the second did not fall", "fell_back")[0]; r.ID != first.ID {
		t.Errorf("another row: %+v", r)
	}
	play("one", true)
	if r := want("the third fell", "fell_back")[0]; r.ID == first.ID || len(r.Tried) != 2 {
		t.Errorf("the row of two falls: %+v", r)
	}
	play("one", false)
	report("one", "transcode")
	if r := want("it is reported", "played")[0]; len(r.Tried) != 2 || r.Tried[0].Encoder != "h264_vaapi" || r.Tried[0].Error == "" {
		t.Errorf("the start's row: %+v", r)
	}
	play("one", true)
	want("a seek after the report fell", "played")

	// A playback that began with no stream of the server's making.
	report("two", "direct")
	play("two", true)
	want("another track of a file that played as it is", "played", "played")
	// One that fell, and then plays the file as it is.
	play("three", true)
	want("it fell", "fell_back", "played", "played")
	report("three", "direct")
	if r := want("it plays as it is", "played", "played", "played")[0]; r.Mode != "direct" || len(r.Tried) != 2 || r.Encoder != nil {
		t.Errorf("the start's row: %+v", r)
	}
}

// TestAFailureHoldsNothingUp: while something else writes to the database,
// as a scan does for seconds, a start that failed, the end of a stream that
// fell and a refusal reach their clients. A failure that finds too many
// waiting is dropped, and the server's stop waits for the rows of the others.
func TestAFailureHoldsNothingUp(t *testing.T) {
	b, _ := newTranscodes(t, 1)
	f := b.encoders.(*fakeEncoders)
	f.res, f.device = gpuThatFails, "/dev/null"
	srv := streamServer(b.Handler())
	defer srv.Close()
	token, kitchen := b.mediaToken(t, b.token), b.mediaToken(t, b.signInOn(t, "noor", "Kitchen tablet", true))
	address := func(id int64, token string) string {
		return "/api/v1/files/" + idStr(id) + "/transcode.mkv?v=h264&t=" + token
	}
	long, paper, salt := b.fileOf(t, "Long Water"), b.fileOf(t, "Paper Comets"), b.fileOf(t, "The Salt Road")
	if err := os.WriteFile(filepath.Join(b.films, "The Salt Road (2005)/The Salt Road (2005).mkv"), []byte("no longer a film"), 0o644); err != nil {
		t.Fatal(err)
	}
	holding, held := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	defer release()
	go b.db.Write(context.Background(), func(context.Context, *db.Tx) error {
		close(holding)
		<-held
		return nil
	})
	<-holding

	start := time.Now()
	for _, c := range []struct {
		file   int64
		status int
	}{{paper.ID, 200}, {salt.ID, 500}} {
		resp, err := http.Get(srv.URL + address(c.file, token))
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != c.status {
			t.Fatalf("%d %v, want %d", resp.StatusCode, err, c.status)
		}
	}
	_, rest := readStream(t, srv.Listener.Addr().String(), address(long.ID, token), false, 64<<10)
	hangUp := sync.OnceFunc(func() { rest() })
	defer hangUp()
	pausedStream(t, b, filepath.Join(b.films, longFilm))
	b.busyFor(t, address(long.ID, kitchen))
	if took := time.Since(start); took > jsonDeadline/2 {
		t.Fatalf("three answers took %v while the database was written to", took)
	}
	waitUntil(t, "three rows wait", func() bool { return len(b.failing) == 3 })
	for range failuresWaiting - 3 {
		b.failing <- struct{}{}
	}
	b.busyFor(t, address(paper.ID, kitchen))
	if !strings.Contains(b.log.String(), "a playback's failure is not logged: too many wait") {
		t.Errorf("one failure too many: %s", b.log.String())
	}
	for range failuresWaiting - 3 {
		<-b.failing
	}
	hangUp() // it fell too
	waitUntil(t, "its row waits as well", func() bool { return len(b.failing) == 4 })

	stopped := make(chan struct{})
	go func() {
		b.FinishFailures()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("the stop did not wait")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-stopped
	rows, err := b.db.PlayLog(context.Background(), 0, 10)
	got := map[string]int{}
	for _, r := range rows {
		got[r.Outcome]++
	}
	if err != nil || len(rows) != 4 || got[db.PlayFell] != 2 || got[db.PlayFailed] != 1 || got[db.PlayBusy] != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
}

// TestAFailureThatCouldNotBeLogged: one whose row could not be written counts
// as not logged, so the next like it is.
func TestAFailureThatCouldNotBeLogged(t *testing.T) {
	var f loggedFailures
	k := failureKey{file: 7, outcome: db.PlayBusy}
	if !f.due(k, 1) || f.due(k, 2) {
		t.Fatal("one failure is not due once")
	}
	f.forget(k)
	if !f.due(k, 3) {
		t.Error("a failure that was not logged is not due again")
	}
}

// TestAStreamThatDiesIsLogged: a stream whose ffmpeg is killed by something
// other than the server is a row; one that an admin stops is none.
func TestAStreamThatDiesIsLogged(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	defer srv.Close()
	long := b.fileOf(t, "Long Water")
	path := filepath.Join(b.films, longFilm)
	start := func(session string) func() error {
		_, rest := readStream(t, srv.Listener.Addr().String(), "/api/v1/files/"+idStr(long.ID)+"/transcode.mkv?v=h264&session="+session+"&t="+b.mediaToken(t, b.token), false, 64<<10)
		pausedStream(t, b, path)
		return rest
	}
	rest := start("stopped")
	b.call(t, "DELETE", "/api/v1/admin/sessions/stopped", b.adminToken, local, nil, nil)
	rest()
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })

	rest = start("killed")
	if err := syscall.Kill(pidOf(t, path), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	rest()
	waitUntil(t, "the row", func() bool { return len(b.playlog(t)) > 0 })
	rows := b.playlog(t)
	if len(rows) != 1 || rows[0].Outcome != "died" || deref(rows[0].Reason) != "failed" || deref(rows[0].Error) != "signal: killed" ||
		deref(rows[0].Encoder) != "libx264" || len(rows[0].Tried) != 0 || rows[0].ServerFirstByte != nil {
		t.Fatalf("%+v", rows)
	}
}
