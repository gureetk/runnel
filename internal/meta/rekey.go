// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Rekey gives the images kept from before their keys had a secret their
// new keys (D83), once: their files are renamed, then the rows that name
// them are changed. A start that stops in between does it again, to the
// same names. It runs before the server serves and before its work
// starts.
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
			// A file that cannot be moved is made again, as any that is
			// missing is.
			if err := os.Rename(file, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
				a.log.Warn("image: a file could not be renamed to its new key", "file", file, "err", err)
				continue
			}
			moved++
		}
	}
	if err := a.db.SetImageKeys(ctx, keys); err != nil {
		return err
	}
	if len(keys) > 0 {
		a.log.Info("images have new keys, made with a secret of the server's", "keys", len(keys), "files", moved)
	}
	return nil
}
