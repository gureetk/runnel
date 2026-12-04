// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// KeptFor is how long what is no longer there is kept before it is
// removed for good: a file that is missing, shown as unavailable, before
// its row goes (docs/03-data-model.md, section 4), and an item that is
// gone, out of every list, before the sweep deletes it with its watch
// state (SweepGone). The two run one after the other: an item whose files
// were deleted goes when their rows do, and is deleted 30 days after.
const KeptFor = 30 * 24 * time.Hour

// A build that is held (D59; docs/06-library-and-metadata.md, section 5).

// HoldAbove is how many items one build may make go while their files
// are still known. A build that would make more go writes nothing, and is
// held on its library until an admin lets it through, or until a later
// build finds no more than this to go.
//
// What counts is a film, a home video, a series or an episode that is
// there and that the build would mark gone, though a file it plays is
// still in the database: one that is being read as something else, or as
// part of another item. An item whose files' rows went after 30 days
// missing does not count: it goes as it always did.
//
// Ten is above what one folder's change of kind makes go in a mixed
// library, a film or a short series with its episodes, and far below a
// category of a library. It is a count and not a share, so that a build
// of some folders and a build of everything hold the same change, and a
// large library gives no room for a larger loss.
const HoldAbove = 10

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

// hold decides whether the build is held: when it would make more than
// HoldAbove items go though their files are still known, and more than
// an admin allowed. A held build writes nothing but what it would do, on its
// library's row, and that only when it differs from what the row says, so
// that a second build changes nothing.
func (b *builder) hold(leaving []*existing, films []DesiredFilm, series []DesiredSeries) (bool, error) {
	var going []*existing
	for _, e := range leaving {
		if counted(e) {
			going = append(going, e)
		}
	}
	if len(going) <= max(HoldAbove, b.allow) {
		return false, nil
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
	folders := map[HeldFolder]int{}
	examples := map[int64]*HeldExample{}
	var order []int64
	for _, e := range going {
		t := b.titleOf(e)
		if t == nil {
			// No build reads an episode without its series; if one did,
			// the episode is counted all the same, under no folder.
			t = e
		}
		folders[HeldFolder{Root: t.rootID, Top: Top(t.key)}]++
		x := examples[t.id]
		if x == nil {
			x = &HeldExample{Type: t.typ, Title: t.title, Root: t.rootID, Key: t.key, Into: into[e.lowest]}
			examples[t.id] = x
			order = append(order, t.id)
		}
		x.Removes++
	}
	held := Held{Since: b.now}
	for f, n := range folders {
		f.Removes = n
		held.Folders = append(held.Folders, f)
	}
	slices.Sort(order)
	for _, id := range order[:min(len(order), heldExamples)] {
		held.Examples = append(held.Examples, *examples[id])
	}

	// The folders of an earlier held build that this one did not read
	// stay held, and when the library was first held stays too.
	old, err := b.readHeld()
	if err != nil {
		return false, err
	}
	if old != nil {
		held.Since = old.Since
		for _, f := range old.Folders {
			if !b.reads(f.Root, f.Top) {
				held.Folders = append(held.Folders, f)
			}
		}
	}
	sortHeld(&held)
	b.res.Held = len(going)
	return true, b.writeHeld(old, &held)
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
	return b.scope == nil || b.scope.Has(root, top)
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
