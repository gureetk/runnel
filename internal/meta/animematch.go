// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/gureetk/runnel/internal/db"
)

// animeTiers are the anime types of anime-offline-database a film or a
// series of a library with the anime profile is looked for among, in
// order: a series' title is taken from a TV series' entry before an ONA's,
// and an ONA's before another kind's, so that an OVA or a special that
// shares its title does not leave it undecided.
var animeTiers = map[string][][]string{
	"movie":  {{"MOVIE"}},
	"series": {{"TV"}, {"ONA"}, {"OVA", "SPECIAL", "UNKNOWN", ""}},
}

// animeMatch is what the anime files match an item to.
type animeMatch struct {
	tmdb  string // the TMDB film or series
	anidb int
}

// byAnimeFiles looks a film or a series of a library with the anime
// profile up in the anime files, before any search
// (docs/06-library-and-metadata.md, section 6.5): its title, normalised,
// among the titles and synonyms of the anime AniDB has, of its kind and
// within a year of its year when both have one; then that anime through
// Anime-Lists to a TMDB series, or a film. It answers only when the
// entries found, of the first kind that has any, all lead to the same
// TMDB title, and for a series to the same season and offset; a series
// mapped to TMDB's specials, or a film to more than one, leaves it to the
// search. ok is false without both files, in another library, or when the
// files do not decide.
func (m *Matcher) byAnimeFiles(ctx context.Context, t db.MatchTarget) (match animeMatch, ok bool, err error) {
	title := normalise(t.Title)
	if t.Profile != "anime" || title == "" {
		return animeMatch{}, false, nil
	}
	if held, err := m.db.AnimeHeld(ctx); err != nil || !held {
		return animeMatch{}, false, err
	}
	entries, err := m.db.AnimeByTitle(ctx, title)
	if err != nil {
		return animeMatch{}, false, err
	}
	entries = slices.DeleteFunc(entries, func(e db.AnimeEntry) bool {
		return t.Year > 0 && e.Year > 0 && (e.Year < t.Year-1 || e.Year > t.Year+1)
	})
	for _, tier := range animeTiers[t.Type] {
		var found []db.AnimeEntry
		for _, e := range entries {
			if slices.Contains(tier, e.Type) {
				found = append(found, e)
			}
		}
		if len(found) == 0 {
			continue
		}
		first, ok := targetOf(t.Type, found[0])
		for _, e := range found[1:] {
			next, nok := targetOf(t.Type, e)
			ok = ok && nok && next == first
		}
		if !ok {
			return animeMatch{}, false, nil
		}
		return animeMatch{tmdb: first.id, anidb: found[0].AniDB}, true, nil
	}
	return animeMatch{}, false, nil
}

// animeTarget is the TMDB title Anime-Lists maps an entry to, for a film
// or a series: a series' with its season and offset, a film's when it
// names one.
type animeTarget struct {
	id             string
	season, offset int
}

// targetOf is the TMDB title an entry leads an item of a type to, and
// whether it leads it to one.
func targetOf(typ string, e db.AnimeEntry) (animeTarget, bool) {
	m := e.Map
	switch {
	case m == nil:
		return animeTarget{}, false
	case typ == "series":
		return animeTarget{strconv.Itoa(m.TMDBTV), m.TMDBSeason, m.TMDBOffset}, m.TMDBTV > 0 && m.TMDBSeason != 0
	}
	id := strings.TrimSpace(m.TMDBMovies)
	if n, err := strconv.Atoi(id); err != nil || n <= 0 {
		return animeTarget{}, false
	}
	return animeTarget{id: id}, true
}
