// SPDX-License-Identifier: GPL-3.0-or-later

package discover

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)

// lan is a network with responders on it, and a clock of its own. Every
// packet to the group reaches every responder, the sender too.
type lan struct {
	t       *testing.T
	now     time.Time
	hosts   []*host
	packets []packet
	queue   []packet
	seen    int
}

type host struct {
	*responder
	addr netip.Addr
}

type packet struct {
	at   time.Time
	from netip.AddrPort
	to   netip.AddrPort
	message
	raw []byte
}

func newLAN(t *testing.T) *lan { return &lan{t: t, now: start} }

// add puts a responder on the network, which starts at once.
func (l *lan) add(name, addr, id string) *host {
	h := &host{newResponder(name, 8610, "0.1.0", id), netip.MustParseAddr(addr)}
	h.random = func(d time.Duration) time.Duration { return d / 2 }
	h.send = func(index int, to netip.AddrPort, b []byte) {
		if index != 1 {
			return
		}
		m, err := parse(b, func([]byte) bool { return true })
		if err != nil {
			l.t.Fatalf("sent a packet that does not parse: %v\n%x", err, b)
		}
		p := packet{l.now, netip.AddrPortFrom(h.addr, port), to, m, slices.Clone(b)}
		l.packets = append(l.packets, p)
		l.queue = append(l.queue, p)
	}
	h.setLinks(l.now, []link{{1, []netip.Prefix{netip.PrefixFrom(h.addr, 24)}}})
	l.hosts = append(l.hosts, h)
	return h
}

func (l *lan) deliver() {
	for len(l.queue) > 0 {
		p := l.queue[0]
		l.queue = l.queue[1:]
		if p.to == group {
			for _, h := range l.hosts {
				h.receive(l.now, 1, p.from, true, p.raw)
			}
		}
	}
}

// run lets time pass, and returns what was sent since it last did.
func (l *lan) run(d time.Duration) []packet {
	first, end := l.seen, l.now.Add(d)
	defer func() { l.seen = len(l.packets) }()
	for {
		next := end
		for _, h := range l.hosts {
			due := h.tick(l.now)
			if !due.IsZero() && due.Before(next) {
				next = due
			}
		}
		if len(l.queue) > 0 {
			l.deliver()
			continue
		}
		if !next.After(l.now) {
			if l.now.Equal(end) {
				return l.packets[first:]
			}
			l.t.Fatalf("a responder is due at %v, which is not after now", next)
		}
		l.now = next
	}
}

// ask multicasts a packet from another host on the network.
func (l *lan) ask(from string, b []byte) {
	for _, h := range l.hosts {
		h.receive(l.now, 1, netip.MustParseAddrPort(from), true, b)
	}
}

func query(n name, typ, class uint16) *builder {
	b := newBuilder(0, 0)
	b.question(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte(n), typ), class))
	return b
}

var (
	service  = newName("_runnel", "_tcp", "local")
	types    = newName("_services", "_dns-sd", "_udp", "local")
	larkspur = newName("Larkspur", "_runnel", "_tcp", "local")
	larkHost = newName("runnel-5d2f8c1a90b3", "local")
)

const larkID = "5d2f8c1a-90b3-4e67-8a21-c0ffee123456"

// show writes a packet's records, one on a line, for a test to compare.
func (p packet) show() string {
	var s []string
	for _, r := range p.answers {
		var data string
		switch r.typ {
		case typePTR:
			data = "PTR " + dots(name(r.data))
		case typeSRV:
			data = fmt.Sprintf("SRV %d %s", binary.BigEndian.Uint16(r.data[4:]), dots(name(r.data[6:])))
		case typeTXT:
			data = "TXT"
			for b := r.data; len(b) > 0; b = b[1+b[0]:] {
				data += " " + string(b[1:1+b[0]])
			}
		case typeA:
			data = "A " + netip.AddrFrom4([4]byte(r.data)).String()
		case typeNSEC:
			data = fmt.Sprintf("NSEC %x", r.data[strings.IndexByte(string(r.data), 0)+1:])
		}
		s = append(s, fmt.Sprintf("%s %d %s", dots(r.name), r.ttl, data))
	}
	return strings.Join(s, "\n")
}

func dots(n name) string {
	var s []string
	for len(n) > 1 {
		s = append(s, string(n[1:1+n[0]]))
		n = n[1+n[0]:]
	}
	return strings.Join(s, ".")
}

const larkRecords = `_runnel._tcp.local 4500 PTR Larkspur._runnel._tcp.local
larkspur._runnel._tcp.local 120 SRV 8610 runnel-5d2f8c1a90b3.local
larkspur._runnel._tcp.local 4500 TXT name=Larkspur version=0.1.0 id=5d2f8c1a-90b3-4e67-8a21-c0ffee123456
runnel-5d2f8c1a90b3.local 120 A 192.0.2.10
runnel-5d2f8c1a90b3.local 120 NSEC 000140`

// settled is a network with one server that has announced itself a while ago.
func settled(t *testing.T) (*lan, *host) {
	l := newLAN(t)
	h := l.add("Larkspur", "192.0.2.10", larkID)
	l.run(time.Minute)
	return l, h
}

func TestItProbesThreeTimesAndThenAnnouncesTwice(t *testing.T) {
	l := newLAN(t)
	l.add("Larkspur", "192.0.2.10", larkID)
	got := l.run(time.Hour)
	if len(got) != 5 {
		t.Fatalf("%d packets, want three probes and two announcements", len(got))
	}
	for i, at := range []time.Duration{125, 375, 625, 875, 1875} {
		if d := got[i].at.Sub(start); d != at*time.Millisecond {
			t.Errorf("packet %d went after %v, want %v ms", i, d, at)
		}
		if got[i].to != group {
			t.Errorf("packet %d went to %v", i, got[i].to)
		}
	}
	for _, p := range got[:3] {
		if p.response || len(p.questions) != 2 || p.questions[0].typ != typeANY || p.questions[0].name != larkspur.key() ||
			p.questions[1].name != larkHost || len(p.proposed) != 3 {
			t.Errorf("not a probe for both names: %+v", p.message)
		}
	}
	for _, p := range got[3:] {
		want := "_services._dns-sd._udp.local 4500 PTR _runnel._tcp.local\n" + larkRecords
		if !p.response || p.show() != want {
			t.Errorf("announced\n%s\nwant\n%s", p.show(), want)
		}
		if p.raw[0] != 0 || p.raw[1] != 0 || p.raw[2] != 0x84 || p.raw[3] != 0 {
			t.Errorf("header %x: want id 0, and an authoritative response", p.raw[:4])
		}
	}
	// Only the records of its own replace what caches hold.
	if n := strings.Count(string(got[3].raw), "\x00\x0c\x00\x01"); n != 2 {
		t.Errorf("%d shared records without the cache-flush bit, want both", n)
	}
	if n := strings.Count(string(got[3].raw), "\x80\x01\x00\x00"); n != 4 {
		t.Errorf("%d unique records with the cache-flush bit, want 4", n)
	}
}

func TestABrowserGetsEverythingInOneAnswer(t *testing.T) {
	l, _ := settled(t)
	l.ask("192.0.2.50:5353", query(newName("_RUNNEL", "_tcp", "Local"), typePTR, classIN).b)
	got := l.run(time.Second)
	if len(got) != 1 || got[0].show() != larkRecords || got[0].to != group {
		t.Fatalf("answered %d times:\n%s", len(got), got[0].show())
	}
	// A shared record waits, so that answers of several hosts do not collide.
	if d := got[0].at.Sub(start.Add(time.Minute)); d != 70*time.Millisecond {
		t.Errorf("after %v, want 20 to 120 ms", d)
	}
}

func TestEachQuestionGetsItsAnswer(t *testing.T) {
	for _, c := range []struct {
		name string
		q    name
		typ  uint16
		want string
	}{
		{"the service's type", types, typePTR, "_services._dns-sd._udp.local 4500 PTR _runnel._tcp.local"},
		{"SRV", larkspur, typeSRV, `larkspur._runnel._tcp.local 120 SRV 8610 runnel-5d2f8c1a90b3.local
runnel-5d2f8c1a90b3.local 120 A 192.0.2.10
runnel-5d2f8c1a90b3.local 120 NSEC 000140`},
		{"TXT", larkspur, typeTXT, "larkspur._runnel._tcp.local 4500 TXT name=Larkspur version=0.1.0 id=" + larkID},
		{"A", larkHost, typeA, `runnel-5d2f8c1a90b3.local 120 A 192.0.2.10
runnel-5d2f8c1a90b3.local 120 NSEC 000140`},
		{"no IPv6 address", larkHost, 28, "runnel-5d2f8c1a90b3.local 120 NSEC 000140"},
		{"nothing else of the service", larkspur, typeA, "larkspur._runnel._tcp.local 120 NSEC 00050000800040"},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, _ := settled(t)
			l.ask("192.0.2.50:5353", query(c.q, c.typ, classIN).b)
			got := l.run(time.Second)
			if len(got) != 1 || got[0].show() != c.want {
				t.Fatalf("%d answers, want\n%s\ngot\n%s", len(got), c.want, show(got))
			}
		})
	}
	for _, c := range []struct {
		name string
		b    []byte
	}{
		{"another service", query(newName("_http", "_tcp", "local"), typePTR, classIN).b},
		{"a name below the service", query(newName("Aster", "_runnel", "_tcp", "local"), typeSRV, classIN).b},
		{"the service's name for another type", query(service, typeTXT, classIN).b},
		{"another class", query(service, typePTR, 3).b},
		{"another opcode", func() []byte { b := query(service, typePTR, classIN).b; b[2] = 0x28; return b }()},
		{"an error", func() []byte { b := query(service, typePTR, classIN).b; b[3] = 3; return b }()},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, _ := settled(t)
			l.ask("192.0.2.50:5353", c.b)
			if got := l.run(time.Minute); len(got) != 0 {
				t.Fatalf("answered\n%s", show(got))
			}
		})
	}
}

func show(packets []packet) string {
	var s []string
	for _, p := range packets {
		s = append(s, fmt.Sprintf("%v to %v\n%s", p.at.Sub(start), p.to, p.show()))
	}
	return strings.Join(s, "\n\n")
}

func TestWhatTheAskerKnowsIsNotSaidAgain(t *testing.T) {
	ask := func(ttl uint32) []byte {
		b := query(service, typePTR, classIN)
		b.record(1, service, typePTR, classIN, ttl, []byte(newName("LARKSPUR", "_runnel", "_tcp", "local")))
		return b.b
	}
	l, _ := settled(t)
	l.ask("192.0.2.50:5353", ask(2250))
	if got := l.run(time.Minute); len(got) != 0 {
		t.Fatalf("answered\n%s", show(got))
	}
	l.ask("192.0.2.50:5353", ask(2249))
	if got := l.run(time.Minute); len(got) != 1 {
		t.Fatalf("%d answers once less than half the time is left, want 1", len(got))
	}
}

func TestKnownAnswersCanGoOnInTheNextPacket(t *testing.T) {
	first := func() []byte {
		b := query(service, typePTR, classIN).b
		b[2] |= flagTruncated >> 8
		return b
	}
	more := newBuilder(0, 0)
	more.record(1, service, typePTR, classIN, 4000, []byte(larkspur))

	l, _ := settled(t)
	l.ask("192.0.2.50:5353", first())
	l.run(100 * time.Millisecond)
	l.ask("192.0.2.50:5353", more.b)
	if got := l.run(time.Minute); len(got) != 0 {
		t.Fatalf("answered\n%s", show(got))
	}
	// Another host's known answers say nothing of the one that asked.
	asked := l.now
	l.ask("192.0.2.50:5353", first())
	l.run(100 * time.Millisecond)
	l.ask("192.0.2.51:5353", more.b)
	got := l.run(time.Minute)
	if len(got) != 1 {
		t.Fatalf("%d answers, want 1", len(got))
	}
	if d := got[0].at.Sub(asked); d < 400*time.Millisecond || d > 500*time.Millisecond {
		t.Errorf("after %v, want 400 to 500 ms", d)
	}
}

func TestARecordGoesToTheNetworkOnceASecond(t *testing.T) {
	l, _ := settled(t)
	var got []packet
	for range 100 {
		l.ask("192.0.2.50:5353", query(service, typePTR, classIN).b)
		l.ask("192.0.2.51:5353", query(larkspur, typeANY, classIN).b)
		got = append(got, l.run(50*time.Millisecond)...)
	}
	got = append(got, l.run(time.Minute)...)
	last := make(map[string]time.Time)
	for _, p := range got {
		for _, r := range p.answers {
			k := fmt.Sprint(r.name, r.typ)
			if d := p.at.Sub(last[k]); d < time.Second {
				t.Fatalf("%q went again after %v", k, d)
			}
			last[k] = p.at
		}
	}
	// Whoever asked last is still answered.
	if len(got) < 5 || got[len(got)-1].at.Before(start.Add(time.Minute+5*time.Second)) {
		t.Errorf("%d packets, the last at %v", len(got), got[len(got)-1].at.Sub(start))
	}
}

func TestAUnicastAnswerGoesToWhoAskedForOne(t *testing.T) {
	const from = "192.0.2.50:5353"
	l, _ := settled(t)
	ask := query(larkspur, typeSRV, classIN|topBit).b
	// The SRV record was multicast a minute ago, more than a quarter of its
	// 120 seconds: every cache gets it again.
	l.ask(from, ask)
	got := l.run(2 * time.Second)
	if len(got) != 1 || got[0].to != group {
		t.Fatalf("sent\n%s\nwant one to the group", show(got))
	}
	l.ask(from, ask)
	got = l.run(2 * time.Second)
	if len(got) != 1 || got[0].to != netip.MustParseAddrPort(from) || !strings.HasPrefix(got[0].show(), "larkspur._runnel._tcp.local 120 SRV") {
		t.Fatalf("sent\n%s\nwant one to %s", show(got), from)
	}
	// An address that is not on the network gets nothing of its own.
	l.ask("198.51.100.7:5353", ask)
	got = l.run(2 * time.Second)
	if len(got) != 1 || got[0].to != group {
		t.Fatalf("sent\n%s\nwant one to the group", show(got))
	}
}

func TestAPlainResolverIsAnsweredDirectly(t *testing.T) {
	const from = "192.0.2.50:40000"
	l, h := settled(t)
	b := query(newName("_Runnel", "_tcp", "local"), typePTR, classIN|topBit).b
	b[0], b[1] = 0xbe, 0xef
	l.ask(from, b)
	got := l.run(0)
	if len(got) != 1 || got[0].to != netip.MustParseAddrPort(from) {
		t.Fatalf("sent\n%s", show(got))
	}
	p := got[0]
	want := `_runnel._tcp.local 10 PTR Larkspur._runnel._tcp.local
larkspur._runnel._tcp.local 10 SRV 8610 runnel-5d2f8c1a90b3.local
larkspur._runnel._tcp.local 10 TXT name=Larkspur version=0.1.0 id=` + larkID + `
runnel-5d2f8c1a90b3.local 10 A 192.0.2.10`
	if p.id != 0xbeef || p.show() != want || p.asked != 1 {
		t.Errorf("id %x, answers\n%s", p.id, p.show())
	}
	// The question comes back as it was written, and nothing says that
	// caches are to be flushed.
	if !strings.Contains(string(p.raw), "\x07_Runnel\x04_tcp\x05local\x00\x00\x0c\x00\x01") || strings.Contains(string(p.raw), "\x80\x01\x00\x00") {
		t.Errorf("packet %q", p.raw)
	}
	// Nothing for an address that is not on the network, to the group or to
	// this machine alone.
	l.ask("198.51.100.7:40000", b)
	h.receive(l.now, 1, netip.MustParseAddrPort("198.51.100.7:40000"), false, b)
	h.receive(l.now, 1, netip.MustParseAddrPort("198.51.100.7:5353"), false, query(service, typePTR, classIN).b)
	if got := l.run(time.Second); len(got) != 0 {
		t.Errorf("answered\n%s", show(got))
	}
}

// A flood of questions, from forged addresses too, gets no more out of the
// server than the limits of the package's description.
func TestAFloodOfQuestionsIsNotMultiplied(t *testing.T) {
	l, _ := settled(t)
	var asked int
	for i := range 20000 {
		from := netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(1 + i%250)}), uint16(5353+i%3))
		class := uint16(classIN)
		if i%2 == 0 {
			class |= topBit
		}
		b := query([]name{service, larkspur, larkHost, types}[i%4], typeANY, class).b
		asked += len(b)
		l.ask(from.String(), b)
		l.run(500 * time.Microsecond)
	}
	var multicast, unicast, bytes int
	l.run(time.Minute)
	for _, p := range l.packets[5:] {
		bytes += len(p.raw)
		if p.to == group {
			multicast++
		} else {
			unicast++
		}
	}
	// Ten seconds: a burst and ten a second of unicast, and for each record
	// at most one a second.
	if unicast > unicastBurst+10*unicastRate+1 || multicast > 12*recCount {
		t.Errorf("%d unicast and %d multicast packets", unicast, multicast)
	}
	if bytes > asked/4 {
		t.Errorf("%d bytes for %d bytes asked", bytes, asked)
	}
}

func TestTheSecondServerOfANameTakesAnother(t *testing.T) {
	l, _ := settled(t)
	var renamed []string
	other := l.add("Larkspur", "192.0.2.20", "77e0a1b2-0000-4000-8000-000000000001")
	other.renamed = func(s string) { renamed = append(renamed, s) }
	l.run(time.Minute)
	if !slices.Equal(renamed, []string{"Larkspur (2)"}) {
		t.Fatalf("renamed to %q", renamed)
	}
	l.ask("192.0.2.50:5353", query(service, typePTR, classIN).b)
	var names []string
	for _, p := range l.run(time.Second) {
		names = append(names, dots(name(p.answers[0].data)))
	}
	slices.Sort(names)
	if want := []string{"Larkspur (2)._runnel._tcp.local", "Larkspur._runnel._tcp.local"}; !slices.Equal(names, want) {
		t.Errorf("browsing finds %q, want %q", names, want)
	}
	// What an app shows is the name in the text record, which stays.
	if !strings.HasPrefix(string(other.txt[1:]), "name=Larkspur\x0d") {
		t.Errorf("text record %q", other.txt)
	}
}

// After a power cut both start together. One goes first, whichever is later
// in order, and the other takes another name.
func TestTwoServersThatStartTogetherEndUpWithTwoNames(t *testing.T) {
	l := newLAN(t)
	a := l.add("Larkspur", "192.0.2.10", larkID)
	b := l.add("Larkspur", "192.0.2.20", "77e0a1b2-0000-4000-8000-000000000001")
	l.run(time.Minute)
	if !a.links[0].claimed || !b.links[0].claimed || a.instance == b.instance || a.n+b.n != 3 {
		t.Errorf("names %q and %q", dots(a.instance), dots(b.instance))
	}
}

// Two servers on one machine have one address and two ports.
func TestTwoServersOfOneMachine(t *testing.T) {
	l, _ := settled(t)
	b := l.add("Larkspur", "192.0.2.10", "77e0a1b2-0000-4000-8000-000000000001")
	l.run(time.Minute)
	if b.n != 2 || !b.links[0].claimed {
		t.Errorf("the second is %q", dots(b.instance))
	}
}

func TestANameIsDefendedAtOnce(t *testing.T) {
	l, h := settled(t)
	probe := query(larkspur, typeANY, classIN|topBit)
	probe.record(2, larkspur, typeSRV, classIN, 120, append([]byte{0, 0, 0, 0, 0xff, 0xff}, newName("aster", "local")...))
	l.ask("192.0.2.30:5353", probe.b)
	got := l.run(0)
	if len(got) == 0 || got[len(got)-1].to != group || !strings.Contains(got[len(got)-1].show(), "SRV 8610") {
		t.Fatalf("sent\n%s", show(got))
	}
	// And again for the next probe, a quarter of a second later.
	l.run(250 * time.Millisecond)
	l.ask("192.0.2.30:5353", probe.b)
	if got := l.run(0); len(got) == 0 || got[len(got)-1].to != group {
		t.Fatalf("sent\n%s", show(got))
	}
	if !h.links[0].claimed || h.n != 1 {
		t.Error("the name was given up")
	}
}

// A host that answers for the name makes the server look again, and give way
// if it is really there.
func TestAConflictLaterIsSettledByProbing(t *testing.T) {
	l, h := settled(t)
	claim := newBuilder(0, flagResponse|flagAuthority)
	claim.record(1, larkspur, typeSRV, classIN|topBit, 120, append([]byte{0, 0, 0, 0, 1, 1}, newName("aster", "local")...))
	l.ask("192.0.2.30:5353", claim.b)
	if h.links[0].claimed || h.n != 1 {
		t.Fatal("it did not look again")
	}
	l.run(200 * time.Millisecond) // the first probe is out
	l.ask("192.0.2.30:5353", claim.b)
	l.run(time.Minute)
	if h.n != 2 || !h.links[0].claimed {
		t.Errorf("it is %q", dots(h.instance))
	}
	// A claim from another port, to this machine alone, or for the service's
	// own name, which everyone shares, is none.
	shared := newBuilder(0, flagResponse|flagAuthority)
	shared.record(1, service, typePTR, classIN, 4500, []byte(newName("Aster", "_runnel", "_tcp", "local")))
	l.ask("192.0.2.30:5353", shared.b)
	again := newBuilder(0, flagResponse|flagAuthority)
	again.record(1, h.instance, typeSRV, classIN, 120, append([]byte{0, 0, 0, 0, 1, 1}, newName("aster", "local")...))
	l.ask("192.0.2.30:40000", again.b)
	h.receive(l.now, 1, netip.MustParseAddrPort("192.0.2.30:5353"), false, again.b)
	if !h.links[0].claimed {
		t.Error("it gave way to what is no conflict")
	}
}

// A second network that has a server of this name gives it another name on
// both, and the first is told that the old one is gone.
func TestANameTakenOnOneNetworkIsGivenUpOnAll(t *testing.T) {
	l, h := settled(t)
	h.setLinks(l.now, []link{h.links[0].link, {2, []netip.Prefix{netip.MustParsePrefix("198.51.100.4/24")}}})
	l.run(200 * time.Millisecond) // the first probe there is out
	claim := newBuilder(0, flagResponse|flagAuthority)
	claim.record(1, larkspur, typeSRV, classIN|topBit, 120, append([]byte{0, 0, 0, 0, 1, 1}, newName("aster", "local")...))
	h.receive(l.now, 2, netip.MustParseAddrPort("198.51.100.9:5353"), true, claim.b)
	got := l.run(time.Minute)
	if len(got) != 6 || !strings.HasPrefix(got[0].show(), "_runnel._tcp.local 0 PTR Larkspur._runnel") ||
		!strings.Contains(got[5].show(), "PTR Larkspur (2)._runnel") {
		t.Errorf("sent on the first network\n%s", show(got))
	}
}

// What others know is taken back also while the names are claimed again.
func TestANewNameDuringAClaimStillEndsTheOldOne(t *testing.T) {
	l, h := settled(t)
	h.setLinks(l.now, []link{{1, []netip.Prefix{netip.MustParsePrefix("192.0.2.11/24")}}})
	h.setName(l.now, "Aster")
	if got := l.run(0); len(got) != 1 || !strings.HasPrefix(got[0].show(), "_runnel._tcp.local 0 PTR Larkspur.") {
		t.Errorf("sent\n%s", show(got))
	}
}

func TestAHostThatAlwaysProbesIsSaidOnce(t *testing.T) {
	l := newLAN(t)
	h := l.add("Larkspur", "192.0.2.10", larkID)
	var said int
	h.blocked = func() { said++ }
	probe := query(larkspur, typeANY, classIN)
	probe.record(2, larkspur, typeSRV, classIN, 120, append([]byte{0xff, 0, 0, 0, 0, 0}, newName("aster", "local")...))
	for range 1000 {
		l.run(500 * time.Millisecond)
		l.ask("192.0.2.30:5353", probe.b)
	}
	if h.links[0].claimed || said != 1 {
		t.Errorf("claimed %v, said %d times", h.links[0].claimed, said)
	}
}

// Its own records, written another way by something that repeats them on the
// network, are no conflict.
func TestItsOwnRecordsRepeatedWithCompressionAreNoConflict(t *testing.T) {
	l, h := settled(t)
	b := newBuilder(0, flagResponse|flagAuthority)
	b.record(1, h.host, typeNSEC, classIN|topBit, 120, []byte("\xc0\x0c\x00\x01\x40"))
	l.ask("192.0.2.1:5353", b.b)
	if !h.links[0].claimed {
		t.Error("it gave way to itself")
	}
}

// A host that claims every name keeps the server from its name, and no more:
// the probes slow down.
func TestEndlessConflictsSlowDown(t *testing.T) {
	l := newLAN(t)
	h := l.add("Larkspur", "192.0.2.10", larkID)
	h.renamed = func(string) {}
	var probes int
	for range 10 * 60 * 10 {
		for _, p := range l.run(100 * time.Millisecond) {
			if !p.response {
				probes++
			}
			for _, q := range p.questions {
				claim := newBuilder(0, flagResponse|flagAuthority)
				claim.record(1, q.name, typeTXT, classIN, 4500, []byte{0})
				l.ask("192.0.2.30:5353", claim.b)
			}
		}
	}
	if probes < 20 || probes > manyConflicts+10*60/5 {
		t.Errorf("%d probes in ten minutes", probes)
	}
}

func TestANewNameReplacesTheOldOne(t *testing.T) {
	l, h := settled(t)
	h.setName(l.now, "Larkspur")
	if got := l.run(time.Minute); len(got) != 0 {
		t.Fatalf("sent for the same name\n%s", show(got))
	}
	h.setName(l.now, "Aster")
	got := l.run(time.Minute)
	if len(got) != 6 {
		t.Fatalf("%d packets:\n%s", len(got), show(got))
	}
	if s := got[0].show(); !strings.HasPrefix(s, "_runnel._tcp.local 0 PTR Larkspur.") || strings.Count(s, " 0 ") != 3 {
		t.Errorf("the goodbye:\n%s", s)
	}
	if s := got[5].show(); !strings.Contains(s, "PTR Aster._runnel") || !strings.Contains(s, "TXT name=Aster ") {
		t.Errorf("the announcement:\n%s", s)
	}
}

func TestANewNetworkIsToldAndTheOthersAreLeftAlone(t *testing.T) {
	l, h := settled(t)
	var second []string
	send := h.send
	h.send = func(index int, to netip.AddrPort, b []byte) {
		if index == 2 {
			m, _ := parse(b, func([]byte) bool { return true })
			second = append(second, packet{message: m}.show())
		}
		send(index, to, b)
	}
	home := link{1, []netip.Prefix{netip.MustParsePrefix("192.0.2.10/24")}}
	guest := link{2, []netip.Prefix{netip.MustParsePrefix("198.51.100.4/24")}}
	h.setLinks(l.now, []link{home, guest})
	if got := l.run(time.Minute); len(got) != 0 {
		t.Errorf("sent on the old network\n%s", show(got))
	}
	// Each network gets the address that it can reach.
	if len(second) != 5 || !strings.Contains(second[4], "A 198.51.100.4") || strings.Contains(second[4], "192.0.2.10") {
		t.Errorf("sent on the new network\n%s", strings.Join(second, "\n\n"))
	}
	// Another address on a network is a new start there.
	home.addrs = []netip.Prefix{netip.MustParsePrefix("192.0.2.11/24")}
	h.setLinks(l.now, []link{home, guest})
	got := l.run(time.Minute)
	if len(got) != 5 || !strings.Contains(got[4].show(), "A 192.0.2.11") {
		t.Errorf("sent for the new address\n%s", show(got))
	}
	h.setLinks(l.now, nil)
	l.ask("192.0.2.50:5353", query(service, typePTR, classIN).b)
	if got := l.run(time.Minute); len(got) != 0 || !h.tick(l.now).IsZero() {
		t.Errorf("sent without a network\n%s", show(got))
	}
}

func TestTheServicesTypeIsKeptWhenAnotherServerLeaves(t *testing.T) {
	l, _ := settled(t)
	bye := newBuilder(0, flagResponse|flagAuthority)
	bye.record(1, types, typePTR, classIN, 0, []byte(service))
	bye.record(1, service, typePTR, classIN, 0, []byte(newName("Aster", "_runnel", "_tcp", "local")))
	l.ask("192.0.2.30:5353", bye.b)
	got := l.run(time.Minute)
	if len(got) != 1 || got[0].show() != "_services._dns-sd._udp.local 4500 PTR _runnel._tcp.local" {
		t.Errorf("sent\n%s", show(got))
	}
}

func TestGoodbyeLeavesNothing(t *testing.T) {
	l, h := settled(t)
	h.goodbye(ofName|1<<recAddr, nil)
	got := l.packets[len(l.packets)-1].show()
	if strings.Count(got, " 0 ") != 4 || strings.Count(got, "\n") != 3 {
		t.Errorf("sent\n%s", got)
	}
}

func TestNamesAreCutToWhatALabelHolds(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"Larkspur", "Larkspur"},
		{"Living room. Upstairs", "Living room. Upstairs"},
		{"  \x07 ", "Runnel"},
		{"", "Runnel"},
		{strings.Repeat("a", 80), strings.Repeat("a", 63)},
		{strings.Repeat("ä", 40), strings.Repeat("ä", 31)},
		{"bad \xff utf", "bad  utf"},
		{"Cafe\u0301 Vie\u0323\u0302t", "Café Việt"},
		{"\u1112\u1161\u11ab\u1100\u1173\u11af", "한글"},
		{"\ufeffLark\ufeffspur \u212b", "Larkspur Å"},
		{"q\u0301 \u0301", "q\u0301 \u0301"}, // no one character exists
	} {
		if got := newResponder(c.name, 1, "1", larkID).service(""); got != c.want {
			t.Errorf("%q is %q, want %q", c.name, got, c.want)
		}
	}
	r := newResponder(strings.Repeat("ä", 40), 1, "1", larkID)
	if got, want := r.service(" (12)"), strings.Repeat("ä", 29)+" (12)"; got != want {
		t.Errorf("with a number it is %q, want %q", got, want)
	}
}

// No message is ever longer than one packet of an Ethernet network, so that
// none needs to be split or compressed.
func TestEveryMessageFitsInAPacket(t *testing.T) {
	l := newLAN(t)
	h := l.add(strings.Repeat("ä", 40), "192.0.2.10", strings.Repeat("f", 300))
	h.version = strings.Repeat("9", 300)
	h.n, h.hostN = 1000, 1000
	h.build()
	var addrs []netip.Prefix
	for i := range maxAddrs {
		addrs = append(addrs, netip.PrefixFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(10 + i)}), 24))
	}
	h.setLinks(l.now, []link{{1, addrs}})
	l.run(time.Minute)
	l.ask("192.0.2.50:40000", query(service, typeANY, classIN).b)
	l.ask("192.0.2.50:40000", query(h.instance, typeANY, classIN).b)
	l.run(time.Minute)
	longest := 0
	for _, p := range l.packets {
		longest = max(longest, len(p.raw))
		if len(p.raw) > 1472 {
			t.Errorf("a packet of %d bytes", len(p.raw))
		}
	}
	t.Logf("the longest has %d bytes", longest)
}

// Someone who sends queries that say they go on, and then goes on for ever,
// holds up nobody else's answer, nor their own for long.
func TestAQueryThatNeverEndsHoldsNothingUp(t *testing.T) {
	l, _ := settled(t)
	long := query(service, typePTR, classIN).b
	long[2] |= flagTruncated >> 8
	for range maxPending + 10 {
		l.ask("192.0.2.66:5353", long)
	}
	more, end := newBuilder(0, flagTruncated), newBuilder(0, 0)
	var got []packet
	for range 50 {
		l.ask("192.0.2.66:5353", more.b)
		l.ask("192.0.2.66:5353", end.b)
		l.ask("192.0.2.50:5353", query(larkspur, typeSRV, classIN).b)
		got = append(got, l.run(200*time.Millisecond)...)
	}
	srv, ptr := 0, 0
	for _, p := range got {
		for _, r := range p.answers {
			if r.typ == typeSRV {
				srv++
			}
			if r.typ == typePTR {
				ptr++
			}
		}
	}
	if srv < 9 || ptr == 0 {
		t.Errorf("in ten seconds of it %d answers to another host, and %d to this one", srv, ptr)
	}
	l.run(time.Minute)

	// Without the bit, more known answers do not make the answer later.
	asked := l.now
	l.ask("192.0.2.50:5353", long)
	l.run(300 * time.Millisecond)
	l.ask("192.0.2.50:5353", end.b)
	if got := l.run(time.Minute); len(got) != 1 || got[0].at.Sub(asked) > 500*time.Millisecond {
		t.Errorf("sent\n%s", show(got))
	}
}

// A record that cannot be read does not hide the conflict beside it (RFC
// 6762, section 6.1).
func TestABadNSECRecordHidesNothing(t *testing.T) {
	l, h := settled(t)
	claim := newBuilder(0, flagResponse|flagAuthority)
	claim.record(1, larkspur, typeNSEC, classIN|topBit, 120, []byte{0xff})
	claim.record(1, larkspur, typeSRV, classIN|topBit, 120, append([]byte{0, 0, 0, 0, 1, 1}, newName("aster", "local")...))
	l.ask("192.0.2.30:5353", claim.b)
	if h.links[0].claimed {
		t.Error("the other host's claim went unnoticed")
	}
}

// Claiming the names again says no record twice in a second (section 6).
func TestClaimingAgainRepeatsNothingWithinASecond(t *testing.T) {
	l, h := settled(t)
	l.ask("192.0.2.50:5353", query(types, typePTR, classIN).b)
	got := l.run(100 * time.Millisecond)
	h.restart(l.now, 0)
	got = append(got, l.run(time.Minute)...)
	last := make(map[string]time.Time)
	said := 0
	for _, p := range got {
		for _, r := range p.answers {
			if k := fmt.Sprint(r.name, r.typ); p.response {
				if d := p.at.Sub(last[k]); d < time.Second {
					t.Errorf("%q went again after %v", k, d)
				}
				last[k] = p.at
				said++
			}
		}
	}
	if said < 11 {
		t.Errorf("%d records, want the answer and two whole announcements", said)
	}
}

// Who lists every address of the link knows them, and who lists one does not
// (section 7.1).
func TestEveryAddressHasToBeKnown(t *testing.T) {
	l, h := settled(t)
	addrs := []netip.Prefix{netip.MustParsePrefix("192.0.2.10/24"), netip.MustParsePrefix("192.0.2.11/24")}
	h.setLinks(l.now, []link{{1, addrs}})
	l.run(time.Minute)
	for known, want := range []int{1, 1, 0} {
		b := query(larkHost, typeA, classIN)
		for _, a := range addrs[:known] {
			b.record(1, larkHost, typeA, classIN, 120, a.Addr().AsSlice())
		}
		l.ask("192.0.2.50:5353", b.b)
		if got := l.run(time.Minute); len(got) != want {
			t.Errorf("%d answers to who knows %d of two addresses, want %d", len(got), known, want)
		}
	}
}

// Where only the host's name is another's, the service keeps its own, and
// nothing that may be the other host's is taken back.
func TestATakenHostNameLeavesTheServicesAlone(t *testing.T) {
	l, h := settled(t)
	h.restart(l.now, 0)
	l.run(200 * time.Millisecond) // the first probe is out
	claim := newBuilder(0, flagResponse|flagAuthority)
	claim.record(1, larkHost, typeA, classIN|topBit, 120, []byte{192, 0, 2, 30})
	l.ask("192.0.2.30:5353", claim.b)
	got := l.run(time.Minute)
	if strings.Contains(show(got), " 0 ") || h.n != 1 || h.host != newName("runnel-5d2f8c1a90b3-2", "local") {
		t.Errorf("as %q at %q, sent\n%s", dots(h.instance), dots(h.host), show(got))
	}
	if !strings.Contains(got[len(got)-1].show(), "SRV 8610 runnel-5d2f8c1a90b3-2.local") {
		t.Errorf("announced\n%s", got[len(got)-1].show())
	}
}

// What may not go to one host any more, since another has used that up, goes
// to all.
func TestOneHostCannotUseUpTheAnswersOfAnother(t *testing.T) {
	l, _ := settled(t)
	answered := 0
	for range 20 {
		for range 50 {
			l.ask("192.0.2.66:5353", query(larkspur, typeSRV, classIN|topBit).b)
		}
		l.ask("192.0.2.50:5353", query(larkspur, typeTXT, classIN|topBit).b)
		for _, p := range l.run(time.Second) {
			if (p.to == group || p.to.Addr() == netip.MustParseAddr("192.0.2.50")) && strings.Contains(p.show(), "TXT") {
				answered++
				break
			}
		}
	}
	if answered < 19 {
		t.Errorf("%d of 20 questions answered within a second", answered)
	}
}

// A probe soon after an answer is told of every record, as soon as a quarter
// of a second is over (section 6).
func TestAProbeAfterAnAnswerIsToldAll(t *testing.T) {
	l, _ := settled(t)
	l.ask("192.0.2.50:5353", query(larkspur, typeSRV, classIN).b)
	l.run(100 * time.Millisecond)
	probe := query(larkspur, typeANY, classIN)
	probe.record(2, larkspur, typeSRV, classIN, 120, append([]byte{0, 0, 0, 0, 0xff, 0xff}, newName("aster", "local")...))
	asked := l.now
	l.ask("192.0.2.30:5353", probe.b)
	got := l.run(time.Minute)
	if s := show(got); !strings.Contains(s, "SRV 8610") || !strings.Contains(s, "TXT") {
		t.Fatalf("sent\n%s", s)
	}
	if d := got[len(got)-1].at.Sub(asked); d > 250*time.Millisecond {
		t.Errorf("after %v", d)
	}

	// Also where the two were last told at different times.
	l.ask("192.0.2.50:5353", query(larkspur, typeTXT, classIN).b)
	l.run(200 * time.Millisecond)
	l.ask("192.0.2.50:5353", query(larkspur, typeSRV, classIN).b)
	l.run(10 * time.Millisecond)
	l.ask("192.0.2.30:5353", probe.b)
	if s := show(l.run(250 * time.Millisecond)); !strings.Contains(s, "SRV 8610") || !strings.Contains(s, "TXT") {
		t.Errorf("sent\n%s", s)
	}
}

// A query sent to this machine alone is answered so (section 5.5), one with
// several questions waits a little (section 6.3), and what another host just
// said for both is not said again (section 7.4).
func TestTheSmallRulesOfAnswering(t *testing.T) {
	l, h := settled(t)
	l.ask("192.0.2.50:5353", query(larkspur, typeANY, classIN).b)
	l.run(2 * time.Second)
	from := netip.MustParseAddrPort("192.0.2.50:5353")
	h.receive(l.now, 1, from, false, query(larkspur, typeSRV, classIN).b)
	if got := l.run(time.Minute); len(got) != 1 || got[0].to != from {
		t.Errorf("to a direct query\n%s", show(got))
	}

	b := query(larkspur, typeSRV, classIN)
	b.question(query(newName("aster", "local"), typeA, classIN).b[headerSize:])
	asked := l.now
	l.ask("192.0.2.50:5353", b.b)
	if got := l.run(time.Minute); len(got) != 1 || got[0].at.Sub(asked) < 20*time.Millisecond || got[0].at.Sub(asked) > 120*time.Millisecond {
		t.Errorf("to two questions\n%s", show(got))
	}

	l.ask("192.0.2.50:5353", query(types, typePTR, classIN).b)
	other := newBuilder(0, flagResponse|flagAuthority)
	other.record(1, types, typePTR, classIN, 4500, []byte(service))
	l.ask("192.0.2.30:5353", other.b)
	if got := l.run(time.Minute); len(got) != 0 {
		t.Errorf("after another host's answer\n%s", show(got))
	}
}
