// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A copy that SQLite finds damaged is refused, and a sound one passes and
// leaves nothing beside it.
func TestCheckCopy(t *testing.T) {
	ctx := context.Background()
	d, path := openTemp(t)
	for _, name := range []string{"Films", "Series", "Clips"} {
		if _, err := d.CreateLibrary(ctx, name, "movies", "default", []string{"/media/" + name}, 1); err != nil {
			t.Fatal(err)
		}
	}
	c, err := d.RequestedBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkCopy(ctx, c.Path); err != nil {
		t.Fatalf("a sound copy: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "backup", "*.db-*")); len(left) != 0 {
		t.Errorf("the check left %v", left)
	}
	// Half the file is lost.
	fi, err := os.Stat(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(c.Path, fi.Size()/2); err != nil {
		t.Fatal(err)
	}
	if err := checkCopy(ctx, c.Path); err == nil {
		t.Error("a copy cut in half passed")
	}
}

// A nightly copy that does not pass the check is not kept, the copies there
// are stay, and the failure is remembered until a copy is made.
func TestAFailedCopyIsRememberedAndNotKept(t *testing.T) {
	ctx := context.Background()
	d, path := openTemp(t)
	now := time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)
	if _, made, err := d.NightlyBackup(ctx, now); err != nil || !made {
		t.Fatal(made, err)
	}
	if f, failed := d.FailedCopy(now); failed {
		t.Fatalf("after a good copy: %+v", f)
	}
	sound := checkCopy
	defer func() { checkCopy = sound }()
	checkCopy = func(context.Context, string) error { return errors.New("page 3 is torn") }
	later := now.Add(24 * time.Hour)
	if _, made, err := d.NightlyBackup(ctx, later); made || err == nil {
		t.Fatal(made, err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "backup", "*"))
	if len(left) != 1 {
		t.Errorf("in backup/: %v, want the first night's copy alone", left)
	}
	f, failed := d.FailedCopy(later)
	if !failed || !f.At.Equal(later) || !strings.Contains(f.Message, "page 3 is torn") || !f.Newest.Equal(now) {
		t.Fatalf("%+v %v", f, failed)
	}
	checkCopy = sound
	if _, err := d.RequestedBackup(ctx); err != nil {
		t.Fatal(err)
	}
	if f, failed := d.FailedCopy(later); failed {
		t.Errorf("after a copy was made: %+v", f)
	}
}
