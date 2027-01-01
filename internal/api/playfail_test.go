// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

// playlog reads the playback log, newest first.
func (b *browse) playlog(t *testing.T) []failureRow {
	t.Helper()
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
