// SPDX-License-Identifier: GPL-3.0-or-later

package parse

import (
	"path"
	"strings"
)

// Grouping folders (docs/06-library-and-metadata.md, section 4.9; D49 as
// D52, D59 and D82 amend it).

// folder is a folder below a root, as the paths of its videos show it.
type folder struct {
	name string
	// video is whether it holds a video of its own that is there, and
	// lost when the last of its own videos that are missing went, or 0.
	video bool
	lost  int64
	// there is whether a video that is there lies in it or below it, and
	// last when the last of the missing videos in it or below it went.
	there bool
	last  int64
	kids  map[string]*folder
	// videos are its own videos, there or missing.
	videos []video
	// grouping is whether it is a grouping folder, and fitted whether it
	// fits, once worked out.
	grouping, fitted *bool
}

// video is one of a folder's own videos: its name, and when it went
// missing, or 0.
type video struct {
	name  string
	since int64
}

func (f *folder) kid(name string) *folder {
	if f.kids == nil {
		f.kids = map[string]*folder{}
	}
	k := f.kids[name]
	if k == nil {
		k = &folder{name: name}
		f.kids[name] = k
	}
	return k
}

// hasYear reports whether a folder's name gives a year: "Name (year)".
func hasYear(dir string) bool {
	_, y := name(dir)
	return y != 0
}

// A folder that still holds a video that is there is read from the videos
// that are there: one that is missing is not a video of its own, and a
// season folder all of whose videos are missing is not a season folder
// of its own. So taking a stray file or folder away puts its folder right
// at the next scan, and not when the file's row goes. A folder all of
// whose videos are missing is read as it was while the last of them were
// there: from those that went missing last, together, so that a disk that
// goes away below a root changes no title, and neither does a video that
// was taken out of the folder before that.

// ownVideo reports whether a folder holds a video of its own.
func (f *folder) ownVideo() bool {
	return f.video || (!f.there && f.lost != 0 && f.lost == f.last)
}

// holdsSeason reports whether a folder holds a season folder of its own.
func (f *folder) holdsSeason() bool {
	for n, k := range f.kids {
		if _, ok := SeasonFolder(n); ok && (k.there || (!f.there && k.last == f.last)) {
			return true
		}
	}
	return false
}

// fits reports whether a folder in a grouping folder is a title's or a
// grouping folder's by its name or its shape: its name has a year or a
// provider's id, it holds a season folder or episodes named after it, or
// it is a grouping folder itself. above is the name of the folder it is
// in.
func (f *folder) fits(above string) bool {
	if f.fitted == nil {
		fits := hasYear(f.name) || IDs(f.name) != nil || f.holdsSeason() ||
			(!partOf(f.name, above) && f.ownEpisodes()) || f.isGrouping()
		f.fitted = &fits
	}
	return *f.fitted
}

// partOf reports whether a folder's name begins with the name of the
// folder it is in, as "Quiet Station Part Two" in "Quiet Station": it is
// a part of that title, whatever its files are named.
func partOf(dir, above string) bool {
	a, _ := name(above)
	d, _ := name(dir)
	title, ws := strings.Fields(normal(a)), words(d)
	return len(title) > 0 && len(ws) >= len(title) && sameWords(ws[:len(title)], title)
}

// ownEpisodes reports whether two of a folder's own videos are named
// after it and give different episodes, as "Kawa no Michi/[Group] Kawa no
// Michi - 01.mkv" and "- 02.mkv" do: it is a series' folder, though its
// name has no year and it has no season folder (D82). The videos read are
// those that ownVideo reads, and the parts of one video are one.
func (f *folder) ownEpisodes() bool {
	var rels []string
	for _, v := range f.videos {
		if v.since == 0 || (!f.there && v.since == f.last) {
			rels = append(rels, f.name+"/"+v.name)
		}
	}
	if len(rels) < 2 {
		return false
	}
	eps, vs := ParseEpisodes(rels), Versions(rels, "")
	seen := map[[2]int]bool{}
	for i, e := range eps {
		if vs[i].Part == 0 && (e.Class == Anchored || e.Class == Explicit) && namedAfter(e.SeriesTitle, rels[i]) {
			seen[[2]int{e.Season, e.Episode}] = true
		}
	}
	return len(seen) > 1
}

// namedAfter reports whether a file's name, without its bracketed
// groups, begins with the words of a title and goes on.
func namedAfter(title, rel string) bool {
	t := strings.Fields(normal(title))
	ws := words(cleaned(Base(rel)))
	return len(t) > 0 && len(ws) > len(t) && sameWords(ws[:len(t)], t)
}

// isGrouping reports whether f is a grouping folder: a folder without a
// year, that holds no video and no season folder of its own, and one of
// whose folders fits. A folder in it that does not does not stop it being
// one (D59): that folder is a title's, and Placed.Unfit says so.
func (f *folder) isGrouping() bool {
	if f.grouping != nil {
		return *f.grouping
	}
	g := false
	if !hasYear(f.name) && !f.ownVideo() && !f.holdsSeason() {
		for _, k := range f.kids {
			if k.fits(f.name) {
				g = true
				break
			}
		}
	}
	f.grouping = &g
	return g
}

// Placed is where a video sits among the grouping folders of its root.
type Placed struct {
	// Group is the grouping folders above its title's folder, joined with
	// /: "" for a title at the top of the root, "films" for one in a
	// grouping folder, "anime/films" for one in two.
	Group string
	// Unfit is a title's folder in a grouping folder that fits none of
	// the rules (folder.fits). It is a title of its own all the same.
	Unfit bool
	// Loose is a video that sits in a grouping folder itself, in no
	// folder of a title's. Only a missing video can: one that is there
	// makes its folder a title's.
	Loose bool
}

// Place reads the paths of a root's videos, below the root, and says
// for each where it sits among the root's grouping folders. missing says
// of each video when it went missing, 0 for one that is there now; nil is
// all there. A grouping folder makes no item: the folders in it are read
// as if they were at the top of the root. Folders that hold no video, nor
// any folder that does, are not seen.
func Place(rels []string, missing []int64) []Placed {
	top := &folder{}
	for i, rel := range rels {
		var since int64
		if missing != nil {
			since = missing[i]
		}
		f := top
		dirs := strings.Split(path.Dir(rel), "/")
		if dirs[0] != "." {
			for _, d := range dirs {
				f = f.kid(d)
				f.there, f.last = f.there || since == 0, max(f.last, since)
			}
		}
		f.video, f.lost = f.video || since == 0, max(f.lost, since)
		f.videos = append(f.videos, video{path.Base(rel), since})
	}
	out := make([]Placed, len(rels))
	for i, rel := range rels {
		dirs := strings.Split(path.Dir(rel), "/")
		if dirs[0] == "." {
			continue
		}
		f, n := top, 0
		for n < len(dirs) {
			k := f.kids[dirs[n]]
			if !k.isGrouping() {
				break
			}
			f, n = k, n+1
		}
		out[i].Group = strings.Join(dirs[:n], "/")
		switch {
		case n == len(dirs):
			out[i].Loose = true
		case n > 0:
			out[i].Unfit = !f.kids[dirs[n]].fits(f.name)
		}
	}
	return out
}

// Groups gives for each of a root's videos, all of them there, the
// grouping folders above its title's folder: Placed.Group.
func Groups(rels []string) []string {
	out := make([]string, len(rels))
	for i, p := range Place(rels, nil) {
		out[i] = p.Group
	}
	return out
}
