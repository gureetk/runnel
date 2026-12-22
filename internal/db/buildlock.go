// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "context"

// LockBuild takes a library's build lock, waiting for whoever holds it, and
// returns the function that gives it back; it returns the context's error if
// that ends first.
//
// A build reads a library's files, plans its items from them, and writes
// them in a transaction of its own (docs/06-library-and-metadata.md, section
// 5). The reading is not in the transaction. Two builds of one library that
// overlap, as one that a scan asks for does with one that a change of the
// library's settings asks for, can each plan from what was there when it
// read, and the one that writes last writes what the other's files made
// stale: an item that the first made is marked gone, or made again beside
// the first's. So a build holds this lock from the first read to the last
// write. Builds of different libraries do not wait for each other.
func (d *DB) LockBuild(ctx context.Context, libraryID int64) (unlock func(), err error) {
	l, _ := d.builds.LoadOrStore(libraryID, make(chan struct{}, 1))
	held := l.(chan struct{})
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
