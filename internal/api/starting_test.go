// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/play"
)

// slowStart holds one transcode's start back until its context ends, with
// its ffmpeg running and its slot held, as one that has not given its first
// output yet.
type slowStart struct {
	Transcodes
	next    atomic.Bool
	waiting chan struct{}
}

func (s *slowStart) Start(ctx context.Context, src play.Source, t play.Target) (*play.Child, error) {
	c, err := s.Transcodes.Start(ctx, src, t)
	if err != nil || !s.next.CompareAndSwap(true, false) {
		return c, err
	}
	s.waiting <- struct{}{}
	<-ctx.Done()
	c.Stop()
	return nil, ctx.Err()
}

// TestADevicesNextRequestEndsItsStartingOne: a device that asks again, as
// on two seeks one after the other, while its first transcode has yet to
// give its first output, takes its slot: the first is answered busy and the
// second plays. Another device's request does not.
func TestADevicesNextRequestEndsItsStartingOne(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	slow := &slowStart{Transcodes: tr, waiting: make(chan struct{})}
	b.transcodes = slow
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)
	long := b.fileOf(t, "Long Water")
	noor := b.signInOn(t, "noor", "Bedroom TV", true)
	target := func(token, query string) string {
		return srv.URL + "/api/v1/files/" + idStr(long.ID) + "/transcode.mkv?v=h264&t=" + b.mediaToken(t, token) + query
	}
	get := func(url string) (int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, err = io.ReadFull(resp.Body, make([]byte, 1))
		return resp.StatusCode, err
	}
	first := make(chan int, 1)
	firstURL, otherURL, secondURL := target(b.token, "&start_ms=5000"), target(noor, ""), target(b.token, "&start_ms=20000")
	slow.next.Store(true)
	go func() {
		status, _ := get(firstURL)
		first <- status
	}()
	<-slow.waiting

	if status, err := get(otherURL); status != 503 {
		t.Fatalf("another device while the first starts: %d %v", status, err)
	}
	if status, err := get(secondURL); status != 200 || err != nil {
		t.Fatalf("the device's next request: %d %v", status, err)
	}
	if status := within(t, 10*time.Second, "the first request's answer", func() int { return <-first }); status != 503 {
		t.Errorf("the request that was left: %d", status)
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
}

// panics is a transcoder whose warm-up start never returns.
type panics struct{ Transcodes }

func (panics) Warm(context.Context, play.Source, play.Target, int) (*play.Warm, error) {
	panic("a start that does not return")
}

// TestAWarmUpThatDoesNotReturnIsCleanedUp: whatever ends a warm-up's start,
// the warm-up leaves the list, so that another device's is not refused for
// good.
func TestAWarmUpThatDoesNotReturnIsCleanedUp(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	long := b.fileOf(t, "Long Water")
	noor := b.signInOn(t, "noor", "Bedroom TV", true)
	body := map[string]any{"mode": "transcode", "v": "h264"}
	b.transcodes = panics{tr}
	if got := b.prepareTranscode(t, b.token, long.ID, body); got.status != 500 {
		t.Fatalf("the warm-up that panics: %+v", got)
	}
	b.transcodes = tr
	if got := b.prepareTranscode(t, noor, long.ID, body); got.status != 200 {
		t.Errorf("another device's warm-up afterwards: %+v", got)
	}
}
