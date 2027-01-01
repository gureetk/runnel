// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"os"

	"golang.org/x/sys/unix"
)

// asNobody has the calling thread, when it is root's, meet files as another
// user does: a folder's mode does not stop root. The system takes root's
// say over files from a thread whose file-system user id is no longer 0
// (setfsuid(2), capabilities(7)). The thread is not to be used again.
func asNobody() error {
	if os.Geteuid() != 0 {
		return nil
	}
	if err := unix.Setfsgid(65534); err != nil {
		return err
	}
	return unix.Setfsuid(65534)
}
