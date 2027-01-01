// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/away"
	"github.com/gureetk/runnel/internal/model"
)

// ErrRootOverlap is returned for a root that is, contains or lies inside
// another root: its files would be indexed twice.
var ErrRootOverlap = errors.New("db: the folder is, contains or lies inside a folder that a library already scans")

// CreateLibrary adds a library with its roots, its new items on Home. Root
// paths must be absolute; they are stored cleaned, without a trailing
// slash.
func (d *DB) CreateLibrary(ctx context.Context, name, kind, profile string, roots []string, now int64) (model.Library, error) {
	return d.AddLibrary(ctx, NewLibrary{Name: name, Kind: kind, Profile: profile, Roots: roots, NewOnHome: true}, now)
}

// NewLibrary is a library to add.
type NewLibrary struct {
	Name, Kind, Profile string
	Roots               []string // absolute paths
	NewOnHome           bool     // its new items on Home's Recently added (D56)
}

// AddLibrary adds a library with its roots, as CreateLibrary does, with
// every setting given.
func (d *DB) AddLibrary(ctx context.Context, n NewLibrary, now int64) (model.Library, error) {
	name, kind, profile, roots := n.Name, n.Kind, n.Profile, n.Roots
	lib := model.Library{Name: name, Kind: kind, Profile: profile, NewOnHome: n.NewOnHome}
	to, err := d.folderLinks(ctx, roots)
	if err != nil {
		return model.Library{}, err
	}
	err = d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var taken bool
		if err := tx.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM libraries WHERE name = ?)`, name).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		existing, err := rootPaths(ctx, tx)
		if err != nil {
			return err
		}
		var clean []string
		for _, r := range roots {
			p := filepath.Clean(r)
			for _, other := range append(existing, clean...) {
				if to.overlap(p, other) {
					return ErrRootOverlap
				}
			}
			clean = append(clean, p)
		}

		seq, err := tx.Seq(ctx)
		if err != nil {
			return err
		}
		// A client that missed a removed library would keep its items
		// under a new library given the same id.
		if lib.ID, err = tx.newID(ctx, "last_library_id", "libraries"); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx,
			`INSERT INTO libraries (id, name, kind, profile, new_on_home, created_at, updated_seq) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			lib.ID, name, kind, profile, n.NewOnHome, now, seq); err != nil {
			return err
		}
		lib.UpdatedSeq = seq
		for _, p := range clean {
			id, err := tx.newID(ctx, "last_root_id", "roots")
			if err != nil {
				return err
			}
			if _, err := tx.tx.ExecContext(ctx, `INSERT INTO roots (id, library_id, path) VALUES (?, ?, ?)`, id, lib.ID, p); err != nil {
				return err
			}
			lib.Roots = append(lib.Roots, model.Root{ID: id, LibraryID: lib.ID, Path: p, Available: true})
		}
		return nil
	})
	if errors.Is(err, ErrNameTaken) || errors.Is(err, ErrRootOverlap) {
		return model.Library{}, err
	}
	if err != nil {
		return model.Library{}, fmt.Errorf("db: create library: %w", err)
	}
	return lib, nil
}

func rootPaths(ctx context.Context, tx *Tx) ([]string, error) {
	rows, err := tx.tx.QueryContext(ctx, `SELECT path FROM roots`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// links is where folders' paths lead once every symbolic link in them is
// followed, for the paths that could be followed.
type links map[string]string

// LinksLimit is how long folderLinks follows paths for, all at once: as long
// as the API gives a library's new folders to open.
const LinksLimit = 30 * time.Second

// folderLinks follows the paths of the libraries' folders that are there,
// and of those asked for. It reads the disk, so it is called before a
// write begins, never inside one. A folder that does not answer in time, as
// on a network mount whose server is gone, is left out, and is so compared as
// its path is written: it does not keep a library from being changed. With
// nothing asked for there is nothing to compare.
func (d *DB) folderLinks(ctx context.Context, asked []string) (links, error) {
	if len(asked) == 0 {
		return nil, nil
	}
	rows, err := d.r.QueryContext(ctx, `SELECT path FROM roots WHERE available = 1`)
	if err != nil {
		return nil, fmt.Errorf("db: read folders: %w", err)
	}
	defer rows.Close()
	paths := slices.Clone(asked)
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("db: read folders: %w", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: read folders: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, d.linksLimit)
	defer cancel()
	real := make([]string, len(paths))
	var wg sync.WaitGroup
	for i, p := range paths {
		paths[i] = filepath.Clean(p)
		wg.Go(func() {
			real[i], _ = away.Do(ctx, d.Away, "links "+paths[i], func(context.Context) (string, error) { return d.followLinks(paths[i]) })
		})
	}
	wg.Wait()
	to := links{}
	for i, p := range paths {
		if real[i] != "" {
			to[p] = real[i]
		}
	}
	return to, nil
}

// overlap reports whether two folders are one, or one inside the other, as
// their cleaned paths are written or where those lead: one folder under two
// names would have everything in it twice.
func (l links) overlap(a, b string) bool {
	real := func(p string) string {
		if r, ok := l[p]; ok {
			return r
		}
		return p
	}
	return overlaps(a, b) || overlaps(real(a), real(b))
}

// overlaps reports whether one of two cleaned absolute paths is the other
// or lies inside it.
func overlaps(a, b string) bool {
	within := func(inner, outer string) bool {
		return inner == outer || outer == "/" || strings.HasPrefix(inner, outer+"/")
	}
	return within(a, b) || within(b, a)
}

// Libraries lists the libraries visible under acc, with their roots, in id order.
func (d *DB) Libraries(ctx context.Context, acc Access) ([]model.Library, error) {
	return libraries(ctx, d.r, acc)
}

// libraries is Libraries, read from q: a reader, or a write transaction.
func libraries(ctx context.Context, q querier, acc Access) ([]model.Library, error) {
	where := ""
	if w := acc.where("l.id"); w != "" {
		where = " WHERE " + w
	}
	rows, err := q.QueryContext(ctx,
		`SELECT l.id, l.name, l.kind, l.profile, l.new_on_home, l.updated_seq, r.id, r.path, r.available
		 FROM libraries l LEFT JOIN roots r ON r.library_id = l.id`+where+`
		 ORDER BY l.id, r.id`)
	if err != nil {
		return nil, fmt.Errorf("db: read libraries: %w", err)
	}
	defer rows.Close()
	var out []model.Library
	for rows.Next() {
		var l model.Library
		var rootID *int64
		var path *string
		var available *bool
		if err := rows.Scan(&l.ID, &l.Name, &l.Kind, &l.Profile, &l.NewOnHome, &l.UpdatedSeq, &rootID, &path, &available); err != nil {
			return nil, fmt.Errorf("db: read libraries: %w", err)
		}
		if n := len(out); n == 0 || out[n-1].ID != l.ID {
			out = append(out, l)
		}
		if rootID != nil {
			last := &out[len(out)-1]
			last.Roots = append(last.Roots, model.Root{ID: *rootID, LibraryID: l.ID, Path: *path, Available: *available})
		}
	}
	return out, rows.Err()
}

// Library is one library visible under acc, with its roots, or ErrNotFound.
func (d *DB) Library(ctx context.Context, id int64, acc Access) (model.Library, error) {
	if !acc.Allows(id) {
		return model.Library{}, ErrNotFound
	}
	return library(ctx, d.r, id, acc)
}

// library is Library, read from q.
func library(ctx context.Context, q querier, id int64, acc Access) (model.Library, error) {
	all, err := libraries(ctx, q, acc)
	if err != nil {
		return model.Library{}, err
	}
	for _, l := range all {
		if l.ID == id {
			return l, nil
		}
	}
	return model.Library{}, ErrNotFound
}
