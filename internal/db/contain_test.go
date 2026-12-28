// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/contain"
)

// TestPathsThroughLinksAreChecked: the functions that hand back a path to
// open apply the rule for links (D78), each in the same way: a stored path
// whose file is reached through a link out of its root is refused, and so
// is one into the data directory, whatever the setting.
func TestPathsThroughLinksAreChecked(t *testing.T) {
	d, dbPath := openTemp(t)
	dataDir := filepath.Dir(dbPath)
	ctx := context.Background()

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	write := func(p string) {
		t.Helper()
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, at string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, at)); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "Film (2020).mkv"))
	write(filepath.Join(elsewhere, "other.mkv"))
	write(filepath.Join(elsewhere, "other.srt"))
	link("Film (2020).mkv", "Same (2020).mkv")                        // stays inside
	link(filepath.Join(elsewhere, "other.mkv"), "Out (2020).mkv")     // leaves
	link(dbPath, "Database (2020).mkv")                               // into the data directory
	link(filepath.Join(elsewhere, "other.srt"), "Film (2020).en.srt") // a track that leaves
	link(dbPath, "Film (2020).fr.srt")                                // a track into the data directory

	lib, err := d.CreateLibrary(ctx, "Films", "movies", "default", []string{root}, 1)
	if err != nil {
		t.Fatal(err)
	}
	rootID := lib.Roots[0].ID
	var seen []SeenFile
	for _, name := range []string{"Film (2020).mkv", "Same (2020).mkv", "Out (2020).mkv", "Database (2020).mkv"} {
		seen = append(seen, SeenFile{RelPath: name, Kind: "video", Size: 1, MtimeNS: 1})
	}
	if err := d.ApplyScan(ctx, rootID, ScanChanges{New: seen}, 2, 0); err != nil {
		t.Fatal(err)
	}
	files, err := d.LibraryFiles(ctx, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]int64{}
	for _, f := range files {
		id[f.RelPath] = f.ID
	}
	tracks := map[string][]ExternalTrack{"Film (2020).mkv": {
		{RelPath: "Film (2020).en.srt", Kind: "subtitle", Codec: "subrip", Lang: "eng", Size: 1, MtimeNS: 1},
		{RelPath: "Film (2020).fr.srt", Kind: "subtitle", Codec: "subrip", Lang: "fre", Size: 1, MtimeNS: 1},
	}}
	if err := d.SyncTracks(ctx, rootID, func(string) bool { return true }, tracks); err != nil {
		t.Fatal(err)
	}
	trackID := map[string]int64{}
	rows, err := d.r.QueryContext(ctx, `SELECT id, rel_path FROM external_tracks`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n int64
		var rel string
		if err := rows.Scan(&n, &rel); err != nil {
			t.Fatal(err)
		}
		trackID[rel] = n
	}
	rows.Close()

	// what each name is expected to give, with links not followed, and
	// followed.
	type want struct{ strict, follows error }
	for name, w := range map[string]want{
		"Film (2020).mkv":     {nil, nil},
		"Same (2020).mkv":     {nil, nil},
		"Out (2020).mkv":      {contain.ErrLeavesRoot, nil},
		"Database (2020).mkv": {contain.ErrKept, contain.ErrKept},
	} {
		for setting, policy := range map[string]contain.Policy{"strict": contain.New(false, dataDir), "following": contain.New(true, dataDir)} {
			d.Links = policy
			expect := w.strict
			if setting == "following" {
				expect = w.follows
			}
			_, rawErr := d.RawFileOf(ctx, id[name], AllAccess())
			_, probeErr := d.ProbeTargetOf(ctx, id[name], 1)
			for fn, err := range map[string]error{"RawFileOf": rawErr, "ProbeTargetOf": probeErr} {
				switch {
				case expect == nil && err != nil:
					t.Errorf("%s, %s, %s: %v", fn, name, setting, err)
				case expect != nil && (!errors.Is(err, ErrOutsideRoot) || !errors.Is(err, expect)):
					t.Errorf("%s, %s, %s: %v, want ErrOutsideRoot because of %v", fn, name, setting, err, expect)
				}
			}
		}
	}
	for name, w := range map[string]want{
		"Film (2020).en.srt": {contain.ErrLeavesRoot, nil},
		"Film (2020).fr.srt": {contain.ErrKept, contain.ErrKept},
	} {
		for setting, policy := range map[string]contain.Policy{"strict": contain.New(false, dataDir), "following": contain.New(true, dataDir)} {
			d.Links = policy
			expect := w.strict
			if setting == "following" {
				expect = w.follows
			}
			_, err := d.TrackFileOf(ctx, id["Film (2020).mkv"], trackID[name], AllAccess())
			switch {
			case expect == nil && err != nil:
				t.Errorf("TrackFileOf, %s, %s: %v", name, setting, err)
			case expect != nil && (!errors.Is(err, ErrOutsideRoot) || !errors.Is(err, expect)):
				t.Errorf("TrackFileOf, %s, %s: %v, want ErrOutsideRoot because of %v", name, setting, err, expect)
			}
		}
	}
}
