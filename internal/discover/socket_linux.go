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
	"unsafe"
)

// ipMulticastAll is IP_MULTICAST_ALL of Linux's <linux/in.h>, which package
// syscall does not have.
const ipMulticastAll = 49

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
				{syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1},
				{syscall.IPPROTO_IP, syscall.IP_PKTINFO, 1},
				// Only the groups this socket joined, not those of others.
				{syscall.IPPROTO_IP, ipMulticastAll, 0},
				// Section 11. Packets never leave the network: routers do not
				// forward this group.
				{syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 255},
				{syscall.IPPROTO_IP, syscall.IP_TTL, 255},
				// Others on this machine look for servers too.
				{syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 1},
			} {
				if err = syscall.SetsockoptInt(int(fd), o.level, o.option, o.value); err != nil {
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
	err := c.member(syscall.IP_ADD_MEMBERSHIP, index)
	if err != nil && !errors.Is(err, syscall.EADDRINUSE) {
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
			c.member(syscall.IP_DROP_MEMBERSHIP, index)
			delete(c.joined, index)
		}
	}
}

func (c *conn) member(option, index int) error {
	var err error
	if e := c.raw.Control(func(fd uintptr) {
		err = syscall.SetsockoptIPMreqn(int(fd), syscall.IPPROTO_IP, option,
			&syscall.IPMreqn{Multiaddr: group.Addr().As4(), Ifindex: int32(index)})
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
	messages, err := syscall.ParseSocketControlMessage(c.oob[:oob])
	if err != nil {
		return in, nil // without its interface the packet is ignored
	}
	for _, m := range messages {
		// struct in_pktinfo: the interface, the local address, and the
		// address the packet was sent to.
		if m.Header.Level == syscall.IPPROTO_IP && m.Header.Type == syscall.IP_PKTINFO && len(m.Data) >= syscall.SizeofInet4Pktinfo {
			in.link = int(int32(binary.NativeEndian.Uint32(m.Data)))
			in.multicast = netip.AddrFrom4([4]byte(m.Data[8:12])) == group.Addr()
		}
	}
	return in, nil
}

// write sends a packet out of one interface, from its address.
func (c *conn) write(index int, source netip.Addr, to netip.AddrPort, packet []byte) error {
	oob := make([]byte, syscall.CmsgSpace(syscall.SizeofInet4Pktinfo))
	h := (*syscall.Cmsghdr)(unsafe.Pointer(&oob[0]))
	h.Level, h.Type = syscall.IPPROTO_IP, syscall.IP_PKTINFO
	h.SetLen(syscall.CmsgLen(syscall.SizeofInet4Pktinfo))
	// struct in_pktinfo, as read has it: the interface and the local address.
	info := oob[syscall.CmsgLen(0):]
	binary.NativeEndian.PutUint32(info, uint32(index))
	if source.Is4() {
		copy(info[4:], source.AsSlice())
	}
	_, _, err := c.udp.WriteMsgUDPAddrPort(packet, oob, to)
	return err
}
