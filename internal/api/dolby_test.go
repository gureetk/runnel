// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/play"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// TestDolbyVisionThatCannotBeMapped: a video of Dolby Vision profile 5 is
// sent as it is, and copied for a page, and is not re-encoded: the stream,
// its prepare and a page's stream answer 409 with a reason of its own, and
// nothing is logged as a failure. One with an HDR10 base layer is encoded.
// The file's answer says the facts behind hdr (D117).
func TestDolbyVisionThatCannotBeMapped(t *testing.T) {
	b := newBrowse(t)
	ffmpeg, _ := tm.Tools(t)
	if !tm.HasEncoder(t, "libx265") || !tm.HasEncoder(t, "libx264") {
		t.Skip("this ffmpeg has no libx265 or no libx264")
	}
	films := []struct {
		name            string
		profile, compat int
	}{{"Glass Orchard", 5, 0}, {"Tin Meadow", 8, 1}, {"Plain Meadow", 0, 0}}
	for _, f := range films {
		p := filepath.Join(b.films, f.name+" (2023)", f.name+" (2023).mp4")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		tm.Make(t, p, tm.Join(tm.Video("2"), tm.PQ(), []string{"-tag:v", "hvc1"})...)
		if f.profile != 0 {
			tm.AddDolbyVision(t, p, f.profile, f.compat)
		}
	}
	b.scanFilms(t)
	enc := &fakeEncoders{res: softwareH264}
	b.encoders = enc
	tr := play.NewTranscoder(play.TranscoderConfig{FFmpeg: ffmpeg, Slots: 1, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, enc)
	t.Cleanup(tr.Close)
	b.transcodes = tr
	srv := streamServer(b.Handler())
	defer srv.Close()

	facts := func(id int64) string {
		t.Helper()
		var f struct {
			Video map[string]json.RawMessage `json:"video"`
		}
		b.call(t, "GET", "/api/v1/files/"+idStr(id), b.token, "", nil, &f)
		var out []string
		for _, k := range []string{"hdr", "transfer", "dv_profile", "dv_compat", "hdr10plus"} {
			out = append(out, string(f.Video[k]))
		}
		return strings.Join(out, " ")
	}
	five, eight, plain := b.fileOf(t, "Glass Orchard").ID, b.fileOf(t, "Tin Meadow").ID, b.fileOf(t, "Plain Meadow").ID
	for id, want := range map[int64]string{five: `"dv" "pq" 5 0 false`, eight: `"dv" "pq" 8 1 false`, plain: `"hdr10" "pq" null null false`} {
		if got := facts(id); got != want {
			t.Errorf("file %d: %s, want %s", id, got, want)
		}
	}

	base := "/api/v1/files/" + idStr(five)
	for _, c := range []struct {
		method, target string
		body           any
	}{
		{"GET", base + "/transcode.mkv?v=h264", nil},
		{"HEAD", base + "/transcode.mkv?v=h264", nil},
		{"GET", base + "/video.mp4?v=h264&max_h=1080&session=s", nil},
		{"POST", base + "/prepare", map[string]any{"mode": "transcode", "v": "h264"}},
		{"POST", base + "/prepare", map[string]any{"mode": "transcode", "v": "h264", "container": "mp4"}},
	} {
		var got struct {
			apiError
			Reason    string          `json:"reason"`
			Supported json.RawMessage `json:"supported"`
			MaxH      *int            `json:"max_h"`
		}
		rec := b.call(t, c.method, c.target, b.token, "", c.body, nil)
		if rec.Code != 409 {
			t.Fatalf("%s %s: %d %s", c.method, c.target, rec.Code, rec.Body)
		}
		if c.method == "HEAD" {
			continue
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error.Code != "unsupported" || got.Reason != "dolby_vision" ||
			!strings.Contains(got.Error.Message, "profile 5") || got.Supported == nil || got.MaxH != nil {
			t.Errorf("%s %s: %s", c.method, c.target, rec.Body)
		}
	}
	if rows := b.playlog(t); len(rows) != 0 || tr.Running() != 0 {
		t.Errorf("a refusal is no failure: %+v, running %d", rows, tr.Running())
	}

	// As it is, it is refused to nobody.
	if rec := b.call(t, "GET", base+"/raw", b.token, "", nil, nil); rec.Code != 200 {
		t.Errorf("raw: %d", rec.Code)
	}
	if rec := b.call(t, "POST", base+"/prepare", b.token, "", map[string]any{"mode": "direct"}, nil); rec.Code != 204 {
		t.Errorf("a direct prepare: %d", rec.Code)
	}
	if rec := b.call(t, "GET", base+"/video.mp4?v=copy", b.token, "", nil, nil); rec.Code != 200 || rec.Body.Len() == 0 {
		t.Errorf("a page's copy: %d", rec.Code)
	}

	var out struct {
		Streams []struct {
			Codec    string `json:"codec_name"`
			Transfer string `json:"color_transfer"`
		} `json:"streams"`
	}
	ffprobed(t, b.transcodeAll(t, srv.URL, eight, "v=h264"), &out, "-show_streams")
	if len(out.Streams) != 1 || out.Streams[0].Codec != "h264" || out.Streams[0].Transfer != "smpte2084" {
		t.Errorf("profile 8 re-encoded: %+v", out)
	}
}

// TestWhichDolbyVisionIsUnmapped: a compatibility of 0 says that the base
// layer is no picture only for a profile that always gives the field. A
// record too short to hold it reads as 0 too.
func TestWhichDolbyVisionIsUnmapped(t *testing.T) {
	for _, c := range []struct {
		profile, compat int
		want            bool
	}{{5, 0, true}, {5, 1, true}, {10, 0, true}, {20, 0, true}, {10, 1, false}, {10, 4, false}, {8, 1, false}, {8, 2, false},
		{8, 4, false}, {8, 0, false}, {7, 6, false}, {7, 0, false}, {4, 0, false}, {9, 2, false}} {
		if got := (&model.DolbyVision{Profile: c.profile, Compat: c.compat}).Unmapped(); got != c.want {
			t.Errorf("profile %d, compatibility %d: %v", c.profile, c.compat, got)
		}
	}
	if (*model.DolbyVision)(nil).Unmapped() {
		t.Error("no Dolby Vision")
	}
}
