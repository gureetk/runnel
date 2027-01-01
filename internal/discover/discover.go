// SPDX-License-Identifier: GPL-3.0-or-later

// Package discover announces the server on the local network, so that an app
// can list it before it knows an address (docs/04-api.md, section 3.6; P6).
//
// It is a DNS-SD responder over multicast DNS, as RFC 6762 and RFC 6763
// describe one, for a single service on the server's port. It answers and
// never asks, but for the probes that find out whether a name is taken. It
// speaks IPv4, which every network that the apps are on at home has.
//
// Everything it reads may come from anyone on the network. The reading of a
// message is bounded by the message's size. What it sends is bounded too,
// whoever asks and however often: a record is multicast at most once a
// second, or four times to defend a name, and what is sent to one host goes
// only to one on the same network, at most ten times a second in all.
package discover

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"
)

const (
	// pollEvery is how often the machine's interfaces are read, to notice a
	// network that came or changed.
	pollEvery = 15 * time.Second
	// retryEvery is how long to wait for a port that could not be taken.
	retryEvery = time.Minute
	// maxLinks is how many interfaces are answered on, as many as Linux lets
	// one socket join the group on by default, or a few less.
	maxLinks = 16
	// maxAddrs is how many addresses of one interface are said. RFC 6762,
	// section 6.2, wants all of them; with more, a message could be too long
	// for one packet.
	maxAddrs = 12
)

// Config is what the server says of itself.
type Config struct {
	// Name is the server's name, as its apps show it.
	Name string
	// Version and ID are the server's version and its instance id.
	Version string
	ID      string
	// Listen is the address of the HTTP server. Where it is one address, the
	// server is announced only on the network that has it.
	Listen netip.AddrPort
	Log    *slog.Logger
}

// Announcer announces the server until it is told to stop.
type Announcer struct {
	cfg Config

	mu    sync.Mutex
	name  string
	conn  *conn
	woken bool
	wake  chan struct{}
}

// New makes an announcer. Run does the work.
func New(cfg Config) *Announcer {
	return &Announcer{cfg: cfg, name: cfg.Name, wake: make(chan struct{}, 1)}
}

// Rename gives the server another name.
func (a *Announcer) Rename(name string) {
	a.mu.Lock()
	a.name = name
	a.mu.Unlock()
	a.interrupt()
}

// interrupt ends the wait that Run is in, or the next one.
func (a *Announcer) interrupt() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.woken = true
	if a.conn != nil {
		a.conn.until(time.Unix(1, 0))
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Run announces the server until ctx ends, and then says that it is gone. It
// never fails: a port that cannot be taken, or a network that is not there,
// is tried again later.
func (a *Announcer) Run(ctx context.Context) {
	if ip := a.cfg.Listen.Addr(); !ip.IsUnspecified() && (!ip.Unmap().Is4() || ip.IsLoopback()) {
		a.cfg.Log.Info("the server is not announced on the local network: it listens on an address that is not one of it", "addr", a.cfg.Listen)
		return
	}
	defer context.AfterFunc(ctx, a.interrupt)()
	warned := false
	for ctx.Err() == nil {
		c, err := listen()
		if err == nil {
			warned = false
			err = a.serve(ctx, c)
		}
		if ctx.Err() != nil {
			return
		}
		if !warned {
			warned = true
			a.cfg.Log.Warn("cannot announce the server on the local network: apps need its address typed in; RUNNEL_DISCOVERY=off turns this off", "err", err)
		}
		if errors.Is(err, errors.ErrUnsupported) {
			return
		}
		retry := time.NewTimer(retryEvery)
		for waiting := true; waiting && ctx.Err() == nil; {
			select {
			case <-a.wake:
			case <-retry.C:
				waiting = false
			}
		}
		retry.Stop()
	}
}

// serve answers on one socket until ctx ends or the socket fails.
func (a *Announcer) serve(ctx context.Context, c *conn) error {
	a.mu.Lock()
	a.conn = c
	name := a.name
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.conn = nil
		a.mu.Unlock()
		c.close()
	}()

	r := newResponder(name, a.cfg.Listen.Port(), a.cfg.Version, a.cfg.ID)
	r.random = func(below time.Duration) time.Duration { return rand.N(below) }
	source := make(map[int]netip.Addr)
	r.send = func(index int, to netip.AddrPort, packet []byte) {
		if err := c.write(index, source[index], to, packet); err != nil {
			a.cfg.Log.Debug("cannot send to the local network", "interface", index, "err", err)
		}
	}
	r.renamed = func(instance string) {
		a.cfg.Log.Info("the local network has another server of this name", "announced as", instance)
	}
	r.blocked = func() {
		a.cfg.Log.Warn("another host on the local network keeps the server from announcing itself: apps need its address typed in")
	}
	// Apps are told that the server goes, so that none lists it.
	defer r.goodbye(ofName|1<<recAddr, nil)

	buf := make([]byte, maxPacket)
	var poll, polled time.Time
	unjoined := false
	for ctx.Err() == nil {
		now := time.Now()
		if !now.Before(poll) {
			// A machine that slept starts anew on every network. Its wall clock
			// went on, and the other one did not.
			if !polled.IsZero() && now.Round(0).Sub(polled.Round(0))-now.Sub(polled) > pollEvery {
				r.restart(now, 0)
			}
			poll, polled = now.Add(pollEvery), now
			links := a.links()
			clear(source)
			links = slices.DeleteFunc(links, func(l link) bool {
				source[l.index] = l.addrs[0].Addr()
				if err := c.join(l.index); err != nil {
					if !unjoined {
						unjoined = true
						a.cfg.Log.Warn("cannot announce the server on one of the machine's networks", "interface", l.index, "err", err)
					}
					return true
				}
				return false
			})
			c.leaveOthers(func(index int) bool { return source[index].IsValid() })
			r.setLinks(now, links)
		}
		a.mu.Lock()
		name = a.name
		a.mu.Unlock()
		r.setName(now, name)
		until := poll
		if due := r.tick(now); !due.IsZero() && due.Before(until) {
			until = due
		}
		if !a.wait(c, until) {
			continue
		}
		in, err := c.read(buf)
		switch {
		case errors.Is(err, os.ErrDeadlineExceeded):
		case err != nil:
			return err
		default:
			r.receive(time.Now(), in.link, in.from, in.multicast, buf[:in.size])
		}
	}
	return nil
}

// wait sets how long the next read may take, unless there is something to do
// at once.
func (a *Announcer) wait(c *conn, until time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.woken {
		a.woken = false
		return false
	}
	c.until(until)
	return true
}

// links are the interfaces that are on a network where others can hear the
// server and reach it.
func (a *Announcer) links() []link {
	ifs, err := net.Interfaces()
	if err != nil {
		a.cfg.Log.Debug("cannot read the machine's interfaces", "err", err)
		return nil
	}
	var links []link
	for _, i := range ifs {
		// Without a carrier, a cable or a Wi-Fi network, nobody hears an
		// announcement. It is made once there is one.
		const want = net.FlagUp | net.FlagRunning | net.FlagMulticast
		if i.Flags&(want|net.FlagLoopback|net.FlagPointToPoint) != want || len(links) == maxLinks {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		l := link{index: i.Index}
		for _, addr := range addrs {
			n, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if ip = ip.Unmap(); !ok || !ip.Is4() || len(l.addrs) == maxAddrs {
				continue
			}
			if only := a.cfg.Listen.Addr(); !only.IsUnspecified() && only.Unmap() != ip {
				continue
			}
			ones, _ := n.Mask.Size()
			l.addrs = append(l.addrs, netip.PrefixFrom(ip, ones))
		}
		if len(l.addrs) > 0 {
			links = append(links, l)
		}
	}
	return links
}

// incoming is a packet that was read.
type incoming struct {
	size      int
	link      int
	from      netip.AddrPort
	multicast bool
}
