// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"cmp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The thresholds of an automatic match (P4; docs/06-library-and-metadata.md,
// section 6.2): the best candidate is taken when it scores at least
// Accept and at least Lead more than the second.
const (
	Accept = 0.90
	Lead   = 0.10
)

// The parts of a score: the title's similarity, the year, and the kind.
const (
	titleWeight = 0.7
	yearWeight  = 0.2
	kindWeight  = 0.1
)

// otherMarks is the most that a title's part counts for when the two
// titles' numbers or sequel words differ (marks).
const otherMarks = 0.5

// Score is how well a candidate fits a film's or a series' title and
// year, from 0 to 1. The title's part is the best similarity of the
// candidate's title or original title to the item's, once both are
// normalised, and at most otherMarks for one whose numbers or sequel
// words differ. The year's is whole when they are the same, half when
// they are a year apart or either is unknown, and none otherwise. The
// kind's is whole: a film is searched among films and a series among
// series.
func Score(title string, year int, candTitle, candOriginal string, candYear int) float64 {
	name := normalise(title)
	compare := func(other string) float64 {
		other = normalise(other)
		if marks(name) != marks(other) {
			return min(similarity(name, other), otherMarks)
		}
		return similarity(name, other)
	}
	t := compare(candTitle)
	if candOriginal != "" {
		t = max(t, compare(candOriginal))
	}
	var y float64
	switch d := year - candYear; {
	case year == 0 || candYear == 0:
		y = 0.5
	case d == 0:
		y = 1
	case d == 1 || d == -1:
		y = 0.5
	}
	return titleWeight*t + yearWeight*y + kindWeight
}

// folds are the letters with marks that are compared as the letters
// without them: Go's standard library decomposes nothing, so the common
// Latin ones are listed, macrons among them, as romanised names use them.
var folds = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'ç': "c", 'ć': "c", 'č': "c", 'ď': "d", 'đ': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ī': "i", 'į': "i", 'ı': "i",
	'ł': "l", 'ñ': "n", 'ń': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o", 'ő': "o",
	'ř': "r", 'ś': "s", 'š': "s", 'ş': "s", 'ß': "ss", 'ť': "t", 'ţ': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ū': "u", 'ů': "u", 'ű': "u",
	'ý': "y", 'ÿ': "y", 'ź': "z", 'ż': "z", 'ž': "z",
	'æ': "ae", 'œ': "oe", 'þ': "th", 'ð': "d",
}

// composed is the one letter that a letter and a mark written after it
// make, for the marks that are part of a letter and not an accent on it:
// the Japanese voicing marks, and the two Cyrillic letters that are not
// read as the letter without its mark.
func composed(base, mark rune) (rune, bool) {
	switch mark {
	case 0x3099, 0x309A:
		// Katakana follows hiragana at the same distance throughout.
		kana, shift := base, rune(0)
		if base >= 'ァ' && base <= 'ヾ' {
			kana, shift = base-0x60, 0x60
		}
		switch {
		case mark == 0x3099 && strings.ContainsRune("かきくけこさしすせそたちつてとはひふへほゝ", kana):
			return kana + 1 + shift, true
		case mark == 0x3099 && kana == 'う':
			return 'ゔ' + shift, true
		case mark == 0x309A && strings.ContainsRune("はひふへほ", kana):
			return kana + 2 + shift, true
		}
	case 0x0306:
		if base == 'и' {
			return 'й', true
		}
	case 0x0308:
		if base == 'е' {
			return 'ё', true
		}
	}
	return 0, false
}

// normalise is a title as it is compared: in lower case, its common Latin
// marks folded, whether a letter holds its mark or the mark follows it,
// "&" read as "and", apostrophes dropped, every other character that is
// not a letter or a digit a space, and a leading "the", "a" or "an" left
// out. Letters of every script are kept.
func normalise(s string) string {
	var out []rune
	for _, r := range strings.ToLower(s) {
		if len(out) > 0 {
			if c, ok := composed(out[len(out)-1], r); ok {
				out[len(out)-1] = c
				continue
			}
		}
		switch {
		case folds[r] != "":
			out = append(out, []rune(folds[r])...)
		case r >= 0x0300 && r <= 0x036F, r == 0x3099, r == 0x309A:
			// An accent written after its letter, as a name may have
			// it: the letter is what is left.
		case r == '\'' || r == '’' || r == 'ʼ':
		case r == '&':
			out = append(out, []rune(" and ")...)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			out = append(out, r)
		default:
			out = append(out, ' ')
		}
	}
	words := strings.Fields(string(out))
	if len(words) > 1 && (words[0] == "the" || words[0] == "a" || words[0] == "an") {
		words = words[1:]
	}
	return strings.Join(words, " ")
}

// The words that marks reads.
var (
	// romans are the Roman numerals up to 20 that are not a letter or,
	// mostly, a word by themselves.
	romans = map[string]string{"ii": "2", "iii": "3", "iv": "4", "vi": "6", "vii": "7", "viii": "8",
		"ix": "9", "xi": "11", "xii": "12", "xiii": "13", "xiv": "14", "xv": "15", "xvi": "16",
		"xvii": "17", "xviii": "18", "xix": "19", "xx": "20"}
	// partWords name what follows them as one of several, and counted
	// are what may follow: a number spelled out, or a letter.
	partWords = map[string]bool{"part": true, "pt": true, "chapter": true, "vol": true, "volume": true,
		"season": true, "cour": true, "episode": true, "book": true, "act": true}
	counted = map[string]string{"one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6",
		"seven": "7", "eight": "8", "nine": "9", "ten": "10", "eleven": "11", "twelve": "12",
		"a": "a", "b": "b", "c": "c", "d": "d"}
	// sequelWords set a title apart from the one without them.
	sequelWords = map[string]bool{"zero": true, "kai": true, "zoku": true, "ova": true, "oad": true,
		"dx": true, "ex": true}
	kanjiNumbers = map[rune]string{'一': "1", '二': "2", '三': "3", '四': "4", '五': "5",
		'六': "6", '七': "7", '八': "8", '九': "9", '十': "10"}
	// cjkParts are the words for the parts of a work that comes in two or
	// three.
	cjkParts = []string{"前編", "中編", "後編", "前篇", "中篇", "後篇", "上巻", "中巻", "下巻"}
)

// marks are what in a normalised title tells one of a family from
// another: its numbers, however they are written, and the words that
// name a sequel or a part. Two titles whose marks differ are not taken
// for one, however alike their letters are: one character in seven would
// otherwise do (docs/06-library-and-metadata.md, section 6.2). The
// digits of a title run together, so that "10,000" is "10000".
func marks(n string) string {
	words := strings.Fields(n)
	var digits, others strings.Builder
	for i, w := range words {
		last := i == len(words)-1
		switch {
		case i > 0 && partWords[words[i-1]] && counted[w] != "":
			digits.WriteString(counted[w])
		case romans[w] != "":
			digits.WriteString(romans[w])
		case i > 0 && last && w == "v":
			digits.WriteString("5")
		case i > 0 && last && w == "x":
			digits.WriteString("10")
		case sequelWords[w]:
			others.WriteString(" " + w)
		case i > 0 && last && len(w) == 1 && w[0] >= 'b' && w[0] <= 'z' && w != "i":
			others.WriteString(" " + w)
		}
		var here strings.Builder
		for _, r := range w {
			switch {
			case r >= '０' && r <= '９':
				here.WriteRune('0' + r - '０')
			case unicode.IsDigit(r):
				here.WriteRune(r)
			default:
				here.WriteString(kanjiNumbers[r])
			}
		}
		d := here.String()
		// "01" is 1, while the "000" of "10,000" stands as it is.
		if strings.HasPrefix(d, "0") && (i == 0 || !endsInDigit(words[i-1])) {
			d = cmp.Or(strings.TrimLeft(d, "0"), "0")
		}
		digits.WriteString(d)
	}
	for _, p := range cjkParts {
		others.WriteString(strings.Repeat(" "+p, strings.Count(n, p)))
	}
	return digits.String() + others.String()
}

func endsInDigit(w string) bool {
	r, _ := utf8.DecodeLastRuneInString(w)
	return unicode.IsDigit(r)
}

// similarity is 1 less the edit distance between two normalised titles,
// in characters, over the longer one's length: 1 for the same, 0 when
// either is empty.
func similarity(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return 1 - float64(prev[len(rb)])/float64(max(len(ra), len(rb)))
}
