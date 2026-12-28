// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// scanFoldersOf is scanFolders for the folder number root of a library of
// several.
func (e *env) scanFoldersOf(root int, folders ...string) {
	e.t.Helper()
	lib, _ := e.db.Library(context.Background(), e.lib.ID, db.AllAccess())
	if err := e.s.ScanFolders(context.Background(), lib, map[int64][]string{lib.Roots[root].ID: folders}); err != nil {
		e.t.Fatal(err)
	}
}

// TestABuildOfSomeFoldersOfHomeVideos holds a partial build in a library of
// home videos to what the build of the whole library makes: after each
// scan the env's hook builds the whole library and fails if that finds
// anything left to change (docs/06-library-and-metadata.md, section 5).
func TestABuildOfSomeFoldersOfHomeVideos(t *testing.T) {
	e := newEnv(t, "videos")
	e.put("Trip 2019/Day 1.mp4")
	e.put("Trip 2019/Day 2.mp4")
	e.put("Trip 2019/Beach/Clip.mp4")
	e.put("Birthday.mp4")
	e.put("Garden/Spring.mp4")
	e.scan()
	e.fingerprint()
	if n := len(titled(e.items(), "video")); n != 5 {
		t.Fatalf("%d videos, want 5", n)
	}

	e.put("Trip 2019/Day 3.mp4")
	e.scanFolders("Trip 2019")
	e.remove("Garden/Spring.mp4")
	e.scanFolders("Garden")
	e.move("Birthday.mp4", "Garden/Birthday.mp4")
	e.scan()
	e.fingerprint()
	e.put("Trip 2019/Beach/Sunset.mp4")
	e.scanFolders("Trip 2019/Beach")
	// A folder that is gone is seen by a scan of the folder it was in, here
	// the root, and its videos are missing, not gone: they have 30 days.
	e.remove("Trip 2019")
	e.scan()
	if n := len(titled(e.items(), "video")); n != 7 {
		t.Fatalf("%d videos after the trip went, want the same 7, unavailable", n)
	}
}

// TestABuildOfSomeFoldersOfAFilmsLibraryOfTwoFolders is the same for a
// films library of two folders: a film with a version in each, a file that
// moves from one folder to the other, and a folder that goes.
func TestABuildOfSomeFoldersOfAFilmsLibraryOfTwoFolders(t *testing.T) {
	e := newEnvRoots(t, "movies", 2)
	a, b := e.roots[0], e.roots[1]
	e.putIn(a, "Alpha (2020)/Alpha (2020).mkv")
	e.putIn(a, "Twin (2021)/Twin (2021).mkv")
	e.putIn(b, "Twin (2021)/Twin (2021) - 720p.mkv")
	e.putIn(b, "Beta (2019)/Beta (2019).mkv")
	e.scan()
	e.fingerprint()
	films := func() (n int) {
		for _, it := range e.items() {
			if it.Type == "movie" && it.GoneSince == 0 {
				n++
			}
		}
		return n
	}
	if n := films(); n != 4 {
		t.Fatalf("%d films, want 4: a film's folder in each of two folders is two films", n)
	}

	// A new film in the second folder, which only a scan of that folder
	// sees.
	e.putIn(b, "Gamma (2018)/Gamma (2018).mkv")
	e.scanFoldersOf(1, "Gamma (2018)")
	if n := films(); n != 5 {
		t.Fatalf("%d films after a new one in the second folder, want 5", n)
	}

	// Beta moves to the first folder.
	if err := os.MkdirAll(filepath.Join(a, "Beta (2019)"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(b, "Beta (2019)", "Beta (2019).mkv"), filepath.Join(a, "Beta (2019)", "Beta (2019).mkv")); err != nil {
		t.Fatal(err)
	}
	e.scan()
	e.fingerprint()
	if n := films(); n != 5 {
		t.Fatalf("%d films after one moved between the folders, want 5", n)
	}

	// Twin's folder in the second root goes, and the scan of that root is
	// of the root: its film is missing, not gone.
	if err := os.RemoveAll(filepath.Join(b, "Twin (2021)")); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if n := films(); n != 5 {
		t.Fatalf("%d films after a folder went, want 5, one of them unavailable", n)
	}
}

// TestABuildOfSomeFoldersOfASeriesOfTwoFolders: a series whose seasons are in
// different folders of a shows library.
func TestABuildOfSomeFoldersOfASeriesOfTwoFolders(t *testing.T) {
	e := newEnvRoots(t, "shows", 2)
	a, b := e.roots[0], e.roots[1]
	e.putIn(a, "Glass Harbor (2020)/Season 01/Glass Harbor - S01E01.mkv")
	e.putIn(b, "Glass Harbor (2020)/Season 02/Glass Harbor - S02E01.mkv")
	e.putIn(b, "Quiet Station (2012)/Season 01/Quiet Station - S01E01.mkv")
	e.scan()
	e.fingerprint()
	episodes := func() (n int) {
		for _, it := range e.items() {
			if it.Type == "episode" && it.GoneSince == 0 {
				n++
			}
		}
		return n
	}
	if n := episodes(); n != 3 {
		t.Fatalf("%d episodes, want 3", n)
	}
	e.putIn(b, "Glass Harbor (2020)/Season 02/Glass Harbor - S02E02.mkv")
	e.scanFoldersOf(1, "Glass Harbor (2020)/Season 02")
	if n := episodes(); n != 4 {
		t.Fatalf("%d episodes after a new one in the second folder, want 4", n)
	}
	if err := os.RemoveAll(filepath.Join(b, "Glass Harbor (2020)", "Season 02")); err != nil {
		t.Fatal(err)
	}
	e.scanFoldersOf(1, "Glass Harbor (2020)")
	if n := episodes(); n != 4 {
		t.Fatalf("%d episodes after the second season went, want the same 4, two of them unavailable", n)
	}
}
