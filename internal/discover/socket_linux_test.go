// SPDX-License-Identifier: GPL-3.0-or-later

package discover

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestOnARealNetwork runs the announcer on the machine's own network, under
// a name that says what it is, and asks it as a plain resolver does. It
// shares the port with a second one, as it does with Avahi.
func TestOnARealNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("announces a test server on the local network for some seconds")
	}
	var mu sync.Mutex
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(writerFunc(func(b []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return logs.Write(b)
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))
	said := func() string { mu.Lock(); defer mu.Unlock(); return logs.String() }

	cfg := Config{Name: "Runnel test", Version: "0.0.0-test", ID: "00000000-0000-4000-8000-000000000001",
		Listen: netip.MustParseAddrPort("[::]:18610"), Log: log}
	first := New(cfg)
	links := first.links()
	if len(links) == 0 {
		t.Skip("this machine is on no network that multicast works on")
	}
	c, err := listen()
	if err != nil {
		t.Skipf("the port cannot be shared here: %v", err)
	}
	c.close()

	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() { first.Run(ctx) })
	cfg.ID, cfg.Listen = "00000000-0000-4000-8000-000000000002", netip.MustParseAddrPort("[::]:18611")
	running.Go(func() { New(cfg).Run(ctx) })

	// Both are found, each under a name of its own.
	addr := links[0].addrs[0].Addr()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: addr.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	found := make(map[string]string) // the instance, by the SRV record's port
	look := func(want func() bool, within time.Duration) bool {
		clear(found)
		buf := make([]byte, maxPacket)
		for end := time.Now().Add(within); !want(); {
			if time.Now().After(end) {
				return false
			}
			if _, err := udp.WriteToUDPAddrPort(query(service, typePTR, classIN).b, group); err != nil {
				t.Fatal(err)
			}
			for udp.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); ; {
				n, err := udp.Read(buf)
				if err != nil {
					break
				}
				m, err := parse(buf[:n], anyName)
				if err != nil {
					t.Fatal(err)
				}
				p := packet{message: m}
				for _, r := range m.answers {
					if r.typ == typeSRV && strings.Contains(p.show(), "0.0.0-test") {
						found[string(r.data[4:6])] = p.show()
					}
				}
			}
		}
		return true
	}
	if !look(func() bool { return len(found) == 2 }, 10*time.Second) {
		t.Fatalf("found %v\n%s", found, said())
	}
	one, two := found["\x48\xb2"], found["\x48\xb3"] // 18610 and 18611
	if strings.Contains(one, "Runnel test (2)") == strings.Contains(two, "Runnel test (2)") || !strings.Contains(one, "A "+addr.String()) {
		t.Errorf("found\n%s\n\nand\n%s", one, two)
	}

	first.Rename("Runnel test upstairs")
	if !look(func() bool { return strings.Contains(found["\x48\xb2"], "name=Runnel test upstairs") }, 10*time.Second) {
		t.Errorf("the new name was not found: %v\n%s", found, said())
	}

	cancel()
	stopped := make(chan struct{})
	go func() { running.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("it did not stop within a second")
	}
	if strings.Contains(said(), "level=WARN") {
		t.Errorf("it warned:\n%s", said())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func TestItIsNotAnnouncedWhereNobodyCanReachIt(t *testing.T) {
	for _, listen := range []string{"127.0.0.1:8610", "[::1]:8610", "[2001:db8::1]:8610"} {
		var logs bytes.Buffer
		done := make(chan struct{})
		go func() {
			defer close(done)
			New(Config{Name: "Runnel test", Listen: netip.MustParseAddrPort(listen), Log: slog.New(slog.NewTextHandler(&logs, nil))}).Run(t.Context())
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("it went on for %s", listen)
		}
		if !strings.Contains(logs.String(), "not announced") {
			t.Errorf("for %s it said %q", listen, logs.String())
		}
	}
	// A server on one address is announced with that address alone.
	all := New(Config{Listen: netip.MustParseAddrPort("0.0.0.0:8610"), Log: slog.New(slog.DiscardHandler)}).links()
	if len(all) == 0 {
		t.Skip("this machine is on no network that multicast works on")
	}
	only := all[0].addrs[0].Addr()
	got := New(Config{Listen: netip.AddrPortFrom(only, 8610), Log: slog.New(slog.DiscardHandler)}).links()
	if len(got) != 1 || len(got[0].addrs) != 1 || got[0].addrs[0].Addr() != only {
		t.Errorf("links for %v: %v", only, got)
	}
}
