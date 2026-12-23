// SPDX-License-Identifier: GPL-3.0-or-later

package parse

import (
	"bufio"
	"os"
	"path"
	"strings"
	"testing"
)

// The builder reads every name of a library in the scanner's own goroutine,
// where nothing catches a panic: a name that made the parser panic would end
// the server, and again at every start. So no name may. `go test` runs the
// seeds; `go test -fuzz FuzzNames ./internal/parse` looks further.
func FuzzNames(f *testing.F) {
	for _, file := range []string{"testdata/names.tsv"} {
		in, err := os.Open(file)
		if err != nil {
			f.Fatal(err)
		}
		sc := bufio.NewScanner(in)
		var rels []string
		for sc.Scan() {
			c := strings.Split(sc.Text(), "\t")
			if len(c) < 2 || strings.HasPrefix(c[0], "#") {
				continue
			}
			for _, w := range c {
				if strings.Contains(w, ".") {
					rels = append(rels, w)
				}
			}
			if len(rels) >= 6 {
				f.Add(strings.Join(rels, "\n"))
				rels = nil
			}
		}
		in.Close()
	}
	f.Add("Caf\xe9 (2001)/Caf\xe9 (2001).mkv\n\xff\xfe - 05.mkv\nS01E\x00.mkv\n - .mkv\n.mkv\n[].mkv\n(((.mkv")
	f.Fuzz(func(t *testing.T, text string) {
		rels := strings.Split(text, "\n")
		if len(rels) > 40 {
			rels = rels[:40]
		}
		var bases []string
		for _, rel := range rels {
			b := Base(rel)
			bases = append(bases, b)
			IDs(rel)
			LocalImage(path.Base(rel))
			IsImage(rel)
			SeasonFolder(path.Dir(rel))
			SeasonFolder(path.Base(rel))
			ParseFilm(rel)
			ParseEpisode(rel)
			HasToken(rel)
			SortTitle(rel)
			Padded(rel)
			TrackKind(rel)
			Part(b)
		}
		got := ParseEpisodes(rels)
		if len(got) != len(rels) {
			t.Fatalf("%d names, %d answers", len(rels), len(got))
		}
		for i, e := range got {
			if e.Class != None && e.Class != Unnumbered && !e.Extra && (e.Episode < 0 || e.Season < 0) {
				t.Fatalf("%q: season %d episode %d", rels[i], e.Season, e.Episode)
			}
			if e.EpisodeEnd != 0 && e.EpisodeEnd < e.Episode {
				t.Fatalf("%q: episodes %d to %d", rels[i], e.Episode, e.EpisodeEnd)
			}
		}
		Apart(rels)
		Versions(rels, path.Dir(rels[0]))
		Distinct(bases)
		Groups(rels)
		missing := make([]int64, len(rels))
		for i := range missing {
			missing[i] = int64(i % 2)
		}
		Place(rels, missing)
		for _, b := range bases {
			ParseTrack(b+".en.forced.srt", b)
			TrackOwner(b+".ass", bases)
		}
	})
}
