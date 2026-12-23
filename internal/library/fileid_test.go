// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A film is copied to another folder of its library and the original
// deleted: the film keeps its id, and the copy's row in files goes. The next
// file that is found may not be given that row's id, while a client may
// still hold it on a card (play.file_id) or in a player's address
// (docs/03-data-model.md, section 4).
func TestAFilesIDIsNotGivenAgain(t *testing.T) {
	e := newEnvRoots(t, "movies", 2)
	other := e.lib.Roots[1].Path
	keep(t, e.root)
	keep(t, other)
	const first, second = "Paper Relay (2001)", "Glass Meridian (2011)"
	e.put(first + "/" + first + ".mkv")
	e.scan()
	e.probed()

	ids := func() map[int64]string {
		out := map[int64]string{}
		for _, r := range e.lib.Roots {
			known, err := e.db.KnownFiles(context.Background(), r.ID)
			if err != nil {
				t.Fatal(err)
			}
			for rel, k := range known {
				if filepath.Ext(rel) == ".mkv" {
					out[k.ID] = rel
				}
			}
		}
		return out
	}
	copyTree(t, filepath.Join(e.root, first), filepath.Join(other, first))
	e.scan()
	e.probed()
	held := ids()
	t.Logf("while both are there: files %v", held)

	if err := os.RemoveAll(filepath.Join(e.root, first)); err != nil {
		t.Fatal(err)
	}
	e.scan()
	t.Logf("the original deleted: files %v", ids())

	e.putIn(other, second+"/"+second+".mkv")
	e.scan()
	now := ids()
	t.Logf("another film added: files %v", now)
	for id, rel := range now {
		if was, ok := held[id]; ok && filepath.Base(was) != filepath.Base(rel) {
			t.Errorf("file %d was %q on the cards a moment ago, and is %q now", id, was, rel)
		}
	}
}
