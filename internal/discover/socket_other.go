// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package discover

import (
	"errors"
	"fmt"
	"net/netip"
	"time"
)

// The responder needs to know the interface of each packet, which systems say
// in ways of their own. Only Linux's is here: the server runs on it.
type conn struct{}

func listen() (*conn, error) {
	return nil, fmt.Errorf("discovery is built for Linux only: %w", errors.ErrUnsupported)
}

func (c *conn) close()                        {}
func (c *conn) until(time.Time)               {}
func (c *conn) leaveOthers(func(int) bool)    {}
func (c *conn) join(int) error                { return errors.ErrUnsupported }
func (c *conn) read([]byte) (incoming, error) { return incoming{}, errors.ErrUnsupported }
func (c *conn) write(int, netip.Addr, netip.AddrPort, []byte) error {
	return errors.ErrUnsupported
}
