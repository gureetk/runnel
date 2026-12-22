// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// withProbes probes the files a scan finds, and tells the artwork of each,
// as serve.go wires it.
func (e *env) withProbes() {
	_, ffprobe := tm.Tools(e.t)
	p := scan.NewProbes(e.db, probe.New(ffprobe, 2), e.art.log)
	p.Probed = e.art.Probed
	e.q.Register(p.Kind())
}

// clip makes a video file of seconds length and the given size, or a file
// of sound alone with w 0.
func (e *env) clip(rel string, w, h int, seconds string) {
	p := filepath.Join(e.root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if w == 0 {
		tm.Make(e.t, p, tm.Join(tm.Tone("440", seconds), []string{"-c:a", "aac"})...)
		return
	}
	tm.Make(e.t, p, "-f", "lavfi", "-i", "testsrc2=size="+strconv.Itoa(w)+"x"+strconv.Itoa(h)+":rate=25:duration="+seconds,
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p")
}

// TestVideoFrames: a home video without a local thumb shows a frame of its
// file, taken once its file is probed, scaled as a thumb; a local thumb
// comes first; a frame whose files went, or whose file changed, is taken
// again; one of sound alone has none; D53's drop keeps frames (D49; 06 §8;
// 01 §6, criterion 12).
func TestVideoFrames(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "videos")
	e.withProbes()
	e.clip("2019/Lake Day.mp4", 640, 360, "4")
	e.clip("2019/Pier.mp4", 640, 360, "2")
	e.image("2019/Pier-thumb.jpg", 400, 300)
	e.clip("Birdsong.mkv", 0, 0, "2")
	e.scan()

	ims := e.images()
	lake := ims["Lake Day/thumb"]
	if lake.Key == "" || !slices.Equal(lake.W, []int{440, 640}) || lake.Aspect == nil || *lake.Aspect < 1.77 || *lake.Aspect > 1.78 || lake.Color == nil {
		t.Fatalf("a video's frame: %+v", lake)
	}
	if pier := ims["Pier/thumb"]; pier.Key == "" || pier.Aspect == nil || *pier.Aspect != 4.0/3 {
		t.Errorf("a local thumb comes first: %+v", pier)
	}
	if bird, ok := ims["Birdsong/thumb"]; ok {
		t.Errorf("a file of sound alone has a frame: %+v", bird)
	}
	for _, w := range lake.W {
		if _, err := os.Stat(e.art.Path(lake.Key, "thumb", w)); err != nil {
			t.Errorf("the frame's file of width %d: %v", w, err)
		}
	}

	// A second scan takes nothing again.
	e.scan()
	if got := e.images()["Lake Day/thumb"]; got.Key != lake.Key {
		t.Errorf("the frame after a second scan: %+v", got)
	}
	if n, err := e.db.CountTasks(ctx, "image", "queued", "running"); err != nil || n != 0 {
		t.Errorf("%d image tasks after a second scan: %v", n, err)
	}

	// Its files gone, the next scan takes it again.
	for _, w := range lake.W {
		os.Remove(e.art.Path(lake.Key, "thumb", w))
	}
	e.scan()
	if _, err := os.Stat(e.art.Path(lake.Key, "thumb", 440)); err != nil {
		t.Errorf("the frame was not taken again: %v", err)
	}

	// D53's drop of what a provider gave keeps it.
	if _, err := e.db.DropStale(ctx, time.Now().Add(24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if got := e.images()["Lake Day/thumb"]; got.Key != lake.Key {
		t.Errorf("after D53's drop: %+v", got)
	}

	// A new file in its place is probed again, and takes a frame of its
	// own; the old one's files go.
	e.clip("2019/Lake Day.mp4", 320, 240, "3")
	e.scan()
	now := e.images()["Lake Day/thumb"]
	if now.Key == "" || now.Key == lake.Key || !slices.Equal(now.W, []int{320}) {
		t.Errorf("the frame of a new file: %+v", now)
	}
	if _, err := os.Stat(e.art.Path(lake.Key, "thumb", 440)); !os.IsNotExist(err) {
		t.Errorf("the old frame's file: %v", err)
	}

	// A local thumb put beside it later takes its place.
	e.image("2019/Lake Day-thumb.jpg", 400, 300)
	e.scan()
	if got := e.images()["Lake Day/thumb"]; got.Key == now.Key || got.Aspect == nil || *got.Aspect != 4.0/3 {
		t.Errorf("a local thumb after the frame: %+v", got)
	}
}

// TestFrameOfAShortClip: a video of one frame, or of a few, has none a
// tenth of the way in, and shows its first (06 §8).
func TestFrameOfAShortClip(t *testing.T) {
	e := newEnv(t, "videos")
	e.withProbes()
	e.clip("Spark.mp4", 320, 240, "0.04")
	e.clip("Flicker.mp4", 320, 240, "0.08")
	e.scan()
	ims := e.images()
	for _, name := range []string{"Spark", "Flicker"} {
		if im := ims[name+"/thumb"]; im.Key == "" || !slices.Equal(im.W, []int{320}) {
			t.Errorf("%s: %+v, want a frame", name, im)
		}
	}
}

// TestFrameIsNotTheCover: a video that carries a cover picture shows a
// frame of its video, not the cover (06 §8).
func TestFrameIsNotTheCover(t *testing.T) {
	e := newEnv(t, "videos")
	e.withProbes()
	work := t.TempDir()
	plain, cover := filepath.Join(work, "plain.mp4"), filepath.Join(work, "cover.png")
	tm.Make(t, plain, "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=2", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p")
	tm.Make(t, cover, "-f", "lavfi", "-i", "color=c=red:size=300x300", "-frames:v", "1")
	p := filepath.Join(e.root, "Covered.mp4")
	tm.Make(t, p, "-i", plain, "-i", cover, "-map", "0", "-map", "1", "-c", "copy", "-disposition:v:1", "attached_pic")
	e.scan()
	if im := e.images()["Covered/thumb"]; im.Key == "" || im.Aspect == nil || *im.Aspect < 1.77 || *im.Aspect > 1.78 {
		t.Errorf("the frame: %+v, want one of the video's 16:9", im)
	}
}
