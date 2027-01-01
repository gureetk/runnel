// SPDX-License-Identifier: GPL-3.0-or-later

// Package library builds items from files (docs/06-library-and-metadata.md,
// section 5), and reports how every file's name parsed.
package library

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/parse"
)

// runningPast is the highest number one season holds: a series with an
// episode numbered higher without an SxxEyy token is numbered in one
// running count (docs/06-library-and-metadata.md, section 5).
const runningPast = 99

// Build makes the items of a library what its files say. Running it twice
// changes nothing the second time.
func Build(ctx context.Context, d *db.DB, libraryID int64, now int64) (db.BuildResult, error) {
	return BuildIn(ctx, d, libraryID, nil, now)
}

// BuildIn builds the part of a library that a scope holds: the films and
// series of the top folders a scan looked at (docs/06-library-and-metadata.md,
// section 5). A nil scope is the whole library. The scope is widened to the
// top folders of the items that play its files now, so that an item whose
// file moved in from another top folder is read with it and can follow
// it, until nothing more is added. While a build is held on the library,
// it is widened the other way too, to the top folders of the files that
// its items play now: a file that moved out of a held folder is read with
// the folder it moved to. Titles never reach past a top folder of
// a root, so what it builds is what a build of the whole library would
// build there.
//
// A build never deletes an item, and one that would make many items go
// at once is held where they would go: it writes nothing below those top
// folders, builds the rest of what it read, and its result says how many
// would go (D59; db.HoldAbove, db.HoldTitles).
func BuildIn(ctx context.Context, d *db.DB, libraryID int64, scope db.Scope, now int64) (db.BuildResult, error) {
	return BuildWith(ctx, d, libraryID, db.BuildOptions{Scope: scope}, now)
}

// BuildWith builds as BuildIn does, with the options given: Allow lets
// through a build that would be held, where it makes no more items go
// below a top folder than the admin who asks for it read there.
func BuildWith(ctx context.Context, d *db.DB, libraryID int64, o db.BuildOptions, now int64) (db.BuildResult, error) {
	// The reads below are not in the write's transaction, so no other build
	// of this library may write between them and it (db.LockBuild).
	unlock, err := d.LockBuild(ctx, libraryID)
	if err != nil {
		return db.BuildResult{}, err
	}
	defer unlock()
	scope := o.Scope
	lib, err := d.Library(ctx, libraryID, db.AllAccess())
	if err != nil {
		return db.BuildResult{}, err
	}
	if scope != nil {
		scope = maps.Clone(scope)
	}
	files, err := d.LibraryFilesIn(ctx, libraryID, scope)
	if err != nil {
		return db.BuildResult{}, err
	}
	// A file lies outside its item's top folder only when no build has
	// read the two together since it moved: the one folder was held, and
	// the other waited with it. So the files that the scope's items play
	// are looked for only while something is held on the library.
	waits := false
	if scope != nil {
		held, err := d.HeldOf(ctx, libraryID)
		if err != nil {
			return db.BuildResult{}, err
		}
		waits = held != nil
	}
	for scope != nil {
		ids := make([]int64, len(files))
		for i, f := range files {
			ids[i] = f.ID
		}
		owners, err := d.ItemsPlaying(ctx, ids)
		if err != nil {
			return db.BuildResult{}, err
		}
		var played db.Scope
		if waits {
			if played, err = d.PlayedOutside(ctx, libraryID, scope); err != nil {
				return db.BuildResult{}, err
			}
		}
		grown := false
		for _, more := range []db.Scope{owners, played} {
			for root, tops := range more {
				for _, t := range tops {
					if !scope.Has(root, t) {
						scope.Add(root, t)
						grown = true
					}
				}
			}
		}
		if !grown {
			break
		}
		if files, err = d.LibraryFilesIn(ctx, libraryID, scope); err != nil {
			return db.BuildResult{}, err
		}
	}
	films, series, err := planItems(lib, files, func(files []int64) (map[int64][]int64, error) { return d.FilmsPlaying(ctx, files) }, now)
	if err != nil {
		return db.BuildResult{}, err
	}
	return d.BuildItemsWith(ctx, libraryID, db.BuildOptions{Scope: scope, Allow: o.Allow}, films, series, parse.SortTitle, now)
}

// planItems says what a library's files make (db.Planner). playing gives
// the films that play some files, each with every file it plays.
func planItems(lib model.Library, files []db.LibraryFile, playing func([]int64) (map[int64][]int64, error), now int64) ([]db.DesiredFilm, []db.DesiredSeries, error) {
	p := plan(lib, files)
	if err := keepTogether(files, &p, playing, now); err != nil {
		return nil, nil, err
	}
	return p.films, p.series, nil
}

// keepTogether puts the files of a film that have long been missing with
// those that are there, where the latter all make one other title now, and
// the former make a title of nothing but themselves. The film then moves
// on with the files it has, and what was watched of it, where a file that
// is gone would hold it at its old folder and leave a new, unwatched film
// at the other (docs/06-library-and-metadata.md, section 5). The missing
// files stay the film's until their rows go.
func keepTogether(files []db.LibraryFile, p *planned, playing func([]int64) (map[int64][]int64, error), now int64) error {
	at := make(map[int64]int, len(files))
	var long []int64
	missingLong := func(f db.LibraryFile) bool {
		return f.MissingSince != 0 && now-f.MissingSince >= db.SettleFor.Milliseconds()
	}
	for i, f := range files {
		at[f.ID] = i
		if missingLong(f) {
			long = append(long, f.ID)
		}
	}
	if len(long) == 0 {
		return nil
	}
	played, err := playing(long)
	if err != nil {
		return err
	}
	titleOf := map[int64]int{} // a file's place in p.films
	for i, f := range p.films {
		for _, v := range f.Files {
			titleOf[v.ID] = i
		}
	}
	left := map[int]bool{} // the titles that went into another
	for _, item := range slices.Sorted(maps.Keys(played)) {
		into, missing, ok := -1, map[int64]bool{}, true
		for _, id := range played[item] {
			i, known := at[id]
			switch {
			case !known:
				ok = false // not all of the film is read
			case files[i].MissingSince == 0:
				t, in := titleOf[id]
				ok = ok && in && (into < 0 || t == into)
				into = t
			case missingLong(files[i]):
				missing[id] = true
			default:
				ok = false // it may be on its way
			}
		}
		if !ok || into < 0 {
			continue
		}
		joined := false
		for _, id := range slices.Sorted(maps.Keys(missing)) {
			t, in := titleOf[id]
			if !in || t == into || left[t] || slices.ContainsFunc(p.films[t].Files, func(v db.DesiredFile) bool { return !missing[v.ID] }) {
				continue
			}
			p.films[into].Files = append(p.films[into].Files, p.films[t].Files...)
			left[t], joined = true, true
		}
		if !joined {
			continue
		}
		// Told apart again, as the versions and parts of one title.
		var all []int
		for _, v := range p.films[into].Files {
			all = append(all, at[v.ID])
		}
		folder := ""
		if key := p.films[into].Key; !slices.ContainsFunc(all, func(i int) bool { return files[i].RelPath == key }) {
			folder = path.Base(key)
		}
		p.films[into].Files = versions(files, all, folder)
	}
	if len(left) > 0 {
		kept := p.films[:0]
		for i, f := range p.films {
			if !left[i] {
				kept = append(kept, f)
			}
		}
		p.films = kept
	}
	return nil
}

// planned is what a library's files say its items should be.
type planned struct {
	films  []db.DesiredFilm
	series []db.DesiredSeries
	// groups are the files that make each film and episode, as indexes
	// into the files given to plan, for the report's notes.
	groups []group
	// read is how each file's name was read, in the order of the files.
	read []reading
}

type group struct {
	files []int
	what  string // how the report names the item: "the film", "S01E05", "episode 112"
}

// reading is how one file's name was read: as a film's file, or as an
// episode's.
type reading struct {
	class   string
	title   string // the film's, or the series'
	year    int
	episode *parse.Episode // nil for a film's file
	note    string
	// extra: a word in the name says the file is an extra of its series
	// (docs/06-library-and-metadata.md, sections 4.3 and 4.6). It makes no
	// item, and the report leaves it out, as it does the scanner's extras.
	extra bool
}

// title is a film's or a series' folder below a root, with grouping
// folders read through (docs/06-library-and-metadata.md, section 4.9), or
// a lone file at the top of a root.
type title struct {
	root  int64
	key   string // the folder below the root, grouping folders included, or the lone file
	lone  bool
	at    []int    // its files, as indexes into the files given to plan
	inner []string // their paths below the grouping folders
	// unfit is a folder in a grouping folder that fits none of its
	// rules, and is a title of its own all the same (D59).
	unfit bool
}

// titlesOf finds the titles of a library's files: for each root, the
// grouping folders are read through, and each folder below them, or at
// the top of the root, is a title's. loose are the files that sit in a
// grouping folder itself, which only a missing file can: they are no
// title's.
func titlesOf(files []db.LibraryFile) (titles []*title, loose []int) {
	byRoot := map[int64][]int{}
	var roots []int64
	for i, f := range files {
		if _, ok := byRoot[f.RootID]; !ok {
			roots = append(roots, f.RootID)
		}
		byRoot[f.RootID] = append(byRoot[f.RootID], i)
	}
	for _, r := range roots {
		at := byRoot[r]
		rels, missing := make([]string, len(at)), make([]int64, len(at))
		for i, n := range at {
			rels[i], missing[i] = files[n].RelPath, files[n].MissingSince
		}
		byKey := map[string]*title{}
		for i, p := range parse.Place(rels, missing) {
			if p.Loose {
				loose = append(loose, at[i])
				continue
			}
			inner := rels[i]
			if p.Group != "" {
				inner = inner[len(p.Group)+1:]
			}
			top, _, nested := strings.Cut(inner, "/")
			key := rels[i]
			if nested {
				key = path.Join(p.Group, top)
			}
			t := byKey[key]
			if t == nil {
				t = &title{root: r, key: key, lone: !nested, unfit: p.Unfit}
				byKey[key] = t
				titles = append(titles, t)
			}
			t.at = append(t.at, at[i])
			t.inner = append(t.inner, inner)
		}
	}
	return titles, loose
}

// looseNote is the note on a missing file that sits in a grouping
// folder itself.
const looseNote = "missing, and in a grouping folder itself, in no folder of a title's: it makes no item"

// unfitNote is the note on the files of a title whose folder, in a
// grouping folder, fits none of its rules.
func unfitNote(t *title) string {
	return fmt.Sprintf("in the folder %q, which has no year in its name and holds no season folder, in the grouping folder %q: read as a title of its own",
		path.Base(t.key), path.Dir(t.key))
}

// plan parses every file and groups the files into the items they make.
// A file in the none class makes no item. A films library reads every
// title as a film, a shows library as a series, and a mixed library each
// by its folder (docs/06-library-and-metadata.md, section 4.10).
func plan(lib model.Library, files []db.LibraryFile) planned {
	p := planned{read: make([]reading, len(files))}
	if lib.Kind == "videos" {
		p.addVideos(files)
		return p
	}
	titles, loose := titlesOf(files)
	for _, n := range loose {
		p.read[n] = reading{class: parse.None, note: looseNote}
	}
	for _, t := range titles {
		var eps []parse.Episode
		if lib.Kind != "movies" {
			eps = parse.ParseEpisodes(t.inner)
		}
		switch {
		case lib.Kind == "movies":
			p.addFilm(files, t, nil)
		case lib.Kind == "shows":
			p.addSeries(files, t, eps)
		case t.lone && parse.HasToken(t.inner[0]):
			// A lone file with an SxxEyy token at the top of a mixed
			// library is an episode with no series folder: no item, as in
			// a shows library.
			p.read[t.at[0]] = reading{class: parse.None, note: "not in a series folder, though its name gives an episode"}
		case t.lone || !seriesFolder(t, eps):
			p.addFilm(files, t, eps)
		default:
			p.addSeries(files, t, eps)
		}
		if t.unfit {
			note := unfitNote(t)
			for _, n := range t.at {
				p.read[n].note = joinNotes(p.read[n].note, note)
			}
		}
	}
	return p
}

// seriesFolder reports whether a mixed library reads a title's folder as a
// series' (D49): when it holds a season folder, a file with an SxxEyy
// token, or two files that the anchored class gives different numbers and
// that the film rules do not read as parts.
func seriesFolder(t *title, eps []parse.Episode) bool {
	for i, rel := range t.inner {
		if dirs := strings.Split(rel, "/"); len(dirs) > 2 {
			if _, ok := parse.SeasonFolder(dirs[1]); ok {
				return true
			}
		}
		if eps[i].Class == parse.Explicit {
			return true
		}
	}
	// A folder that holds a video named as it is, year and all, holds a
	// film: numbers in a folder inside it that is no season folder, as of
	// a disc's bonuses, do not make it a series' (D82).
	if filmNamed(t) {
		return len(numbers(t, eps, direct, parse.Anchored)) > 1
	}
	return len(numbers(t, eps, nil, parse.Anchored)) > 1
}

// filmNamed reports whether a title's folder, with a year in its name,
// holds a video of that very name itself.
func filmNamed(t *title) bool {
	folder := path.Base(t.key)
	return slices.ContainsFunc(t.inner, func(rel string) bool {
		return direct(rel) && strings.EqualFold(parse.Base(rel), folder) && parse.ParseFilm(rel).Year != 0
	})
}

// direct reports whether a file, by its path below the grouping folders,
// lies in its title's folder itself.
func direct(rel string) bool { return strings.Count(rel, "/") == 1 }

// numbers are the different episode numbers that the given classes give
// a title's files, read as episodes, leaving out the parts of one video,
// and the files that where, if given, refuses.
func numbers(t *title, eps []parse.Episode, where func(string) bool, classes ...string) map[int]bool {
	vs := parse.Versions(t.inner, "")
	out := map[int]bool{}
	for i, e := range eps {
		if vs[i].Part == 0 && slices.Contains(classes, e.Class) && (where == nil || where(t.inner[i])) {
			out[e.Episode] = true
		}
	}
	return out
}

// filmLooksLikeEpisodes is the note on the files of a film in a mixed
// library whose files, read as episodes, give different numbers.
const filmLooksLikeEpisodes = "read as a film, though its folder's files give different episode numbers: " +
	seriesRule

// seriesRule is what makes a folder of a mixed library a series'.
const seriesRule = "a series' folder holds a season folder, a file with an SxxEyy token, or two files with anchored numbers"

// filmNamesAnEpisode is the note on the files of a film in a mixed library
// one of whose names reads as an episode's, an opening's or a special's.
const filmNamesAnEpisode = "read as a film, though a file's name reads as an episode's, an opening's or a special's: " +
	seriesRule

// filmNamesApart is the note on the files of a film whose names look like
// those of different films.
const filmNamesApart = "one of the files read as one film, though their names begin differently or give different years: " +
	"if they are different films, each needs a folder of its own, \"Title (year)\", and no video loose beside those folders"

// addFilm reads a title as a film. eps, in a mixed library, are its files read
// as episodes: where they give different numbers, every file of the film
// gets a note, since they look like a series' episodes, and so where a
// name reads as an episode's, an opening's or a special's. Every file of a
// film whose names look like different films' gets a note too.
func (p *planned) addFilm(files []db.LibraryFile, t *title, eps []parse.Episode) {
	var pf parse.Film
	for i, n := range t.at {
		pf = parse.ParseFilm(t.inner[i])
		p.read[n] = reading{class: pf.Class, title: pf.Title, year: pf.Year}
	}
	// Every file of a folder gives the folder's title, and a lone file is
	// a title by itself.
	if pf.Class == parse.None {
		return
	}
	// A film in a folder is named after it; a lone file is a film by
	// itself, with no versions or parts.
	folder := ""
	if !t.lone {
		folder, _, _ = strings.Cut(t.inner[0], "/")
	}
	p.films = append(p.films, db.DesiredFilm{RootID: t.root, Key: t.key, Stray: t.unfit, Title: pf.Title, Year: pf.Year,
		IDs: filmIDs(t), Files: versions(files, t.at, folder)})
	p.groups = append(p.groups, group{files: t.at, what: "the film"})
	note := func(text string) {
		for _, n := range t.at {
			p.read[n].note = joinNotes(p.read[n].note, text)
		}
	}
	if eps != nil {
		switch {
		case len(numbers(t, eps, nil, parse.Anchored, parse.Dash, parse.Guess)) > 1:
			note(filmLooksLikeEpisodes)
		case namesAnEpisode(t, eps):
			note(filmNamesAnEpisode)
		}
	}
	if len(t.at) > 1 && parse.Apart(t.inner) {
		note(filmNamesApart)
	}
}

// namesAnEpisode reports whether a name among a film's files says it is an
// extra or a special of a series, or numbers it as a release numbers an
// episode, "Title - 01".
func namesAnEpisode(t *title, eps []parse.Episode) bool {
	for i, e := range eps {
		numbered := e.Class == parse.Anchored || e.Class == parse.Dash
		if e.Extra || e.Special || numbered && parse.Padded(t.inner[i]) {
			return true
		}
	}
	return false
}

// addVideos makes every file of a home-videos library one item of its
// own, keyed by its path below the root, titled from its name and dated
// by its file (D49; docs/06-library-and-metadata.md, section 4.11).
// Nothing is parsed from its name: its class is explicit, since it makes
// its item for certain.
func (p *planned) addVideos(files []db.LibraryFile) {
	for i, f := range files {
		title := VideoTitle(f.RelPath)
		date, year := db.VideoDate(f.CreatedAt, f.MtimeNS)
		p.films = append(p.films, db.DesiredFilm{RootID: f.RootID, Key: f.RelPath, Title: title, Year: year,
			Video: true, Date: date, RuntimeMS: f.DurationMS, Files: []db.DesiredFile{{ID: f.ID}}})
		p.groups = append(p.groups, group{files: []int{i}, what: "the video"})
		p.read[i] = reading{class: parse.Explicit, title: title, year: year}
	}
}

// VideoTitle is a home video's title: its file's name without the
// extension, or the whole name when nothing else is left.
func VideoTitle(rel string) string {
	name := path.Base(rel)
	if t := strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name))); t != "" {
		return t
	}
	return name
}

// filmIDs are the providers' ids that a film's names carry: its folder's
// first, then its files' for any provider the folder does not name, in the
// order of the files (docs/06-library-and-metadata.md, section 4.5).
func filmIDs(t *title) map[string]string {
	var out map[string]string
	if !t.lone {
		out = parse.IDs(path.Base(t.key))
	}
	for _, rel := range t.inner {
		for p, v := range parse.IDs(parse.Base(rel)) {
			if _, ok := out[p]; !ok {
				if out == nil {
					out = map[string]string{}
				}
				out[p] = v
			}
		}
	}
	return out
}

// addSeries reads a title as a series, from its files read as episodes.
func (p *planned) addSeries(files []db.LibraryFile, t *title, eps []parse.Episode) {
	type ep struct {
		at int
		p  parse.Episode
	}
	var all []ep
	for i, n := range t.at {
		e := eps[i]
		r := reading{class: e.Class, title: e.SeriesTitle, year: e.SeriesYear, note: e.Note, extra: e.Extra}
		if e.Class != parse.None {
			r.episode = &eps[i]
			all = append(all, ep{n, e})
		}
		p.read[n] = r
	}
	if len(all) == 0 {
		return
	}
	first := all[0].p
	s := db.DesiredSeries{RootID: t.root, Key: t.key, Stray: t.unfit, Title: first.SeriesTitle, Year: first.SeriesYear,
		IDs: parse.IDs(path.Base(t.key))}
	// A number past what a season holds, without a token, makes the
	// series one running count: then every such number is the episode's
	// running number, which is its key. A token, or the specials' folder,
	// says where an episode is, and its number is not in the count.
	counted := func(p parse.Episode) bool {
		return p.Class != parse.Explicit && p.Class != parse.Unnumbered && p.Season != 0
	}
	// Season folders that hold one number each are not a count: each
	// season begins at 1 again. Read as one count, the first episode of
	// the second season is a version of the first episode of the first.
	restarts := false
	firstSeen := map[int]int{} // a number -> the season it was first seen in
	for _, e := range all {
		if !counted(e.p) {
			continue
		}
		if season, ok := firstSeen[e.p.Episode]; ok && season != e.p.Season {
			restarts = true
		} else if !ok {
			firstSeen[e.p.Episode] = e.p.Season
		}
	}
	for _, e := range all {
		if counted(e.p) && e.p.Episode > runningPast && !restarts {
			s.Absolute = true
		}
	}
	// A series with no season folder, the specials' aside, can be found to
	// be a running count once the provider's counts are known.
	s.Loose = true
	for i := range t.at {
		if eps[i].Class == parse.None {
			continue
		}
		if dirs := strings.Split(t.inner[i], "/"); len(dirs) > 2 {
			if season, ok := parse.SeasonFolder(dirs[1]); ok && season >= 1 {
				s.Loose = false
				break
			}
		}
	}
	// An episode without a number is its file alone (D51).
	type ekey struct {
		season, episode, absolute int
		file                      int64
	}
	byEp := map[ekey][]ep{}
	var eorder []ekey
	for _, e := range all {
		k := ekey{season: e.p.Season, episode: e.p.Episode}
		switch {
		case e.p.Class == parse.Unnumbered:
			k = ekey{season: e.p.Season, file: files[e.at].ID}
		case s.Absolute && counted(e.p):
			k = ekey{absolute: e.p.Episode}
		}
		if _, ok := byEp[k]; !ok {
			eorder = append(eorder, k)
		}
		byEp[k] = append(byEp[k], e)
	}
	for _, k := range eorder {
		members := byEp[k]
		first := members[0].p
		de := db.DesiredEpisode{Season: first.Season, Episode: first.Episode, Absolute: k.absolute, Counted: counted(first)}
		if first.Class == parse.Unnumbered {
			de.Unnumbered, de.Order, de.Title, de.Token = true, first.Decimal, first.Title, first.Token
		}
		at := make([]int, len(members))
		for i, m := range members {
			at[i] = m.at
			de.EpisodeEnd = max(de.EpisodeEnd, m.p.EpisodeEnd)
		}
		de.Files = versions(files, at, "")
		s.Episodes = append(s.Episodes, de)
		what := fmt.Sprintf("S%02dE%02d", de.Season, de.Episode)
		switch {
		case de.Unnumbered:
			what = "an episode without a number"
		case de.Absolute != 0:
			what = fmt.Sprintf("episode %d", de.Absolute)
		}
		p.groups = append(p.groups, group{files: at, what: what})
	}
	sort.Slice(s.Episodes, func(i, j int) bool {
		a, b := s.Episodes[i], s.Episodes[j]
		return a.Season < b.Season || (a.Season == b.Season && (a.Episode < b.Episode || (a.Episode == b.Episode && a.Absolute < b.Absolute)))
	})
	p.series = append(p.series, s)
}

// versions tells the files of one item apart as versions and parts
// (docs/06-library-and-metadata.md, section 4.4).
func versions(files []db.LibraryFile, at []int, folder string) []db.DesiredFile {
	rels := make([]string, len(at))
	for i, n := range at {
		rels[i] = files[n].RelPath
	}
	vs := parse.Versions(rels, folder)
	out := make([]db.DesiredFile, len(at))
	for i, n := range at {
		out[i] = db.DesiredFile{ID: files[n].ID, Label: vs[i].Label, Part: vs[i].Part}
	}
	slices.SortFunc(out, func(a, b db.DesiredFile) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// ReportRow is how one file's name parsed.
type ReportRow struct {
	FileID     int64
	LibraryID  int64
	Path       string // below its root
	Class      string
	Title      string // the film's, or the series'
	Year       int
	IsEpisode  bool // read as an episode's file, with the season and numbers below
	Season     int
	Episode    int
	EpisodeEnd int
	Note       string
}

// Report parses the names of every video file of the given libraries
// again and returns how each parsed. Nothing about parsing is stored, so
// the report is always that of the parser that is running.
//
// Files are grouped into the items they make, as building does. Where
// several files make one item and their names do not tell them apart as
// versions or parts, every one of them gets a note: that is how a wrong
// number in a trusted class shows (docs/06-library-and-metadata.md,
// section 4.4). A file that a word in its name makes an extra (section
// 4.3 there) is left out, as the scanner's extras are.
func Report(ctx context.Context, d *db.DB, libs []model.Library) ([]ReportRow, error) {
	var rows []ReportRow
	for _, lib := range libs {
		files, err := d.LibraryFiles(ctx, lib.ID)
		if err != nil {
			return nil, fmt.Errorf("report: %w", err)
		}
		start := len(rows)
		p := plan(lib, files)
		for i, f := range files {
			rd := p.read[i]
			r := ReportRow{FileID: f.ID, LibraryID: lib.ID, Path: f.RelPath, Class: rd.class, Title: rd.title, Year: rd.year,
				Note: rd.note}
			if e := rd.episode; e != nil {
				r.IsEpisode, r.Season, r.Episode, r.EpisodeEnd = true, e.Season, e.Episode, e.EpisodeEnd
			}
			rows = append(rows, r)
		}
		for _, g := range p.groups {
			if len(g.files) < 2 {
				continue
			}
			bases := make([]string, len(g.files))
			for i, n := range g.files {
				bases[i] = parse.Base(files[n].RelPath)
			}
			if parse.Distinct(bases) {
				continue
			}
			note := fmt.Sprintf("one of %d files that make %s, and their names do not tell them apart as versions or parts", len(g.files), g.what)
			for _, n := range g.files {
				rows[start+n].Note = joinNotes(rows[start+n].Note, note)
			}
		}
		// An extra told by a word in its name is not listed, as the
		// scanner's extras are not.
		kept := rows[:start]
		for i, r := range rows[start:] {
			if !p.read[i].extra {
				kept = append(kept, r)
			}
		}
		rows = kept
	}
	return rows, nil
}

func joinNotes(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// AsNamed is a series as its files' names make it, before a manual match's
// numbering and offsets or a running count's mapping apply, with each of
// its files' paths below the root: what the preview of a series' match
// maps (docs/04-api.md, section 8.4). db.ErrNotFound: the folder makes no
// series now.
func AsNamed(ctx context.Context, d *db.DB, libraryID, rootID int64, key string) (db.DesiredSeries, map[int64]string, error) {
	lib, err := d.Library(ctx, libraryID, db.AllAccess())
	if err != nil {
		return db.DesiredSeries{}, nil, err
	}
	scope := db.Scope{}
	scope.Add(rootID, db.Top(key))
	files, err := d.LibraryFilesIn(ctx, libraryID, scope)
	if err != nil {
		return db.DesiredSeries{}, nil, err
	}
	paths := map[int64]string{}
	for _, f := range files {
		paths[f.ID] = f.RelPath
	}
	for _, s := range plan(lib, files).series {
		if s.RootID == rootID && s.Key == key {
			return s, paths, nil
		}
	}
	return db.DesiredSeries{}, nil, db.ErrNotFound
}
