// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"context"
	"errors"
	"testing"
)

// TestALargeFileAfterASmallOneOfItsKind: a GPU whose encoder passed its
// check fails for a kind of source. A small file teaches the failure memory
// that both ways through the GPU fail, since software worked. A file of the
// same kind above 1080p has no software on its ladder, and both others are
// remembered: something is still tried, and the request is answered with
// what ffmpeg said.
func TestALargeFileAfterASmallOneOfItsKind(t *testing.T) {
	for v, encoder := range map[string]string{"vp9": "libvpx-vp9", "av1": "libsvtav1"} {
		t.Run(v, func(t *testing.T) {
			small := film(t)
			small.Width, small.Height = 320, 180
			large := small
			large.Width, large.Height = 3840, 2160
			tr, _ := newTranscoder(t, caps{device: "/dev/dri/no-such-device", rows: []Row{
				{V: v, Depth: 8, How: "hardware", Encoder: v + "_vaapi", Works: true},
				{V: v, Depth: 8, How: "software", Encoder: encoder, Works: true}}}, 1)
			tg := Target{V: v, Depth: 8, Audio: AllAudio, Subs: true}
			c, err := tr.Start(context.Background(), small, tg)
			if err != nil {
				t.Fatal(err)
			}
			c.Stop()
			if n := len(tr.Failures()); n != 2 {
				t.Fatalf("%d ways remembered as failed", n)
			}
			var failed *FailedError
			if _, err := tr.Start(context.Background(), large, tg); !errors.As(err, &failed) {
				t.Fatalf("the large file: %v", err)
			}
			if tr.Running() != 0 {
				t.Errorf("%d places held", tr.Running())
			}
		})
	}
}
