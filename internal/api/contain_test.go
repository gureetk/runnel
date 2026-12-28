// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/contain"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
	"github.com/gureetk/runnel/internal/tasks"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// TestLinksOutOfALibraryFolder: a link in a library that leads to a file
// outside it is neither scanned nor served, unless links are followed, and
// one that leads into the data directory is neither, whatever the setting
// (D78). What the database already knows is checked again when it is
// served, so a link that was allowed once, or that was put there after a
// scan, serves nothing.
func TestLinksOutOfALibraryFolder(t *testing.T) {
	b := newBrowse(t)
	dataDir := filepath.Dir(b.path)
	elsewhere := t.TempDir()
	secret := []byte("1\n00:00:00,500 --> 00:00:02,000\nA line from a folder that is not a library\n")
	os.WriteFile(filepath.Join(elsewhere, "notes.srt"), secret, 0o644)
	tm.Make(t, filepath.Join(elsewhere, "kept.mkv"), tm.Join(tm.Video("1"), tm.Tone("440", "1"),
		[]string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac"})...)
	film, _ := os.ReadFile(filepath.Join(elsewhere, "kept.mkv"))
	tm.Settle(t, elsewhere)

	os.WriteFile(filepath.Join(dataDir, "a-token"), []byte("rn_invented"), 0o600)
	dir := filepath.Join(b.films, "Paper Comets (2019)")
	for target, name := range map[string]string{
		filepath.Join(elsewhere, "notes.srt"): "Paper Comets (2019).en.srt", // out of the folder
		b.path:                                "Paper Comets (2019).de.srt", // the database itself
		filepath.Join(dataDir, "a-token"):     "Paper Comets (2019).fr.srt", // another file of the data directory
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(elsewhere, "kept.mkv"), filepath.Join(b.films, "Linked Film (2018).mkv")); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	_, ffprobe := tm.Tools(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := scan.New(b.db, logger)
	q := tasks.New(b.db, tasks.NewGate(), logger)
	q.Register(scan.NewProbes(b.db, probe.New(ffprobe, 2), logger).Kind())
	s.Built = func(ctx context.Context, id int64, scope db.Scope, _ db.Allowed) error {
		_, err := library.BuildIn(ctx, b.db, id, scope, 2)
		return err
	}
	scanFilms := func() (message string) {
		t.Helper()
		lib, _ := b.db.Library(ctx, 1, db.AllAccess())
		results, err := s.ScanLibrary(ctx, lib)
		if err != nil {
			t.Fatal(err)
		}
		if err := q.Drain(ctx); err != nil {
			t.Fatal(err)
		}
		return results[0].Error
	}
	get := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", target, nil)
		rec := httptest.NewRecorder()
		b.Handler().ServeHTTP(rec, req)
		return rec
	}
	subtitles := func() []subtitleLine {
		f := b.fileOf(t, "Paper Comets")
		var out []subtitleLine
		for _, s := range f.Subtitles {
			out = append(out, subtitleLine{lang: *s.Lang, id: *s.ExternalID, file: f.ID})
		}
		return out
	}
	hasLinkedFilm := func() bool {
		var page itemsPage
		b.call(t, "GET", "/api/v1/items?library=1", b.token, "", nil, &page)
		for _, c := range page.Items {
			if c.Title == "Linked Film" {
				return true
			}
		}
		return false
	}

	// Not followed, the default: nothing of them is known.
	b.db.Links = contain.New(false, dataDir)
	msg := scanFilms()
	if len(subtitles()) != 0 || hasLinkedFilm() {
		t.Fatalf("a link out of the folder is in the library: %+v, film %v", subtitles(), hasLinkedFilm())
	}
	if !strings.Contains(msg, "4 links were not followed") || !strings.Contains(msg, "RUNNEL_FOLLOW_LINKS") {
		t.Errorf("the scan does not say what it left out, or how to follow it: %q", msg)
	}

	// Followed: the one out of the folder is there, and serves the file it
	// leads to. The two into the data directory are not.
	b.db.Links = contain.New(true, dataDir)
	msg = scanFilms()
	subs := subtitles()
	if len(subs) != 1 || subs[0].lang != "eng" || !hasLinkedFilm() {
		t.Fatalf("following links: %+v, film %v", subs, hasLinkedFilm())
	}
	if !strings.Contains(msg, "2 links were not followed") || !strings.Contains(msg, "data directory") {
		t.Errorf("the scan does not say what it left out: %q", msg)
	}
	track := "/api/v1/files/" + idStr(subs[0].file) + "/external/" + idStr(subs[0].id) + "?t=" + b.mediaToken(t, b.token)
	if rec := get(track); rec.Code != 200 || rec.Body.String() != string(secret) {
		t.Fatalf("a followed link: %d %q", rec.Code, rec.Body.String())
	}
	linked := b.fileOf(t, "Linked Film")
	raw := "/api/v1/files/" + idStr(linked.ID) + "/raw?t=" + b.mediaToken(t, b.token)
	if rec := get(raw); rec.Code != 200 || rec.Body.String() != string(film) {
		t.Fatalf("a followed link to a video: %d %q", rec.Code, rec.Body.String())
	}

	// Not followed again, before any scan: the rows are still there, and
	// what they lead to is not served.
	b.db.Links = contain.New(false, dataDir)
	if rec := get(track); rec.Code != 404 || strings.Contains(rec.Body.String(), "A line from") {
		t.Fatalf("a link served after the setting was turned off: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(raw); rec.Code != 404 || strings.Contains(rec.Body.String(), "kept elsewhere") {
		t.Fatalf("a link to a video served after the setting was turned off: %d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(b.log.String(), "the link leads out of the library folder") {
		t.Errorf("the refusal is not in the log:\n%s", b.log.String())
	}

	// A link put in the place of a file that is known: the same.
	b.db.Links = contain.New(true, dataDir)
	scanFilms()
	own := filepath.Join(b.films, "Paper Comets (2019)", "Paper Comets (2019).mkv")
	file := b.fileOf(t, "Paper Comets")
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b.path, own); err != nil {
		t.Fatal(err)
	}
	rawOwn := "/api/v1/files/" + idStr(file.ID) + "/raw?t=" + b.mediaToken(t, b.token)
	if rec := get(rawOwn); rec.Code != 404 || strings.HasPrefix(rec.Body.String(), "SQLite format") {
		t.Fatalf("a video replaced with a link to the database: %d, %d bytes", rec.Code, rec.Body.Len())
	}
}

type subtitleLine struct {
	lang string
	id   int64
	file int64
}
