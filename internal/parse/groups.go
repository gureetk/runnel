// SPDX-License-Identifier: GPL-3.0-or-later

package parse

import (
	"path"
	"strings"
)

// Grouping folders (docs/06-library-and-metadata.md, section 4.9; D49 as
// D52 and D59 amend it).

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
	// grouping is whether it is a grouping folder, once worked out.
	grouping *bool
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
// grouping folder's by its name or its shape: its name has a year, it
// holds a season folder, or it is a grouping folder itself.
func (f *folder) fits() bool {
	return hasYear(f.name) || f.holdsSeason() || f.isGrouping()
}

// isGrouping reports whether f is a grouping folder: a folder without a
// year, that holds no video and no season folder of its own, and one of
// whose folders has a year, holds a season folder, or is a grouping
// folder itself. A folder in it that is none of these does not stop it
// being one (D59): that folder is a title's, and Placed.Unfit says so.
func (f *folder) isGrouping() bool {
	if f.grouping != nil {
		return *f.grouping
	}
	g := false
	if !hasYear(f.name) && !f.ownVideo() && !f.holdsSeason() {
		for _, k := range f.kids {
			if k.fits() {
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
	// the rules: its name has no year, it holds no season folder, and it
	// is no grouping folder itself. It is a title of its own all the
	// same.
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
			out[i].Unfit = !f.kids[dirs[n]].fits()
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
