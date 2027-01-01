// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package api

import (
	"errors"
	"os"
)

func asNobody() error {
	if os.Geteuid() == 0 {
		return errors.New("run this as another user than root: a folder's mode does not stop root")
	}
	return nil
}
