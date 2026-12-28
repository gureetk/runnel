// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
)

// A name on disk need not be UTF-8: a disk filled from an old system has
// such folders. A build that reads or holds one reads that folder and no
// other (docs/06-library-and-metadata.md, section 5).

const latin1 = "Sp\xe9cial"

// TestAHeldBuildOfAFolderWhoseNameIsNotUTF8: a loose video put among the
// films of a folder whose name is not UTF-8 holds the build, once, and
// what is held can be let through.
func TestAHeldBuildOfAFolderWhoseNameIsNotUTF8(t *testing.T) {
	for _, folder := range []string{"Plain", latin1, "Stray\xa9byte"} {
		t.Run(folder, func(t *testing.T) {
			e := newEnv(t, "movies")
			for _, f := range []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12"} {
				e.put(folder + "/Paper Boat " + f + " (1951)/Paper Boat " + f + " (1951).mkv")
			}
			e.scan()
			if n := len(e.items()); n != 12 {
				t.Fatalf("%d films, want 12", n)
			}
			e.put(folder + "/loose clip.mkv")
			// A build that holds for ever would end the test binary with a
			// stack that overflows, long after this.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			lib, _ := e.db.Library(ctx, e.lib.ID, db.AllAccess())
			if _, err := e.s.ScanLibrary(ctx, lib); err != nil {
				t.Fatalf("the scan: %v", err)
			}
			h := e.held()
			if h == nil || len(h.Folders) != 1 || h.Folders[0].Top != folder {
				t.Fatalf("held %+v", h)
			}
			if n := len(e.items()); n != 12 {
				t.Errorf("%d films, want 12", n)
			}
			e.letThrough()
			if h := e.held(); h != nil {
				t.Errorf("still held after it was let through: %+v", h)
			}
		})
	}
}

// TestANewEpisodeInAFolderWhoseNameIsNotUTF8: a build of single folders,
// which is what the watcher asks for, reads such a folder.
func TestANewEpisodeInAFolderWhoseNameIsNotUTF8(t *testing.T) {
	for _, series := range []string{"Plain Harbor (2006)", "Nuit Pr\xe9c\xe9dente (2006)", "Stray\xa9byte (2006)"} {
		t.Run(series, func(t *testing.T) {
			e := newEnv(t, "shows")
			e.put(series + "/Season 01/Ep S01E01.mkv")
			e.put(series + "/Season 01/Ep S01E02.mkv")
			e.scan()
			before := len(e.items())
			e.put(series + "/Season 01/Ep S01E03.mkv")
			e.scanFolders(series + "/Season 01")
			if n := len(e.items()); n != before+1 {
				t.Errorf("%d items after the folder with a new episode was scanned, want %d", n, before+1)
			}
		})
	}
}
