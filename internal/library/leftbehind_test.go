// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"path/filepath"
	"testing"
	"time"
)

// A film was watched, and its file replaced by a better one in the same
// folder. Days later the folder is renamed, or moved to another folder of
// the library. The film goes with the file that is there, with what was
// watched of it: the deleted file, whose row is kept for 30 days, does not
// hold it where it was (docs/06-library-and-metadata.md, section 5).
func TestAFilmIsNotHeldByAFileLongMissing(t *testing.T) {
	for _, c := range []struct {
		name, to string
		root     bool
	}{
		{"the folder renamed", "Paper Relay (2002)", false},
		{"moved to another folder of the library", "Paper Relay (2001)", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, "movies")
			_, more := e.folder()
			keep(t, e.root)
			e.put("Paper Relay (2001)/Paper Relay (2001) 720p.mkv")
			e.scan()
			e.probed()
			user := e.user()
			e.playAll(user)
			film := byTitle(e.items(), "movie", "Paper Relay")

			e.put("Paper Relay (2001)/Paper Relay (2001) 1080p.mkv")
			e.remove("Paper Relay (2001)/Paper Relay (2001) 720p.mkv")
			e.scan()
			e.probed()

			// An hour later, as the builds are told.
			e.now = time.Now().Add(time.Hour).UnixMilli()
			into := e.root
			if c.root {
				into = more
			}
			rename(t, filepath.Join(e.root, "Paper Relay (2001)"), filepath.Join(into, c.to))
			e.scan()
			// Again, to the same effect.
			e.scan()
			films := 0
			for _, it := range e.items() {
				if it.Type != "movie" {
					continue
				}
				films++
				if it.ID != film.ID || it.PathKey != c.to || !e.marks(user)[it.ID] || len(it.FileIDs) != 2 {
					t.Errorf("the film: %d in %q, files %v, played %v; want %d in %q, with both files, played",
						it.ID, it.PathKey, it.FileIDs, e.marks(user)[it.ID], film.ID, c.to)
				}
			}
			if films != 1 {
				t.Errorf("%d films, want the one", films)
			}
		})
	}
}

// A file that went missing just now may be on its way: the film stays
// where it is, as before.
func TestAFileJustMissingStillHoldsItsFilm(t *testing.T) {
	e := newEnv(t, "movies")
	keep(t, e.root)
	e.put("Paper Relay (2001)/Paper Relay (2001) 720p.mkv")
	e.put("Paper Relay (2001)/Paper Relay (2001) 1080p.mkv")
	e.scan()
	e.probed()
	film := byTitle(e.items(), "movie", "Paper Relay")
	e.now = time.Now().UnixMilli()
	rename(t, filepath.Join(e.root, "Paper Relay (2001)/Paper Relay (2001) 1080p.mkv"),
		filepath.Join(e.root, "Paper Relay (2002)/Paper Relay (2002) 1080p.mkv"))
	e.remove("Paper Relay (2001)/Paper Relay (2001) 720p.mkv")
	e.scan()
	var at []string
	for _, it := range e.items() {
		if it.ID == film.ID {
			at = append(at, it.PathKey)
		}
	}
	if len(at) != 1 || at[0] != "Paper Relay (2001)" {
		t.Errorf("the film is at %v, want the folder that held it", at)
	}
}
