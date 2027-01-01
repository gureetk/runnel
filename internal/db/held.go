// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"time"
	"unicode/utf8"
)

// KeptFor is how long what is no longer there is kept before it is
// removed for good: a file that is missing, shown as unavailable, before
// its row goes (docs/03-data-model.md, section 4), and an item that is
// gone, out of every list, before the sweep deletes it with its watch
// state (SweepGone). The two run one after the other: an item whose files
// were deleted goes when their rows do, and is deleted 30 days after.
const KeptFor = 30 * 24 * time.Hour

// SettleFor is how long a file is missing before it is taken not to be on
// its way somewhere: a move between two file systems is a copy and then a
// delete (docs/06-library-and-metadata.md, sections 2.1 and 5).
const SettleFor = 10 * time.Minute

// A build that is held (D59; docs/06-library-and-metadata.md, section 5).

// HoldAbove is how many items one build may make go while their files
// are still known. A build that would make more go writes nothing below
// the top folders where they would, and is held there on its library
// until an admin lets it through, or until a later build finds no more
// than this to go.
//
// What counts is a film, a home video, a series or an episode that is
// there and that the build would mark gone, though a file it plays is
// still in the database: one that is being read as something else, or as
// part of another item. An item whose files' rows went after 30 days
// missing does not count: it goes as it always did.
//
// Ten is above what one folder's change of kind makes go in a mixed
// library, a film or a short series with its episodes, and far below a
// category of a large library.
const HoldAbove = 10

// HoldTitles is how many titles of one grouping folder a build may not
// make go when they are more than half of the titles in it: films, home
// videos and series, counted as for HoldAbove, whose folders or lone
// files sit in the same folder below the top of a root. The titles in it
// are those that would go and those that the build leaves in it. A title
// that follows its files out of the folder is neither, and nor is one
// whose files' rows went. A category of a few films read as one title
// stays below HoldAbove, and loses as much of itself as a large one. A
// build of some folders and a build of everything read the same whole
// top folders, so both hold the same change.
//
// Two, because one title that goes is what ordinary tidying makes: two
// versions of a film put into one folder, two folders of a series made
// one, a folder that changes kind. Those need no admin, at any size of
// category. Two that go, and are most of their category, are a category
// of three read as one title, or three titles made one by hand, which is
// rare enough to ask about. At three, a category of three collapsed
// with nothing held and nobody told.
//
// What it cannot hold is a category of two read as one title: one title
// goes, as when two versions are put into one folder, and the folders
// look the same (docs/06-library-and-metadata.md, section 4.9). The
// title that went is kept for 30 days and comes back when the folder is
// put right.
const HoldTitles = 2

// heldExamples is how many titles a held build names.
const heldExamples = 5

// Held is a build that was held on its library, as its row keeps it.
type Held struct {
	// Since is when a build of the library was first held, in ms.
	Since int64 `json:"since"`
	// Folders are the folders at the top of the library's roots where
	// items would go, with how many: films, home videos, series and
	// episodes.
	Folders []HeldFolder `json:"folders"`
	// Examples are some of the titles that would go, or lose episodes.
	Examples []HeldExample `json:"examples"`
}

// HeldFolder is a folder, or a lone file, at the top of a root.
type HeldFolder struct {
	Root    int64  `json:"root"`
	Top     string `json:"top"`
	Removes int    `json:"removes"`
}

// The names of a record are written as diskName writes them.
type (
	heldFolderRow  HeldFolder
	heldExampleRow HeldExample
)

func (f HeldFolder) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		heldFolderRow
		Top diskName `json:"top"`
	}{heldFolderRow(f), diskName(f.Top)})
}

func (f *HeldFolder) UnmarshalJSON(b []byte) error {
	var x struct {
		heldFolderRow
		Top diskName `json:"top"`
	}
	err := json.Unmarshal(b, &x)
	*f = HeldFolder(x.heldFolderRow)
	f.Top = string(x.Top)
	return err
}

func (e HeldExample) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		heldExampleRow
		Key  diskName `json:"key"`
		Into diskName `json:"into"`
	}{heldExampleRow(e), diskName(e.Key), diskName(e.Into)})
}

func (e *HeldExample) UnmarshalJSON(b []byte) error {
	var x struct {
		heldExampleRow
		Key  diskName `json:"key"`
		Into diskName `json:"into"`
	}
	err := json.Unmarshal(b, &x)
	*e = HeldExample(x.heldExampleRow)
	e.Key, e.Into = string(x.Key), string(x.Into)
	return err
}

// diskName is a name on disk, or a path below a root, as a library's row
// keeps it in JSON. A name that is UTF-8 is a JSON string. One that is not
// is kept as its bytes, which a string cannot hold: read back with U+FFFD
// in it, it would name no folder, and what is held there could not be let
// through.
type diskName string

func (n diskName) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(n)) {
		return json.Marshal(string(n))
	}
	return json.Marshal(struct {
		Bytes []byte `json:"bytes"`
	}{[]byte(n)})
}

func (n *diskName) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '{' {
		var x struct {
			Bytes []byte `json:"bytes"`
		}
		err := json.Unmarshal(b, &x)
		*n = diskName(x.Bytes)
		return err
	}
	var s string
	err := json.Unmarshal(b, &s)
	*n = diskName(s)
	return err
}

// HeldExample is a film, a home video or a series that a held build
// would mark gone, or whose episodes it would.
type HeldExample struct {
	Type  string `json:"type"`
	Title string `json:"title"`
	Root  int64  `json:"root"`
	Key   string `json:"key"` // its folder, or its file, below the root
	// Removes is how many of its items would go: itself, and a series'
	// episodes.
	Removes int `json:"removes"`
	// Into is the folder, or the file, below the same root, of the title
	// its lowest file would make, or "" when it would make none.
	Into string `json:"into"`
}

// Removes is how many items the held build would make go.
func (h Held) Removes() int {
	n := 0
	for _, f := range h.Folders {
		n += f.Removes
	}
	return n
}

// Allowed is what an admin lets a held build do: the folders of the
// record as the admin read it, each with how many items would go below
// it (docs/04-api.md, section 8.2). A build may make that many go below
// that folder, and no more, and nothing is let through anywhere else.
type Allowed []HeldFolder

// Removes is how many items the admin lets go, over all the folders.
func (a Allowed) Removes() int { return Held{Folders: a}.Removes() }

// counted reports whether an item that a build would make go counts
// towards HoldAbove: a film, a home video, a series or an episode one of
// whose files is still known.
func counted(e *existing) bool {
	return e.typ != "season" && e.lowest != 0
}

// titleOf is the film, the home video or the series that an item is, or
// is an episode of. nil for an episode whose series the build did not
// read.
func (b *builder) titleOf(e *existing) *existing {
	if e.typ == "episode" || e.typ == "season" {
		return b.items[e.seriesID]
	}
	return e
}

// topFolder is a folder, or a lone file, at the top of a root.
type topFolder struct {
	root int64
	name string
}

// hold decides which top folders of the build are held: those where
// items would go though their files are still known, when more than
// HoldAbove would go in all, and otherwise those that hold a grouping
// folder where HoldTitles titles or more would go that are more than
// half of the titles in it. What
// would go below a folder that an admin let through, no more of it than
// the admin read, is not counted and not held. It returns the folders it
// holds, nil when it holds none, and writes what the build would do
// there on the library's row, only when that differs from what the row
// says, so that a second build changes nothing. What an earlier build
// held of folders that this one did not read stays on the row as it is.
func (b *builder) hold(leaving []*existing, films []DesiredFilm, filmItems []*existing, series []DesiredSeries, seriesItems []*existing) (Scope, error) {
	going := map[topFolder][]*existing{}
	for _, e := range leaving {
		// What goes of a series that came from another library is not
		// held: its folder there is no folder of this library. A title that
		// gives its folder up to the one it was copied from is no loss, and
		// neither are its episodes.
		if !counted(e) || e.foreign || b.yields[e.id] || b.yields[e.seriesID] {
			continue
		}
		t := b.titleOf(e)
		if t == nil {
			// No build reads an episode without its series; if one did,
			// the episode is counted all the same, under no folder.
			t = e
		}
		k := topFolder{t.rootID, Top(t.key)}
		going[k] = append(going[k], e)
	}
	taken, err := b.taken(films, series)
	if err != nil {
		return nil, err
	}
	for k, list := range taken {
		going[k] = append(going[k], list...)
	}
	// where is the root and the folder an item is counted under: its own,
	// or for one of another library, where its files lie now.
	where := func(e *existing) (int64, string) {
		if at, ok := b.takenAt[e.id]; ok {
			return at.root, at.name
		}
		return e.rootID, e.key
	}
	total := 0
	for k, list := range going {
		if n := b.allow[k]; n > 0 && len(list) <= n {
			delete(going, k)
			continue
		}
		total += len(list)
	}
	if total > HoldAbove {
		// Every folder where something would go.
	} else if total >= HoldTitles {
		// The titles of each grouping folder that would go, and those
		// that stay in it: a title is in the folder that its own folder,
		// or its lone file, sits in. One at the top of a root is in none.
		in := func(typ string, root int64, key string) (topFolder, bool) {
			dir := path.Dir(key)
			return topFolder{root, dir}, dir != "." && (typ == "movie" || typ == "video" || typ == "series")
		}
		// A title stays when the item that is there is the title of a
		// folder, or a lone file, that sits in the same folder as before.
		// One that follows its files out of the folder, to another
		// category or into the one title the folder is read as, does not
		// stay and does not go, so it is no title of the folder here:
		// counted with those that stay, it let the rest of a category go
		// unheld as soon as one title was moved out of it.
		stay, leave := map[topFolder]int{}, map[topFolder]int{}
		stays := func(e *existing, root int64, key string) {
			if e == nil || e.gone {
				return
			}
			if g, ok := in(e.typ, e.rootID, e.key); ok {
				if to, ok := in(e.typ, root, key); ok && to == g {
					stay[g]++
				}
			}
		}
		for i, f := range films {
			stays(filmItems[i], f.RootID, f.Key)
		}
		for i, s := range series {
			stays(seriesItems[i], s.RootID, s.Key)
		}
		for _, list := range going {
			for _, e := range list {
				root, key := where(e)
				if g, ok := in(e.typ, root, key); ok {
					leave[g]++
				}
			}
		}
		most := map[topFolder]bool{}
		for g, n := range leave {
			// More than half of those that stay and those that would go.
			if n >= HoldTitles && n > stay[g] {
				most[topFolder{g.root, Top(g.name)}] = true
			}
		}
		for k := range going {
			if !most[k] {
				delete(going, k)
			}
		}
	} else {
		return nil, nil
	}
	if len(going) == 0 {
		return nil, nil
	}

	// Where each file would go: the folder of the title it makes now.
	into := map[int64]string{}
	for _, f := range films {
		for _, df := range f.Files {
			into[df.ID] = f.Key
		}
	}
	for _, s := range series {
		for _, ep := range s.Episodes {
			for _, df := range ep.Files {
				into[df.ID] = s.Key
			}
		}
	}
	held := Held{Since: b.now}
	scope := Scope{}
	examples := map[int64]*HeldExample{}
	var order []int64
	for k, list := range going {
		held.Folders = append(held.Folders, HeldFolder{Root: k.root, Top: k.name, Removes: len(list)})
		scope.Add(k.root, k.name)
		b.res.Held += len(list)
		for _, e := range list {
			t := b.titleOf(e)
			if t == nil {
				t = e
			}
			x := examples[t.id]
			if x == nil {
				root, key := where(t)
				x = &HeldExample{Type: t.typ, Title: t.title, Root: root, Key: key, Into: into[e.lowest]}
				examples[t.id] = x
				order = append(order, t.id)
			}
			x.Removes++
		}
	}
	// The titles of each folder, the lowest ids first.
	slices.Sort(order)
	named := map[topFolder][]HeldExample{}
	for _, id := range order {
		x := examples[id]
		k := topFolder{x.Root, Top(x.Key)}
		named[k] = append(named[k], *x)
	}

	// The folders of an earlier held build that this one did not read
	// stay held, with the titles named for them, and when the library
	// was first held stays too.
	old, err := b.readHeld()
	if err != nil {
		return nil, err
	}
	if old != nil {
		held.Since = old.Since
		for _, f := range old.Folders {
			if !b.reads(f.Root, f.Top) {
				held.Folders = append(held.Folders, f)
			}
		}
		for _, x := range old.Examples {
			if k := (topFolder{x.Root, Top(x.Key)}); !b.reads(k.root, k.name) {
				named[k] = append(named[k], x)
			}
		}
	}
	sortHeld(&held)
	held.Examples = someOf(held.Folders, named)
	return scope, b.writeHeld(old, &held)
}

// taken are the titles of other libraries that this build would take
// every file of without taking them: films read as part of another title
// here, as when their folders are moved into one of this library that
// reads as one. They count, and hold the folder their files are in now, as
// this library's own would (D59). Where each lies is kept in takenAt.
func (b *builder) taken(films []DesiredFilm, series []DesiredSeries) (map[topFolder][]*existing, error) {
	b.takenAt = map[int64]topFolder{}
	wanted := map[int64]topFolder{} // file id -> the folder of the title that would play it
	for _, f := range films {
		for _, df := range f.Files {
			wanted[df.ID] = topFolder{f.RootID, f.Key}
		}
	}
	for _, s := range series {
		for _, ep := range s.Episodes {
			for _, df := range ep.Files {
				wanted[df.ID] = topFolder{s.RootID, s.Key}
			}
		}
	}
	out := map[topFolder][]*existing{}
	episodes := map[int64]struct{ all, taken int }{} // foreign series id -> its episodes
	seriesAt := map[int64]topFolder{}
	for _, id := range slices.Sorted(maps.Keys(b.items)) {
		e := b.items[id]
		if !e.foreign || e.gone || e.typ == "series" || e.typ == "season" {
			continue
		}
		// What a folder that is about to go loses is not counted: an admin
		// asked for it.
		if t := b.titleOf(e); t != nil && b.leaving[t.rootID] {
			continue
		}
		var to topFolder
		var lowest int64
		every := len(e.links) > 0 && !e.outside && !e.matched
		for f := range e.links {
			t, ok := wanted[f]
			every = every && ok
			if ok && (lowest == 0 || f < lowest) {
				lowest, to = f, t
			}
		}
		if e.typ == "episode" {
			n := episodes[e.seriesID]
			n.all++
			if every {
				n.taken++
			}
			episodes[e.seriesID] = n
		}
		if !every {
			continue
		}
		var root int64
		var rel string
		if err := b.tx.tx.QueryRowContext(b.ctx, `SELECT root_id, rel_path FROM files WHERE id = ?`, lowest).Scan(&root, &rel); err != nil {
			return nil, err
		}
		// Where the title would be as a folder of its own: the folder
		// the file is in, when that lies in another, else the file.
		at := rel
		if dir := path.Dir(rel); dir != "." && path.Dir(dir) != "." {
			at = dir
		}
		k := topFolder{to.root, Top(to.name)}
		b.takenAt[id] = topFolder{root, at}
		out[k] = append(out[k], e)
		if e.typ == "episode" {
			if _, ok := seriesAt[e.seriesID]; !ok {
				seriesAt[e.seriesID] = k
			}
		}
	}
	// A series all of whose episodes are taken goes with them.
	for id, k := range seriesAt {
		s := b.items[id]
		if n := episodes[id]; s != nil && !s.gone && !s.matched && n.taken == n.all {
			b.takenAt[id] = topFolder{k.root, k.name}
			out[k] = append(out[k], s)
		}
	}
	return out, nil
}

// someOf picks the titles a held build names, heldExamples at most: one
// of each folder in turn, in the folders' order, so that every folder
// that is held has a title named while there is room, whichever build
// held it.
func someOf(folders []HeldFolder, named map[topFolder][]HeldExample) []HeldExample {
	var out []HeldExample
	for i := 0; len(out) < heldExamples; i++ {
		took := false
		for _, f := range folders {
			if l := named[topFolder{f.Root, f.Top}]; i < len(l) && len(out) < heldExamples {
				out = append(out, l[i])
				took = true
			}
		}
		if !took {
			break
		}
	}
	return out
}

// entangled widens the top folders a build holds by those that share a
// file with them: a folder whose title would be made of a file that an
// item of another folder plays now. Such a file moved from the one to the
// other since the last build, and its item is to follow it, so neither
// folder can be built without the other. With them left out, what is
// built of the rest is what a build with nothing held would build there.
func (b *builder) entangled(held Scope, films []DesiredFilm, series []DesiredSeries) Scope {
	type edge struct{ a, b topFolder }
	edges := map[edge]bool{}
	note := func(root int64, key string, files []DesiredFile) {
		to := topFolder{root, Top(key)}
		for _, f := range files {
			e := b.items[b.itemOf[f.ID]]
			if e == nil {
				continue
			}
			if t := b.titleOf(e); t != nil {
				if from := (topFolder{t.rootID, Top(t.key)}); from != to {
					edges[edge{from, to}] = true
				}
			}
		}
	}
	for _, f := range films {
		note(f.RootID, f.Key, f.Files)
	}
	for _, s := range series {
		for _, ep := range s.Episodes {
			note(s.RootID, s.Key, ep.Files)
		}
	}
	out := maps.Clone(held)
	for grown := true; grown && len(edges) > 0; {
		grown = false
		for e := range edges {
			a, b := out.Has(e.a.root, e.a.name), out.Has(e.b.root, e.b.name)
			if a == b {
				continue
			}
			if a {
				out.Add(e.b.root, e.b.name)
			} else {
				out.Add(e.a.root, e.a.name)
			}
			grown = true
		}
	}
	return out
}

// release takes off the library's row what an earlier build held of the
// folders this build read: it went through.
func (b *builder) release() error {
	old, err := b.readHeld()
	if err != nil || old == nil {
		return err
	}
	left := Held{Since: old.Since}
	for _, f := range old.Folders {
		if !b.reads(f.Root, f.Top) {
			left.Folders = append(left.Folders, f)
		}
	}
	if len(left.Folders) == 0 {
		return b.writeHeld(old, nil)
	}
	for _, x := range old.Examples {
		if !b.reads(x.Root, Top(x.Key)) {
			left.Examples = append(left.Examples, x)
		}
	}
	sortHeld(&left)
	return b.writeHeld(old, &left)
}

// reads reports whether the build reads a folder at the top of a root.
func (b *builder) reads(root int64, top string) bool {
	return (b.scope == nil || b.scope.Has(root, top)) && !b.without.Has(root, top)
}

// partial reports whether the build reads less than the whole library.
func (b *builder) partial() bool { return b.scope != nil || b.without != nil }

// where is the SQL condition that a row with the given root and path
// columns is in what the build reads, and its arguments.
func (b *builder) where(root, path string) (string, []any) {
	cond, args := "1", []any(nil)
	if b.scope != nil {
		cond, args = b.scope.where(root, path)
	}
	if b.without != nil {
		not, more := b.without.where(root, path)
		cond, args = "("+cond+" AND NOT "+not+")", append(args, more...)
	}
	return cond, args
}

func sortHeld(h *Held) {
	slices.SortFunc(h.Folders, func(a, b HeldFolder) int {
		if a.Root != b.Root {
			return int(a.Root - b.Root)
		}
		return compareStrings(a.Top, b.Top)
	})
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (b *builder) readHeld() (*Held, error) {
	var raw sql.NullString
	if err := b.tx.tx.QueryRowContext(b.ctx, `SELECT held FROM libraries WHERE id = ?`, b.lib).Scan(&raw); err != nil {
		return nil, err
	}
	return parseHeld(raw)
}

// parseHeld reads a library's held build. A record that cannot be read
// is no record: it is an admin's notice, and neither a build nor the
// list of libraries may fail for it. The next build that is held writes
// it anew.
func parseHeld(raw sql.NullString) (*Held, error) {
	if !raw.Valid || raw.String == "" {
		return nil, nil
	}
	var h Held
	if err := json.Unmarshal([]byte(raw.String), &h); err != nil || len(h.Folders) == 0 {
		return nil, nil
	}
	return &h, nil
}

// writeHeld writes what is held on the library's row, or NULL for nil,
// when it differs from what is there. It takes no sequence value: only
// an admin reads it.
func (b *builder) writeHeld(old, held *Held) error {
	var was, now []byte
	if old != nil {
		was, _ = json.Marshal(old)
	}
	if held != nil {
		now, _ = json.Marshal(held)
	}
	if string(was) == string(now) {
		return nil
	}
	var v any
	if held != nil {
		v = string(now)
	}
	_, err := b.tx.tx.ExecContext(b.ctx, `UPDATE libraries SET held = ? WHERE id = ?`, v, b.lib)
	return err
}

// unholdRoots takes off a library's row what a build held of folders
// that the library has no more.
func (t *Tx) unholdRoots(ctx context.Context, libraryID int64, rootIDs []int64) error {
	var raw sql.NullString
	if err := t.tx.QueryRowContext(ctx, `SELECT held FROM libraries WHERE id = ?`, libraryID).Scan(&raw); err != nil {
		return err
	}
	old, err := parseHeld(raw)
	if err != nil || old == nil {
		return err
	}
	left := Held{Since: old.Since}
	for _, f := range old.Folders {
		if !slices.Contains(rootIDs, f.Root) {
			left.Folders = append(left.Folders, f)
		}
	}
	for _, x := range old.Examples {
		if !slices.Contains(rootIDs, x.Root) {
			left.Examples = append(left.Examples, x)
		}
	}
	if len(left.Folders) == len(old.Folders) {
		return nil
	}
	var v any
	if len(left.Folders) > 0 {
		j, _ := json.Marshal(left)
		v = string(j)
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE libraries SET held = ? WHERE id = ?`, v, libraryID)
	return err
}

// HeldOf is the build held on a library, or nil when none is.
// ErrNotFound: no such library.
func (d *DB) HeldOf(ctx context.Context, libraryID int64) (*Held, error) {
	var raw sql.NullString
	err := d.r.QueryRowContext(ctx, `SELECT held FROM libraries WHERE id = ?`, libraryID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("db: read the held build of library %d: %w", libraryID, err)
	}
	h, err := parseHeld(raw)
	if err != nil {
		return nil, fmt.Errorf("db: library %d: %w", libraryID, err)
	}
	return h, nil
}

// SweepGone deletes for good the items that have been gone since before
// a time, with what hangs on them: the 30 days are over
// (docs/06-library-and-metadata.md, section 5). Their delete markers were
// written when they went, so it writes none and takes no sequence value.
// It returns how many items it deleted.
func (d *DB) SweepGone(ctx context.Context, before int64) (int, error) {
	n := 0
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		n = 0
		// A gone series' seasons and episodes went with it or before it,
		// so they are deleted with it, and counted. An item with a child
		// that is there is left alone: no build makes one, and the
		// cascade would take the child.
		const due = `SELECT g.id FROM items g WHERE g.gone_since IS NOT NULL AND g.gone_since < ?1
			AND NOT EXISTS (SELECT 1 FROM items c WHERE (c.parent_id = g.id OR c.series_id = g.id) AND c.gone_since IS NULL)`
		var ids []int64
		rows, err := tx.tx.QueryContext(ctx, `SELECT id FROM items WHERE id IN (`+due+`) OR parent_id IN (`+due+`)
			OR series_id IN (`+due+`) ORDER BY id`, before)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		list, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		if err := tx.joinSplits(ctx, `SELECT value FROM json_each(?)`, string(list)); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM items_fts WHERE rowid IN (SELECT value FROM json_each(?))`, string(list)); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM items WHERE id IN (SELECT value FROM json_each(?))`, string(list)); err != nil {
			return err
		}
		n = len(ids)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("db: sweep gone items: %w", err)
	}
	return n, nil
}
