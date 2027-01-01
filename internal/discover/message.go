// SPDX-License-Identifier: GPL-3.0-or-later

package discover

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// The record types the responder has or reads (RFC 1035, RFC 2782,
// RFC 4034).
const (
	typeA    = 1
	typePTR  = 12
	typeTXT  = 16
	typeSRV  = 33
	typeNSEC = 47
	typeANY  = 255
)

const (
	classIN  = 1
	classANY = 255
	// topBit asks for a unicast answer in a question's class, and says that
	// a record replaces what caches hold in a record's (RFC 6762, sections
	// 5.4 and 10.2).
	topBit = 0x8000
)

const (
	flagResponse  = 0x8000
	flagAuthority = 0x0400
	flagTruncated = 0x0200
	maskOpcode    = 0x7800
	maskRcode     = 0x000f
)

const (
	headerSize = 12
	// maxPacket is the longest message that is read. Multicast DNS allows
	// 9,000 bytes with the IP and UDP headers (RFC 6762, section 17).
	maxPacket = 9000
	// maxName is the longest name, as it is written in a message: 255 bytes
	// and the zero at its end (RFC 6762, appendix C).
	maxName = 256
	// maxJumps bounds the compression pointers followed in one name, and so
	// what a packet full of them costs. A name in this protocol has a handful
	// of labels, and an honest one needs fewer pointers than labels.
	maxJumps = 16
	// maxKept bounds the questions, and the records, kept from one message.
	// Only those about the responder's own names are kept at all.
	maxKept = 64
)

var errMessage = errors.New("discover: malformed message")

// name is a domain name as it is written in a message without compression:
// each label after its length, and a zero at the end. Labels may hold dots,
// so a name is never joined into a string with dots.
type name string

// newName makes a name of labels, each of 1 to 63 bytes.
func newName(labels ...string) name {
	var b []byte
	for _, l := range labels {
		b = append(append(b, byte(len(l))), l...)
	}
	return name(append(b, 0))
}

// key is the name in lower case, for ASCII letters only, which is how names
// are compared (RFC 6762, section 16).
func (n name) key() name {
	b := []byte(n)
	lower(b)
	return name(b)
}

// lower turns ASCII capitals into small letters. A label's length is below
// 64, and so is never taken for a letter.
func lower(b []byte) {
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
}

type question struct {
	name    name // as key gives it
	raw     []byte
	typ     uint16
	class   uint16
	unicast bool
}

type record struct {
	name  name // as key gives it
	typ   uint16
	class uint16
	ttl   uint32
	// data is the record's data, with any name in it written out in full.
	data []byte
}

// message is what the responder reads of a message: the questions and the
// records about its own names.
type message struct {
	id        uint16
	response  bool
	truncated bool
	// asked is how many questions the message has, about its names or not.
	asked     int
	questions []question
	// answers are the known answers of a query, or every record of a
	// response.
	answers []record
	// proposed are the records another host would like to have, in a probe.
	proposed []record
}

// parse reads a message that anyone on the network may have written. It
// reads at most the message's own bytes, whatever the counts in its header
// say, and keeps only what ours says is about the responder.
func parse(packet []byte, ours func(key []byte) bool) (message, error) {
	var m message
	if len(packet) < headerSize || len(packet) > maxPacket {
		return m, errMessage
	}
	flags := binary.BigEndian.Uint16(packet[2:])
	// Anything else is from another protocol, and is ignored (RFC 6762,
	// sections 18.3 and 18.11).
	if flags&maskOpcode != 0 || flags&maskRcode != 0 {
		return m, errMessage
	}
	m.id = binary.BigEndian.Uint16(packet)
	m.response = flags&flagResponse != 0
	m.truncated = flags&flagTruncated != 0
	var counts [4]int
	for i := range counts {
		counts[i] = int(binary.BigEndian.Uint16(packet[4+2*i:]))
	}
	m.asked = counts[0]

	var buf [maxName]byte
	off := headerSize
	for range counts[0] {
		start := off
		n, next, err := readName(packet, off, buf[:0])
		if err != nil {
			return m, err
		}
		if len(packet)-next < 4 {
			return m, errMessage
		}
		raw := n
		typ, class := binary.BigEndian.Uint16(packet[next:]), binary.BigEndian.Uint16(packet[next+2:])
		off = next + 4
		if len(m.questions) == maxKept || m.response {
			continue
		}
		q := question{typ: typ, class: class &^ topBit, unicast: class&topBit != 0}
		lower(raw)
		if ours(raw) {
			q.name = name(raw)
			// The question as it was asked, for an answer that repeats it.
			q.raw, _, _ = readName(packet, start, nil)
			q.raw = binary.BigEndian.AppendUint16(q.raw, typ)
			q.raw = binary.BigEndian.AppendUint16(q.raw, class&^topBit)
			m.questions = append(m.questions, q)
		}
	}
	for section := 1; section < 4; section++ {
		for range counts[section] {
			n, next, err := readName(packet, off, buf[:0])
			if err != nil {
				return m, err
			}
			if len(packet)-next < 10 {
				return m, errMessage
			}
			r := record{
				typ:   binary.BigEndian.Uint16(packet[next:]),
				class: binary.BigEndian.Uint16(packet[next+2:]) &^ topBit,
				ttl:   binary.BigEndian.Uint32(packet[next+4:]),
			}
			size := int(binary.BigEndian.Uint16(packet[next+8:]))
			data := next + 10
			if len(packet)-data < size {
				return m, errMessage
			}
			off = data + size
			list := &m.answers
			switch {
			case m.response:
			case section == 2:
				list = &m.proposed
			case section == 3:
				continue // nothing of a query's additional records is used
			}
			if len(*list) == maxKept {
				continue
			}
			if lower(n); !ours(n) {
				continue
			}
			r.name = name(n)
			if r.data, err = readData(packet, data, size, r.typ); err != nil {
				if r.typ == typeNSEC {
					continue // the rest of the message counts (RFC 6762, section 6.1)
				}
				return m, err
			}
			*list = append(*list, r)
		}
	}
	return m, nil
}

// readName reads the name at off and appends it to dst, written out in
// full. next is where the message goes on after it. A compression pointer
// may only point to before the place the name is being read at, so the
// reading always ends.
func readName(packet []byte, off int, dst []byte) (n []byte, next int, err error) {
	low, jumps := off, 0
	for {
		if off >= len(packet) {
			return nil, 0, errMessage
		}
		c := int(packet[off])
		switch c & 0xc0 {
		case 0x00:
			if len(packet)-off < 1+c || len(dst)+1+c > maxName {
				return nil, 0, errMessage
			}
			dst = append(dst, packet[off:off+1+c]...)
			off += 1 + c
			if c == 0 {
				if jumps == 0 {
					next = off
				}
				return dst, next, nil
			}
		case 0xc0:
			if len(packet)-off < 2 {
				return nil, 0, errMessage
			}
			if jumps == 0 {
				next = off + 2
			}
			to := (c&0x3f)<<8 | int(packet[off+1])
			if jumps++; to >= low || to < headerSize || jumps > maxJumps {
				return nil, 0, errMessage
			}
			low, off = to, to
		default:
			return nil, 0, errMessage
		}
	}
}

// readData copies a record's data, and writes out the name in the types
// that the responder compares.
func readData(packet []byte, off, size int, typ uint16) ([]byte, error) {
	fixed := 0
	switch typ {
	case typePTR:
	case typeSRV:
		fixed = 6
	case typeNSEC:
		data, next, err := readName(packet, off, nil)
		if err != nil || next > off+size {
			return nil, errMessage
		}
		return append(data, packet[next:off+size]...), nil
	default:
		return bytes.Clone(packet[off : off+size]), nil
	}
	if size < fixed {
		return nil, errMessage
	}
	data, next, err := readName(packet, off+fixed, nil)
	if err != nil || next != off+size {
		return nil, errMessage
	}
	return append(bytes.Clone(packet[off:off+fixed]), data...), nil
}

// sameData reports whether two records of a type have the same data. Names
// are compared without regard to case.
func sameData(typ uint16, a, b []byte) bool {
	switch typ {
	case typePTR:
		return name(a).key() == name(b).key()
	case typeSRV:
		return len(a) > 6 && len(b) > 6 && bytes.Equal(a[:6], b[:6]) && name(a[6:]).key() == name(b[6:]).key()
	case typeNSEC:
		i, j := bytes.IndexByte(a, 0), bytes.IndexByte(b, 0) // where the name ends
		return i >= 0 && i == j && name(a[:i]).key() == name(b[:j]).key() && bytes.Equal(a[i:], b[j:])
	}
	return bytes.Equal(a, b)
}

// builder writes a message. Names are not compressed, as RFC 6762, section
// 18.14, advises: what the responder says fits in one packet without it,
// which a test checks.
type builder struct {
	b []byte
}

func newBuilder(id, flags uint16) *builder {
	b := make([]byte, headerSize, 1024)
	binary.BigEndian.PutUint16(b, id)
	binary.BigEndian.PutUint16(b[2:], flags)
	return &builder{b}
}

// count adds one to a section's count in the header: 0 is the questions, 1
// the answers, 2 the authority section and 3 the additional records.
func (b *builder) count(section int) {
	at := b.b[4+2*section:]
	binary.BigEndian.PutUint16(at, binary.BigEndian.Uint16(at)+1)
}

func (b *builder) question(raw []byte) {
	b.b = append(b.b, raw...)
	b.count(0)
}

func (b *builder) record(section int, n name, typ, class uint16, ttl uint32, data []byte) {
	b.b = append(b.b, n...)
	b.b = binary.BigEndian.AppendUint16(b.b, typ)
	b.b = binary.BigEndian.AppendUint16(b.b, class)
	b.b = binary.BigEndian.AppendUint32(b.b, ttl)
	b.b = binary.BigEndian.AppendUint16(b.b, uint16(len(data)))
	b.b = append(b.b, data...)
	b.count(section)
}
