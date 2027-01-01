// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
	"github.com/gureetk/runnel/internal/parse"
)

// decimals gives the episodes that a decimal places, such as 08.5, the
// details of the provider's special that was shown where they are, where
// one alone was (D122; docs/06-library-and-metadata.md, section 6.9).
// season reads one of the series' seasons as the provider lists it, or an
// empty one. It reports whether a build has to title one from its name
// again. A season that the provider fails on leaves the decimals that need
// it as they are, and no others.
func (f *Fetcher) decimals(ctx context.Context, libraryID int64, all []db.Decimal, season func(int) (db.SeasonMetadata, error), now int64, of db.Title) (rebuild bool, err error) {
	specials, err := season(0)
	if err != nil {
		return false, err
	}
	// The special of each, and how many of them are at other places
	// between the same two episodes: one special is not two episodes.
	chosen := make([]*db.EpisodeMetadata, len(all))
	skip := make([]bool, len(all))
	var failed error
	if len(specials.Episodes) > 0 {
		for i, d := range all {
			if d.Unplaced || slices.ContainsFunc(all, func(o db.Decimal) bool {
				return !o.Unplaced && o.Season == d.Season && o.Order != d.Order && math.Floor(o.Order) == math.Floor(d.Order)
			}) {
				continue
			}
			from, to, err := around(d, season)
			if down := (*tmdb.UpstreamError)(nil); errors.As(err, &down) && !down.Away {
				if skip[i] = true; !errors.Is(failed, err) {
					failed = errors.Join(failed, err)
				}
				continue
			} else if err != nil {
				return false, err
			}
			chosen[i] = onlyBetween(specials.Episodes, from, to)
		}
	}
	for i, d := range all {
		if skip[i] {
			continue
		}
		untitled, err := f.db.ApplyDecimal(ctx, d, chosen[i], parse.SortTitle, now, of)
		if err != nil {
			return false, err
		}
		rebuild = rebuild || untitled
		if s := chosen[i]; s != nil && s.Still != "" {
			if err := f.want(ctx, libraryID, d.ID, "thumb", s.Still, of); err != nil {
				return false, err
			}
		}
	}
	return rebuild, failed
}

// around gives the dates of the episodes that a decimal stands between,
// empty where the provider lists none or gives it no date: by their
// numbers in its season, or in a running count by their places there, the
// last of a season being followed by the first of the next.
func around(d db.Decimal, season func(int) (db.SeasonMetadata, error)) (from, to string, err error) {
	s, err := season(d.Season)
	if err != nil {
		return "", "", err
	}
	n := int(d.Order)
	if !d.Running {
		return dateOf(s.Episodes, n), dateOf(s.Episodes, n+1), nil
	}
	in := inOrder(s.Episodes)
	from, to = dateAt(in, n), dateAt(in, n+1)
	if n == len(in) {
		next, err := season(d.Season + 1)
		if err != nil {
			return "", "", err
		}
		to = dateAt(inOrder(next.Episodes), 1)
	}
	return from, to, nil
}

func dateOf(eps []db.EpisodeMetadata, number int) string {
	for _, e := range eps {
		if e.Number == number {
			return e.Date
		}
	}
	return ""
}

// inOrder is a season's episodes by number, the first of each, as a
// running count takes them (db.ApplySeason).
func inOrder(eps []db.EpisodeMetadata) []db.EpisodeMetadata {
	eps = slices.Clone(eps)
	slices.SortStableFunc(eps, func(a, b db.EpisodeMetadata) int { return cmp.Compare(a.Number, b.Number) })
	return slices.CompactFunc(eps, func(a, b db.EpisodeMetadata) bool { return a.Number == b.Number })
}

func dateAt(eps []db.EpisodeMetadata, place int) string {
	if place < 1 || place > len(eps) {
		return ""
	}
	return eps[place-1].Date
}

// onlyBetween is the one special with a title that was first shown after
// from and before to, or nil where there is none, or more than one. Dates
// are as the provider gives them, 2010-02-25, which sort as text.
func onlyBetween(specials []db.EpisodeMetadata, from, to string) *db.EpisodeMetadata {
	if from == "" || to == "" {
		return nil
	}
	var only *db.EpisodeMetadata
	for _, s := range inOrder(specials) {
		if s.Date <= from || s.Date >= to {
			continue
		}
		if only != nil {
			return nil
		}
		only = &s
	}
	if only == nil || only.Title == "" {
		return nil
	}
	return only
}
