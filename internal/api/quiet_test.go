// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"net/http/httptest"
	"testing"
	"time"
)

// TestMemoryIsHandedBackAfterAQuiet: once requests have been answered and
// none follows, the memory is handed back, once; a health check does not
// count as a request (docs/02-architecture.md, section 8).
func TestMemoryIsHandedBackAfterAQuiet(t *testing.T) {
	b := newBrowse(t)
	freed := make(chan struct{}, 8)
	b.quiet.after = 50 * time.Millisecond
	b.quiet.free = func() { freed <- struct{}{} }
	ask := func(path string) {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+b.token)
		b.Handler().ServeHTTP(httptest.NewRecorder(), req)
	}
	after := func(d time.Duration) bool {
		select {
		case <-freed:
			return true
		case <-time.After(d):
			return false
		}
	}
	ask(healthPath)
	if after(200 * time.Millisecond) {
		t.Fatal("handed back after a health check alone")
	}
	// One request being answered holds it off, however long it takes.
	held := b.quiet.asked()
	ask("/api/v1/items?library=1")
	if after(200 * time.Millisecond) {
		t.Fatal("handed back while a request was being answered")
	}
	held()
	if !after(10 * time.Second) {
		t.Fatal("not handed back once quiet")
	}
	if after(200 * time.Millisecond) {
		t.Fatal("handed back twice for one quiet")
	}
}
