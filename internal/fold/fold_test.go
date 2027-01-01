// SPDX-License-Identifier: GPL-3.0-or-later

package fold

import (
	"strings"
	"testing"
	"unicode"
)

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"Ångström Road": "angstrom road", "ÉCLAT": "eclat", "Señor Žižek": "senor zizek",
		// Two marks on one letter, and marks written after their letter.
		"Tiếng Việt": "tieng viet", "Re\u0301sume\u0301": "resume", "e\u0302\u0301a": "ea",
		// What Unicode does not decompose.
		"Smørrebrød": "smorrebrod", "Łódź": "lodz", "Straße": "strasse", "GROẞ": "gross", "Æther": "aether",
		"Œuvre": "oeuvre", "Đorđe": "dorde", "Óðinn": "odinn", "Þing": "thing", "ısı": "isi", "İzmir": "izmir",
		"Ǿ ǽ ẛ ſ": "o ae s s",
		// Other scripts are in lower case, and otherwise as they are.
		"Άνθρωπος": "άνθρωπος", "Йогурт и Ёлка": "йогурт и ёлка", "и\u0306": "и\u0306", "ガラスの港": "ガラスの港",
		"カ\u3099": "カ\u3099", "مدرسةُ": "مدرسةُ", "빛": "빛",
		"Salt & Road!": "salt & road!", "": "",
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
		if got := Text(want); got != want {
			t.Errorf("Text(%q) = %q: folding twice changes it", want, got)
		}
	}
}

// Every letter of the table is a lower-case Latin one, and becomes plain
// letters. Together with the blocks where Latin letters with marks are, it
// leaves none that Unicode names as a letter of the alphabet with a mark.
func TestTable(t *testing.T) {
	n := 0
	for _, p := range plain {
		if strings.Trim(p.letter, "abcdefghijklmnopqrstuvwxyz") != "" {
			t.Errorf("%q is not plain", p.letter)
		}
		for _, r := range p.from {
			n++
			if !unicode.Is(unicode.Latin, r) || unicode.ToLower(r) != r {
				t.Errorf("%q is not a Latin letter in lower case", r)
			}
			if Letter(r) != p.letter {
				t.Errorf("%q is listed twice", r)
			}
		}
	}
	// 250 that decompose (all but one, ǯ, whose letter ʒ is no plain
	// one), and the ten that do not.
	if n != 260 {
		t.Errorf("%d letters in the table, want 260", n)
	}
	// Latin Extended Additional is letters with marks, but for four.
	for r := rune(0x1E00); r <= 0x1EF9; r++ {
		if r != unicode.ToLower(r) || strings.ContainsRune("ẚẜẝẟ", r) {
			continue
		}
		if Letter(r) == "" {
			t.Errorf("%q is not in the table", r)
		}
	}
}

func TestSortTitle(t *testing.T) {
	for in, want := range map[string]string{
		"The Salt Road": "salt road", "A Quiet Morning": "quiet morning", "An Echo": "echo",
		"Theory of Glass": "theory of glass", "The": "the", "Ångström Road": "angstrom road",
		"The Éclat": "eclat", "À la mer": "a la mer", " Øya ": "oya", "Ölwechsel": "olwechsel",
	} {
		if got := SortTitle(in); got != want {
			t.Errorf("SortTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
