// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
)

// aged is put in one of the library's folders, with the time the file was
// last changed.
func (e *env) aged(root, rel string, changed time.Time) {
	e.t.Helper()
	e.putIn(root, rel)
	if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(rel)), changed, changed); err != nil {
		e.t.Fatal(err)
	}
}

// wasAdded checks when a film or a series was added: on a day, or, for a
// zero day, since the time since, which is when a scan found it.
func (e *env) wasAdded(typ, title string, day, since time.Time) {
	e.t.Helper()
	it := byTitle(e.items(), typ, title)
	if it == nil {
		e.t.Fatalf("no %s %s", typ, title)
	}
	switch {
	case !day.IsZero() && it.AddedAt != day.UnixMilli():
		e.t.Errorf("%s was added %v, want %v", title, time.UnixMilli(it.AddedAt).UTC(), day)
	case day.IsZero() && (it.AddedAt < since.UnixMilli() || it.AddedAt > time.Now().UnixMilli()):
		e.t.Errorf("%s was added %v, want when it was found, after %v", title, time.UnixMilli(it.AddedAt).UTC(), since.UTC())
	}
}

// TestTheFirstScanOfAFolderTakesTheFilesDates: what lay in a folder when a
// library first scanned it was added when the file was last changed (D114).
// Everything found later was added when it was found, whatever its date.
func TestTheFirstScanOfAFolderTakesTheFilesDates(t *testing.T) {
	spring, autumn := time.Date(2015, 4, 1, 12, 0, 0, 0, time.UTC), time.Date(2018, 10, 1, 12, 0, 0, 0, time.UTC)
	never := time.Time{}
	start := time.Now().Truncate(time.Millisecond)
	e := newEnv(t, "mixed")
	// The folder is away at first, as a disk that is mounted late: a scan
	// that finds it away is not its first.
	away := e.root + ".away"
	e.aged(e.root, "Salt Road (2005)/Salt Road (2005).mkv", spring)
	e.aged(e.root, "Harbor Lantern (2010)/Season 01/Harbor Lantern - S01E01.mkv", spring)
	e.aged(e.root, "Harbor Lantern (2010)/Season 01/Harbor Lantern - S01E02.mkv", autumn)
	e.aged(e.root, "Tomorrow (2019)/Tomorrow (2019).mkv", start.AddDate(1, 0, 0))
	e.aged(e.root, "No Date (2001)/No Date (2001).mkv", time.Unix(0, 0))
	rename(t, e.root, away)
	e.scan()
	// Nor is one that finds the empty folder that the disk is mounted on.
	if err := os.Mkdir(e.root, 0o755); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if libs, err := e.db.Libraries(context.Background(), db.AllAccess()); err != nil || !libs[0].Roots[0].Available {
		t.Fatalf("the empty folder was not scanned: %+v %v", libs, err)
	}
	if err := os.Remove(e.root); err != nil {
		t.Fatal(err)
	}
	rename(t, away, e.root)
	e.scan()
	e.wasAdded("movie", "Salt Road", spring, start)
	e.wasAdded("series", "Harbor Lantern", autumn, start)
	// A date that is yet to come, or none, is the day of the scan.
	e.wasAdded("movie", "Tomorrow", never, start)
	e.wasAdded("movie", "No Date", never, start)

	// A later scan, and files that are as old.
	e.aged(e.root, "Paper Comets (2019)/Paper Comets (2019).mkv", spring)
	e.aged(e.root, "Harbor Lantern (2010)/Season 01/Harbor Lantern - S01E03.mkv", spring)
	// A file that changed, and one that moved, keep the day they have.
	e.aged(e.root, "Salt Road (2005)/Salt Road (2005).mkv", autumn)
	e.scan()
	e.wasAdded("movie", "Paper Comets", never, start)
	e.wasAdded("series", "Harbor Lantern", never, start)
	e.wasAdded("movie", "Salt Road", spring, start)
	e.probed()
	e.move("Salt Road (2005)", "films/Salt Road (2005)")
	e.scan()
	e.wasAdded("movie", "Salt Road", spring, start)

	// A folder that the library is given later has a first scan of its own,
	// which is the one that first finds something in it.
	_, more := e.folder()
	e.scan()
	e.aged(more, "Glass River (2003)/Glass River (2003).mkv", autumn)
	e.scan()
	e.wasAdded("movie", "Glass River", autumn, start)
	e.aged(more, "Lone Lantern (1999)/Lone Lantern (1999).mkv", autumn)
	e.scan()
	e.wasAdded("movie", "Lone Lantern", never, start)
}
