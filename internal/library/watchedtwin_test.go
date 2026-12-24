// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

// A film lies twice in one library, both watched, and one of the two is
// moved to another library by a copy and a delete. The other, which holds
// its own watch state, may not be taken in its place, and does not keep the
// copy in the other library from being taken: the watched film goes there
// (docs/06-library-and-metadata.md, section 2.1, "Which copy").
func TestAWatchedDuplicateDoesNotStandInTheWay(t *testing.T) {
	a := newEnv(t, "movies")
	b := a.library("Other", "movies")
	keep(t, a.root)
	keep(t, b.root)
	const film = "Paper Relay (2001)"
	a.put("films/" + film + "/" + film + ".mkv")
	a.scan()
	a.probed()
	copyTree(t, filepath.Join(a.root, "films", film), filepath.Join(a.root, "old rips", film))
	a.scan()
	a.probed()
	user := a.user()
	var first, second db.ItemSummary
	for _, i := range a.items() {
		switch i.PathKey {
		case "films/" + film:
			first = i
		case "old rips/" + film:
			second = i
		}
	}
	if first.ID == 0 || second.ID == 0 {
		t.Fatalf("items %d and %d", first.ID, second.ID)
	}
	a.played(user, &first)
	a.played(user, &second)
	copyTree(t, filepath.Join(a.root, "films", film), filepath.Join(b.root, "new", film))
	b.scan()
	a.scan()
	b.probed()
	if err := os.RemoveAll(filepath.Join(a.root, "films", film)); err != nil {
		t.Fatal(err)
	}
	a.scan()
	b.scan()
	var there []db.ItemSummary
	for _, it := range b.items() {
		if it.Type == "movie" {
			there = append(there, it)
		}
	}
	if len(there) != 1 || there[0].ID != first.ID || !b.isPlayed(user, first.ID) {
		t.Errorf("the other library has %+v, want the watched film %d that was moved there", there, first.ID)
	}
	for _, it := range a.items() {
		if it.ID == second.ID && !a.isPlayed(user, it.ID) {
			t.Error("the copy that stayed lost its mark")
		}
	}
}
