// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import "testing"

func TestNormalise(t *testing.T) {
	for in, want := range map[string]string{
		"The Salt Road":               "salt road",
		"Tide Runner: The Lost Reef":  "tide runner the lost reef",
		"Tide Runner - The Lost Reef": "tide runner the lost reef",
		"Winter's Letters":            "winters letters",
		"Copper & Glass":              "copper and glass",
		"Ōkami no Uta":                "okami no uta",
		"Café Lumière":                "cafe lumiere",
		// The same names with each mark written after its letter.
		"To\u0304kyo\u0304 Lantern":                         "tokyo lantern",
		"Cafe\u0301 Lumie\u0300re":                          "cafe lumiere",
		"\u30ab\u3099\u30f3\u30bf\u3099\u30e0":              "\u30ac\u30f3\u30c0\u30e0",
		"\u30cf\u309a\u30f3 \u304b\u3099\u3063\u3053\u3046": "\u30d1\u30f3 \u304c\u3063\u3053\u3046",
		"\u30a6\u3099\u30a1":                                "\u30f4\u30a1",
		"\u041c\u043e\u0438\u0306":                          "мой",
		"I\u0307stanbul":                                    "istanbul",
		"波の音":                                               "波の音",
		"A":                                                 "a",
		"  Glass   Harbor (Remastered)":                     "glass harbor remastered",
	} {
		if got := normalise(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// TestScore: the near misses of a real library, with invented titles
// (P4: taken at 0.90 with a lead of 0.10).
func TestScore(t *testing.T) {
	for _, c := range []struct {
		name                string
		title               string
		year                int
		candTitle, candOrig string
		candYear            int
		want                float64
	}{
		{"same title and year", "Salt Road", 2005, "Salt Road", "", 2005, 1},
		{"a leading article", "The Salt Road", 2005, "Salt Road", "", 2005, 1},
		{"a year apart", "Winter Letters", 2018, "Winter Letters", "", 2019, 0.9},
		{"no year in the name", "Glass Harbor", 0, "Glass Harbor", "", 1958, 0.9},
		{"the same title another year", "Salt Road", 2005, "Salt Road", "", 2019, 0.8},
		{"a sequel", "Tide Runner", 2005, "Tide Runner 2", "", 2008, 0.45},
		{"the original title", "波の音", 2010, "Sound of Waves", "波の音", 2010, 1},
		{"a romanised title", "Nami no Oto", 2010, "Sound of Waves", "波の音", 2010, 0.4},
	} {
		if got := round3(Score(c.title, c.year, c.candTitle, c.candOrig, c.candYear)); got != round3(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, round3(c.want))
		}
	}
}

func TestDecide(t *testing.T) {
	c := func(scores ...float64) []Candidate {
		var out []Candidate
		for _, s := range scores {
			out = append(out, Candidate{Score: s})
		}
		return out
	}
	for _, tc := range []struct {
		cands []Candidate
		want  string
	}{
		{nil, "no_results"},
		{c(1), ""},
		{c(0.9), ""},
		{c(0.899), "low_score"},
		{c(1, 0.9), ""},
		{c(1, 0.901), "too_close"},
		{c(0.9, 0.9), "too_close"},
		{c(1, 0.692), ""},
	} {
		if got := decide(tc.cands).reason; got != tc.want {
			t.Errorf("%v: %q, want %q", tc.cands, got, tc.want)
		}
	}
}

// TestMarks: titles that differ only in a number or a sequel word are not
// taken for one another, however the number is written.
func TestMarks(t *testing.T) {
	for _, c := range [][2]string{
		{"Hoshi no Tsuri Part 1", "Hoshi no Tsuri Part 2"},
		{"Hoshi no Tsuri Cour 2", "Hoshi no Tsuri"},
		{"Harbor of Glass Part One", "Harbor of Glass Part Two"},
		{"The Long Winter Part A", "The Long Winter Part B"},
		{"7 Lanterns", "8 Lanterns"},
		{"Room 104", "Room 105"},
		{"2001: Sea Voyage", "2002: Sea Voyage"},
		{"Quiet Station II", "Quiet Station III"},
		{"Quiet Station Season 2", "Quiet Station Season 3"},
		{"Glass Harbor Chronicles", "Glass Harbor Chronicles Zero"},
		{"Glass Harbor Chronicles", "Glass Harbor Chronicles R"},
		{"Kawa no Michi", "Kawa no Michi 2"},
		{"冬の港の物語 第1部", "冬の港の物語 第2部"},
		{"冬の港の物語 第一部", "冬の港の物語 第二部"},
		{"冬の港の物語 前編", "冬の港の物語 後編"},
		{"Северный маяк 2", "Северный маяк 3"},
	} {
		if got := Score(c[0], 2010, c[1], "", 2010); got >= Accept {
			t.Errorf("%q would take %q: %v", c[0], c[1], got)
		}
		if got := Score(c[1], 2010, c[0], "", 2010); got >= Accept {
			t.Errorf("%q would take %q: %v", c[1], c[0], got)
		}
	}
	// One title, written two ways.
	for _, c := range [][2]string{
		{"Quiet Station 2", "Quiet Station II"},
		{"Quiet Station 5", "Quiet Station V"},
		{"Lantern Unit 01", "Lantern Unit 1"},
		{"The 10000 Lanterns", "The 10,000 Lanterns"},
		{"冬の港の物語 第2部", "冬の港の物語 第二部"},
		{"冬の港の物語 ２", "冬の港の物語 2"},
	} {
		if got := Score(c[0], 2010, c[1], "", 2010); got < Accept {
			t.Errorf("%q would not take %q: %v (%q and %q)", c[0], c[1], got, marks(normalise(c[0])), marks(normalise(c[1])))
		}
	}
	// Either of a candidate's titles may be the one.
	if got := round3(Score("Lantern Quay 2", 2010, "Lantern Quay Returns", "Lantern Quay 2", 2010)); got != 1 {
		t.Errorf("by the original title: %v", got)
	}
}
