// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
)

// lockFile is the file in the data directory that a running server holds
// locked (docs/02-architecture.md, section 7). It is empty: the lock is
// the system's, on the open file, and is not a thing the file holds.
const lockFile = "server.lock"

// errServerRunning is returned by a start on a data directory that another
// server holds.
var errServerRunning = errors.New("another runnel server is running on this data directory")

// lockDataDir takes the data directory for this process, before anything
// in it is read or written: one server writes a database, makes the local
// admin token and answers for the change feed's epoch, and a second one
// started by mistake would do each of them over the first (D73). The lock
// is flock(2)'s, exclusive and not waited for, on a file kept open for the
// life of the process, so the system lets it go when the process ends,
// however it ends, and a file left behind locks nothing.
//
// A start that finds it held fails with errServerRunning, and has changed
// nothing. Where the file system cannot lock at all, the server starts
// without one and says so: untested, the sandbox's file systems all can.
func lockDataDir(dir string, log *slog.Logger) (release func(), err error) {
	path := filepath.Join(dir, lockFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("data directory: %w", err)
	}
	switch err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); {
	case err == nil:
	case errors.Is(err, syscall.EWOULDBLOCK):
		f.Close()
		return nil, fmt.Errorf("%s: %w", dir, errServerRunning)
	default:
		log.Warn("the data directory cannot be locked: nothing stops a second server from being started on it", "file", path, "err", err)
	}
	return func() { f.Close() }, nil
}
