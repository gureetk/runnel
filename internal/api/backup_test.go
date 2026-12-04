// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/db"
)

type fakeBackups struct{ err error }

func (f fakeBackups) RequestedBackup(context.Context) (db.Copy, error) { return db.Copy{}, f.err }

// TestBackupAPI: POST /admin/backup copies the whole database now and
// answers where the copy is and how large.
func TestBackupAPI(t *testing.T) {
	ts := newTestServer(t)
	ts.addUser(t, "ada", "correct horse", true)
	noor := ts.signIn(t, "noor", false, "tv")

	var got struct {
		Path   string `json:"path"`
		Size   int64  `json:"size"`
		Schema int    `json:"schema"`
	}
	if rec := ts.call(t, "POST", "/api/v1/admin/backup", ts.adminToken, local, nil, &got); rec.Code != 200 {
		t.Fatalf("POST /admin/backup: %d %s", rec.Code, rec.Body)
	}
	fi, err := os.Stat(got.Path)
	if err != nil {
		t.Fatalf("the copy the answer names: %v", err)
	}
	if got.Size != fi.Size() || got.Size == 0 || got.Schema != db.SchemaVersion() ||
		filepath.Base(filepath.Dir(got.Path)) != "backup" || !strings.HasSuffix(got.Path, "-requested.db") {
		t.Errorf("the answer: %+v, and the file is %d bytes at %s", got, fi.Size(), got.Path)
	}

	// It is the whole database, with the people made before it: a database
	// that opens, and holds ada and noor.
	restored, err := db.Open(context.Background(), got.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	users, err := restored.Users(context.Background())
	if err != nil || len(users) != 2 {
		t.Errorf("the copy's people: %d, %v", len(users), err)
	}

	// Another is another file, with the person made since.
	ts.addUser(t, "sam", "another horse", false)
	var second struct{ Path string }
	ts.call(t, "POST", "/api/v1/admin/backup", ts.adminToken, local, nil, &second)
	if second.Path == "" {
		t.Fatal("no second answer")
	}

	if rec := ts.call(t, "POST", "/api/v1/admin/backup", noor, local, nil, nil); rec.Code != 403 {
		t.Errorf("for a person who is not an admin: %d", rec.Code)
	}
	if rec := ts.call(t, "POST", "/api/v1/admin/backup", "", local, nil, nil); rec.Code != 401 {
		t.Errorf("without a token: %d", rec.Code)
	}
}

func TestBackupAPIErrors(t *testing.T) {
	ts := newTestServer(t)

	var e apiError
	ts.backups = fakeBackups{fmt.Errorf("%w: /var/lib/runnel/backup has 3 MB free and the copy needs about 40 MB", db.ErrNoRoom)}
	if rec := ts.call(t, "POST", "/api/v1/admin/backup", ts.adminToken, local, nil, &e); rec.Code != 507 || e.Error.Code != "no_room" ||
		!strings.Contains(e.Error.Message, "3 MB free") {
		t.Errorf("no room: %d %+v", rec.Code, e)
	}
	e = apiError{}
	ts.backups = fakeBackups{errors.New("disk on fire")}
	if rec := ts.call(t, "POST", "/api/v1/admin/backup", ts.adminToken, local, nil, &e); rec.Code != 500 || e.Error.Code != "internal" ||
		strings.Contains(e.Error.Message, "fire") {
		t.Errorf("another failure: %d %+v", rec.Code, e)
	}
}
