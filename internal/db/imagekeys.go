// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// An image's key is 128 bits of the HMAC-SHA256, under a secret of this
// server's, of the first 128 bits of the SHA-256 of what the image is made
// from (docs/06-library-and-metadata.md, section 8). The route that serves
// images takes no token, and a provider's paths are public: without the
// secret, anyone could work out a title's keys and ask which of them the
// server has (D83). The hash inside is the key as it was made before, so
// that a key kept from then is made anew from itself.

// imageKeySize is the length of a key, and of the hash it is made from.
const imageKeySize = 16

// ImageKey is the key of the image made from what from names: a
// provider's path, as "tmdb:/p.jpg", or a file's fingerprint, as
// "local:…" or "frame:…". It must not be called inside a Write.
func (d *DB) ImageKey(ctx context.Context, from string) (string, error) {
	secret, err := d.imageSecret(ctx)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(from))
	return underSecret(secret, sum[:imageKeySize]), nil
}

func underSecret(secret, hashed []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(hashed)
	return hex.EncodeToString(m.Sum(nil)[:imageKeySize])
}

// imageSecret is the secret that images' keys are made with: made when it
// is first needed and kept in meta, so that it goes where the rows that
// hold the keys go.
func (d *DB) imageSecret(ctx context.Context) ([]byte, error) {
	if s := d.secret.Load(); s != nil {
		return *s, nil
	}
	var kept string
	err := d.r.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'image_secret'`).Scan(&kept)
	if errors.Is(err, sql.ErrNoRows) {
		b := make([]byte, 32)
		rand.Read(b)
		err = d.Write(ctx, func(ctx context.Context, tx *Tx) error {
			if _, err := tx.tx.ExecContext(ctx,
				`INSERT INTO meta (key, value) VALUES ('image_secret', ?) ON CONFLICT (key) DO NOTHING`,
				hex.EncodeToString(b)); err != nil {
				return err
			}
			return tx.tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'image_secret'`).Scan(&kept)
		})
	}
	if err != nil {
		return nil, fmt.Errorf("db: the secret of images' keys: %w", err)
	}
	secret, err := hex.DecodeString(kept)
	if err != nil || len(secret) == 0 {
		return nil, errors.New("db: the secret of images' keys cannot be read")
	}
	d.secret.Store(&secret)
	return secret, nil
}

// ImageRekey is what each key kept from before keys had a secret becomes,
// while migration 0014's request for that stands; nil when it does not.
func (d *DB) ImageRekey(ctx context.Context) (map[string]string, error) {
	var asked bool
	if err := d.r.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM meta WHERE key = 'image_rekey')`).Scan(&asked); err != nil {
		return nil, fmt.Errorf("db: read whether images' keys are to be made anew: %w", err)
	}
	if !asked {
		return nil, nil
	}
	secret, err := d.imageSecret(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := d.r.QueryContext(ctx, `SELECT key FROM images UNION SELECT image_key FROM people WHERE image_key IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("db: read image keys: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var old string
		if err := rows.Scan(&old); err != nil {
			return nil, fmt.Errorf("db: read image keys: %w", err)
		}
		if b, err := hex.DecodeString(old); err == nil && len(b) == imageKeySize {
			out[old] = underSecret(secret, b)
		}
	}
	return out, rows.Err()
}

// SetImageKeys changes every key kept by keys, from the old to the new,
// and ends migration 0014's request, in one transaction. Every item is
// stamped, since a card carries the keys of its own images and of others'.
func (d *DB) SetImageKeys(ctx context.Context, keys map[string]string, now int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		for old, key := range keys {
			if _, err := tx.tx.ExecContext(ctx, `UPDATE images SET key = ? WHERE key = ?`, key, old); err != nil {
				return err
			}
			if _, err := tx.tx.ExecContext(ctx, `UPDATE people SET image_key = ? WHERE image_key = ?`, key, old); err != nil {
				return err
			}
		}
		if len(keys) > 0 {
			rows, err := tx.tx.QueryContext(ctx, `SELECT id FROM items WHERE gone_since IS NULL ORDER BY id`)
			if err != nil {
				return err
			}
			defer rows.Close()
			var ids []int64
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					return err
				}
				ids = append(ids, id)
			}
			if err := rows.Err(); err != nil {
				return err
			}
			rows.Close()
			if err := tx.stampItems(ctx, ids); err != nil {
				return err
			}
			// Until a while after this, the files of the old keys stay
			// (ImagesRekeyedAt).
			if _, err := tx.tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('image_rekeyed_at', ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value`, now); err != nil {
				return err
			}
		}
		_, err := tx.tx.ExecContext(ctx, `DELETE FROM meta WHERE key = 'image_rekey'`)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: make images' keys anew: %w", err)
	}
	return nil
}

// ImagesRekeyedAt is when images were last given new keys, in Unix
// milliseconds; 0 when they never were.
func (d *DB) ImagesRekeyedAt(ctx context.Context) (int64, error) {
	var at int64
	err := d.r.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'image_rekeyed_at'`).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("db: read when images had new keys: %w", err)
	}
	return at, nil
}
