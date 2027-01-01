// SPDX-License-Identifier: GPL-3.0-or-later

package discover

import (
	"bytes"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func anyName([]byte) bool { return true }

func TestCompressedNamesAreReadInFull(t *testing.T) {
	// _runnel._tcp.local PTR Larkspur._runnel._tcp.local, as other
	// responders write it: with the second name pointing to the first.
	b := []byte("\x00\x00\x84\x00\x00\x00\x00\x01\x00\x00\x00\x00" +
		"\x07_Runnel\x04_tcp\x05local\x00\x00\x0c\x80\x01\x00\x00\x11\x94\x00\x0b\x08Larkspur\xc0\x0c")
	m, err := parse(b, anyName)
	if err != nil {
		t.Fatal(err)
	}
	r := m.answers[0]
	if r.name != newName("_runnel", "_tcp", "local") || r.class != classIN || r.ttl != 4500 ||
		name(r.data) != newName("Larkspur", "_Runnel", "_tcp", "local") {
		t.Errorf("read %+v", r)
	}
}

func TestMalformedMessagesAreRefused(t *testing.T) {
	head := func(counts string) string { return "\x00\x00\x00\x00" + counts }
	const question, answer = "\x00\x01\x00\x00\x00\x00\x00\x00", "\x00\x00\x00\x01\x00\x00\x00\x00"
	for _, c := range []struct{ name, b string }{
		{"nothing", ""},
		{"half a header", "\x00\x00\x00\x00\x00\x01"},
		{"a question that is not there", head(question)},
		{"a name without an end", head(question) + "\x05local"},
		{"a label past the end", head(question) + "\x3flocal\x00\x00\x01\x00\x01"},
		{"a question cut short", head(question) + "\x05local\x00\x00\x01"},
		{"a pointer to itself", head(question) + "\xc0\x0c\x00\x01\x00\x01"},
		{"a pointer ahead", head(question) + "\xc0\x0e\x05local\x00\x00\x01\x00\x01"},
		{"a pointer into the header", head(question) + "\xc0\x02\x00\x01\x00\x01"},
		{"a pointer cut short", head(question) + "\xc0"},
		{"two names that point to each other", head("\x00\x02\x00\x00\x00\x00\x00\x00") +
			"\x01a\xc0\x14\x00\x01\x00\x01\x01b\xc0\x0c\x00\x01\x00\x01"},
		{"an unknown kind of label", head(question) + "\x41a\x00\x00\x01\x00\x01"},
		{"a name that is too long", head(question) + strings.Repeat("\x3f"+strings.Repeat("a", 63), 4) + "\x00\x00\x01\x00\x01"},
		{"data past the end", head(answer) + "\x01a\x00\x00\x10\x00\x01\x00\x00\x00\x00\x00\x09a"},
		{"an SRV record without a name", head(answer) + "\x01a\x00\x00\x21\x00\x01\x00\x00\x00\x00\x00\x04aaaa"},
		{"a name longer than its data", head(answer) + "\x01a\x00\x00\x0c\x00\x01\x00\x00\x00\x00\x00\x02\x05local\x00"},
		{"more than fits", head(question) + "\x00\x00\x01\x00\x01" + strings.Repeat("\x00", maxPacket)},
	} {
		if _, err := parse([]byte(c.b), anyName); err == nil {
			t.Errorf("%s was read", c.name)
		}
	}
}

// The longest name is 255 bytes and the zero at its end.
func TestTheLongestNameIsRead(t *testing.T) {
	long := strings.Repeat("\x3f"+strings.Repeat("a", 63), 3) + "\x3e" + strings.Repeat("a", 62)
	for _, c := range []struct {
		n  string
		ok bool
	}{{long + "\x00", true}, {long[:192] + "\x3f" + strings.Repeat("a", 63) + "\x00", false}} {
		b := newBuilder(0, 0)
		b.question(append([]byte(c.n), 0, 1, 0, 1))
		if _, err := parse(b.b, anyName); (err == nil) != c.ok {
			t.Errorf("a name of %d bytes: %v", len(c.n), err)
		}
	}
}

// A packet full of names that lead through pointers keeps little, and the
// pointers of one name are few.
func TestABigMessageCostsLittle(t *testing.T) {
	b := newBuilder(0, 0)
	b.question(append([]byte(strings.Repeat("\x01a", 100)+"\x00"), 0, 1, 0, 1))
	at := headerSize
	for range maxJumps {
		next := len(b.b)
		b.question([]byte{0xc0 | byte(at>>8), byte(at), 0, 1, 0, 1})
		at = next
	}
	over := newBuilder(0, 0)
	over.b = bytes.Clone(b.b)
	over.question([]byte{0xc0 | byte(at>>8), byte(at), 0, 1, 0, 1})
	if _, err := parse(over.b, anyName); err == nil {
		t.Error("a name through more pointers was read")
	}
	for len(b.b) < maxPacket-6 {
		b.question([]byte{0xc0 | byte(at>>8), byte(at - 6), 0, 1, 0, 1})
	}
	m, err := parse(b.b, anyName)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.questions) != maxKept {
		t.Errorf("%d questions kept, want %d", len(m.questions), maxKept)
	}
	if n := testing.AllocsPerRun(10, func() { parse(b.b, func([]byte) bool { return false }) }); n > 2 {
		t.Errorf("%v allocations for a message about others", n)
	}
}

func fuzzSeeds(f *testing.F) {
	f.Helper()
	l := &lan{t: &testing.T{}, now: start}
	h := l.add("Larkspur", "192.0.2.10", larkID)
	l.run(time.Minute)
	for _, p := range l.packets {
		f.Add(p.raw)
	}
	for _, n := range []name{service, types, larkspur, larkHost} {
		for _, class := range []uint16{classIN, classIN | topBit} {
			b := query(n, typeANY, class)
			b.record(1, service, typePTR, classIN, 4500, []byte(h.instance))
			b.record(2, larkspur, typeTXT, classIN, 4500, []byte{0})
			f.Add(b.b)
		}
	}
	f.Add([]byte("\x00\x00\x84\x00\x00\x00\x00\x01\x00\x00\x00\x00" +
		"\x07_Runnel\x04_tcp\x05local\x00\x00\x0c\x80\x01\x00\x00\x11\x94\x00\x0b\x08Larkspur\xc0\x0c"))
}

// FuzzParse checks that no message breaks the reading, and that what is read
// is a set of whole names.
func FuzzParse(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		before := bytes.Clone(b)
		m, err := parse(b, anyName)
		if !bytes.Equal(b, before) {
			t.Fatal("the packet was changed")
		}
		if err != nil {
			return
		}
		if len(m.questions) > maxKept || len(m.answers) > maxKept || len(m.proposed) > maxKept {
			t.Fatalf("kept too much: %+v", m)
		}
		for _, q := range m.questions {
			whole(t, q.name)
		}
		for _, r := range append(m.answers, m.proposed...) {
			whole(t, r.name)
			if r.typ == typePTR {
				whole(t, name(r.data))
			}
		}
	})
}

func whole(t *testing.T, n name) {
	t.Helper()
	read, next, err := readName([]byte(n), 0, nil)
	if err != nil || next != len(n) || name(read) != n || len(n) > maxName {
		t.Fatalf("%q is not a whole name", n)
	}
}

// FuzzReceive gives the whole responder a packet, in each state and from
// near and far, and checks what it sends: messages that parse, on time, and
// never a unicast answer to an address that is not on the network.
func FuzzReceive(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, age := range []time.Duration{0, 200 * time.Millisecond, 5 * time.Second} {
			for _, from := range []string{"192.0.2.50:5353", "192.0.2.50:40000", "198.51.100.7:5353", "198.51.100.7:40000"} {
				l := newLAN(t)
				h := l.add("Larkspur", "192.0.2.10", larkID)
				l.run(age)
				first := len(l.packets)
				h.receive(l.now, 1, netip.MustParseAddrPort(from), true, b)
				h.receive(l.now, 1, netip.MustParseAddrPort(from), false, b)
				l.run(10 * time.Second)
				sent := l.packets[first:]
				if len(sent) > 12 {
					t.Fatalf("%d packets for one", len(sent))
				}
				for _, p := range sent {
					if p.to != group && p.to.String()[:8] != "192.0.2." {
						t.Fatalf("sent to %v", p.to)
					}
				}
				if !h.links[0].claimed {
					t.Fatal("one packet took the name away")
				}
			}
		}
	})
}
