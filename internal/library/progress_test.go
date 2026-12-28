// SPDX-License-Identifier: GPL-3.0-or-later

package library

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/probe"
)

// TestAnItemThatGoesWhilePlayedKeepsItsPosition: a playback that began
// before a build made its item go still reports its position, for the
// file it plays, and the position is on the item when it comes back.
// Before, the item answered as not found from the moment it went, and
// what the person watched after their last report was lost.
func TestAnItemThatGoesWhilePlayedKeepsItsPosition(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	user := e.user()
	for i := 1; i <= 3; i++ {
		e.put(fmt.Sprintf("films/Film %02d (%d)/Film %02d (%d).mkv", i, 1980+i, i, 1980+i))
	}
	e.scan()
	ids := titled(e.items(), "movie")
	// The films run for 100 minutes.
	known, err := e.db.KnownFiles(ctx, e.lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range known {
		p := filepath.Join(e.root, filepath.FromSlash(k.RelPath))
		if _, err := e.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Path: p, Size: k.Size, MtimeNS: k.MtimeNS},
			model.Probe{Container: "matroska", DurationMS: 6_000_000}, "", probe.Version, 1); err != nil {
			t.Fatal(err)
		}
	}
	second, third := byTitle(e.items(), "movie", "Film 02"), byTitle(e.items(), "movie", "Film 03")
	report := func(item, file, position int64, stopped bool, at int64) (bool, error) {
		saved, err := e.db.SaveProgress(ctx, user, db.Progress{ItemID: item, FileID: file, PositionMS: position, Stopped: stopped, At: at}, db.AllAccess())
		return saved.Changed, err
	}
	if changed, err := report(second.ID, second.FileIDs[0], 600_000, false, 50); err != nil || !changed {
		t.Fatalf("the first report: %v (%v)", changed, err)
	}

	// The category becomes one title while the second film plays: an
	// admin lets through the scan that was held for it.
	e.put("films/Stray.mkv")
	e.scan()
	e.letThrough()
	if g := e.gone(); len(g) != 2 {
		t.Fatalf("%d gone, want the second and third films", len(g))
	}
	seq := e.seq()
	if changed, err := report(second.ID, second.FileIDs[0], 900_000, false, 60); err != nil || !changed {
		t.Fatalf("a report for the film that went: %v (%v), want it saved", changed, err)
	}
	// Any other file is no file of its playback, and the film is not
	// found, as for every other call that names it.
	if _, err := report(second.ID, third.FileIDs[0], 900_000, false, 61); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("a report for the film that went, with another film's file: %v, want ErrNotFound", err)
	}
	if _, err := e.db.Item(ctx, second.ID, db.AllAccess()); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("the film that went, read by id: %v, want ErrNotFound", err)
	}
	// Watched to its end, the third film is played.
	if changed, err := report(third.ID, third.FileIDs[0], 5_900_000, true, 62); err != nil || !changed {
		t.Fatalf("a stop at the end of the other film that went: %v (%v)", changed, err)
	}
	if e.seq() == seq {
		t.Error("the reports took no sequence value: the rows could not be told from older ones")
	}

	e.remove("films/Stray.mkv")
	e.scan()
	now := titled(e.items(), "movie")
	for title, id := range ids {
		if now[title] != id {
			t.Errorf("%s has id %d, want %d", title, now[title], id)
		}
	}
	states, err := e.db.StatesOf(ctx, user, []int64{second.ID, third.ID}, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if s := states[second.ID]; s.PositionMS != 900_000 || s.Played || s.LastPlayedAt != 60 {
		t.Errorf("the second film's state when it is back: %+v, want the position of its last report", s)
	}
	if s := states[third.ID]; !s.Played || s.PlayCount != 1 || s.PositionMS != 0 {
		t.Errorf("the third film's state when it is back: %+v, want it played", s)
	}
}
