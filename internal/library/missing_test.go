// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
)

// TestADiskAwayAfterAStrayFileWent: a stray file taken out of a category
// leaves its row for 30 days. When every other video below the category
// then goes missing at once, as when a disk below the root is away, the
// category is read from the videos that went last, and stays a category.
// Before, the stray file's row made it one title, and the build was held
// for a change that letting through would have made real.
func TestADiskAwayAfterAStrayFileWent(t *testing.T) {
	e := newEnv(t, "movies")
	user := e.user()
	ids, played := thirtyFilms(e, user)
	e.put("Lone Lantern (1999)/Lone Lantern (1999).mkv")
	e.put("films/Stray.mkv")
	e.scan()
	e.remove("films/Stray.mkv")
	e.scan()
	if e.held() != nil {
		t.Fatalf("held after the stray file went: %+v", e.held())
	}
	// The scans are told apart by their time, in ms.
	time.Sleep(3 * time.Millisecond)
	away := filepath.Join(t.TempDir(), "films")
	if err := os.Rename(filepath.Join(e.root, "films"), away); err != nil {
		t.Fatal(err)
	}
	e.scan()
	if e.built != (db.BuildResult{}) || e.held() != nil {
		t.Fatalf("the build with the category away: %+v, held %+v; want nothing changed and nothing held", e.built, e.held())
	}
	sameFilms(t, e, user, ids, played, "with the category away")
	e.unchanged("with the category away")

	if err := os.Rename(away, filepath.Join(e.root, "films")); err != nil {
		t.Fatal(err)
	}
	e.scan()
	sameFilms(t, e, user, ids, played, "with the category back")
	if e.held() != nil || len(e.gone()) != 0 {
		t.Errorf("with the category back: held %+v, gone %+v", e.held(), e.gone())
	}
}
