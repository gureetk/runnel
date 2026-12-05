// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package api

import (
	"net"
	"time"
)

// watchPeer does nothing where the system has no TCP_USER_TIMEOUT, or
// counts it otherwise: a client that is gone is found by the system's own
// retries, as before (peer_linux.go).
func watchPeer(c *net.TCPConn, limit, every time.Duration) (stop func()) { return func() {} }
