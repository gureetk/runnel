// SPDX-License-Identifier: GPL-3.0-or-later

// Package parse reads names: what film, or which episode of which series,
// a file is, from its path below its root. It implements the conventions
// of docs/06-library-and-metadata.md, section 4, and no others.
package parse

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gureetk/runnel/internal/fold"
)

// The confidence classes, from surest to least sure
// (docs/06-library-and-metadata.md, sections 4.1 and 4.3).
const (
	Explicit = "explicit" // an SxxEyy token; for a film, a name with its year
	Anchored = "anchored" // the number after the series' own title
	Dash     = "dash"     // a number after " - "
	Guess    = "guess"    // the last number that stands alone; a film without a year
	// Unnumbered is a video in a series' folder whose name gives no
	// episode number, or only a decimal: an episode without a number (D51).
	Unnumbered = "unnumbered"
	None       = "none" // nothing usable: the file makes no item
)

// Classes lists the classes in order.
var Classes = []string{Explicit, Anchored, Dash, Guess, Unnumbered, None}

// Film is what a film's path gives.
type Film struct {
	Key   string // the item's key: its folder, or the lone file
	Title string
	Year  int
	Class string
}

// Episode is what an episode's path gives.
type Episode struct {
	SeriesKey   string // the series' folder
	SeriesTitle string
	SeriesYear  int
	Season      int // 0 is the specials
	Episode     int
	EpisodeEnd  int // set for a file that holds several episodes
	Class       string
	Note        string // what the report should show, such as a season that disagrees with its folder

	// For an episode without a number (class unnumbered): Decimal is the
	// decimal its name gives, such as 8.5, which places it after episode
	// 8, or 0; Title is its name without brackets, which titles it.
	Decimal float64
	Title   string
	// Token is set where the name writes the decimal with its season, as
	// SxxEyy or 1x05 do: it is one of that season's.
	Token bool

	// Extra is set where a word in the name, such as NCOP, says that the
	// file is an extra of the series. Its class is none: it makes no
	// item, and the parse report leaves it out, as it leaves out the
	// extras the scanner tells by their folders and suffixes.
	Extra bool
	// Special is set where such a word, as OVA, says that the file is a
	// special without a number.
	Special bool

	// lead is the number that begins the name, before a dash, as in
	// "017 - The Kite", when hasLead is set. ParseEpisodes trusts it when
	// every video in the folder has one and no two are the same.
	lead    int
	hasLead bool
	// leadDecimal is set when the name begins with a decimal before a
	// dash, as in "08.5 - Recap": the name follows the folder's numbering,
	// but its number is not read.
	leadDecimal bool
	// dirNotes are the notes about the file's folders, which hold whatever
	// number the name gives.
	dirNotes []string
}

var (
	brackets   = regexp.MustCompile(`\[[^\]]*\]|\{[^}]*\}`)
	parens     = regexp.MustCompile(`\([^)]*\)`)
	yearParens = regexp.MustCompile(`\((\d{4})\)`)
	spaces     = regexp.MustCompile(`\s+`)
	nonWord    = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	wordRun    = regexp.MustCompile(`[\p{L}\p{N}]+`)

	// An SxxEyy token. It starts the name or follows a character that is
	// not a letter or a digit, so an underscore separates it as a space does.
	token = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(S(\d{1,4})[ ._-]{0,3}EP?(\d{1,4}))`)
	// What can follow a token, or the end of a range, to extend the range:
	// E03 (after a dash, an ampersand, a plus, a comma, a space, a dot or an
	// underscore, or nothing), -03, and -S01E03 with the same season.
	rangeE     = regexp.MustCompile(`(?i)^[ ._]?[-&+,]?[ ._]?EP?(\d{1,4})`)
	rangeNum   = regexp.MustCompile(`^[-~](\d{1,4})`)
	rangeToken = regexp.MustCompile(`(?i)^ ?- ?S(\d{1,4})[ ._-]{0,3}E(\d{1,4})`)

	// 1x05, perhaps with the end of a range, 1x05-06: a season of one or two
	// digits and an episode of two.
	crossed = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])((\d{1,2})x(\d{2}))(?:$|[^\p{L}\p{N}])`)
	// A season and an episode written out, "Season 1 Episode 5", which is
	// read where a season folder says a season too.
	spelled = regexp.MustCompile(`(?i)(?:^|[\s_.])season[\s_.]+(\d{1,2})[\s_.]+(?:-[\s_.]+)?(?:episode|ep)[\s_.]*(\d{1,4})(?:v\d+)?(?:$|[^\p{L}\p{N}])`)
	// An episode as Japanese and Chinese names write it: 第05話.
	ordinal = regexp.MustCompile(`第[\s_]*(\d{1,4})[\s_]*(?:話|话|集)`)
	// A bracketed group that holds a number alone, perhaps with a version.
	bracketed = regexp.MustCompile(`\[\s*(\d{1,3})(?:v\d)?\s*\]`)

	// seasonBefore is a season and then the episode's number, as "S2 - 05",
	// "Season 2 - 05", "2nd Season - 05" and "Second Season - 05" write
	// them. seasonAside is a season in round brackets, which cleaned drops.
	seasonBefore = regexp.MustCompile(`(?i)(?:^|[\s_.])(?:s(\d{1,2})|season[\s_.]+(\d{1,2})|(\d{1,2}(?:st|nd|rd|th)|second|third|fourth|fifth)[\s_.]+season)` +
		`[\s_.]+(?:-[\s_.]+)?(?:(?:episode|ep|e)[\s_.]*)?(\d{1,4})(?:v\d+)?(?:$|[\s_~+&-]|\.\d{1,2}(?:$|[^\d])|\.[^\d])`)
	seasonAside   = regexp.MustCompile(`(?i)\(season[\s_.]*(\d{1,2})\)`)
	leadingDigits = regexp.MustCompile(`^\d+`)
	seasonDir     = regexp.MustCompile(`(?i)^season[ ._-]*(\d{1,4})$`)
	// A number after " - ": the dash between spaces or underscores. E and EP
	// before the number are read as "episode".
	afterDash = regexp.MustCompile(`(?i)(?:^|[\s_])-[\s_]+(?:ep?)?(\d{1,4})(?:v\d+)?(?:[\s_]|$)`)
	// A word that is a number standing alone: 1 to 4 digits, perhaps after E
	// or EP, perhaps with a version suffix such as 05v2.
	// Also 05of12, and 05a to 05d where a number is split.
	number = regexp.MustCompile(`(?i)^(?:ep?)?(?:(\d{1,4})(?:v\d+|of\d{1,3})?|(\d{2,3})[a-d])$`)
	// A number that begins a name, before a dash between spaces or
	// underscores: "017 - The Kite", "017_-_The Kite". E and EP before it,
	// and a version suffix after it, are allowed, as in step 3. A decimal
	// part is caught so that "08.5 - Recap" is known to follow the numbering.
	leading = regexp.MustCompile(`(?i)^(?:ep?)?(\d{1,4})(\.\d{1,2})?(?:v\d+)?[\s_]*-[\s_]`)
	// A decimal such as 12.5: a number, a dot and one or two digits, where
	// the number does not follow a dot, so that dots between words are not
	// taken for decimal points.
	decimal = regexp.MustCompile(`(?:^|[^.\d])(\d{1,4})\.(\d{1,2})(?:$|[^.\d\p{L}])`)
	// A dash between spaces or underscores, as afterDash reads one.
	dash = regexp.MustCompile(`(?:^|[\s_])-[\s_]`)
	// One of the words below glued to its number, perhaps with a version
	// suffix: NCOP1, SP02, OVA2v2.
	glued = regexp.MustCompile(`^(ncop|nced|pv|cm|menu|trailer|preview|teaser|promo|commentary|ova|oad|specials|special|sp|movie|recap|extra|bonus)(\d{1,4})(?:v\d+|[a-d])?$`)

	// What follows the number of a file that holds several episodes, when
	// its name has no SxxEyy token: -06, ~06 and -E06, as in "05-06".
	numRange = regexp.MustCompile(`(?i)^[-~]e?(\d{1,4})`)
	// Two episodes joined otherwise: "05 & 06", "05+06", "05 - 06". Read
	// only where the second is the next one, written as wide, and nothing
	// but a title after a dash follows.
	looseRange = regexp.MustCompile(`(?i)^(?:[ ]?[&+][ ]?|[ _][-~][ _])(?:ep?)?(\d{1,4})(?:v\d+)?(?:[ ._]*$|[ _]+-[ _])`)
	// A name's parts that describe the file and hold numbers that would
	// stand alone as words, found by technical: a dotted video codec
	// (H.264), a bit depth (10-bit), MPEG-2 and MPEG-4, an audio codec and
	// its channels (DDP.5.1, AAC 2.0, DTS-HD.MA.7.1, TrueHD.Atmos.7.1), and
	// the range of a name written as 1x05-06.
	technicalParts = regexp.MustCompile(`(?i)` + strings.Join([]string{
		`[hx][. ]26[45]`,
		`vc-?1`,
		`\d{1,2}[- ]?bit`,
		`mpeg-?[24]`,
		`(?:(?:e?ac-?3|aac|ddpa?|ddp?|dd\+|dts(?:[-.]?hd)?(?:[-. ]?(?:ma|hra|x))?|truehd|flac|opus|atmos|l?pcm|vorbis)[ ._-]?)+[1-9][. ][0-2](?:\.\d)?(?:ch)?`,
		`[1-9]\.[0-2]ch`,
		`\d{1,3}(?:\.\d{1,3})?[ .]?fps`,
		`crf[ .-]?\d{1,2}`,
		`\d{1,4}(?:\.\d{1,2})?[ ]?[gm]b`,
		`\d{3,4}[ ]?x[ ]?\d{3,4}`,
	}, "|"))
)

// The words that, between a series' title and the number, say that a file
// is not an episode (docs/06-library-and-metadata.md, section 4.3). With
// one of extraWords the file is an extra of the series; with one of
// specialWords it is a special without a number. glued holds both lists.
var (
	extraWords   = map[string]bool{"ncop": true, "nced": true, "pv": true, "cm": true, "menu": true, "trailer": true, "preview": true, "teaser": true, "promo": true, "commentary": true}
	specialWords = map[string]bool{"ova": true, "oad": true, "special": true, "specials": true, "sp": true, "movie": true, "recap": true, "extra": true, "bonus": true}
	// Words that are no part of a title, so that they count also after a
	// title that is not the folder's, as in another language.
	anyTitleWords = map[string]bool{"ncop": true, "nced": true, "ova": true, "oad": true}
	// Two words that say it together and neither alone: "Creditless OP" is
	// an opening without credits, where "OP" alone is also an opus (D71,
	// D79). Keyed by the two words in lower case, with a space between.
	extraPhrases = map[string]bool{
		"creditless op": true, "creditless ed": true, "creditless opening": true, "creditless ending": true,
		"clean op": true, "clean ed": true, "clean opening": true, "clean ending": true,
		"textless op": true, "textless ed": true, "textless opening": true, "textless ending": true,
		"nc op": true, "nc ed": true, "nc opening": true, "nc ending": true,
		"credit op": true, "credit ed": true, "credit opening": true, "credit ending": true,
	}
	specialPhrases = map[string]bool{"picture drama": true, "mini anime": true}
	// Words that may stand between such a word and its number, as in
	// "OVA Episode 2".
	episodeWords = map[string]bool{"e": true, "ep": true, "episode": true}
)

// isYear reports whether a word is a year: four digits, from 1880 to
// 2100, as a year in brackets is read (section 4.1).
func isYear(w word) bool {
	if len(w.text) != 4 {
		return false
	}
	n, err := strconv.Atoi(w.text)
	return err == nil && n >= 1880 && n <= 2100
}

// name reads a folder's or a file's name as a title and a year:
// "Name (year) [ids]". Brackets are dropped; IDs reads the ids in them.
func name(s string) (title string, year int) {
	s = brackets.ReplaceAllString(s, " ")
	if m := yearParens.FindAllStringSubmatchIndex(s, -1); m != nil {
		last := m[len(m)-1]
		y, _ := strconv.Atoi(s[last[2]:last[3]])
		if y >= 1880 && y <= 2100 {
			year = y
			s = s[:last[0]]
		}
	}
	s = parens.ReplaceAllString(s, " ")
	s = strings.Trim(spaces.ReplaceAllString(s, " "), " -._")
	return s, year
}

// normal is a name in the form names are compared in: lower case, every
// run of other characters one space.
func normal(s string) string {
	return strings.TrimSpace(nonWord.ReplaceAllString(strings.ToLower(s), " "))
}

// Base is a file's name without its folders and its extension.
func Base(rel string) string {
	b := path.Base(rel)
	return strings.TrimSuffix(b, path.Ext(b))
}

// SeasonFolder reads a season folder's name: Season and a number, or
// Specials, which is season 0, either with a year after it, as in
// "Season 1 (2020)" (D80). Any other name is not a season folder
// (docs/06-library-and-metadata.md, section 4.2).
func SeasonFolder(dir string) (int, bool) {
	// A year is read as any folder's is. It is what would otherwise make
	// the folder above read as a category of titles (section 4.9 there).
	if title, year := name(dir); year != 0 {
		dir = title
	}
	if m := seasonDir.FindStringSubmatch(dir); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	if strings.EqualFold(dir, "specials") {
		return 0, true
	}
	return 0, false
}

// ParseFilm reads a film from its path below the root: a folder
// "Name (year) [ids]" holding the film, or a lone file "Name (year).ext"
// at the top.
func ParseFilm(rel string) Film {
	var f Film
	if top, _, nested := strings.Cut(rel, "/"); nested {
		f.Key = top
		f.Title, f.Year = name(top)
	} else {
		f.Key = rel
		f.Title, f.Year = name(Base(rel))
	}
	switch {
	case f.Title == "":
		f.Class = None
	case f.Year == 0:
		f.Class = Guess
	default:
		f.Class = Explicit
	}
	return f
}

// word is a run of letters and digits in a cleaned name, lower case, with
// where it stands.
type word struct {
	text       string
	start, end int
}

func words(s string) []word {
	var out []word
	for _, loc := range wordRun.FindAllStringIndex(s, -1) {
		out = append(out, word{text: strings.ToLower(s[loc[0]:loc[1]]), start: loc[0], end: loc[1]})
	}
	return out
}

// numberOf reads a word that is a number standing alone.
func numberOf(w word) (int, bool) {
	m := number.FindStringSubmatch(w.text)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1] + m[2])
	return n, true
}

// fileName is a file's base name without its bracketed groups, read as
// words, for steps 3 to 6 of docs/06-library-and-metadata.md, section 4.3.
type fileName struct {
	clean string
	ws    []word
	date  []bool // the words that are a date's parts, which are not numbers
	// cut is set where the name begins with the first word of a longer
	// title of the series and not with all of it: "SP - 05" in
	// "SP - Security Police". The word is then the title, and marks nothing.
	cut bool
}

func readName(clean string) fileName {
	f := fileName{clean: clean, ws: words(clean)}
	f.date = make([]bool, len(f.ws))
	// A date: a year, a month and a day, with the same mark between each,
	// 2024-05-17, 2024.05.17, 2024_05_17 or 2024 05 17; or the day, the
	// month and the year, or the month, the day and the year, 17.05.2024
	// and 05-17-2024.
	for i := 0; i+2 < len(f.ws); i++ {
		a, b, c := f.ws[i], f.ws[i+1], f.ws[i+2]
		sep := clean[a.end:b.start]
		if len(sep) != 1 || !strings.Contains("-._ ", sep) || clean[b.end:c.start] != sep {
			continue
		}
		switch {
		case isYear(a) && twoDigits(b) && twoDigits(c) && monthAndDay(b, c):
		case isYear(c) && twoDigits(a) && twoDigits(b) && (monthAndDay(a, b) || monthAndDay(b, a)):
		default:
			continue
		}
		f.date[i], f.date[i+1], f.date[i+2] = true, true, true
		i += 2
	}
	// A year of two digits, 24-03-05, and a day or a month of one, 5.3.2024:
	// with dashes or dots only, which words are not parted by.
	for i := 0; i+2 < len(f.ws); i++ {
		a, b, c := f.ws[i], f.ws[i+1], f.ws[i+2]
		sep := clean[a.end:b.start]
		if f.date[i] || (sep != "-" && sep != ".") || clean[b.end:c.start] != sep {
			continue
		}
		short := twoDigits(a) && twoDigits(b) && twoDigits(c) && monthAndDay(b, c)
		long := isYear(c) && oneOrTwoDigits(a) && oneOrTwoDigits(b) && (monthAndDay(a, b) || monthAndDay(b, a))
		if short || long {
			f.date[i], f.date[i+1], f.date[i+2] = true, true, true
			i += 2
		}
	}
	f.namedMonths()
	return f
}

var (
	months = map[string]bool{"january": true, "february": true, "march": true, "april": true, "may": true, "june": true, "july": true,
		"august": true, "september": true, "october": true, "november": true, "december": true,
		"jan": true, "feb": true, "mar": true, "apr": true, "jun": true, "jul": true, "aug": true, "sep": true, "sept": true, "oct": true, "nov": true, "dec": true}
	weekdays = map[string]bool{"monday": true, "tuesday": true, "wednesday": true, "thursday": true, "friday": true, "saturday": true, "sunday": true}
	dayOf    = regexp.MustCompile(`^(\d{1,2})(?:st|nd|rd|th)?$`)
)

// namedMonths marks the dates that name their month: 5 March 2024,
// 05-Mar-2024, March 5, 2024, and with the weekday in place of the year,
// Tuesday 5 March. A day and a month alone are not taken for a date.
func (f fileName) namedMonths() {
	// joined reports whether only what stands within a date is between
	// word i and the one after it.
	joined := func(i int) bool {
		if i < 0 || i+1 >= len(f.ws) {
			return false
		}
		gap := f.clean[f.ws[i].end:f.ws[i+1].start]
		return len(gap) == 1 && strings.Contains("-._ ,", gap) || gap == ", "
	}
	day := func(i int) bool {
		if i < 0 || i >= len(f.ws) {
			return false
		}
		m := dayOf.FindStringSubmatch(f.ws[i].text)
		if m == nil {
			return false
		}
		n, _ := strconv.Atoi(m[1])
		return n >= 1 && n <= 31
	}
	mark := func(from, to int) {
		for k := from; k <= to; k++ {
			f.date[k] = true
		}
	}
	for i, w := range f.ws {
		if !months[w.text] {
			continue
		}
		switch {
		case day(i-1) && joined(i-1) && joined(i) && isYear(f.ws[i+1]):
			mark(i-1, i+1)
		case joined(i) && day(i+1) && joined(i+1) && isYear(f.ws[i+2]):
			mark(i, i+2)
		case day(i-1) && joined(i-1) && joined(i-2) && weekdays[f.ws[i-2].text]:
			mark(i-2, i)
		}
	}
}

// oneOrTwoDigits reports whether a word is a number of one or two digits.
func oneOrTwoDigits(w word) bool {
	_, err := strconv.Atoi(w.text)
	return len(w.text) <= 2 && err == nil
}

// twoDigits reports whether a word is two digits, as a month and a day are
// written in a date.
func twoDigits(w word) bool {
	_, err := strconv.Atoi(w.text)
	return len(w.text) == 2 && err == nil
}

// monthAndDay reports whether the words m and d, two digits each, are a
// month from 1 to 12 and a day from 1 to 31.
func monthAndDay(m, d word) bool {
	mm, _ := strconv.Atoi(m.text)
	dd, _ := strconv.Atoi(d.text)
	return mm >= 1 && mm <= 12 && dd >= 1 && dd <= 31
}

// num reads word i as a number: one that stands alone, as numberOf reads
// it, or one of the words that say a file is not an episode glued to its
// number, such as NCOP1, which is returned with it. A date's parts are not
// numbers.
func (f fileName) num(i int) (n int, label string, ok bool) {
	if f.date[i] {
		return 0, "", false
	}
	if m := glued.FindStringSubmatch(f.ws[i].text); m != nil {
		n, _ = strconv.Atoi(m[2])
		return n, m[1], true
	}
	n, ok = numberOf(f.ws[i])
	return n, "", ok
}

// dashedAfter reports whether a dash between spaces or underscores stands
// between word i and the word after it, or after word i at the end.
func (f fileName) dashedAfter(i int) bool {
	end := len(f.clean)
	if i+1 < len(f.ws) {
		end = f.ws[i+1].start
	}
	return strings.Contains(f.clean[f.ws[i].end:end], "-")
}

// notEpisode finds the word, of extraWords and specialWords, or the first of
// the two of extraPhrases and specialPhrases, that says the file is not an
// episode: the index of the word that holds it, or -1. label gives it. from is the first word after the series'
// title and its year, or 0 for a name that does not begin with the title;
// at are the words that hold the numbers the step reads. The word counts
// where it stands:
//
//   - glued to one of those numbers (NCOP1);
//   - right before one of them, with spaces, dots or underscores between,
//     and perhaps E, EP or Episode ("OVA Episode 2"). After the series'
//     title (from > 0) a dash may stand between too ("Title OVA - 02").
//     In a name that does not begin with the title, the word must begin
//     the name or follow a dash ("NCED 02", "Other Title - NCED 02"):
//     there, words before it may be the file's own title, which may end
//     in such a word;
//   - right after the first dash after the title, followed by a number,
//     a dash or nothing ("Title 2 - NCOP 1", "Title S2 - NCOP");
//   - as the first word after the title, followed by a dash or nothing
//     ("Title OVA - The Lost Lantern", "NCED").
func (f fileName) notEpisode(from int, at ...int) int {
	for _, i := range at {
		if i < from || i >= len(f.ws) {
			continue
		}
		if _, label, ok := f.num(i); ok && label != "" {
			return i
		}
		for j := i - 1; j >= from; j-- {
			if from == 0 && f.dashedAfter(j) && !anyTitleWords[f.ws[j].text] {
				break
			}
			if episodeWords[f.ws[j].text] {
				continue
			}
			if k := f.listedEnding(j); k >= from && (from > 0 || k == 0 || f.dashedAfter(k-1) || anyTitleWords[f.ws[k].text]) {
				return k
			}
			break
		}
	}
	// followed is true where word i is followed by a number, a dash or
	// nothing, perhaps with E, EP or Episode before the number.
	followed := func(i int) bool {
		if i+1 >= len(f.ws) || f.dashedAfter(i) {
			return true
		}
		j := i + 1
		if episodeWords[f.ws[j].text] && j+1 < len(f.ws) {
			j++
		}
		_, _, ok := f.num(j)
		return ok
	}
	start := 0
	if from > 0 {
		start = f.ws[from-1].end
	}
	if loc := dash.FindStringIndex(f.clean[start:]); loc != nil {
		for k := from; k < len(f.ws); k++ {
			if f.ws[k].start < start+loc[1] {
				continue
			}
			if _, label, ok := f.num(k); ok && label != "" {
				return k
			}
			if last := f.listedAt(k); last >= 0 && followed(last) {
				return k
			}
			break
		}
	}
	if last := f.listedAt(from); last >= 0 && (last+1 == len(f.ws) || f.dashedAfter(last)) {
		return from
	}
	return -1
}

// listedAt gives the index of the last word of the listing that begins at
// word i, a word of extraWords or specialWords or two of the phrases, or -1
// when none begins there. The two words of a phrase have only spaces, dots
// or underscores between.
func (f fileName) listedAt(i int) int {
	if i < 0 || i >= len(f.ws) || (i == 0 && f.cut) {
		return -1
	}
	if w := f.ws[i].text; extraWords[w] || specialWords[w] {
		return i
	}
	if i+1 < len(f.ws) && !f.dashedAfter(i) {
		if p := f.ws[i].text + " " + f.ws[i+1].text; extraPhrases[p] || specialPhrases[p] {
			return i + 1
		}
	}
	return -1
}

// listedEnding gives the index of the first word of the listing that ends
// at word j, or -1 when none does.
func (f fileName) listedEnding(j int) int {
	if f.listedAt(j) == j {
		return j
	}
	if j > 0 && f.listedAt(j-1) == j {
		return j - 1
	}
	return -1
}

// label is the word of extraWords or specialWords that word i holds, in
// lower case and as the name writes it: "ncop" and "NCOP" for NCOP1. For
// the first word of a phrase it is both words: "clean op" and "Clean.OP".
func (f fileName) label(i int) (lower, as string) {
	if last := f.listedAt(i); last > i {
		return f.ws[i].text + " " + f.ws[last].text, f.clean[f.ws[i].start:f.ws[last].end]
	}
	lower = f.ws[i].text
	if m := glued.FindStringSubmatch(lower); m != nil {
		lower = m[1]
	}
	return lower, f.clean[f.ws[i].start : f.ws[i].start+len(lower)]
}

// decimals gives, where the parts of every decimal in s start, the
// decimal's value: 12.5 at the start of 12 and at the start of 5.
func decimals(s string) map[int]float64 {
	out := map[int]float64{}
	for _, m := range decimal.FindAllStringSubmatchIndex(s, -1) {
		v, _ := strconv.ParseFloat(s[m[2]:m[3]]+"."+s[m[4]:m[5]], 64)
		out[m[2]], out[m[4]] = v, v
	}
	return out
}

// rangeEnd reads what follows an SxxEyy token for the last episode of a
// file that holds several: -E03, E03, " - E03", -03 and -S01E03, as often
// as they repeat. It returns 0 when there is none. Like Jellyfin, it does
// not read a number that runs on into a digit, a p or an i, as in
// S01E14-1080p, and an end must come after the start.
func rangeEnd(rest string, season, first int) int {
	end, last := 0, first
	ok := func(i int) bool { return i >= len(rest) || !strings.ContainsRune("0123456789iIpP", rune(rest[i])) }
	for {
		var n, used int
		if m := rangeE.FindStringSubmatchIndex(rest); m != nil && ok(m[1]) {
			n, _ = strconv.Atoi(rest[m[2]:m[3]])
			used = m[1]
		} else if m := rangeNum.FindStringSubmatchIndex(rest); m != nil && ok(m[1]) {
			n, _ = strconv.Atoi(rest[m[2]:m[3]])
			used = m[1]
		} else if m := rangeToken.FindStringSubmatchIndex(rest); m != nil && ok(m[1]) {
			if s, _ := strconv.Atoi(rest[m[2]:m[3]]); s != season {
				return end
			}
			n, _ = strconv.Atoi(rest[m[4]:m[5]])
			used = m[1]
		} else {
			return end
		}
		if n <= last || !near(n, last) {
			return end
		}
		end, last, rest = n, n, rest[used:]
	}
}

// technical is a name with the parts that describe the file, not the
// episode, blanked out: each of technicalParts that stands apart from the
// letters and digits around it becomes spaces, so the name keeps its
// length and every position in it is where it was. Its numbers are not
// episode numbers: "H.264" is not episode 264, nor "5.1" of "DDP.5.1"
// episode 5 or a decimal.
func technical(clean string) string {
	isWordRune := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	var out []byte
	for _, m := range technicalParts.FindAllStringIndex(clean, -1) {
		before, _ := utf8.DecodeLastRuneInString(clean[:m[0]])
		after, _ := utf8.DecodeRuneInString(clean[m[1]:])
		if (m[0] > 0 && isWordRune(before)) || (m[1] < len(clean) && isWordRune(after)) {
			continue
		}
		if out == nil {
			out = []byte(clean)
		}
		for i := m[0]; i < m[1]; i++ {
			out[i] = ' '
		}
	}
	if out == nil {
		return clean
	}
	return string(out)
}

// numberRange reads the end of a range after a number that ends at byte
// end of s: "05-06" and "05~06", "E05-E06". It returns 0 when there is no
// range: the end must come after the start, must not run on into a digit,
// a p or an i ("-1080p"), and must not be part of a date or a decimal
// ("05-17-2024", "05-06.5").
func numberRange(s string, end, first int) int {
	rest := s[end:]
	m := numRange.FindStringSubmatchIndex(rest)
	if m == nil {
		// The next episode, written as wide as this one.
		if m = looseRange.FindStringSubmatchIndex(rest); m != nil {
			width := 0
			for width < end && s[end-1-width] >= '0' && s[end-1-width] <= '9' {
				width++
			}
			if n, _ := strconv.Atoi(rest[m[2]:m[3]]); n == first+1 && m[3]-m[2] == width && width > 1 {
				return n
			}
		}
		return 0
	}
	if after := rest[m[1]:]; after != "" {
		if strings.ContainsRune("0123456789iIpP", rune(after[0])) {
			return 0
		}
		if len(after) > 1 && strings.ContainsRune("-~./", rune(after[0])) && after[1] >= '0' && after[1] <= '9' {
			return 0
		}
	}
	n, _ := strconv.Atoi(rest[m[2]:m[3]])
	if n <= first || !near(n, first) {
		return 0
	}
	return n
}

// near reports whether a number of four digits can end a range that begins
// at first: a running count's next episodes, and not a year or a
// resolution after an episode's number.
func near(n, first int) bool { return n < 1000 || n-first <= 10 }

// ParseEpisode reads an episode from its path below the root: the series'
// folder at the top, perhaps a season folder in it, and the file, whose
// name only has to give the episode's number.
func ParseEpisode(rel string) Episode {
	parts := strings.Split(rel, "/")
	if len(parts) < 2 {
		// A file at the top of a shows library has no series folder.
		return Episode{Class: None, Note: "not in a series folder"}
	}
	e := Episode{SeriesKey: parts[0], Season: 1}
	e.SeriesTitle, e.SeriesYear = name(parts[0])
	if e.SeriesTitle == "" {
		return Episode{SeriesKey: parts[0], Class: None, Note: "the series folder has no title"}
	}
	var notes []string
	folderSeason := -1
	dirs := parts[1 : len(parts)-1]
	if len(dirs) > 0 {
		if n, ok := SeasonFolder(dirs[0]); ok {
			folderSeason, e.Season = n, n
			dirs = dirs[1:]
		}
	}
	for _, d := range dirs {
		notes = append(notes, "in the folder "+strconv.Quote(d)+", which is not a season folder")
	}
	done := func(class string, note ...string) Episode {
		e.Class = class
		e.dirNotes = notes
		e.Note = strings.Join(append(slices.Clip(notes), note...), "; ")
		return e
	}

	// 1. Bracketed groups go: [Group], [1080p], (…).
	clean := cleaned(Base(rel))

	// A number that begins the name, for ParseEpisodes, which reads it
	// against the folder's other videos. The series' year there is not
	// one: "Paper Comets (2005)/2005 - Paper Comets.mkv".
	if m := leading.FindStringSubmatch(clean); m != nil {
		if n, _ := strconv.Atoi(m[1]); (e.SeriesYear == 0 || n != e.SeriesYear) && !(len(m[1]) == 4 && n >= 1880 && n <= 2100) {
			e.lead, e.hasLead, e.leadDecimal = n, true, m[2] != ""
		}
	}

	masked := technical(clean)
	// The numbers below are read from the name without the parts that
	// describe the file (technical). Its title is not: it keeps them.
	f := readName(masked)
	ws := f.ws
	dec := decimals(masked)
	// An episode without a number sits in the season its folder names.
	// Without a season folder, a decimal stays in season 1 with the
	// numbered episodes it falls between, and any other goes among the
	// specials (D51). A special, told by a word in its name, is among the
	// specials wherever it is.
	unnumbered := func(decimal float64, special bool, note string) Episode {
		e.Class, e.Episode, e.EpisodeEnd, e.Decimal = Unnumbered, 0, 0, decimal
		e.Special = special
		e.Title = strings.Trim(spaces.ReplaceAllString(strings.ReplaceAll(clean, "_", " "), " "), " -.")
		if e.Title == "" {
			e.Title = Base(rel)
		}
		if special || (folderSeason < 0 && decimal == 0) {
			e.Season = 0
		}
		e.dirNotes = notes
		e.Note = strings.Join(append(slices.Clip(notes), note), "; ")
		return e
	}
	// 2. An SxxEyy token, with the end of a range after it for a file that
	// holds several episodes.
	if m := token.FindStringSubmatchIndex(clean); m != nil {
		s, _ := strconv.Atoi(clean[m[4]:m[5]])
		// As in the steps for bare numbers (pick): "S01E05.5" is no
		// episode 5.
		if d, ok := dec[m[6]]; ok {
			e.Season, e.Token = s, true
			return unnumbered(d, false, "a decimal episode number: an episode without a number, after episode "+strconv.Itoa(int(d)))
		}
		e.Episode, _ = strconv.Atoi(clean[m[6]:m[7]])
		e.EpisodeEnd = rangeEnd(masked[m[3]:], s, e.Episode)
		if folderSeason >= 0 && folderSeason != s {
			notes = append(notes, "the name says season "+clean[m[4]:m[5]]+", its folder season "+strconv.Itoa(folderSeason))
		}
		e.Season = s
		return done(Explicit)
	}

	// pick takes the number at word w, unless it is part of a decimal, which
	// is not read: it would join the episode of its whole part.
	pick := func(w word, n int, class string, note ...string) Episode {
		at := w.start // where its digits begin, past an E or EP
		for at < w.end-1 && (masked[at] < '0' || masked[at] > '9') {
			at++
		}
		if d, ok := dec[at]; ok {
			return unnumbered(d, false, "a decimal episode number: an episode without a number, after episode "+strconv.Itoa(int(d)))
		}
		// In the specials' folder a part's number is the part of one
		// special, not the number of a special.
		if folderSeason == 0 && precededBy(ws, w.start, "part") {
			return unnumbered(0, false, "a part's number, not an episode's: an episode without a number, among the specials")
		}
		e.Episode = n
		e.EpisodeEnd = numberRange(masked, w.end, n)
		return done(class, note...)
	}
	// written takes a season and an episode that the name writes together.
	written := func(season, from, to int, class string) Episode {
		if folderSeason >= 0 && folderSeason != season {
			notes = append(notes, "the name says season "+strconv.Itoa(season)+", its folder season "+strconv.Itoa(folderSeason))
		}
		e.Season = season
		n, _ := strconv.Atoi(masked[from:to])
		return pick(word{start: from, end: to}, n, class)
	}
	// 2b. 1x05 is read as a token is, where it agrees with the season
	// folder, begins the name, follows the series' title, or follows a dash
	// with no other number before it. Elsewhere it can be part of an
	// episode's title.
	if m := crossed.FindStringSubmatchIndex(masked); m != nil {
		s, _ := strconv.Atoi(masked[m[4]:m[5]])
		before := strings.TrimRight(masked[:m[2]], " ._[(")
		beyondTitle := strings.TrimPrefix(normal(before), normal(e.SeriesTitle))
		dashed := strings.HasSuffix(before, "-") && !strings.ContainsAny(beyondTitle, "0123456789")
		if s == folderSeason || before == "" || dashed || normal(before) == normal(e.SeriesTitle) {
			at := written(s, m[6], m[7], Explicit)
			at.Token = at.Class == Unnumbered
			return at
		}
	}
	// "Season 1 Episode 5" in a season folder. Without one, the season
	// before the number is read below.
	if m := spelled.FindStringSubmatchIndex(masked); m != nil && folderSeason >= 0 {
		s, _ := strconv.Atoi(masked[m[2]:m[3]])
		class := Dash
		if title := strings.Fields(normal(e.SeriesTitle)); len(ws) > len(title) && sameWords(ws[:len(title)], title) {
			class = Anchored
		}
		return written(s, m[4], m[5], class)
	}
	// 第05話.
	if m := ordinal.FindStringSubmatchIndex(masked); m != nil {
		n, _ := strconv.Atoi(masked[m[2]:m[3]])
		return pick(word{start: m[2], end: m[3]}, n, Anchored)
	}
	// take is pick for steps 3 and 4, where the number ends a title: there
	// a year, the word at i, is a year and not an episode's number.
	take := func(i int, w word, n int, class string, note ...string) Episode {
		if i >= 0 && isYear(ws[i]) {
			return unnumbered(0, false, "a year, not an episode number: an episode without a number, after the season's numbered ones")
		}
		return pick(w, n, class, note...)
	}
	// marked is a file that the word at i says is not an episode: an
	// extra, which makes no item, or a special without a number.
	marked := func(i int) Episode {
		label, as := f.label(i)
		if extraWords[label] || extraPhrases[label] {
			e.Class, e.Episode, e.EpisodeEnd, e.Extra = None, 0, 0, true
			e.dirNotes = notes
			e.Note = strings.Join(append(slices.Clip(notes), "the word "+strconv.Quote(as)+": an extra of the series, which makes no item"), "; ")
			return e
		}
		return unnumbered(0, true, "the word "+strconv.Quote(as)+": a special without a number, among the specials")
	}
	// dashNumber finds the first number after " - " from the byte from on,
	// leaving out a date's parts: the number's digits, as a word for pick,
	// and the index of the word that holds them.
	dashNumber := func(from int) (word, int, int, bool) {
		for from < len(masked) {
			m := afterDash.FindStringSubmatchIndex(masked[from:])
			if m == nil {
				break
			}
			at := -1
			for i, w := range ws {
				if w.start <= from+m[2] && from+m[2] < w.end {
					at = i
				}
			}
			if at >= 0 && f.date[at] {
				from += m[3]
				continue
			}
			n, _ := strconv.Atoi(masked[from+m[2] : from+m[3]])
			return word{start: from + m[2], end: from + m[3]}, at, n, true
		}
		return word{}, -1, 0, false
	}

	// A season written before the number is the file's season where no
	// season folder says one: "Title S2 - 05", "Title 2nd Season - 05",
	// "Title Season 2 - 05". Read otherwise, a second season in the series
	// folder itself would join the first's episodes as other versions of
	// them.
	if folderSeason < 0 {
		if m := seasonAside.FindStringSubmatch(Base(rel)); m != nil {
			e.Season = seasonNumber(m[1])
		}
		title := strings.Fields(normal(e.SeriesTitle))
		at, class := 0, Dash
		if len(title) > 0 && len(ws) > len(title) && sameWords(ws[:len(title)], title) {
			at, class = ws[len(title)-1].end, Anchored
		}
		if m := seasonBefore.FindStringSubmatchIndex(masked[at:]); m != nil {
			season := 0
			for _, g := range []int{2, 4, 6} {
				if m[g] >= 0 {
					season = seasonNumber(masked[at+m[g] : at+m[g+1]])
				}
			}
			number := word{start: at + m[8], end: at + m[9]}
			n, _ := strconv.Atoi(masked[number.start:number.end])
			e.Season = season
			for _, w := range ws {
				if w.start <= number.start && number.start < w.end && isYear(w) {
					return unnumbered(0, false, "a year, not an episode number: an episode without a number, after the season's numbered ones")
				}
			}
			return pick(number, n, class)
		}
	}

	// 3. The name starts with the series' own title: the first number that
	// stands alone after it, past the folder's year. Where the number after
	// " - " differs from it, it is not trusted, unless it is the season
	// folder's own number: then the number after the dash is the episode.
	// A word between the title and the number may say that the file is not
	// an episode, and a year there is not a number.
	from := 0 // where the words after the series' title begin
	title := strings.Fields(normal(e.SeriesTitle))
	begins := len(title) > 0 && len(ws) > len(title) && sameWords(ws[:len(title)], title)
	f.cut = !begins && len(title) > 1 && len(ws) > 0 && ws[0].text == title[0]
	if begins {
		from = len(title)
		year := false
		if e.SeriesYear != 0 && !f.date[from] && ws[from].text == strconv.Itoa(e.SeriesYear) {
			from++
			year = true
		}
		// A year that is the season folder's number, or that an E number
		// follows, is the season the name writes and no episode's number:
		// "Series - 2024 - 05" in "Season 2024", "Series 2023 E05".
		if from+1 < len(ws) && isYear(ws[from]) && (ws[from].text == strconv.Itoa(folderSeason) || strings.HasPrefix(ws[from+1].text, "e")) {
			if _, _, ok := f.num(from + 1); ok {
				from++
			}
		}
		first := -1
		for i := from; i < len(ws); i++ {
			if _, _, ok := f.num(i); ok {
				first = i
				break
			}
		}
		dw, di, d, dashed := dashNumber(ws[from-1].end)
		if i := f.notEpisode(from, first, di); i >= 0 {
			return marked(i)
		}
		if first >= 0 {
			a, _, _ := f.num(first)
			switch {
			case dashed && d != a && folderSeason >= 0 && a == folderSeason:
				return take(di, dw, d, Anchored)
			case dashed && d != a:
				return take(di, dw, d, Guess, "the number after the title, "+strconv.Itoa(a)+", and the number after the dash, "+strconv.Itoa(d)+", differ")
			}
			return take(first, ws[first], a, Anchored)
		}
		if year {
			// The series' year alone after its title is the year, which
			// step 5 would take for a number.
			return unnumbered(0, false, "a year, not an episode number: an episode without a number, after the season's numbered ones")
		}
	}

	// 4. A number that follows " - ".
	if dw, di, d, ok := dashNumber(0); ok {
		if i := f.notEpisode(from, di); i >= 0 {
			return marked(i)
		}
		return take(di, dw, d, Dash)
	}

	// 5. The last number that stands alone, for a person to look at.
	last := -1
	for i := len(ws) - 1; i >= 0; i-- {
		if _, _, ok := f.num(i); ok {
			last = i
			break
		}
	}
	if i := f.notEpisode(from, last); i >= 0 {
		return marked(i)
	}
	// An opening or an ending without credits needs no number.
	if n := len(ws); last < 0 && n > 0 && (ws[n-1].text == "ncop" || ws[n-1].text == "nced") {
		return marked(n - 1)
	}
	// A number alone in brackets, where the name has none outside them, as
	// [05]. Widths and heights of a picture are not one.
	if last < 0 {
		var found []int
		for _, m := range bracketed.FindAllStringSubmatch(Base(rel), -1) {
			if n, _ := strconv.Atoi(m[1]); n != 480 && n != 576 && n != 720 {
				found = append(found, n)
			}
		}
		if len(found) == 1 {
			e.Episode, e.EpisodeEnd = found[0], 0
			return done(Guess, "the number is read from brackets")
		}
	}
	if last >= 0 {
		n, _, _ := f.num(last)
		// The last of two numbers joined by a dash or a tilde, the larger
		// after the smaller, ends a range: "05-06" is episodes 5 and 6.
		if last > 0 {
			p, joint := ws[last-1], masked[ws[last-1].end:ws[last].start]
			if pn, label, ok := f.num(last - 1); ok && label == "" && pn < n && (joint == "-" || joint == "~") {
				return pick(p, pn, Guess)
			}
		}
		return pick(ws[last], n, Guess)
	}
	if slices.Contains(f.date, true) {
		return unnumbered(0, false, "a date, not an episode number: an episode without a number, after the season's numbered ones")
	}
	return unnumbered(0, false, "no episode number in the name: an episode without a number, after the season's numbered ones")
}

// precededBy reports whether the word before the one at byte at is w.
func precededBy(ws []word, at int, w string) bool {
	for i := 1; i < len(ws); i++ {
		if ws[i].start <= at && at < ws[i].end {
			return ws[i-1].text == w
		}
	}
	return false
}

// seasonNumber reads a season as seasonBefore takes it: a number, perhaps
// with the letters of its place, or the word for it.
func seasonNumber(s string) int {
	if n, err := strconv.Atoi(leadingDigits.FindString(s)); err == nil {
		return n
	}
	return 2 + slices.Index([]string{"second", "third", "fourth", "fifth"}, strings.ToLower(s))
}

// cleaned is a file's base name without its bracketed groups: [Group],
// [1080p], (…).
func cleaned(base string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(parens.ReplaceAllString(brackets.ReplaceAllString(base, " "), " "), " "))
}

// HasToken reports whether a file's name holds an SxxEyy token, as step 2
// reads it.
func HasToken(rel string) bool {
	return token.MatchString(cleaned(Base(rel)))
}

// ParseEpisodes reads the episodes of one root, as ParseEpisode does, and
// then reads each folder's videos together: where every video in a folder
// begins its name with a number before a dash, and no two of those numbers
// are the same, that number is the episode's, class anchored, in place of
// a guess (docs/06-library-and-metadata.md, section 4.3). A name that begins
// with a decimal follows the folder's numbering, takes no part in the
// comparison, and keeps what its name gives. An extra told by a word in
// its name is left out, as the scanner's extras are.
func ParseEpisodes(rels []string) []Episode {
	out := make([]Episode, len(rels))
	byDir := map[string][]int{}
	var dirs []string
	for i, rel := range rels {
		out[i] = ParseEpisode(rel)
		d := path.Dir(rel)
		if _, ok := byDir[d]; !ok {
			dirs = append(dirs, d)
		}
		byDir[d] = append(byDir[d], i)
	}
	for _, d := range dirs {
		at := byDir[d]
		seen := map[int]bool{}
		trusted := true
		for _, i := range at {
			e := out[i]
			// An extra is not one of the folder's episodes, as an extra
			// the scanner tells by its folder or suffix is not.
			if e.Extra {
				continue
			}
			if !e.hasLead {
				trusted = false
				break
			}
			if e.leadDecimal {
				continue
			}
			if seen[e.lead] {
				trusted = false
				break
			}
			seen[e.lead] = true
		}
		if !trusted {
			continue
		}
		for _, i := range at {
			e := &out[i]
			if e.leadDecimal || e.Class != Guess {
				continue
			}
			e.Episode, e.EpisodeEnd, e.Class = e.lead, 0, Anchored
			e.Note = strings.Join(e.dirNotes, "; ")
		}
	}
	return out
}

func sameWords(ws []word, title []string) bool {
	for i, w := range ws {
		if w.text != title[i] {
			return false
		}
	}
	return true
}

// SortTitle is a title as lists sort it: lower case, without a leading
// article, its Latin letters without their marks
// (docs/06-library-and-metadata.md, section 5).
func SortTitle(title string) string { return fold.SortTitle(title) }

// paddedAfterDash is a number with a leading zero after a dash, as release
// names number episodes: "Title - 01".
var paddedAfterDash = regexp.MustCompile(`(?i)(?:^|[ _])-[ _]+(?:ep?)?0[0-9]{1,3}(?:v[0-9])?(?:$|[ _.])`)

// Padded reports whether a file's name, without its bracketed groups,
// gives a number with a leading zero after a dash.
func Padded(rel string) bool {
	return paddedAfterDash.MatchString(cleaned(Base(rel)))
}

// Apart reports whether the names of files that are read as one film look
// like those of different films: they begin with different words, an
// article aside, or give different years
// (docs/06-library-and-metadata.md, section 4.10). The parts of one video
// are left out.
func Apart(rels []string) bool {
	vs := Versions(rels, "")
	first, year := "", 0
	for i, rel := range rels {
		if vs[i].Part != 0 {
			continue
		}
		b := Base(rel)
		if ws := strings.Fields(SortTitle(normal(cleaned(b)))); len(ws) > 0 {
			if first != "" && ws[0] != first {
				return true
			}
			first = ws[0]
		}
		if _, y := name(b); y != 0 {
			if year != 0 && y != year {
				return true
			}
			year = y
		}
	}
	return false
}
