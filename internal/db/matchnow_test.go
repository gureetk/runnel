// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "testing"

// TestSameMatch: which saves of a match change nothing. A title on the
// review list is not the same once it is matched by hand, which takes it
// off: one that search was not sure of, one whose folder fits no rule
// (D59), and a series that is there twice (D121).
func TestSameMatch(t *testing.T) {
	has := Override{Provider: "tmdb", Value: "7", EpisodeOffset: 2, Numbering: "absolute"}
	other := has
	other.Value = "8"
	moved := has
	moved.SeasonOffset = 1
	plain := Override{Provider: "tmdb", Value: "7"}
	for _, c := range []struct {
		name string
		now  MatchNow
		o    Override
		want bool
	}{
		{"by hand", MatchNow{State: "manual", Override: has}, has, true},
		{"another title", MatchNow{State: "manual", Override: has}, other, false},
		{"another offset", MatchNow{State: "manual", Override: has}, moved, false},
		{"another numbering", MatchNow{State: "manual", Override: has}, Override{Provider: "tmdb", Value: "7", EpisodeOffset: 2}, false},
		{"by search", MatchNow{State: "matched", Override: plain}, plain, true},
		{"by Anime-Lists", MatchNow{State: "matched", Override: plain, Anime: Override{Numbering: "counted", EpisodeOffset: 12}}, plain, true},
		{"on review for its folder", MatchNow{State: "matched", Override: plain, Stray: true}, plain, false},
		{"on review as another's twin", MatchNow{State: "matched", Override: plain, Twice: true}, plain, false},
		{"for its folder, by hand", MatchNow{State: "manual", Override: plain, Stray: true}, plain, true},
		{"on review with an id", MatchNow{State: "review", Override: plain}, plain, false},
		{"unmatched", MatchNow{State: "unmatched"}, plain, false},
		{"left unmatched", MatchNow{State: "ignored", Override: Override{Provider: "none"}}, Override{Provider: "none"}, true},
		{"left unmatched, matched now", MatchNow{State: "ignored", Override: Override{Provider: "none"}}, plain, false},
	} {
		if got := c.now.Same(c.o); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
