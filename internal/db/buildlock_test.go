// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBuildLock(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()

	unlock, err := d.LockBuild(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The same library waits, and gives up when its context ends.
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := d.LockBuild(short, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second lock on the library: %v, want the context's deadline", err)
	}
	// Another library does not.
	other, err := d.LockBuild(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	other()
	// Given back, it can be taken again, and a waiter gets it.
	got := make(chan func(), 1)
	go func() {
		u, err := d.LockBuild(ctx, 1)
		if err != nil {
			t.Error(err)
			got <- func() {}
			return
		}
		got <- u
	}()
	select {
	case <-got:
		t.Fatal("the lock was given while it was held")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	select {
	case u := <-got:
		u()
	case <-time.After(5 * time.Second):
		t.Fatal("the lock was not given when it was released")
	}
}
