// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// watchPeer gives a transcode's connection a limit on what its client
// leaves unacknowledged (TCP_USER_TIMEOUT), so that a client that is gone
// is taken for gone after limit, where the system's own retries would take
// many minutes. Linux also counts against that limit the time a client
// keeps its receive window shut, as a paused player does once its buffers
// are full: with the limit alone, a paused client that still answers was
// cut limit into its pause (checked on Linux 6.18 in a development
// sandbox; peer_linux_test.go). So every interval it reads the
// connection's state: while the client has nothing unacknowledged and
// answers the probes the system sends into its shut window, the limit is
// lifted, and it is put back once the client reads again or two probes in
// a row go unanswered. Then a client that went during its pause is cut at
// the next probe, since it has been silent for longer than limit.
//
// stop ends the watch and takes the limit off, since the connection may
// carry the client's next request, which may be a direct play that pauses.
// A connection that the system does not let it change is left as it is.
func watchPeer(c *net.TCPConn, limit, every time.Duration) (stop func()) {
	raw, err := c.SyscallConn()
	if err != nil || setUserTimeout(c, limit) != nil {
		return func() {}
	}
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(every)
		defer tick.Stop()
		lifted := false
		for {
			select {
			case <-done:
				return
			case <-tick.C:
			}
			var info *unix.TCPInfo
			var ierr error
			if err := raw.Control(func(fd uintptr) {
				info, ierr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
			}); err != nil || ierr != nil {
				return // the connection is closed
			}
			// Nothing in flight while a write waits means a shut window; a
			// probe unanswered for a moment is ordinary, two are not.
			paused := info.Unacked == 0 && info.Probes < 2
			if paused == lifted {
				continue
			}
			to := limit
			if paused {
				to = 0
			}
			if setUserTimeout(c, to) != nil {
				return
			}
			lifted = paused
		}
	}()
	return func() {
		close(done)
		<-finished
		_ = setUserTimeout(c, 0)
	}
}

// setUserTimeout sets a connection's TCP_USER_TIMEOUT: 0 leaves it to the
// system.
func setUserTimeout(c *net.TCPConn, d time.Duration) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	if err := raw.Control(func(fd uintptr) {
		serr = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(d.Milliseconds()))
	}); err != nil {
		return err
	}
	return serr
}

// userTimeoutOf reads a connection's TCP_USER_TIMEOUT, for tests.
func userTimeoutOf(c *net.TCPConn) (time.Duration, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var ms int
	var gerr error
	if err := raw.Control(func(fd uintptr) {
		ms, gerr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT)
	}); err != nil {
		return 0, err
	}
	return time.Duration(ms) * time.Millisecond, gerr
}
