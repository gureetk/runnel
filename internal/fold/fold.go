// SPDX-License-Identifier: GPL-3.0-or-later

// Package fold is how titles are written for sorting, for searching and
// for comparing: in lower case, with Latin letters as the plain letters
// they are typed as (docs/08-decisions.md, D120). The titles themselves
// are kept and shown as they are.
package fold

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Version is the number of this folding. What is kept folded in the
// database is folded again at the first start of a server with another
// (db.FoldTitles), so a change to what this package answers raises it.
const Version = 1

// plain are the plain letters, each with the lower-case letters that are
// read as it: every Latin letter that Unicode decomposes canonically into
// a letter and its marks (Unicode 15.1), and the letters that it does not
// decompose, since their stroke or their form is part of them: ø, ł, đ, ð,
// þ, ß, æ, œ, ı and ſ. Go's standard library holds no decompositions.
var plain = []struct{ letter, from string }{
	{"a", "àáâãäåāăąǎǟǡǻȁȃȧḁạảấầẩẫậắằẳẵặ"},
	{"ae", "ǣǽæ"},
	{"b", "ḃḅḇ"},
	{"c", "çćĉċčḉ"},
	{"d", "ďḋḍḏḑḓđð"},
	{"e", "èéêëēĕėęěȅȇȩḕḗḙḛḝẹẻẽếềểễệ"},
	{"f", "ḟ"},
	{"g", "ĝğġģǧǵḡ"},
	{"h", "ĥȟḣḥḧḩḫẖ"},
	{"i", "ìíîïĩīĭįǐȉȋḭḯỉịı"},
	{"j", "ĵǰ"},
	{"k", "ķǩḱḳḵ"},
	{"l", "ĺļľḷḹḻḽł"},
	{"m", "ḿṁṃ"},
	{"n", "ñńņňǹṅṇṉṋ"},
	{"o", "òóôõöōŏőơǒǫǭȍȏȫȭȯȱṍṏṑṓọỏốồổỗộớờởỡợǿø"},
	{"oe", "œ"},
	{"p", "ṕṗ"},
	{"r", "ŕŗřȑȓṙṛṝṟ"},
	{"s", "śŝşšșṡṣṥṧṩẛſ"},
	{"ss", "ß"},
	{"t", "ţťțṫṭṯṱẗ"},
	{"th", "þ"},
	{"u", "ùúûüũūŭůűųưǔǖǘǚǜȕȗṳṵṷṹṻụủứừửữự"},
	{"v", "ṽṿ"},
	{"w", "ŵẁẃẅẇẉẘ"},
	{"x", "ẋẍ"},
	{"y", "ýÿŷȳẏẙỳỵỷỹ"},
	{"z", "źżžẑẓẕ"},
}

var letters = func() map[rune]string {
	m := map[rune]string{}
	for _, p := range plain {
		for _, r := range p.from {
			m[r] = p.letter
		}
	}
	return m
}()

// Letter is the plain letter, or the two, that a lower-case Latin letter
// is read as, or "" for a letter that is read as it is.
func Letter(r rune) string { return letters[r] }

// Mark reports whether r is an accent written after its letter, as a name
// from some file systems has them.
func Mark(r rune) bool { return r >= 0x0300 && r <= 0x036F }

// Text is s in lower case with its Latin letters plain, whether a letter
// holds its mark or the mark is written after it. Letters of every other
// script keep their marks: there a mark often makes another letter.
func Text(s string) string {
	s = strings.ToLower(s)
	i := strings.IndexFunc(s, func(r rune) bool { return r >= utf8.RuneSelf })
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	latin := false // the letter before is a Latin one
	for _, r := range s {
		if latin && Mark(r) {
			continue
		}
		latin = unicode.Is(unicode.Latin, r)
		if p := letters[r]; p != "" {
			b.WriteString(p)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SortTitle is a title as lists sort it: Text, without a leading English
// article (docs/06-library-and-metadata.md, section 5). The article is
// looked for before the letters are made plain: the "À" of a French title
// is not one.
func SortTitle(title string) string {
	t := strings.ToLower(strings.TrimSpace(title))
	for _, a := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(t, a) && len(t) > len(a) {
			t = strings.TrimSpace(t[len(a):])
			break
		}
	}
	return Text(t)
}
