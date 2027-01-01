// SPDX-License-Identifier: GPL-3.0-or-later

package meta

// What the provider has no text for in the language the server is set to
// (docs/06-library-and-metadata.md, section 6.3; D120): TMDB falls back to
// no other language itself, so the English text is asked for and taken
// where the set language has none.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gureetk/runnel/internal/meta/tmdb"
)

// untranslated reports whether a title is none that a person who set the
// language l would know it by: an empty one, or the original one of
// another language with a letter that l is not written in, as TMDB gives a
// title that it has no translation of. An original title in Latin letters
// stays, and so does one in letters that the two languages share, as
// Russian and Ukrainian do, or Chinese and Japanese: a title is often the
// same in several languages, and nothing tells that from one not
// translated.
func untranslated(l tmdb.Locale, title, original, language string) bool {
	return title == "" || title == original && !sameLanguage(language, l.Language()) &&
		strings.ContainsFunc(title, func(r rune) bool {
			return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) && !unicode.In(r, scripts[l.Language()]...)
		})
}

// sameLanguage compares a title's original language with the one set. TMDB
// gives Cantonese as "cn", which is no code of ISO 639-1: it is Chinese
// here (docs/06-library-and-metadata.md, section 6.4).
func sameLanguage(original, set string) bool {
	if original == "cn" {
		original = "zh"
	}
	return original == set
}

// scripts are the letters that each language is written in, for the
// languages of ISO 639-1 that are not written in Latin ones: the script
// that Unicode's CLDR 48 has as the likely one of each, and Arabic for
// Punjabi too, as in Pakistan. Korean is Hangul alone: a title only in
// Chinese characters is not a Korean one.
var scripts = func() map[string][]*unicode.RangeTable {
	m := map[string][]*unicode.RangeTable{}
	for _, s := range []struct {
		languages string
		letters   *unicode.RangeTable
	}{
		{"ab av ba be bg ce cu cv kk kv ky mk mn os ru sr tg tt uk", unicode.Cyrillic},
		{"ar fa ks pa ps sd ug ur", unicode.Arabic},
		{"zh ja", unicode.Han}, {"ja", unicode.Hiragana}, {"ja", unicode.Katakana}, {"ko", unicode.Hangul},
		{"bh hi mr ne sa", unicode.Devanagari}, {"as bn", unicode.Bengali}, {"pa", unicode.Gurmukhi}, {"gu", unicode.Gujarati},
		{"or", unicode.Oriya}, {"ta", unicode.Tamil}, {"te", unicode.Telugu}, {"kn", unicode.Kannada}, {"ml", unicode.Malayalam},
		{"si", unicode.Sinhala}, {"dv", unicode.Thaana}, {"th", unicode.Thai}, {"lo", unicode.Lao}, {"km", unicode.Khmer},
		{"my", unicode.Myanmar}, {"bo dz", unicode.Tibetan}, {"am ti", unicode.Ethiopic}, {"he yi", unicode.Hebrew},
		{"el", unicode.Greek}, {"hy", unicode.Armenian}, {"ka", unicode.Georgian}, {"ii", unicode.Yi},
		{"cr iu oj", unicode.Canadian_Aboriginal}, {"ae", unicode.Avestan},
	} {
		for _, l := range strings.Fields(s.languages) {
			m[l] = append(m[l], s.letters)
		}
	}
	return m
}()

// placeholder reports whether an episode's name only counts it, such as
// "Folge 5" or "第 5 集" of episode 5: its number, once, with at most two
// words about it.
func placeholder(name string, number int) bool {
	digit := func(r rune) bool { return r >= '0' && r <= '9' }
	numbers := strings.FieldsFunc(name, func(r rune) bool { return !digit(r) })
	words := strings.FieldsFunc(name, func(r rune) bool { return digit(r) || !unicode.IsLetter(r) })
	return len(numbers) == 1 && numbers[0] == strconv.Itoa(number) && len(words) <= 2
}

// take is the English text where there is none.
func take(text *string, english string) { *text = cmp.Or(*text, english) }

// english reads the provider's English answer to a request into into, and
// reports whether it has one.
func english(ctx context.Context, p Provider, path string, q url.Values, age time.Duration, into any) (bool, error) {
	ans, err := p.Get(ctx, path, q, age)
	if err != nil || ans.Status != http.StatusOK {
		return false, err
	}
	if err := json.Unmarshal(ans.Body, into); err != nil {
		return false, fmt.Errorf("fetch: TMDB's English answer to %s: %w", path, err)
	}
	return true, nil
}

func (f *Fetcher) fillMovie(ctx context.Context, id string, m *tmdb.Movie, age time.Duration) error {
	title := untranslated(f.Locale, m.Title, m.OriginalTitle, m.OriginalLang)
	if f.Locale.Default() || !title && m.Overview != "" {
		return nil
	}
	var en tmdb.Movie
	if ok, err := english(ctx, f.provider, tmdb.MoviePath(id), tmdb.MovieQuery(), age, &en); err != nil || !ok {
		return err
	}
	if title {
		m.Title = cmp.Or(en.Title, m.Title)
	}
	take(&m.Overview, en.Overview)
	return nil
}

func (f *Fetcher) fillSeries(ctx context.Context, id string, s *tmdb.Series, age time.Duration) error {
	title := untranslated(f.Locale, s.Name, s.OriginalName, s.OriginalLang)
	if f.Locale.Default() || !title && s.Overview != "" {
		return nil
	}
	var en tmdb.Series
	if ok, err := english(ctx, f.provider, tmdb.SeriesPath(id), tmdb.SeriesQuery(), age, &en); err != nil || !ok {
		return err
	}
	if title {
		s.Name = cmp.Or(en.Name, s.Name)
	}
	take(&s.Overview, en.Overview)
	return nil
}

func (f *Fetcher) fillCollection(ctx context.Context, id string, c *tmdb.Collection, age time.Duration) error {
	if f.Locale.Default() || c.Name != "" && c.Overview != "" {
		return nil
	}
	var en tmdb.Collection
	if ok, err := english(ctx, f.provider, tmdb.CollectionPath(id), tmdb.CollectionQuery(), age, &en); err != nil || !ok {
		return err
	}
	take(&c.Name, en.Name)
	take(&c.Overview, en.Overview)
	return nil
}

// fillSeason gives a season and its episodes the English text that they
// lack. An episode without an overview whose name only counts it is taken
// for one not translated, and keeps that name where the English one only
// counts it too.
func fillSeason(ctx context.Context, p Provider, l tmdb.Locale, id string, n int, se *tmdb.Season, age time.Duration) error {
	lacking := se.Name == "" || se.Overview == ""
	for _, e := range se.Episodes {
		lacking = lacking || e.Name == "" || e.Overview == ""
	}
	if l.Default() || !lacking {
		return nil
	}
	var en tmdb.Season
	if ok, err := english(ctx, p, tmdb.SeasonPath(id, n), tmdb.SeasonQuery(), age, &en); err != nil || !ok {
		return err
	}
	take(&se.Name, en.Name)
	take(&se.Overview, en.Overview)
	for i := range se.Episodes {
		e := &se.Episodes[i]
		for _, o := range en.Episodes {
			if o.Number != e.Number {
				continue
			}
			if e.Name == "" || e.Overview == "" && placeholder(e.Name, e.Number) && !placeholder(o.Name, o.Number) {
				e.Name = cmp.Or(o.Name, e.Name)
			}
			take(&e.Overview, o.Overview)
			break
		}
	}
	return nil
}

// AliasesKept reads a series' alternative titles from the provider's answer
// that the cache holds, of any age, and whether it holds one: in the
// language that is set, or else in English. They are the same titles.
func (f *Fetcher) AliasesKept(ctx context.Context, tmdbID string) ([]string, bool, error) {
	for _, q := range []url.Values{f.Locale.Of(tmdb.SeriesQuery()), tmdb.SeriesQuery()} {
		c, found, err := f.db.CacheGet(ctx, tmdb.Provider, tmdb.CacheKey(tmdb.SeriesPath(tmdbID), q))
		if err != nil {
			return nil, false, err
		}
		var s tmdb.Series
		if found && c.Status == http.StatusOK && json.Unmarshal(c.Body, &s) == nil {
			return aliasesOf(s), true, nil
		}
	}
	return nil, false, nil
}

// SetLanguage makes what was fetched in another language than Locale due
// again, so that the rounds that queue fetches and searches ask for it, as
// for anything whose age has passed (db.SetMetadataLanguage). It is called
// at start, before the background work.
func (f *Fetcher) SetLanguage(ctx context.Context) error {
	l := cmp.Or(f.Locale, tmdb.Language)
	was, items, err := f.db.SetMetadataLanguage(ctx, string(l), tmdb.Language, f.Stale())
	if err == nil && was != string(l) {
		f.log.Info("the language of titles and details changed: what was fetched is fetched again", "was", was, "is", string(l), "items", items)
	}
	return err
}

// Stale is the time before which everything fetched is due again.
func (f *Fetcher) Stale() int64 { return f.now().Add(-Every).UnixMilli() - 1 }
