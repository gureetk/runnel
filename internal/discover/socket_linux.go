// SPDX-License-Identifier: GPL-3.0-or-later

package discover

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// conn is the socket on multicast DNS's port, which other responders on the
// machine, such as Avahi, have open too (RFC 6762, section 15). One socket
// serves every interface: each packet says which one it came in on.
type conn struct {
	udp *net.UDPConn
	raw syscall.RawConn
	oob [128]byte
	// joined are the interfaces whose packets to the group are asked for.
	// Linux allows a socket some 20 of them, and counts those of interfaces
	// that are gone.
	joined map[int]bool
}

func listen() (*conn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		if e := raw.Control(func(fd uintptr) {
			for _, o := range []struct{ level, option, value int }{
				{unix.SOL_SOCKET, unix.SO_REUSEADDR, 1},
				{unix.IPPROTO_IP, unix.IP_PKTINFO, 1},
				// Only the groups this socket joined, not those of others.
				{unix.IPPROTO_IP, unix.IP_MULTICAST_ALL, 0},
				// Section 11. Packets never leave the network: routers do not
				// forward this group.
				{unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, 255},
				{unix.IPPROTO_IP, unix.IP_TTL, 255},
				// Others on this machine look for servers too.
				{unix.IPPROTO_IP, unix.IP_MULTICAST_LOOP, 1},
			} {
				if err = unix.SetsockoptInt(int(fd), o.level, o.option, o.value); err != nil {
					return
				}
			}
		}); e != nil {
			return e
		}
		return err
	}}
	p, err := lc.ListenPacket(context.Background(), "udp4", netip.AddrPortFrom(netip.IPv4Unspecified(), port).String())
	if err != nil {
		return nil, err
	}
	c := &conn{udp: p.(*net.UDPConn), joined: make(map[int]bool)}
	if c.raw, err = c.udp.SyscallConn(); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *conn) close() { c.udp.Close() }

func (c *conn) until(t time.Time) { c.udp.SetReadDeadline(t) }

// join asks for the group's packets on an interface. Doing so again does
// nothing.
func (c *conn) join(index int) error {
	if c.joined[index] {
		return nil
	}
	err := c.member(unix.IP_ADD_MEMBERSHIP, index)
	if err != nil && !errors.Is(err, unix.EADDRINUSE) {
		return err
	}
	c.joined[index] = true
	return nil
}

// leaveOthers gives back what join took for the interfaces that are not
// wanted any more.
func (c *conn) leaveOthers(wanted func(index int) bool) {
	for index := range c.joined {
		if !wanted(index) {
			c.member(unix.IP_DROP_MEMBERSHIP, index)
			delete(c.joined, index)
		}
	}
}

func (c *conn) member(option, index int) error {
	var err error
	if e := c.raw.Control(func(fd uintptr) {
		err = unix.SetsockoptIPMreqn(int(fd), unix.IPPROTO_IP, option,
			&unix.IPMreqn{Multiaddr: group.Addr().As4(), Ifindex: int32(index)})
	}); e != nil {
		return e
	}
	return err
}

func (c *conn) read(buf []byte) (incoming, error) {
	size, oob, _, from, err := c.udp.ReadMsgUDPAddrPort(buf, c.oob[:])
	if err != nil {
		return incoming{}, err
	}
	in := incoming{size: size, from: netip.AddrPortFrom(from.Addr().Unmap(), from.Port())}
	messages, err := unix.ParseSocketControlMessage(c.oob[:oob])
	if err != nil {
		return in, nil // without its interface the packet is ignored
	}
	for _, m := range messages {
		// struct in_pktinfo: the interface, the local address, and the
		// address the packet was sent to.
		if m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_PKTINFO && len(m.Data) >= unix.SizeofInet4Pktinfo {
			in.link = int(int32(binary.NativeEndian.Uint32(m.Data)))
			in.multicast = netip.AddrFrom4([4]byte(m.Data[8:12])) == group.Addr()
		}
	}
	return in, nil
}

// write sends a packet out of one interface, from its address.
func (c *conn) write(index int, source netip.Addr, to netip.AddrPort, packet []byte) error {
	info := unix.Inet4Pktinfo{Ifindex: int32(index)}
	if source.Is4() {
		info.Spec_dst = source.As4()
	}
	_, _, err := c.udp.WriteMsgUDPAddrPort(packet, unix.PktInfo4(&info), to)
	return err
}
