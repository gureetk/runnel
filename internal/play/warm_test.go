// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"bytes"
	"context"
	"syscall"
	"testing"
	"time"
)

// TestAWarmUpHoldsThenHandsOver: the warm-up reads up to its limit and
// stops, so that ffmpeg waits; claimed, it gives what it held first, then
// the rest of the stream, as a transcode without it would have.
func TestAWarmUpHoldsThenHandsOver(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	var plain bytes.Buffer
	c, err := tr.Start(context.Background(), src, h264)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Relay(&plain, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	c.Stop()

	const limit = 96 << 10
	w, err := tr.Warm(context.Background(), src, h264, limit)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Running() != 1 {
		t.Fatalf("a warm-up takes a slot: running %d", tr.Running())
	}
	deadline := time.Now().Add(10 * time.Second)
	for !w.Held() {
		if time.Now().After(deadline) {
			t.Fatalf("not held after 10 s: %d bytes", w.Buffered())
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if n := w.Buffered(); n < limit || n > limit+readSize {
		t.Fatalf("held %d bytes for a limit of %d", n, limit)
	}
	held := w.Buffered()
	if gone(w.Child().PID()) {
		t.Fatal("ffmpeg ended while held")
	}
	claimed := w.Claim()
	var out bytes.Buffer
	if err := claimed.Relay(&out, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	claimed.Stop()
	// Matroska's segment id is random, so the bytes differ from a plain
	// stream's; the length does not, beyond a little.
	if out.Len() < held || !bytes.HasPrefix(out.Bytes(), []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		t.Fatalf("the claimed stream: %d bytes, %d held", out.Len(), held)
	}
	if d := out.Len() - plain.Len(); d < -4096 || d > 4096 {
		t.Errorf("the claimed stream is %d bytes, a plain one %d", out.Len(), plain.Len())
	}
	if tr.Running() != 0 {
		t.Errorf("running %d after the stream", tr.Running())
	}

	// Stopped before it is claimed: ffmpeg goes, and the slot with it.
	w, err = tr.Warm(context.Background(), src, h264, limit)
	if err != nil {
		t.Fatal(err)
	}
	pid := w.Child().PID()
	w.Stop()
	if !gone(pid) || tr.Running() != 0 {
		t.Errorf("after Stop: ffmpeg gone %v, running %d", gone(pid), tr.Running())
	}
}

// TestAWarmUpWhoseFFmpegIsGoneHoldsNoSlot: a warm-up's ffmpeg that exits
// before the warm-up is claimed, killed or done with all there is to write,
// gives its slot up at once, and what it wrote stays to be claimed
// (docs/05-playback.md, section 4.4).
func TestAWarmUpWhoseFFmpegIsGoneHoldsNoSlot(t *testing.T) {
	src := film(t)
	tr, _ := newTranscoder(t, softwareOnly, 1)
	free := func(what string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for tr.Running() != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("%s: the slot is still held", what)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	const limit = 96 << 10
	w, err := tr.Warm(context.Background(), src, h264, limit)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(w.Child().PID(), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	free("killed")
	if !w.Child().Slotless() {
		t.Error("a killed warm-up's child is not marked")
	}
	if w.Stop() {
		t.Error("Stop says a killed warm-up held a slot")
	}

	// One that writes all it has into its buffer, and ends.
	short := h264
	short.MaxH, short.StartMS = 90, 18000
	w, err = tr.Warm(context.Background(), src, short, WarmBuffer)
	if err != nil {
		t.Fatal(err)
	}
	free("ended")
	var out bytes.Buffer
	claimed := w.Claim()
	if err := claimed.Relay(&out, func() error { return nil }); err != nil {
		t.Fatalf("claiming a warm-up that had ended: %v", err)
	}
	claimed.Stop()
	if out.Len() == 0 || tr.Running() != 0 {
		t.Errorf("%d bytes, running %d", out.Len(), tr.Running())
	}

	// A claimed one keeps its slot until it is stopped.
	w, err = tr.Warm(context.Background(), src, h264, limit)
	if err != nil {
		t.Fatal(err)
	}
	claimed = w.Claim()
	if tr.Running() != 1 || claimed.Slotless() {
		t.Errorf("claimed: running %d, slotless %v", tr.Running(), claimed.Slotless())
	}
	claimed.Stop()
	free("stopped")
}
