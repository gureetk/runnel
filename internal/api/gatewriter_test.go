// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// The playback gate is held from a file's request until its first byte has
// gone out. An answer that is no file, a range past the end or a 304, is
// not a start.
func TestGateWriterCountsOnlyAFilesBytes(t *testing.T) {
	for status, counts := range map[int]bool{0: true, 200: true, 206: true, 304: false, 404: false, 416: false, 503: false} {
		calls := 0
		w := &gateWriter{ResponseWriter: httptest.NewRecorder(), first: func() { calls++ }}
		if status != 0 {
			w.WriteHeader(status)
		}
		w.Write([]byte("bytes"))
		w.Write([]byte("more"))
		if want := map[bool]int{true: 1, false: 0}[counts]; calls != want {
			t.Errorf("status %d: first called %d times, want %d", status, calls, want)
		}
	}
}

// A request for a range past the end of the file holds the gate for no
// longer than the request.
func TestARangePastTheEndHoldsNoGate(t *testing.T) {
	b := newBrowse(t)
	g := &countGate{}
	b.Server.gate = g
	b.Server.firstByteHold = 300 * time.Millisecond
	f := b.fileOf(t, "Paper Comets")
	url := "/api/v1/files/" + strconv.FormatInt(f.ID, 10) + "/raw?t=" + b.mediaToken(t, b.token)
	get := func(rng string) int {
		req := httptest.NewRequest("GET", url, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		rec := httptest.NewRecorder()
		b.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := get("bytes=999999999-"); code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("a range past the end: %d", code)
	}
	if g.held() != 0 {
		t.Errorf("the gate is held %d times after a request that was refused", g.held())
	}
	// A range that is served holds it, for firstByteHold after the first byte.
	if code := get("bytes=0-99"); code != http.StatusPartialContent {
		t.Fatalf("a range: %d", code)
	}
	if g.held() != 1 {
		t.Errorf("the gate is held %d times right after a file's bytes went out, want once", g.held())
	}
	waitUntil(t, "the playback lets the gate go", func() bool { return g.held() == 0 })
}
