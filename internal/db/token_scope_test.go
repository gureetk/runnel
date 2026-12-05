// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/gureetk/runnel/internal/model"
)

// TestTokenScope: a token is stored with what it may do, and read back
// with it. Only "full" is full: a value this server does not know, and a
// row written without one, can do no more than playback (D62).
func TestTokenScope(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	u, err := d.CreateUser(ctx, "ada", nil, true, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		device string
		scope  model.Scope
		want   model.Scope
	}{
		{"full", model.ScopeFull, model.ScopeFull},
		{"playback", model.ScopePlayback, model.ScopePlayback},
		{"none", "", model.ScopePlayback},
		{"unknown", "owner", model.ScopePlayback},
	} {
		hash := []byte("token on " + c.device)
		if err := d.ReplaceToken(ctx, u.ID, model.Device{ID: c.device}, hash, c.scope, 2); err != nil {
			t.Fatal(err)
		}
		got, err := d.UserByToken(ctx, hash)
		if err != nil || got.Scope != c.want || got.User.ID != u.ID || !got.User.IsAdmin {
			t.Errorf("stored as %q: read %+v (%v), want %q", c.scope, got, err, c.want)
		}
		byID, stored, err := d.UserByTokenID(ctx, got.TokenID)
		if err != nil || byID != got || !bytes.Equal(stored, hash) {
			t.Errorf("token %d by its id: %+v %q (%v), want %+v %q", got.TokenID, byID, stored, err, got, hash)
		}
	}

	// The column's own default is the smaller scope, and a value that is
	// in the column without being one of the two is no more than that.
	err = d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.tx.ExecContext(ctx, `INSERT INTO tokens (id, hash, user_id, device_id, created_at) VALUES (90, ?, ?, 'x', 3)`,
			[]byte("no scope named"), u.ID); err != nil {
			return err
		}
		_, err := tx.tx.ExecContext(ctx, `INSERT INTO tokens (id, hash, user_id, device_id, created_at, scope) VALUES (91, ?, ?, 'y', 3, 'FULL')`,
			[]byte("FULL"), u.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, hash := range []string{"no scope named", "FULL"} {
		if got, err := d.UserByToken(ctx, []byte(hash)); err != nil || got.Scope != model.ScopePlayback {
			t.Errorf("the row %q: %+v (%v), want playback", hash, got, err)
		}
	}
	devices, err := d.Devices(ctx, u.ID)
	if err != nil || len(devices) != 6 {
		t.Fatalf("devices %+v (%v)", devices, err)
	}
	full := 0
	for _, dev := range devices {
		if dev.Scope == model.ScopeFull {
			full++
		} else if dev.Scope != model.ScopePlayback {
			t.Errorf("device %d has the scope %q", dev.ID, dev.Scope)
		}
	}
	if full != 1 {
		t.Errorf("%d full devices among %+v, want 1", full, devices)
	}
	all, err := d.AllDevices(ctx)
	if err != nil || len(all) != 6 {
		t.Fatalf("all devices %+v (%v)", all, err)
	}

	// A token that is signed out is not found by its id either, and no id
	// is found that was never given.
	full1, _ := d.UserByToken(ctx, []byte("token on full"))
	if err := d.SignOut(ctx, u.ID, full1.TokenID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{full1.TokenID, 0, -1, 9999} {
		if _, _, err := d.UserByTokenID(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("token %d by its id: %v, want ErrNotFound", id, err)
		}
	}
}

// TestOlderTokensStayFull: migration 0012 leaves a token that was there
// before it full, as it was, and a pairing that was approved before it
// gives a playback token, as every pairing does unless it is asked
// otherwise (D62).
func TestOlderTokensStayFull(t *testing.T) {
	d, path := openTemp(t)
	ctx := context.Background()
	u, err := d.CreateUser(ctx, "ada", nil, true, 1)
	if err != nil {
		t.Fatal(err)
	}
	// As the server before 0012 left them: a token, a pairing that waits
	// and one that was approved and not collected yet.
	err = d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		for _, q := range []string{
			`ALTER TABLE tokens DROP COLUMN scope`,
			`ALTER TABLE pairings DROP COLUMN approved_scope`,
			`INSERT INTO tokens (id, hash, user_id, device_id, created_at) VALUES (7, CAST('made before' AS BLOB), 1, 'phone', 2)`,
			`INSERT INTO pairings (code, secret_hash, device_id, created_at, expires_at) VALUES ('AAAAAA', CAST('secret a' AS BLOB), 'tv a', 2, 1000)`,
			`INSERT INTO pairings (code, secret_hash, device_id, created_at, expires_at, approved_user_id)
			   VALUES ('BBBBBB', CAST('secret b' AS BLOB), 'tv b', 2, 1000, 1)`,
			`UPDATE meta SET value = '11' WHERE key = 'schema_version'`,
		} {
			if _, err := tx.tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	d2, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if v, err := d2.schemaVersion(ctx); err != nil || v != SchemaVersion() {
		t.Fatalf("schema version %d (%v)", v, err)
	}
	if got, err := d2.UserByToken(ctx, []byte("made before")); err != nil || got.Scope != model.ScopeFull || got.TokenID != 7 {
		t.Fatalf("a token made before: %+v (%v), want full", got, err)
	}
	// The one approved before is collected as a playback token.
	got, scope, approved, err := d2.ClaimPairing(ctx, "BBBBBB", []byte("secret b"), []byte("token b"), 10)
	if err != nil || !approved || got.ID != u.ID || scope != model.ScopePlayback {
		t.Fatalf("a pairing approved before: %+v %q %v (%v)", got, scope, approved, err)
	}
	if tu, err := d2.UserByToken(ctx, []byte("token b")); err != nil || tu.Scope != model.ScopePlayback {
		t.Fatalf("its token: %+v (%v), want playback", tu, err)
	}
	// A token made after the migration, without a scope, is not full.
	if err := d2.ReplaceToken(ctx, u.ID, model.Device{ID: "later"}, []byte("made after"), "", 11); err != nil {
		t.Fatal(err)
	}
	if tu, err := d2.UserByToken(ctx, []byte("made after")); err != nil || tu.Scope != model.ScopePlayback {
		t.Fatalf("a token made after, with no scope: %+v (%v), want playback", tu, err)
	}
}

// TestPairingScope: a pairing gives the scope its approver gave, and the
// smaller one when none was given.
func TestPairingScope(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	u, err := d.CreateUser(ctx, "ada", nil, true, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		code  string
		given model.Scope
		want  model.Scope
	}{
		{"AAAAAA", model.ScopeFull, model.ScopeFull},
		{"BBBBBB", model.ScopePlayback, model.ScopePlayback},
		{"CCCCCC", "", model.ScopePlayback},
		{"DDDDDD", "owner", model.ScopePlayback},
	} {
		secret, token := []byte("secret "+c.code), []byte("token "+c.code)
		if err := d.StartPairing(ctx, c.code, secret, model.Device{ID: "tv " + c.code}, 2, 1000, 20); err != nil {
			t.Fatal(err)
		}
		if _, _, approved, err := d.ClaimPairing(ctx, c.code, secret, token, 3); err != nil || approved {
			t.Fatalf("%s before its approval: %v (%v)", c.code, approved, err)
		}
		if err := d.ApprovePairing(ctx, c.code, u.ID, c.given, 4); err != nil {
			t.Fatal(err)
		}
		got, scope, approved, err := d.ClaimPairing(ctx, c.code, secret, token, 5)
		if err != nil || !approved || got.ID != u.ID || scope != c.want {
			t.Errorf("%s approved as %q: %+v %q %v (%v), want %q", c.code, c.given, got, scope, approved, err, c.want)
		}
		if tu, err := d.UserByToken(ctx, token); err != nil || tu.Scope != c.want {
			t.Errorf("%s: its token %+v (%v), want %q", c.code, tu, err, c.want)
		}
	}
}

// TestSetPasswordSignsOthersOut: a change of password leaves every token
// as it is, or deletes all of the person's but one, and nobody else's.
func TestSetPasswordSignsOthersOut(t *testing.T) {
	d, u := peopleFixture(t)
	ctx := context.Background()
	ada, noor := u[0], u[1]
	for _, dev := range []string{"tv", "tablet"} {
		if err := d.ReplaceToken(ctx, ada.ID, model.Device{ID: dev}, []byte("ada on "+dev), model.ScopePlayback, 3); err != nil {
			t.Fatal(err)
		}
	}
	phone, err := d.UserByToken(ctx, []byte("token of ada"))
	if err != nil {
		t.Fatal(err)
	}
	pw := model.Password{Hash: []byte("new"), Salt: []byte("s"), Iter: 2}

	if out, err := d.SetPassword(ctx, ada.ID, pw, 0); err != nil || out != 0 {
		t.Fatalf("a change that signs nothing out: %d (%v)", out, err)
	}
	if n := count(t, d, `SELECT count(*) FROM tokens WHERE user_id = ?`, ada.ID); n != 3 {
		t.Fatalf("%d of ada's tokens left, want 3", n)
	}

	pw.Hash = []byte("newer")
	if out, err := d.SetPassword(ctx, ada.ID, pw, phone.TokenID); err != nil || out != 2 {
		t.Fatalf("a change that signs the others out: %d (%v), want 2", out, err)
	}
	if got, err := d.UserByToken(ctx, []byte("token of ada")); err != nil || got.TokenID != phone.TokenID {
		t.Fatalf("the device that changed the password: %+v (%v)", got, err)
	}
	for _, dev := range []string{"tv", "tablet"} {
		if _, err := d.UserByToken(ctx, []byte("ada on "+dev)); !errors.Is(err, ErrNotFound) {
			t.Errorf("ada on the %s: %v, want ErrNotFound", dev, err)
		}
	}
	if _, err := d.UserByToken(ctx, []byte("token of noor")); err != nil {
		t.Errorf("noor was signed out by ada's change: %v", err)
	}
	if got, _ := d.PasswordOf(ctx, ada.ID); got == nil || string(got.Hash) != "newer" {
		t.Errorf("ada's password: %+v", got)
	}
	// Signing the others out again finds none, and noor's own change
	// leaves ada's device alone.
	if out, err := d.SetPassword(ctx, ada.ID, pw, phone.TokenID); err != nil || out != 0 {
		t.Fatalf("again: %d (%v)", out, err)
	}
	nt, _ := d.UserByToken(ctx, []byte("token of noor"))
	if out, err := d.SetPassword(ctx, noor.ID, pw, nt.TokenID); err != nil || out != 0 {
		t.Fatalf("noor's change: %d (%v)", out, err)
	}
	if _, err := d.UserByToken(ctx, []byte("token of ada")); err != nil {
		t.Errorf("ada was signed out by noor's change: %v", err)
	}
}
