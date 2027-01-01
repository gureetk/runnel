// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/gureetk/runnel/internal/model"
)

// ErrNotFound is returned when the row asked for does not exist.
var ErrNotFound = errors.New("db: not found")

// ErrNameTaken is returned when a name must be new and is not.
var ErrNameTaken = errors.New("db: the name is taken")

// ErrNoLibrary is returned when a library id in a person's access list does not exist.
var ErrNoLibrary = errors.New("db: no such library")

// checkLibraries deduplicates ids and verifies every library exists in tx.
func checkLibraries(ctx context.Context, tx *Tx, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return []int64{}, nil
	}
	clean := slices.Clone(ids)
	slices.Sort(clean)
	clean = slices.Compact(clean)
	for _, id := range clean {
		if id <= 0 {
			return nil, ErrNoLibrary
		}
		var exists bool
		if err := tx.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM libraries WHERE id = ?)`, id).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrNoLibrary
		}
	}
	return clean, nil
}

// CreateUser adds a user with access to all libraries. The first user is
// always an admin, so that a new server has one. Names compare without case,
// as the column does.
func (d *DB) CreateUser(ctx context.Context, name string, pw *model.Password, isAdmin bool, now int64) (model.User, error) {
	return d.CreateUserWithLibraries(ctx, name, pw, isAdmin, nil, now)
}

// CreateUserWithLibraries adds a user with either all libraries (libraries == nil)
// or a picked list of library ids (non-nil slice, empty meaning none).
// ErrNoLibrary is returned if any library id does not exist.
func (d *DB) CreateUserWithLibraries(ctx context.Context, name string, pw *model.Password, isAdmin bool, libraries []int64, now int64) (model.User, error) {
	u := model.User{Name: name, IsAdmin: isAdmin}
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var picked []int64
		if libraries != nil {
			var err error
			if picked, err = checkLibraries(ctx, tx, libraries); err != nil {
				return err
			}
		}
		var taken, anyUser bool
		if err := tx.tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM users WHERE name = ?), EXISTS (SELECT 1 FROM users)`, name,
		).Scan(&taken, &anyUser); err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		if !anyUser {
			u.IsAdmin = true
		}
		var hash, salt, iter any
		if pw != nil {
			hash, salt, iter = pw.Hash, pw.Salt, pw.Iter
		}
		var err error
		if u.ID, err = tx.newID(ctx, "last_user_id", "users"); err != nil {
			return err
		}
		allLibs := libraries == nil
		if _, err := tx.tx.ExecContext(ctx,
			`INSERT INTO users (id, name, pw_hash, pw_salt, pw_iter, is_admin, all_libraries, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			u.ID, name, hash, salt, iter, u.IsAdmin, allLibs, now); err != nil {
			return err
		}
		for _, libID := range picked {
			if _, err := tx.tx.ExecContext(ctx, `INSERT INTO user_libraries (user_id, library_id) VALUES (?, ?)`, u.ID, libID); err != nil {
				return err
			}
		}
		// The setup code goes with the first person, however they were
		// made (docs/03-data-model.md, section 4).
		_, err = tx.tx.ExecContext(ctx, `DELETE FROM meta WHERE key = 'setup_code'`)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrNameTaken) || errors.Is(err, ErrNoLibrary) {
			return model.User{}, err
		}
		return model.User{}, fmt.Errorf("db: create user: %w", err)
	}
	return u, nil
}

// UserAccess reads a user's current effective library access, or ErrNotFound.
func (d *DB) UserAccess(ctx context.Context, userID int64) (Access, error) {
	var raw sql.NullString
	err := d.r.QueryRowContext(ctx, `SELECT `+accessColumn("u")+` FROM users u WHERE u.id = ?`, userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Access{}, ErrNotFound
	}
	if err != nil {
		return Access{}, fmt.Errorf("db: read user access: %w", err)
	}
	return parseAccess(raw)
}

// FileLibrary returns the library id of a file's folder (roots.library_id), or ErrNotFound.
func (d *DB) FileLibrary(ctx context.Context, fileID int64) (int64, error) {
	var libID int64
	err := d.r.QueryRowContext(ctx, `SELECT r.library_id FROM files f JOIN roots r ON r.id = f.root_id WHERE f.id = ?`, fileID).Scan(&libID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("db: read file library: %w", err)
	}
	return libID, nil
}

// UserForLogin returns the user with this name and their password. A user
// who signs in by pairing only has a nil password.
func (d *DB) UserForLogin(ctx context.Context, name string) (model.User, *model.Password, error) {
	var u model.User
	var p model.Password
	var iter sql.NullInt64
	err := d.r.QueryRowContext(ctx,
		`SELECT id, name, is_admin, pw_hash, pw_salt, pw_iter FROM users WHERE name = ?`, name,
	).Scan(&u.ID, &u.Name, &u.IsAdmin, &p.Hash, &p.Salt, &iter)
	if errors.Is(err, sql.ErrNoRows) {
		return model.User{}, nil, ErrNotFound
	}
	if err != nil {
		return model.User{}, nil, fmt.Errorf("db: read user: %w", err)
	}
	if p.Hash == nil || !iter.Valid {
		return u, nil, nil
	}
	p.Iter = int(iter.Int64)
	return u, &p, nil
}

// ReplaceToken stores the hash of a new token for a user on a device, with
// what the token may do. An earlier token of the same user on the same
// device is deleted in the same transaction (docs/04-api.md, section 3.2).
func (d *DB) ReplaceToken(ctx context.Context, userID int64, dev model.Device, hash []byte, scope model.Scope, now int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error { return tx.putToken(ctx, userID, dev, hash, scope, now) })
	if err != nil {
		return fmt.Errorf("db: store token: %w", err)
	}
	return nil
}

// putToken stores a token's hash for a user on a device, in place of an
// earlier token of the same user on the same device. Every token is made
// here, and its scope is always named: the column's own default is the
// smaller scope (docs/03-data-model.md, section 4).
func (t *Tx) putToken(ctx context.Context, userID int64, dev model.Device, hash []byte, scope model.Scope, now int64) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM tokens WHERE user_id = ? AND device_id = ?`, userID, dev.ID); err != nil {
		return err
	}
	id, err := t.newID(ctx, "last_token_id", "tokens")
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(ctx,
		`INSERT INTO tokens (id, hash, user_id, device_id, device_name, client, created_at, last_used_at, scope)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, hash, userID, dev.ID, nullString(dev.Name), nullString(dev.Client), now, now, string(model.ScopeOf(string(scope))))
	return err
}

// TokenUser is a token that is in use, with its user and library access.
type TokenUser struct {
	TokenID    int64
	LastUsedAt int64 // 0 if never written
	User       model.User
	Scope      model.Scope // what the token may do (D62)
	Access     Access      // which libraries the user may see (D99)
	// Seq is the sequence value of the last change to what is the user's
	// alone (Tx.SeqOf), read in the statement that read Access: an ETag
	// built from it is never newer than the access its answer was read with.
	Seq int64
}

// tokenUserColumns are read by scanTokenUser, from tokens t and users u.
var tokenUserColumns = `t.id, t.last_used_at, t.scope, u.id, u.name, u.is_admin, ` + accessColumn("u") + `,
	COALESCE((SELECT CAST(value AS INTEGER) FROM meta WHERE key = '` + personSeqKey + `' || u.id), 0)`

// scanTokenUser reads tokenUserColumns, and then what more follows them.
func scanTokenUser(row *sql.Row, more ...any) (TokenUser, error) {
	var t TokenUser
	var last sql.NullInt64
	var scope string
	var rawAccess sql.NullString
	err := row.Scan(append([]any{&t.TokenID, &last, &scope, &t.User.ID, &t.User.Name, &t.User.IsAdmin, &rawAccess, &t.Seq}, more...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenUser{}, ErrNotFound
	}
	if err != nil {
		return TokenUser{}, fmt.Errorf("db: read token: %w", err)
	}
	acc, err := parseAccess(rawAccess)
	if err != nil {
		return TokenUser{}, fmt.Errorf("db: read token access: %w", err)
	}
	t.LastUsedAt, t.Scope, t.Access = last.Int64, model.ScopeOf(scope), acc
	return t, nil
}

// UserByToken finds the user of a token from its hash. A revoked or unknown
// token is ErrNotFound.
func (d *DB) UserByToken(ctx context.Context, hash []byte) (TokenUser, error) {
	return scanTokenUser(d.r.QueryRowContext(ctx, `SELECT `+tokenUserColumns+`
		FROM tokens t JOIN users u ON u.id = t.user_id
		WHERE t.hash = ? AND t.revoked_at IS NULL`, hash))
}

// UserByTokenID finds a token that is in use by its id, with its user and
// the hash it is stored as, which a media token of that device is signed
// over (docs/04-api.md, section 3.5). A token that was signed out, and one
// that never was, is ErrNotFound.
func (d *DB) UserByTokenID(ctx context.Context, id int64) (TokenUser, []byte, error) {
	var hash []byte
	t, err := scanTokenUser(d.r.QueryRowContext(ctx, `SELECT `+tokenUserColumns+`, t.hash
		FROM tokens t JOIN users u ON u.id = t.user_id
		WHERE t.id = ? AND t.revoked_at IS NULL`, id), &hash)
	if err != nil {
		return TokenUser{}, nil, err
	}
	return t, hash, nil
}

// TouchToken records that a token was used. The caller writes it at most
// once in ten minutes for a token (docs/03-data-model.md, section 4).
func (d *DB) TouchToken(ctx context.Context, tokenID, now int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.tx.ExecContext(ctx, `UPDATE tokens SET last_used_at = ? WHERE id = ?`, now, tokenID)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: touch token: %w", err)
	}
	return nil
}

// nullString stores an empty string as NULL.
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
