// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// oldKeysKept is how long after images are given new keys their files stay
// under the old ones too, so that a copy of the database from before, put
// back, still finds them (docs/03-data-model.md, section 7).
const oldKeysKept = 7 * 24 * time.Hour

// Rekey gives the images kept from before their keys had a secret their
// new keys (D83), once: each file is given its new name beside the old one,
// which Sweep deletes oldKeysKept later, then the rows that name them are
// changed. A start that stops in between does it again, to the same names.
// It runs before the server serves and before its work starts.
func (a *Artwork) Rekey(ctx context.Context) error {
	keys, err := a.db.ImageRekey(ctx)
	if err != nil || keys == nil {
		return err
	}
	moved := 0
	for old, key := range keys {
		files, err := filepath.Glob(filepath.Join(a.dir, old[:2], old+"_*"))
		if err != nil || len(files) == 0 {
			continue
		}
		if err := os.MkdirAll(filepath.Join(a.dir, key[:2]), 0o755); err != nil {
			return err
		}
		for _, file := range files {
			to := filepath.Join(a.dir, key[:2], key+strings.TrimPrefix(filepath.Base(file), old))
			// A file that cannot be given its new name is made again, as
			// any that is missing is.
			if err := alsoAs(file, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
				a.log.Warn("image: a file could not be given the name of its new key", "file", file, "err", err)
				continue
			}
			moved++
		}
	}
	if err := a.db.SetImageKeys(ctx, keys, a.now().UnixMilli()); err != nil {
		return err
	}
	if len(keys) > 0 {
		a.log.Info("images have new keys, made with a secret of the server's", "keys", len(keys), "files", moved)
	}
	return nil
}

// alsoAs gives a file a second name: a link, or a copy where the file
// system makes none. A name that is there already is left.
func alsoAs(file, name string) error {
	err := os.Link(file, name)
	switch {
	case errors.Is(err, fs.ErrExist):
		return nil
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return err
	}
	part := name + ".part"
	defer os.Remove(part)
	if err := copyFile(file, part); err != nil {
		return err
	}
	return os.Rename(part, name)
}
