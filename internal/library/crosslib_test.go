// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"os"
	"path/filepath"
	"testing"
)

// TestFilmsReadAsOneTitleInAnotherLibrary: thirty played films moved into
// a folder of another library that holds a loose video, so that the folder
// is read as one title, are held there, as within one library; once the
// loose video is gone they follow with their ids and marks (D59).
func TestFilmsReadAsOneTitleInAnotherLibrary(t *testing.T) {
	for _, let := range []bool{false, true} {
		name := "the loose video taken away"
		if let {
			name = "let through first"
		}
		t.Run(name, func(t *testing.T) {
			a := newEnv(t, "movies")
			b := a.library("Other", "movies")
			keep(t, a.root)
			ids := a.films("films", 30)
			a.probed()
			user := a.user()
			a.playAll(user)
			b.put("films/clip.mkv")
			b.scan()
			b.probed()
			entries, err := os.ReadDir(filepath.Join(a.root, "films"))
			if err != nil {
				t.Fatal(err)
			}
			for _, en := range entries {
				rename(t, filepath.Join(a.root, "films", en.Name()), filepath.Join(b.root, "films", en.Name()))
			}
			b.scan()
			a.scan()
			if h := b.held(); h == nil || h.Removes() < 30 {
				t.Fatalf("held in the receiving library: %+v", h)
			}
			if n := len(titled(b.items(), "movie")); n != 1 {
				t.Errorf("the receiving library has %d films while held, want its one", n)
			}
			if let {
				b.letThrough()
				a.letThrough()
				if n := len(titled(b.items(), "movie")); n != 1 {
					t.Fatalf("let through: %d films", n)
				}
			}

			b.remove("films/clip.mkv")
			b.scan()
			a.scan()
			b.scan()
			got, marks := titled(b.items(), "movie"), b.marks(user)
			same, played := 0, 0
			for title, id := range got {
				if ids[title] == id {
					same++
				}
				if marks[id] {
					played++
				}
			}
			if len(got) != 30 || same != 30 || played != 30 {
				t.Errorf("%d films, %d with their ids, %d played, want 30 of each", len(got), same, played)
			}
			if h := a.held(); h != nil {
				t.Errorf("still held in the library they left: %+v", h)
			}
			if h := b.held(); h != nil {
				t.Errorf("still held: %+v", h)
			}
		})
	}
}
