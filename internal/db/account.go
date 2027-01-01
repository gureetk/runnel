// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/gureetk/runnel/internal/model"
)

// Device is a person signed in on a device: one token (docs/04-api.md,
// section 3.5).
type Device struct {
	ID         int64 // the token's id
	Name       string
	Client     string
	SignedInAt int64
	LastUsedAt int64       // 0 if never written
	Scope      model.Scope // what its token may do (D62)
}

const deviceColumns = `id, device_name, client, created_at, last_used_at, scope`

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var dev Device
	var name, client sql.NullString
	var last sql.NullInt64
	var scope string
	err := row.Scan(&dev.ID, &name, &client, &dev.SignedInAt, &last, &scope)
	dev.Name, dev.Client, dev.LastUsedAt, dev.Scope = name.String, client.String, last.Int64, model.ScopeOf(scope)
	return dev, err
}

// Devices lists a user's signed-in devices, the one used last first.
func (d *DB) Devices(ctx context.Context, userID int64) ([]Device, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT `+deviceColumns+` FROM tokens
		WHERE user_id = ? AND revoked_at IS NULL ORDER BY COALESCE(last_used_at, created_at) DESC, id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("db: read devices: %w", err)
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		dev, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, dev)
	}
	return out, rows.Err()
}

// DeviceOf reads the device of a token, or ErrNotFound.
func (d *DB) DeviceOf(ctx context.Context, tokenID int64) (Device, error) {
	dev, err := scanDevice(d.r.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM tokens WHERE id = ? AND revoked_at IS NULL`, tokenID))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, fmt.Errorf("db: read a device: %w", err)
	}
	return dev, nil
}

// ErrNeedsFull is returned when a playback token asks for what only a full
// one may do to a full one (D62).
var ErrNeedsFull = errors.New("db: a playback token ends no full one")

// SignOut deletes one of a user's tokens, for a caller whose own token has
// the scope by. A playback token signs out itself and the user's other
// playback tokens, and no full one: ErrNeedsFull (docs/04-api.md, section
// 3.2; D62). ErrNotFound: the user has no such token.
func (d *DB) SignOut(ctx context.Context, userID, tokenID int64, by model.Scope) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var scope string
		err := tx.tx.QueryRowContext(ctx, `SELECT scope FROM tokens WHERE id = ? AND user_id = ?`, tokenID, userID).Scan(&scope)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if by != model.ScopeFull && model.ScopeOf(scope) == model.ScopeFull {
			return ErrNeedsFull
		}
		_, err = tx.tx.ExecContext(ctx, `DELETE FROM tokens WHERE id = ? AND user_id = ?`, tokenID, userID)
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNeedsFull) {
		return fmt.Errorf("db: sign out: %w", err)
	}
	return err
}

// PasswordOf reads a user's password, nil for one who signs in by
// pairing only. ErrNotFound: no such user.
func (d *DB) PasswordOf(ctx context.Context, userID int64) (*model.Password, error) {
	var p model.Password
	var iter sql.NullInt64
	err := d.r.QueryRowContext(ctx, `SELECT pw_hash, pw_salt, pw_iter FROM users WHERE id = ?`, userID).Scan(&p.Hash, &p.Salt, &iter)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("db: read a password: %w", err)
	}
	if p.Hash == nil || !iter.Valid {
		return nil, nil
	}
	p.Iter = int(iter.Int64)
	return &p, nil
}

// SignedOut is what a change of password that signs the others out ended.
type SignedOut struct {
	Devices   int // the user's other tokens
	Approvals int // pairings approved as the user that no device had collected
}

// SetPassword stores a user's new password. Their tokens stay valid,
// unless keepOnly names one: then, in the same transaction, every other
// token of theirs is deleted, so that the devices they signed in on before
// are signed out, and so is every pairing that was approved as them and
// not collected yet, so that no device comes in afterwards on an approval
// given before. It returns what was ended (docs/04-api.md, section 3.5;
// D62).
func (d *DB) SetPassword(ctx context.Context, userID int64, p model.Password, keepOnly int64) (SignedOut, error) {
	var out SignedOut
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		out = SignedOut{}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE users SET pw_hash = ?, pw_salt = ?, pw_iter = ? WHERE id = ?`, p.Hash, p.Salt, p.Iter, userID); err != nil {
			return err
		}
		if keepOnly == 0 {
			return nil
		}
		res, err := tx.tx.ExecContext(ctx, `DELETE FROM tokens WHERE user_id = ? AND id <> ?`, userID, keepOnly)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		out.Devices = int(n)
		// A pairing that is spent stays, so that its code is still said to
		// have run out (PairingKept).
		res, err = tx.tx.ExecContext(ctx, `DELETE FROM pairings WHERE approved_user_id = ? AND claimed_at IS NULL`, userID)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		out.Approvals = int(n)
		return err
	})
	if err != nil {
		return SignedOut{}, fmt.Errorf("db: store a password: %w", err)
	}
	return out, nil
}

// UserRow is a user as GET /admin/users lists them (docs/04-api.md,
// section 8.6).
type UserRow struct {
	model.User
	HasPassword  bool
	Devices      int
	LastActiveAt int64   // the latest use of one of their tokens; 0 never
	Libraries    []int64 // nil for all libraries, sorted slice (possibly empty) for a picked list
}

// Users lists every user, by name.
func (d *DB) Users(ctx context.Context) ([]UserRow, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT u.id, u.name, u.is_admin, u.pw_hash IS NOT NULL,
		  (SELECT count(*) FROM tokens t WHERE t.user_id = u.id AND t.revoked_at IS NULL),
		  (SELECT max(COALESCE(t.last_used_at, t.created_at)) FROM tokens t WHERE t.user_id = u.id AND t.revoked_at IS NULL),
		  u.all_libraries,
		  (SELECT json_group_array(library_id) FROM (SELECT library_id FROM user_libraries WHERE user_id = u.id ORDER BY library_id))
		FROM users u ORDER BY u.name`)
	if err != nil {
		return nil, fmt.Errorf("db: read users: %w", err)
	}
	defer rows.Close()
	out := []UserRow{}
	for rows.Next() {
		var u UserRow
		var last sql.NullInt64
		var allLibs bool
		var rawLibs string
		if err := rows.Scan(&u.ID, &u.Name, &u.IsAdmin, &u.HasPassword, &u.Devices, &last, &allLibs, &rawLibs); err != nil {
			return nil, err
		}
		u.LastActiveAt = last.Int64
		if !allLibs {
			u.Libraries = []int64{}
			if err := json.Unmarshal([]byte(rawLibs), &u.Libraries); err != nil {
				return nil, fmt.Errorf("db: read libraries of user %d: %w", u.ID, err)
			}
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ErrLastAdmin is returned for a change that would leave the server with
// no admin (docs/04-api.md, section 8.6).
var ErrLastAdmin = errors.New("db: the server would have no admin")

// UserChange is what a change to a user asks for. Nil fields stay as they
// are, NoPassword takes the password away, and SetLibraries updates library
// access (Libraries == nil for all libraries, non-nil slice for a picked list).
type UserChange struct {
	Name         *string
	Password     *model.Password
	NoPassword   bool
	IsAdmin      *bool
	SetLibraries bool
	Libraries    []int64
}

func effectiveAccess(isAdmin, allLibs bool, libs []int64) Access {
	if isAdmin || allLibs {
		return AllAccess()
	}
	return OnlyLibraries(libs)
}

// ChangeUser renames a user, gives them a new password or takes it away,
// makes them an admin or not, and updates their library access, all in one
// transaction. Their tokens stay valid. When effective library visibility
// changes, access_gen rises and a sequence value is taken so that their
// cached ETags expire. ErrNotFound: no such user. ErrNameTaken: another user has the
// name, compared without case. ErrLastAdmin: the change would leave the
// server without an admin. ErrNoLibrary: a library id does not exist.
func (d *DB) ChangeUser(ctx context.Context, id int64, c UserChange) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var u model.User
		var beforeAll bool
		err := tx.tx.QueryRowContext(ctx, `SELECT name, is_admin, all_libraries FROM users WHERE id = ?`, id).Scan(&u.Name, &u.IsAdmin, &beforeAll)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		beforeAdmin := u.IsAdmin
		var beforeLibs []int64
		lrows, err := tx.tx.QueryContext(ctx, `SELECT library_id FROM user_libraries WHERE user_id = ? ORDER BY library_id`, id)
		if err != nil {
			return err
		}
		for lrows.Next() {
			var libID int64
			if err := lrows.Scan(&libID); err != nil {
				lrows.Close()
				return err
			}
			beforeLibs = append(beforeLibs, libID)
		}
		lrows.Close()
		if err := lrows.Err(); err != nil {
			return err
		}

		if c.Name != nil {
			var taken bool
			if err := tx.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE name = ? AND id <> ?)`, *c.Name, id).Scan(&taken); err != nil {
				return err
			}
			if taken {
				return ErrNameTaken
			}
			u.Name = *c.Name
		}
		if c.IsAdmin != nil {
			if u.IsAdmin && !*c.IsAdmin {
				if err := lastAdmin(ctx, tx, id); err != nil {
					return err
				}
			}
			u.IsAdmin = *c.IsAdmin
		}

		afterAll := beforeAll
		afterLibs := beforeLibs
		if c.SetLibraries {
			if c.Libraries == nil {
				afterAll = true
				afterLibs = nil
			} else {
				picked, err := checkLibraries(ctx, tx, c.Libraries)
				if err != nil {
					return err
				}
				afterAll = false
				afterLibs = picked
			}
		}

		if _, err := tx.tx.ExecContext(ctx, `UPDATE users SET name = ?, is_admin = ?, all_libraries = ? WHERE id = ?`, u.Name, u.IsAdmin, afterAll, id); err != nil {
			return err
		}
		if c.SetLibraries {
			if _, err := tx.tx.ExecContext(ctx, `DELETE FROM user_libraries WHERE user_id = ?`, id); err != nil {
				return err
			}
			for _, libID := range afterLibs {
				if _, err := tx.tx.ExecContext(ctx, `INSERT INTO user_libraries (user_id, library_id) VALUES (?, ?)`, id, libID); err != nil {
					return err
				}
			}
		}
		before := effectiveAccess(beforeAdmin, beforeAll, beforeLibs)
		after := effectiveAccess(u.IsAdmin, afterAll, afterLibs)
		if !before.Equal(after) {
			if _, err := tx.tx.ExecContext(ctx, `UPDATE users SET access_gen = access_gen + 1 WHERE id = ?`, id); err != nil {
				return err
			}
			if _, err := tx.SeqOf(ctx, id); err != nil {
				return err
			}
		}

		switch {
		case c.Password != nil:
			_, err = tx.tx.ExecContext(ctx, `UPDATE users SET pw_hash = ?, pw_salt = ?, pw_iter = ? WHERE id = ?`,
				c.Password.Hash, c.Password.Salt, c.Password.Iter, id)
		case c.NoPassword:
			_, err = tx.tx.ExecContext(ctx, `UPDATE users SET pw_hash = NULL, pw_salt = NULL, pw_iter = NULL WHERE id = ?`, id)
		}
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrNameTaken) && !errors.Is(err, ErrLastAdmin) && !errors.Is(err, ErrNoLibrary) {
		return fmt.Errorf("db: change user %d: %w", id, err)
	}
	return err
}

// lastAdmin is ErrLastAdmin when no admin other than the user exists.
func lastAdmin(ctx context.Context, tx *Tx, id int64) error {
	var others bool
	if err := tx.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE is_admin = 1 AND id <> ?)`, id).Scan(&others); err != nil {
		return err
	}
	if !others {
		return ErrLastAdmin
	}
	return nil
}

// DeleteUser removes a user, with their watch state, their list, their
// track choices and their sign-ins. Their rows of the start-time log stay,
// as the snapshots they are, without the user's id
// (docs/03-data-model.md, section 4). ErrNotFound: no such user.
// ErrLastAdmin: they are the last admin.
func (d *DB) DeleteUser(ctx context.Context, id int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var admin bool
		err := tx.tx.QueryRowContext(ctx, `SELECT is_admin FROM users WHERE id = ?`, id).Scan(&admin)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if admin {
			if err := lastAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		if _, err := tx.tx.ExecContext(ctx, `UPDATE play_log SET user_id = NULL WHERE user_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, `DELETE FROM meta WHERE key = ?`, personSeqKey+strconv.FormatInt(id, 10)); err != nil {
			return err
		}
		_, err = tx.tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		return err
	})
	if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrLastAdmin) {
		return fmt.Errorf("db: remove user %d: %w", id, err)
	}
	return err
}

// SignedIn is a person signed in on a device, with who they are.
type SignedIn struct {
	Device
	UserID   int64
	UserName string
}

// AllDevices lists every signed-in device, one entry for each person on a
// device, the one used last first (docs/04-api.md, section 8.6).
func (d *DB) AllDevices(ctx context.Context) ([]SignedIn, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT t.id, t.device_name, t.client, t.created_at, t.last_used_at, t.scope, u.id, u.name
		FROM tokens t JOIN users u ON u.id = t.user_id
		WHERE t.revoked_at IS NULL ORDER BY COALESCE(t.last_used_at, t.created_at) DESC, t.id DESC`)
	if err != nil {
		return nil, fmt.Errorf("db: read devices: %w", err)
	}
	defer rows.Close()
	out := []SignedIn{}
	for rows.Next() {
		var s SignedIn
		var name, client sql.NullString
		var last sql.NullInt64
		var scope string
		if err := rows.Scan(&s.ID, &name, &client, &s.SignedInAt, &last, &scope, &s.UserID, &s.UserName); err != nil {
			return nil, fmt.Errorf("db: read devices: %w", err)
		}
		s.Name, s.Client, s.LastUsedAt, s.Scope = name.String, client.String, last.Int64, model.ScopeOf(scope)
		out = append(out, s)
	}
	return out, rows.Err()
}

// RevokeToken signs out one device of anyone's. ErrNotFound: no such
// token.
func (d *DB) RevokeToken(ctx context.Context, tokenID int64) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		res, err := tx.tx.ExecContext(ctx, `DELETE FROM tokens WHERE id = ?`, tokenID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("db: sign out a token: %w", err)
	}
	return err
}
