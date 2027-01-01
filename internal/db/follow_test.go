// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"testing"
	"time"
)

// TestAChangeThatIsMadeIsReported: once a change to a library is
// committed, nothing that comes after can make it read as one that was
// not made. Here every connection that reads is taken, so that a read
// after the commit would wait until the call's time is over.
func TestAChangeThatIsMadeIsReported(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	lib, err := d.CreateLibrary(ctx, "Films", "movies", "default", []string{t.TempDir(), t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for range readers {
		c, err := d.r.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	name := "Cinema"
	for _, c := range []struct {
		change LibraryChange
		folder int
	}{{LibraryChange{RemoveRoots: []int64{lib.Roots[0].ID}}, 1}, {LibraryChange{Name: &name}, 1}} {
		short, cancel := context.WithTimeout(ctx, time.Second)
		got, _, err := d.ChangeLibraryFollowing(short, lib.ID, c.change, Follow{}, 2)
		cancel()
		if err != nil {
			t.Fatalf("%+v: %v, want the change that was made", c.change, err)
		}
		if got.ID != lib.ID || len(got.Roots) != c.folder || got.Roots[0].ID != lib.Roots[1].ID || got.UpdatedSeq <= lib.UpdatedSeq {
			t.Errorf("%+v: %+v, want the library as it is now", c.change, got)
		}
		lib.UpdatedSeq = got.UpdatedSeq
	}
}
