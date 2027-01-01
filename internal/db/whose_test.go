// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"errors"
	"testing"
)

// whoseTags is what the ETags of two people are built from: where the
// sequence stood at the last change to the catalogue, and at the last to
// what is each one's alone.
type whoseTags struct{ catalogue, ada, bo int64 }

func tagsNow(t *testing.T, d *DB) whoseTags {
	t.Helper()
	ctx := context.Background()
	var w whoseTags
	var err error
	if w.catalogue, err = d.CatalogueSeq(ctx); err != nil {
		t.Fatal(err)
	}
	for hash, into := range map[byte]*int64{1: &w.ada, 2: &w.bo} {
		u, err := d.UserByToken(ctx, []byte{hash})
		if err != nil {
			t.Fatal(err)
		}
		*into = u.Seq
	}
	return w
}

// TestWhoseAChangeIs: what is one person's alone moves that person's half
// of the ETags and no other, a change of several people's moves each of
// theirs, and everything else moves the catalogue's, which is in every
// person's tag (D118).
func TestWhoseAChangeIs(t *testing.T) {
	d := watchFixture(t)
	ctx := context.Background()
	exec(t, d, `INSERT INTO tokens (id, hash, user_id, device_id, device_name, client, created_at)
		VALUES (8, x'02', 2, 'd2', 'Tablet', 'runnel-test/1.0', 1)`)
	if w := tagsNow(t, d); w != (whoseTags{}) {
		t.Fatalf("before any change: %+v", w)
	}

	const ada, bo = 1, 2
	all := AllAccess()
	yes := true
	boom := errors.New("boom")
	for _, c := range []struct {
		name               string
		catalogue, ada, bo bool // which are to move
		write              func() error
	}{
		{"a progress report", false, true, false, func() error {
			s, err := d.SaveProgress(ctx, ada, Progress{ItemID: 50, FileID: 500, PositionMS: 60_000, At: 10}, all)
			if err == nil && !s.Changed {
				err = errors.New("nothing was saved")
			}
			return err
		}},
		{"the same progress report again", false, false, false, func() error {
			_, err := d.SaveProgress(ctx, ada, Progress{ItemID: 50, FileID: 500, PositionMS: 60_000, At: 10}, all)
			return err
		}},
		{"a series marked played", false, false, true, func() error {
			_, err := d.MarkPlayed(ctx, bo, []int64{10}, true, 11, all)
			return err
		}},
		{"its undo", false, false, true, func() error {
			_, err := d.RestoreStates(ctx, bo, []State{{ItemID: 101}}, nil, all)
			return err
		}},
		{"a film on the list", false, true, false, func() error { return d.SetListed(ctx, ada, 50, true, 12, all) }},
		{"a film off the list", false, true, false, func() error { return d.SetListed(ctx, ada, 50, false, 13, all) }},
		{"a series' track choice", false, false, true, func() error {
			return d.SetItemPrefs(ctx, bo, 10, Prefs{AudioLang: "jpn", SubMode: "on"}, all)
		}},
		{"a season's track choice, which is the series' too", false, true, false, func() error {
			return d.SetItemPrefs(ctx, ada, 11, Prefs{AudioLang: "jpn", SubMode: "on"}, all)
		}},
		{"a season's choice alone", false, false, true, func() error {
			return d.SetSeasonOnlyPrefs(ctx, bo, 11, Prefs{AudioLang: "eng", SubMode: "off"}, all)
		}},
		{"a series' choice reset, and its season's with it", false, false, true, func() error {
			return d.SetItemPrefs(ctx, bo, 10, Prefs{}, all)
		}},
		{"a track default for a library", false, true, false, func() error {
			return d.SetLibraryPrefs(ctx, ada, 1, Prefs{AudioLang: "jpn", SubMode: "on"}, all)
		}},
		{"track defaults", false, true, false, func() error { return d.SetDefaultPrefs(ctx, ada, Prefs{SubMode: "on"}) }},
		{"library access taken away", false, false, true, func() error {
			return d.ChangeUser(ctx, bo, UserChange{SetLibraries: true, Libraries: []int64{1}})
		}},
		{"a person made an admin, who then sees every library", false, false, true, func() error {
			return d.ChangeUser(ctx, bo, UserChange{IsAdmin: &yes})
		}},
		{"play states imported for two people", false, true, true, func() error {
			n, err := d.ImportStates(ctx, []ImportState{{UserID: ada, ItemID: 102, Played: true, PlayCount: 1, LastPlayedAt: 20},
				{UserID: bo, ItemID: 102, Played: true, PlayCount: 1, LastPlayedAt: 20}}, true)
			if err == nil && n != 2 {
				err = errors.New("not both were written")
			}
			return err
		}},
		{"favourites imported for two people", false, true, true, func() error {
			n, err := d.ImportList(ctx, []ImportListed{{UserID: ada, ItemID: 60}, {UserID: bo, ItemID: 60}}, true)
			if err == nil && len(n) != 2 {
				err = errors.New("not both were written")
			}
			return err
		}},
		{"an item that changed", true, false, false, func() error {
			return d.Write(ctx, func(ctx context.Context, tx *Tx) error { return tx.stampItems(ctx, []int64{50}) })
		}},
		// The default: who does not say whose a change is moves everybody's.
		{"a value taken with nothing said", true, false, false, func() error {
			return d.Write(ctx, func(ctx context.Context, tx *Tx) error { _, err := tx.Seq(ctx); return err })
		}},
		{"a change that is a person's and the catalogue's", true, false, false, func() error {
			return d.Write(ctx, func(ctx context.Context, tx *Tx) error {
				if _, err := tx.Seq(ctx); err != nil {
					return err
				}
				_, err := tx.SeqOf(ctx, ada)
				return err
			})
		}},
		{"a person's change that is rolled back", false, false, false, func() error {
			err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
				if err := tx.putStates(ctx, ada, []State{{ItemID: 103, Played: true}}); err != nil {
					return err
				}
				return boom
			})
			if errors.Is(err, boom) {
				return nil
			}
			return errors.New("it was not rolled back")
		}},
		{"a catalogue change that is rolled back", false, false, false, func() error {
			err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
				if err := tx.stampItems(ctx, []int64{50}); err != nil {
					return err
				}
				return boom
			})
			if errors.Is(err, boom) {
				return nil
			}
			return errors.New("it was not rolled back")
		}},
		// A removed library takes an item with the states of two people.
		{"a library removed, with items that people have states of", true, false, false, func() error {
			_, err := d.DeleteLibrary(ctx, 1)
			return err
		}},
	} {
		before := tagsNow(t, d)
		if err := c.write(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		after := tagsNow(t, d)
		for _, m := range []struct {
			whose         string
			before, after int64
			moves         bool
		}{{"the catalogue's", before.catalogue, after.catalogue, c.catalogue}, {"ada's", before.ada, after.ada, c.ada}, {"bo's", before.bo, after.bo, c.bo}} {
			if !m.moves && m.after != m.before || m.moves && m.after <= m.before {
				t.Errorf("%s: %s value went from %d to %d, want moved: %v", c.name, m.whose, m.before, m.after, m.moves)
			}
			if seq := seqNow(t, d); m.moves && m.after != seq {
				t.Errorf("%s: %s value is %d, the sequence is at %d", c.name, m.whose, m.after, seq)
			}
		}
	}

	// A person's row goes with the person.
	if n := count(t, d, `SELECT count(*) FROM meta WHERE key LIKE 'seq_user_%'`); n != 2 {
		t.Fatalf("%d rows for two people", n)
	}
	if err := d.DeleteUser(ctx, ada); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM meta WHERE key = 'seq_user_1'`); n != 0 {
		t.Error("the row of a person who was removed stayed")
	}
}
