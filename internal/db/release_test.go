// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/gureetk/runnel/internal/probe"
)

// TestADatabaseOfAnEarlierReleaseIsProbedAgain opens a database that the
// server of tag v0.3.0-rc.1 made: it scanned two films and two episodes,
// generated for it, and one film was marked played. Its sessions and its
// password's hash were taken out afterwards. Opening it brings the schema
// up to date, and every video in it is due to be probed again: that
// release's probe kept fewer facts.
func TestADatabaseOfAnEarlierReleaseIsProbedAgain(t *testing.T) {
	packed, err := os.ReadFile("testdata/v0.3.0-rc.1.db.gz")
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "runnel.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	due, err := d.Unprobed(ctx, probe.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 4 {
		t.Errorf("%d files are due to be probed, want all 4: %v", len(due), due)
	}
	// What it held is still there.
	states, err := d.StatesOf(ctx, 1, []int64{1}, AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if !states[1].Played {
		t.Errorf("the film marked played before the upgrade: %+v", states[1])
	}
}
