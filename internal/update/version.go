// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"cmp"
	"strconv"
	"strings"
)

// version is a release's tag read as Semantic Versioning 2.0.0 writes it,
// with a v before it: vMAJOR.MINOR.PATCH, a pre-release after -, build
// metadata after +, which is dropped (docs/02-architecture.md, section 12.1).
type version struct {
	major, minor, patch uint64
	pre                 []string
}

// parse reads a tag, or reports that it is not of that form.
func parse(tag string) (version, bool) {
	s, ok := strings.CutPrefix(tag, "v")
	if !ok {
		return version{}, false
	}
	if i := strings.IndexByte(s, '+'); i >= 0 {
		if !identifiers(s[i+1:], false) {
			return version{}, false
		}
		s = s[:i]
	}
	var v version
	core, pre, hasPre := strings.Cut(s, "-")
	if hasPre {
		if !identifiers(pre, true) {
			return version{}, false
		}
		v.pre = strings.Split(pre, ".")
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return version{}, false
	}
	nums := [3]*uint64{&v.major, &v.minor, &v.patch}
	for i, p := range parts {
		n, ok := number(p)
		if !ok {
			return version{}, false
		}
		*nums[i] = n
	}
	return v, true
}

// digits says whether an identifier is a number.
func digits(s string) bool { return s != "" && strings.TrimLeft(s, "0123456789") == "" }

// number reads a numeric identifier: digits, with no leading zero.
func number(s string) (uint64, bool) {
	if !digits(s) || len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

// identifiers checks dot-separated identifiers of [0-9A-Za-z-]; in a
// pre-release a numeric one has no leading zero.
func identifiers(s string, pre bool) bool {
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		digits := true
		for _, r := range id {
			switch {
			case r >= '0' && r <= '9':
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-':
				digits = false
			default:
				return false
			}
		}
		if pre && digits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

// compare orders two versions by Semantic Versioning's precedence: -1, 0
// or 1 (section 11 of its specification).
func compare(a, b version) int {
	for _, d := range [][2]uint64{{a.major, b.major}, {a.minor, b.minor}, {a.patch, b.patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		if c := compareIdentifier(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.pre) < len(b.pre):
		return -1
	case len(a.pre) > len(b.pre):
		return 1
	}
	return 0
}

// compareIdentifier: numbers as numbers and before words, words in ASCII
// order. A number may be too long for any integer: with no leading zero,
// the longer one is the larger, and of one length they order as text.
func compareIdentifier(a, b string) int {
	aNum, bNum := digits(a), digits(b)
	switch {
	case aNum && bNum:
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}
