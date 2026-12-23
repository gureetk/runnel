// SPDX-License-Identifier: GPL-3.0-or-later

package parse

import "testing"

// TestGroups reads grouping folders by the rule of
// docs/06-library-and-metadata.md, section 4.9: a folder without a year,
// with no video and no season folder of its own, one of whose folders has
// a year, holds a season folder, or is a grouping folder itself.
func TestGroups(t *testing.T) {
	cases := []struct {
		rel, group string
		unfit      bool
	}{
		// Rooted a level above the titles: a folder for each category.
		{"films/Amber Atlas (1969)/[Grp] Amber Atlas (BD 1080p).mkv", "films", false},
		{"films/Winter Letters (2018)/Winter Letters (2018).mkv", "films", false},
		{"series/Glass Harbor (2020)/Season 03/Glass Harbor - S03E01.mkv", "series", false},
		// A series without a year counts by its season folder.
		{"series/Quiet Station/Season 01/Quiet Station - S01E01.mkv", "series", false},
		// Nested: each folder in "anime" is a grouping folder itself.
		{"anime/films/Tide Runner (2005)/Tide Runner.mkv", "anime/films", false},
		{"anime/shows/Copper Tower (2007)/Season 01/Copper Tower - S01E01.mkv", "anime/shows", false},
		// Titles at the top.
		{"Paper Comets (2019)/Paper Comets (2019).mkv", "", false},
		{"Lone Lantern (1999).mp4", "", false},
		// A folder without a year that holds a video is a title's.
		{"Glass River/Glass River.mkv", "", false},
		// One that holds a season folder is a series'.
		{"Harbor Lantern/Season 01/Harbor Lantern - S01E01.mkv", "", false},
		{"Harbor Lantern/Season 02/Harbor Lantern - S02E01.mkv", "", false},
		// A folder in a grouping folder without a year or a season folder,
		// and that is no grouping folder, is a title of its own: it does
		// not stop the folder above it being one (D59).
		{"Odd Lot/Ferry Signal/Ferry Signal.mkv", "Odd Lot", true},
		{"Odd Lot/Salt Road (2010)/Salt Road.mkv", "Odd Lot", false},
		{"series/New Show/New Show - 01.mkv", "series", true},
		{"anime/unsorted/Stray.mkv", "anime", true},
		// A folder none of whose folders has a year or a season folder is
		// a title's, as before D49: a series whose episodes sit in folders
		// of their own does not fall apart.
		{"Low Water/Arc 1/Low Water - 01.mkv", "", false},
		{"Low Water/Arc 2/Low Water - 13.mkv", "", false},
		// A video of its own keeps it a title's too.
		{"Box Set/Box Film (2001)/Box Film.mkv", "", false},
		{"Box Set/Box Set.mkv", "", false},
		// Episodes named after their folder make it a series' (D82): a
		// category of such series makes no item.
		{"cartoons/Kawa no Michi/[Grp] Kawa no Michi - 01.mkv", "cartoons", false},
		{"cartoons/Kawa no Michi/[Grp] Kawa no Michi - 02.mkv", "cartoons", false},
		{"cartoons/Hoshi no Tsuri (dub)/Hoshi no Tsuri S01E01.mkv", "cartoons", false},
		{"cartoons/Hoshi no Tsuri (dub)/Hoshi no Tsuri S01E02.mkv", "cartoons", false},
		// One such file is not enough, beside folders that do fit.
		{"cartoons/Lone Lantern/Lone Lantern - 01.mkv", "cartoons", true},
		// A folder named after the one above it is a part of that title,
		// whatever its files are named.
		{"Copper Tower/Copper Tower Part Two/Copper Tower Part Two - 01.mkv", "", false},
		{"Copper Tower/Copper Tower Part Two/Copper Tower Part Two - 02.mkv", "", false},
		// And folders whose files are named after the title above them are
		// that title's, as before.
		{"Ferry Bell/Disc A/Ferry Bell - 01.mkv", "", false},
		{"Ferry Bell/Disc A/Ferry Bell - 02.mkv", "", false},
		// Two files of one video in parts are not two episodes.
		{"Night Desk/Salt Flats/Salt Flats 1 - part1.mkv", "", false},
		{"Night Desk/Salt Flats/Salt Flats 1 - part2.mkv", "", false},
		// A provider's id in a folder's name says it is a title's.
		{"Flicks/Amber Atlas [tmdbid-101]/Amber Atlas.mkv", "Flicks", false},
		// And so does a season folder of its own.
		{"Shelf/Season 01/Shelf - S01E01.mkv", "", false},
		{"Shelf/North Light (2012)/North Light.mkv", "", false},
		// A season folder with a year is a season folder (D80), so the
		// series folder above it is not a category holding a title of
		// that name.
		{"Amber Station/Season 1 (2020)/Amber Station - S01E01.mkv", "", false},
		{"series/Iron Meadow/Season 2 (2021)/Iron Meadow - S02E01.mkv", "series", false},
		// A folder with a year is a title's, whatever it holds.
		{"Night Ferry (2016)/Night Ferry One (2016)/Night Ferry One.mkv", "", false},
		// A season folder in a series' folder below a grouping folder.
		{"collected/Hollow Atlas (2026)/Season 01/Season 01/Hollow Atlas - S01E01.mkv", "collected", false},
	}
	rels := make([]string, len(cases))
	for i, c := range cases {
		rels[i] = c.rel
	}
	got := Place(rels, nil)
	groups := Groups(rels)
	for i, c := range cases {
		if got[i].Group != c.group || got[i].Unfit != c.unfit || got[i].Loose || groups[i] != c.group {
			t.Errorf("%s: placed %+v, want grouping folders %q, unfit %v", c.rel, got[i], c.group, c.unfit)
		}
	}
	// A folder is read by what the root holds: alone, "Odd Lot" holds one
	// folder with a year, and is read through; without it, it holds none
	// that fits, and is a title's.
	if g := Groups([]string{"Odd Lot/Salt Road (2010)/Salt Road.mkv"}); g[0] != "Odd Lot" {
		t.Errorf("a folder whose only folder has a year: %q", g[0])
	}
	if g := Groups([]string{"Odd Lot/Ferry Signal/Ferry Signal.mkv"}); g[0] != "" {
		t.Errorf("a folder whose only folder fits no rule: %q", g[0])
	}
}

// TestPlaceMissing reads grouping folders when some videos are missing:
// a folder that still holds a video that is there is read from those that
// are there, and one that holds none is read as it was while the last of
// its videos were there.
func TestPlaceMissing(t *testing.T) {
	type file struct {
		rel     string
		missing int64 // when it went missing, or 0
		want    Placed
	}
	for name, files := range map[string][]file{
		// A video dropped into a grouping folder and taken away again:
		// the folder is a grouping folder at once, not when the row goes.
		"a stray video that is gone": {
			{"films/Amber Atlas (1969)/Amber Atlas.mkv", 0, Placed{Group: "films"}},
			{"films/Stray.mkv", 5, Placed{Group: "films", Loose: true}},
		},
		// While it is there, the folder is a title's.
		"a stray video that is there": {
			{"films/Amber Atlas (1969)/Amber Atlas.mkv", 0, Placed{}},
			{"films/Stray.mkv", 0, Placed{}},
		},
		// A season folder dropped into a grouping folder, and taken away.
		"a stray season folder that is gone": {
			{"series/Glass Harbor (2020)/Season 01/Glass Harbor - S01E01.mkv", 0, Placed{Group: "series"}},
			{"series/Season 01/Stray - S01E01.mkv", 5, Placed{Group: "series", Unfit: true}},
		},
		"a stray season folder that is there": {
			{"series/Glass Harbor (2020)/Season 01/Glass Harbor - S01E01.mkv", 0, Placed{}},
			{"series/Season 01/Stray - S01E01.mkv", 0, Placed{}},
		},
		// A title whose videos are missing is still a title of its
		// grouping folder, and keeps it one.
		"a missing title beside a folder that fits no rule": {
			{"films/Amber Atlas (1969)/Amber Atlas.mkv", 5, Placed{Group: "films"}},
			{"films/unsorted/Stray.mkv", 0, Placed{Group: "films", Unfit: true}},
		},
		// A disk that goes away below the root: every folder is read as
		// it was.
		"everything missing": {
			{"series/Glass Harbor (2020)/Season 01/Glass Harbor - S01E01.mkv", 5, Placed{Group: "series"}},
			{"series/Quiet Station/Quiet Station - 01.mkv", 5, Placed{Group: "series", Unfit: true}},
			{"series/Quiet Station/Quiet Station (2018)/Quiet Station - 02.mkv", 5, Placed{Group: "series", Unfit: true}},
			{"films/Box Set/Box Set.mkv", 5, Placed{}},
			{"films/Box Set/Box Film (2001)/Box Film.mkv", 5, Placed{}},
		},
		// The disk goes away after a stray video was taken out of the
		// grouping folder, whose row is kept for 30 days: the folder is
		// read from the videos that went last, and the stray video, which
		// went before them, makes it no title's.
		"a disk away after a stray video went": {
			{"films/Amber Atlas (1969)/Amber Atlas.mkv", 9, Placed{Group: "films"}},
			{"films/Dune Road (1975)/Dune Road.mkv", 9, Placed{Group: "films"}},
			{"films/Stray.mkv", 5, Placed{Group: "films", Loose: true}},
		},
		"a disk away after a stray season folder went": {
			{"series/Glass Harbor (2020)/Season 01/Glass Harbor - S01E01.mkv", 9, Placed{Group: "series"}},
			{"series/Season 01/Stray - S01E01.mkv", 5, Placed{Group: "series", Unfit: true}},
		},
		// The other way round, the video in the folder itself went last:
		// while it was the only one there, the folder was a title's.
		"a video of the folder's own that went last": {
			{"films/Amber Atlas (1969)/Amber Atlas.mkv", 5, Placed{}},
			{"films/Stray.mkv", 9, Placed{}},
		},
		// Each folder is read by the last of its own: a title whose
		// videos went before the rest of the disk is still a title of its
		// grouping folder, and a series whose loose episode went before
		// its season folder is read by the season folder.
		"folders whose videos went at different times": {
			{"films/Amber Atlas (1969)/Amber Atlas.mkv", 3, Placed{Group: "films"}},
			{"films/Dune Road (1975)/Dune Road.mkv", 9, Placed{Group: "films"}},
			{"series/Quiet Station/Quiet Station - 01.mkv", 5, Placed{Group: "series"}},
			{"series/Quiet Station/Season 02/Quiet Station - S02E01.mkv", 9, Placed{Group: "series"}},
		},
		// A series' folder whose season folder is missing, beside its
		// loose episodes, is read from what is there.
		"a missing season folder in a title's folder": {
			{"series/Glass Harbor (2020)/Season 01/Glass Harbor - S01E01.mkv", 0, Placed{Group: "series"}},
			{"series/Quiet Station/Quiet Station - 01.mkv", 0, Placed{Group: "series", Unfit: true}},
			{"series/Quiet Station/Season 02/Quiet Station - S02E01.mkv", 5, Placed{Group: "series", Unfit: true}},
		},
	} {
		rels, missing := make([]string, len(files)), make([]int64, len(files))
		for i, f := range files {
			rels[i], missing[i] = f.rel, f.missing
		}
		for i, got := range Place(rels, missing) {
			if got != files[i].want {
				t.Errorf("%s: %s: placed %+v, want %+v", name, files[i].rel, got, files[i].want)
			}
		}
	}
}

func TestHasToken(t *testing.T) {
	for rel, want := range map[string]bool{
		"Stray - S01E01.mkv":              true,
		"[Grp] Stray_S02E03 [1080p].mkv":  true,
		"Lone Lantern (1999).mp4":         false,
		"Stray - 01.mkv":                  false,
		"Season 01/Stray - S01E01.mkv":    true,
		"[S01E01] Stray.mkv":              false, // inside brackets: not read
		"Stray.Cove.S1.E2.mkv":            true,
		"Stray Cove S01 E02 - Night.mkv":  true,
		"Stray Cove S01.E02 - Night.mkv":  true,
		"Stray Cove S01___E02.mkv":        true,
		"Stray Cove S01____E02.mkv":       false, // more than three between them
		"Stray Cove (S01E02).mkv":         false,
		"Stray Cove - Special S00E01.mkv": true,
	} {
		if got := HasToken(rel); got != want {
			t.Errorf("%s: %v, want %v", rel, got, want)
		}
	}
}
