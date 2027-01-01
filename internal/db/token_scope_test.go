// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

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
		same := byID.TokenID == got.TokenID && byID.LastUsedAt == got.LastUsedAt && byID.User == got.User && byID.Scope == got.Scope && byID.Access.Equal(got.Access)
		if err != nil || !same || !bytes.Equal(stored, hash) {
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
	if err := d.SignOut(ctx, u.ID, full1.TokenID, model.ScopeFull); err != nil {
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
			// And what a track choice keeps besides a language, which a later migration adds again.
			`ALTER TABLE series_prefs DROP COLUMN audio_title`, `ALTER TABLE series_prefs DROP COLUMN audio_channels`,
			`ALTER TABLE series_prefs DROP COLUMN sub_title`, `ALTER TABLE series_prefs DROP COLUMN sub_forced`,
			`ALTER TABLE users DROP COLUMN audio_title`, `ALTER TABLE users DROP COLUMN audio_channels`,
			`ALTER TABLE users DROP COLUMN sub_title`, `ALTER TABLE users DROP COLUMN sub_forced`,
			`ALTER TABLE items DROP COLUMN awaits_build`, `DROP INDEX items_split_from`, `ALTER TABLE items DROP COLUMN split_from`,
			`DELETE FROM meta WHERE key = 'last_file_id'`,
			`DROP INDEX user_state_file`,
			`ALTER TABLE items DROP COLUMN listed`,
			`DROP TABLE item_names`, `DROP TABLE season_prefs`, `DROP TABLE library_prefs`,
			`DROP TABLE user_libraries`,
			`ALTER TABLE users DROP COLUMN all_libraries`, `ALTER TABLE users DROP COLUMN access_gen`,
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

	if out, err := d.SetPassword(ctx, ada.ID, pw, 0); err != nil || out != (SignedOut{}) {
		t.Fatalf("a change that signs nothing out: %+v (%v)", out, err)
	}
	if n := count(t, d, `SELECT count(*) FROM tokens WHERE user_id = ?`, ada.ID); n != 3 {
		t.Fatalf("%d of ada's tokens left, want 3", n)
	}

	pw.Hash = []byte("newer")
	if out, err := d.SetPassword(ctx, ada.ID, pw, phone.TokenID); err != nil || out != (SignedOut{Devices: 2}) {
		t.Fatalf("a change that signs the others out: %+v (%v), want 2 devices", out, err)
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
	if out, err := d.SetPassword(ctx, ada.ID, pw, phone.TokenID); err != nil || out != (SignedOut{}) {
		t.Fatalf("again: %+v (%v)", out, err)
	}
	nt, _ := d.UserByToken(ctx, []byte("token of noor"))
	if out, err := d.SetPassword(ctx, noor.ID, pw, nt.TokenID); err != nil || out != (SignedOut{}) {
		t.Fatalf("noor's change: %+v (%v)", out, err)
	}
	if _, err := d.UserByToken(ctx, []byte("token of ada")); err != nil {
		t.Errorf("ada was signed out by noor's change: %v", err)
	}
}

// TestSetPasswordWithdrawsApprovals: a change of password that signs the
// others out also deletes the pairings approved as the person that no
// device has collected, in the same transaction, so that none of them
// gives a token afterwards. A change that signs nothing out leaves them,
// and so does someone else's (D62).
func TestSetPasswordWithdrawsApprovals(t *testing.T) {
	d, u := peopleFixture(t)
	ctx := context.Background()
	ada, noor := u[0], u[1]
	phone, err := d.UserByToken(ctx, []byte("token of ada"))
	if err != nil {
		t.Fatal(err)
	}
	const now, ends = 10, 1000
	start := func(code string, approvedAs int64, scope model.Scope) {
		t.Helper()
		if err := d.StartPairing(ctx, code, []byte("secret "+code), model.Device{ID: "tv " + code}, now, ends, 20); err != nil {
			t.Fatal(err)
		}
		if approvedAs != 0 {
			if err := d.ApprovePairing(ctx, code, approvedAs, scope, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	claim := func(code string) (bool, error) {
		_, _, approved, err := d.ClaimPairing(ctx, code, []byte("secret "+code), []byte("token "+code), now+1)
		return approved, err
	}
	start("AAAAAA", ada.ID, model.ScopeFull)     // approved as ada, in full, and not collected
	start("BBBBBB", ada.ID, model.ScopePlayback) // the same, for playback
	start("CCCCCC", ada.ID, model.ScopePlayback) // approved as ada, and collected
	start("DDDDDD", noor.ID, model.ScopeFull)    // approved as noor
	start("EEEEEE", 0, "")                       // still waits for its approval
	if approved, err := claim("CCCCCC"); err != nil || !approved {
		t.Fatalf("CCCCCC collects its token: %v (%v)", approved, err)
	}
	pw := model.Password{Hash: []byte("new"), Salt: []byte("s"), Iter: 2}

	// Without the sign-out, every approval stands.
	if out, err := d.SetPassword(ctx, ada.ID, pw, 0); err != nil || out != (SignedOut{}) {
		t.Fatalf("a change that signs nothing out: %+v (%v)", out, err)
	}
	if n := count(t, d, `SELECT count(*) FROM pairings`); n != 5 {
		t.Fatalf("%d pairings after a change that signs nothing out, want 5", n)
	}
	// Someone else's change leaves ada's approvals alone.
	nt, _ := d.UserByToken(ctx, []byte("token of noor"))
	start("FFFFFF", noor.ID, model.ScopePlayback)
	if out, err := d.SetPassword(ctx, noor.ID, pw, nt.TokenID); err != nil || out != (SignedOut{Approvals: 2}) {
		t.Fatalf("noor's change: %+v (%v), want her two approvals", out, err)
	}
	if n := count(t, d, `SELECT count(*) FROM pairings WHERE approved_user_id = ?`, ada.ID); n != 3 {
		t.Fatalf("%d pairings approved as ada after noor's change, want 3", n)
	}

	// With it: ada's two that were not collected are gone, with the token
	// CCCCCC collected, which is one of her other devices.
	if out, err := d.SetPassword(ctx, ada.ID, pw, phone.TokenID); err != nil || out != (SignedOut{Devices: 1, Approvals: 2}) {
		t.Fatalf("a change that signs the others out: %+v (%v), want 1 device and 2 approvals", out, err)
	}
	for _, code := range []string{"AAAAAA", "BBBBBB"} {
		if approved, err := claim(code); !errors.Is(err, ErrNotFound) || approved {
			t.Errorf("%s after the change: %v (%v), want ErrNotFound", code, approved, err)
		}
		if _, err := d.UserByToken(ctx, []byte("token "+code)); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s holds a token after the change: %v", code, err)
		}
		if _, err := d.PairingOf(ctx, code, now+1); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s looked up after the change: %v, want ErrNotFound", code, err)
		}
	}
	// The pairing that was spent is still said to be spent, and the one
	// that waits still waits, for whoever approves it next.
	if _, err := d.PairingOf(ctx, "CCCCCC", now+1); !errors.Is(err, ErrExpired) {
		t.Errorf("the spent pairing: %v, want ErrExpired", err)
	}
	if approved, err := claim("EEEEEE"); err != nil || approved {
		t.Errorf("the pairing that waits: %v (%v)", approved, err)
	}
	if err := d.ApprovePairing(ctx, "EEEEEE", ada.ID, model.ScopePlayback, now+2); err != nil {
		t.Fatal(err)
	}
	if approved, err := claim("EEEEEE"); err != nil || !approved {
		t.Errorf("a pairing approved after the change: %v (%v)", approved, err)
	}
}

// TestAPlaybackTokenSignsOutNoFullOne: a token signs out a token of its
// person that holds no more than it does (D62).
func TestAPlaybackTokenSignsOutNoFullOne(t *testing.T) {
	d, u := peopleFixture(t)
	ctx := context.Background()
	ada, noor := u[0], u[1]
	id := func(device string, scope model.Scope) int64 {
		t.Helper()
		if err := d.ReplaceToken(ctx, ada.ID, model.Device{ID: device}, []byte("ada on "+device), scope, 3); err != nil {
			t.Fatal(err)
		}
		tu, err := d.UserByToken(ctx, []byte("ada on "+device))
		if err != nil {
			t.Fatal(err)
		}
		return tu.TokenID
	}
	laptop, desk := id("laptop", model.ScopeFull), id("desk", model.ScopeFull)
	tv, bedroom := id("tv", model.ScopePlayback), id("bedroom", model.ScopePlayback)
	signedIn := func(tokenID int64) bool {
		_, _, err := d.UserByTokenID(ctx, tokenID)
		return err == nil
	}

	for _, by := range []model.Scope{model.ScopePlayback, "", "owner"} {
		if err := d.SignOut(ctx, ada.ID, laptop, by); !errors.Is(err, ErrNeedsFull) || !signedIn(laptop) {
			t.Fatalf("a token of scope %q signs a full one out: %v, signed in %v", by, err, signedIn(laptop))
		}
	}
	if err := d.SignOut(ctx, ada.ID, bedroom, model.ScopePlayback); err != nil || signedIn(bedroom) {
		t.Errorf("a playback token signs another out: %v", err)
	}
	if err := d.SignOut(ctx, ada.ID, tv, model.ScopeFull); err != nil || signedIn(tv) {
		t.Errorf("a full token signs a playback one out: %v", err)
	}
	if err := d.SignOut(ctx, ada.ID, desk, model.ScopeFull); err != nil || signedIn(desk) {
		t.Errorf("a full token signs another full one out: %v", err)
	}
	// Someone else's token is not found, whatever it holds and whoever
	// asks: the answer does not say that it is there.
	for _, by := range []model.Scope{model.ScopePlayback, model.ScopeFull} {
		if err := d.SignOut(ctx, noor.ID, laptop, by); !errors.Is(err, ErrNotFound) || !signedIn(laptop) {
			t.Errorf("noor, with a %s token, signs ada's laptop out: %v", by, err)
		}
	}
	if err := d.SignOut(ctx, ada.ID, 9999, model.ScopePlayback); !errors.Is(err, ErrNotFound) {
		t.Errorf("a token that is not there: %v", err)
	}
}

// TestAPollThatIsNotAnsweredWithATokenTakesNoWriter: the route that polls
// has no sign-in, so what it asks of the one writer is what anyone on the
// network may ask. While another write holds the writer, a poll of a pairing
// that waits, of a wrong secret, of a code nobody has and of one that ran out
// is answered all the same, and only a poll of an approved pairing waits for
// it.
func TestAPollThatIsNotAnsweredWithATokenTakesNoWriter(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	ada, err := d.CreateUser(ctx, "ada", nil, true, 1)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("secret")
	for _, code := range []string{"WAITIN", "APPROV", "OLDONE"} {
		if err := d.StartPairing(ctx, code, secret, model.Device{ID: "tv " + code}, 2, 1000, 20); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.ApprovePairing(ctx, "APPROV", ada.ID, model.ScopePlayback, 3); err != nil {
		t.Fatal(err)
	}

	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.Write(ctx, func(ctx context.Context, tx *Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	released := false
	defer func() {
		if !released {
			close(release)
		}
		<-done
	}()

	errApproved := errors.New("approved")
	poll := func(code string, secret []byte, now int64) <-chan error {
		out := make(chan error, 1)
		go func() {
			_, _, approved, err := d.ClaimPairing(ctx, code, secret, []byte("token "+code), now)
			if approved {
				err = errApproved
			}
			out <- err
		}()
		return out
	}
	answered := func(what string, c <-chan error, want error) {
		t.Helper()
		select {
		case err := <-c:
			if !errors.Is(err, want) {
				t.Errorf("%s: %v, want %v", what, err, want)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s: waits for the writer", what)
		}
	}
	answered("a pairing that waits", poll("WAITIN", secret, 4), nil)
	answered("a wrong secret", poll("WAITIN", []byte("wrong"), 4), ErrNotFound)
	answered("a code nobody has", poll("ZZZZZZ", secret, 4), ErrNotFound)
	answered("a code that ran out", poll("OLDONE", secret, 2000), ErrExpired)

	approved := poll("APPROV", secret, 5)
	select {
	case err := <-approved:
		t.Fatalf("an approved pairing was claimed while the writer was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	released = true
	close(release)
	answered("an approved pairing, once the writer is free", approved, errApproved)
}
