// SPDX-License-Identifier: GPL-3.0-or-later

package parse

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Versions and parts (docs/06-library-and-metadata.md, section 4.4).

// part is Jellyfin's rule for files that split a video: at the end of the
// name, after a space, a dot, a dash or an underscore, or right after a
// closing bracket, one of cd, dvd, part, pt, disc and disk, perhaps in
// brackets, then a number or a letter a to d.
var part = regexp.MustCompile(`(?i)^(?:(.*?)[ ._-]+|(.*?[\])}]))[(\[]?(?:cd|dvd|part|pt|dis[ck])[ ._-]*(\d+|[a-d])[)\]]?$`)

// Part reads a part token at the end of a base name. It returns the part's
// number, a letter counting as 1 to 4, and the name before the token; or 0
// and the whole name when there is none. A part counts only where another
// file of the same item has the same name before its token: alone, "Part 2"
// is as likely a title's.
func Part(base string) (int, string) {
	m := part.FindStringSubmatch(base)
	if m == nil {
		return 0, base
	}
	before := m[1] + m[2]
	if n, err := strconv.Atoi(m[3]); err == nil {
		return n, before
	}
	return int(strings.ToLower(m[3])[0]-'a') + 1, before
}

// pieces splits a name into runs of letters and digits and runs of
// everything else, in order.
func pieces(s string) []string {
	var out []string
	last := 0
	for _, loc := range wordRun.FindAllStringIndex(s, -1) {
		if loc[0] > last {
			out = append(out, s[last:loc[0]])
		}
		out = append(out, s[loc[0]:loc[1]])
		last = loc[1]
	}
	if last < len(s) {
		out = append(out, s[last:])
	}
	return out
}

// differences returns what is left of each name once the beginning and the
// end that all of them share are taken off, cut where letters and digits
// meet other characters and trimmed of those: for "Film - 1080p" and
// "Film - 720p", 1080p and 720p.
func differences(names []string) []string {
	split := make([][]string, len(names))
	shortest := -1
	for i, n := range names {
		split[i] = pieces(n)
		if shortest < 0 || len(split[i]) < shortest {
			shortest = len(split[i])
		}
	}
	same := func(at func(p []string) string) bool {
		for _, p := range split[1:] {
			if !strings.EqualFold(at(p), at(split[0])) {
				return false
			}
		}
		return true
	}
	lead := 0
	for lead < shortest && same(func(p []string) string { return p[lead] }) {
		lead++
	}
	tail := 0
	for lead+tail < shortest && same(func(p []string) string { return p[len(p)-1-tail] }) {
		tail++
	}
	out := make([]string, len(names))
	for i, p := range split {
		out[i] = strings.TrimFunc(strings.Join(p[lead:len(p)-tail], ""), func(r rune) bool {
			return !wordRun.MatchString(string(r))
		})
	}
	return out
}

// Version is how one file plays its item: as a version, by its label (""
// for the main one, or when there is only one), and as a part of it (0 for
// the whole item).
type Version struct {
	Label string
	Part  int
}

// Versions tells the files of one item apart, from their paths below the
// root: which are parts of one version, and what label each version has. A
// part is of a version only with another part of the same name before it
// and the same extension: "Film - Part 1.mkv" and "Film - Part 2.mp4" are
// two versions, as a version of each is one file, and not two parts.
// folder is the item's own folder name, for a film whose files begin with
// it, as Jellyfin names versions: "Film (2001) - 1080p" in "Film (2001)".
// Other names are labelled by what follows the beginning they share. Two
// versions whose names tie are told apart by their extension, then by their
// folder.
func Versions(rels []string, folder string) []Version {
	out := make([]Version, len(rels))
	type group struct {
		name  string // the version's name: the base, or what precedes its part
		files []int
	}
	var groups []*group
	byKey := map[string]*group{}
	bases := make([]string, len(rels))
	parts := make([]int, len(rels))
	rests := make([]string, len(rels))
	for i, rel := range rels {
		bases[i] = Base(rel)
		parts[i], rests[i] = Part(bases[i])
	}
	for i, rel := range rels {
		if parts[i] != 0 {
			shared := false
			for j := range rels {
				if j != i && parts[j] != 0 && parts[j] != parts[i] && strings.EqualFold(rests[i], rests[j]) &&
					extension(rels[i]) == extension(rels[j]) {
					shared = true
				}
			}
			if !shared {
				parts[i], rests[i] = 0, bases[i]
			}
		}
		// Parts of one version share their name before the part and their
		// extension; a file that is not a part is a version of its own.
		key := "\x00" + strconv.Itoa(i)
		if parts[i] != 0 {
			key = strings.ToLower(rests[i] + "\x00" + extension(rel))
		}
		g := byKey[key]
		if g == nil {
			g = &group{name: rests[i]}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.files = append(g.files, i)
		out[i].Part = parts[i]
	}
	if len(groups) < 2 {
		return out
	}
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = g.name
	}
	labels := leadingDifferences(names)
	if folder != "" {
		for i, n := range names {
			if len(n) >= len(folder) && strings.EqualFold(n[:len(folder)], folder) {
				labels[i] = trimLabel(n[len(folder):])
			}
		}
	}
	// Ties: the extension, then the folder below the item's own.
	for _, tell := range []func(g *group) string{
		func(g *group) string { return extension(rels[g.files[0]]) },
		func(g *group) string { return path.Base(path.Dir(rels[g.files[0]])) },
	} {
		// What a tied label would be told apart by, for each label: a way
		// that gives the same word to every one of them tells nothing, and
		// is not added, so that two files of one extension in two folders
		// are labelled by their folders and not by "mkv" and a folder.
		tied := map[string][]int{}
		for i, l := range labels {
			tied[strings.ToLower(l)] = append(tied[strings.ToLower(l)], i)
		}
		for _, set := range tied {
			if len(set) < 2 {
				continue
			}
			differs := false
			for _, i := range set[1:] {
				if !strings.EqualFold(tell(groups[i]), tell(groups[set[0]])) {
					differs = true
				}
			}
			if !differs {
				continue
			}
			for _, i := range set {
				if labels[i] == "" {
					labels[i] = tell(groups[i])
				} else {
					labels[i] += " " + tell(groups[i])
				}
			}
		}
	}
	for i, g := range groups {
		for _, f := range g.files {
			out[f].Label = labels[i]
		}
	}
	return out
}

func extension(rel string) string { return strings.TrimPrefix(strings.ToLower(path.Ext(rel)), ".") }

func trimLabel(s string) string {
	return balanced(strings.TrimFunc(s, func(r rune) bool { return !wordRun.MatchString(string(r)) }))
}

// balanced is s with no half of a pair of brackets: a bracket that was
// opened and trimmed off is closed again, and one closed that was never
// opened is left out.
func balanced(s string) string {
	const opening, closing = "([{", ")]}"
	var out strings.Builder
	var open []byte // the closers still owed
	for _, r := range s {
		if i := strings.IndexRune(opening, r); i >= 0 {
			open = append(open, closing[i])
		} else if strings.ContainsRune(closing, r) {
			if len(open) == 0 || rune(open[len(open)-1]) != r {
				continue
			}
			open = open[:len(open)-1]
		}
		out.WriteRune(r)
	}
	for i := len(open) - 1; i >= 0; i-- {
		out.WriteByte(open[i])
	}
	return strings.TrimSpace(out.String())
}

// leadingDifferences returns what follows the beginning that all the names
// share, cut where letters and digits meet other characters, and trimmed.
func leadingDifferences(names []string) []string {
	split := make([][]string, len(names))
	shortest := -1
	for i, n := range names {
		split[i] = pieces(n)
		if shortest < 0 || len(split[i]) < shortest {
			shortest = len(split[i])
		}
	}
	lead := 0
	for ; lead < shortest; lead++ {
		same := true
		for _, p := range split[1:] {
			if !strings.EqualFold(p[lead], split[0][lead]) {
				same = false
			}
		}
		if !same {
			break
		}
	}
	out := make([]string, len(names))
	for i, p := range split {
		out[i] = trimLabel(strings.Join(p[lead:], ""))
	}
	return out
}

// numberOnly is a difference that is a number and nothing else, perhaps
// marked as an episode's: such names are more likely two episodes than two
// versions of one.
var numberOnly = regexp.MustCompile(`(?i)^(?:e|ep|episode)?[ ._-]?\d{1,4}(?:v\d+)?$|^\d{1,4}\.\d{1,2}$`)

// anotherRun is a difference that names another season or another day than
// a version of the same one does: a season's number in Roman figures, or a
// month.
var anotherRun = regexp.MustCompile(`(?i)^(?:ii|iii|iv)$|^(?:jan|feb|mar|apr|may|jun|jul|aug|sept?|oct|nov|dec|january|february|march|april|june|july|august|september|october|november|december)(?:$|[ ._-]+\d)`)

// Distinct reports whether the base names of the files that make one item
// tell them apart, as versions by a label or as parts by a part number. Two
// names that differ in nothing, or only by a number, do not: those files
// are more likely episodes that parsed to the same number, or copies.
func Distinct(bases []string) bool {
	if len(bases) < 2 {
		return true
	}
	parts := make([]int, len(bases))
	rests := make([]string, len(bases))
	for i, b := range bases {
		parts[i], rests[i] = Part(b)
	}
	for i := range bases {
		if parts[i] == 0 {
			continue
		}
		shared := false
		for j := range bases {
			if j != i && parts[j] != 0 && parts[j] != parts[i] && strings.EqualFold(rests[i], rests[j]) {
				shared = true
			}
		}
		if !shared {
			parts[i], rests[i] = 0, bases[i]
		}
	}
	type key struct {
		part int
		diff string
	}
	seen := map[key]bool{}
	for i, d := range differences(rests) {
		if numberOnly.MatchString(d) || anotherRun.MatchString(d) {
			return false
		}
		k := key{parts[i], strings.ToLower(d)}
		if seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}
