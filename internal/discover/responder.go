// SPDX-License-Identifier: GPL-3.0-or-later

package discover

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// port is multicast DNS's, and group its IPv4 address (RFC 6762, section 3).
const port = 5353

var group = netip.AddrPortFrom(netip.AddrFrom4([4]byte{224, 0, 0, 251}), port)

// The timings of RFC 6762.
const (
	probeGap      = 250 * time.Millisecond // section 8.1
	probeCount    = 3
	announceGap   = time.Second // section 8.3
	announceCount = 2
	probeLost     = time.Second     // section 8.2: after losing to another prober
	probeSlow     = 5 * time.Second // section 8.1: once there were many conflicts
	manyConflicts = 15
	conflictsPast = time.Minute // without one, they are forgotten

	multicastGap = time.Second            // section 6: one record, on one link
	defendGap    = 250 * time.Millisecond // section 6: in answer to a probe

	ttlHost   = 120  // section 10: what names a host
	ttlOther  = 4500 // and everything else
	ttlLegacy = 10   // section 6.7
)

// Unicast answers go only to a source that is on the link, and no faster
// than this in all. An answer is longer than its question, so this is what
// keeps a forged source from being flooded: some 3 KB a second at most.
const (
	unicastRate  = 10 // a second
	unicastBurst = 20
)

// maxPending bounds the answers that wait for one querier. Those past it go
// to the whole link with what waits for that, and never get lost.
const maxPending = 64

// maxWait is how long a query whose known answers go on in more packets is
// waited for, however many come (RFC 6762, section 7.2, leaves that open).
const maxWait = 2 * time.Second

// link is a network interface to answer on, with its IPv4 addresses.
type link struct {
	index int
	addrs []netip.Prefix
}

func (l link) equal(o link) bool { return l.index == o.index && slices.Equal(l.addrs, o.addrs) }

// The records of the service, each a bit of a set.
const (
	recType   = iota // _services._dns-sd._udp.local PTR _runnel._tcp.local
	recPTR           // _runnel._tcp.local PTR <instance>
	recSRV           // <instance> SRV <port> <host>
	recTXT           // <instance> TXT name, version, id
	recAddr          // <host> A <the link's addresses>
	recNoInst        // <instance> has nothing but SRV and TXT
	recNoHost        // <host> has nothing but A
	recCount
)

type set uint8

func (s set) has(rec int) bool { return s&(1<<rec) != 0 }

const (
	all    set = 1<<recType | 1<<recPTR | 1<<recSRV | 1<<recTXT | 1<<recAddr
	shared set = 1<<recType | 1<<recPTR
	ofName set = 1<<recPTR | 1<<recSRV | 1<<recTXT
)

// linkState is how far the names are claimed on one link, since each link is
// a network of its own.
type linkState struct {
	link
	claimed bool      // the names are this server's here, and it answers
	told    bool      // others here know the names, also while they are claimed again
	since   time.Time // when it began to claim them
	steps   int       // probes sent, or announcements once claimed
	next    time.Time // when the next of those is due; zero when none is
	sent    [recCount]time.Time
}

// free is when all of a set of records may go to the link again.
func (s *linkState) free(recs set) time.Time {
	var at time.Time
	for rec := range recCount {
		if again := s.sent[rec].Add(multicastGap); recs.has(rec) && !s.sent[rec].IsZero() && at.Before(again) {
			at = again
		}
	}
	return at
}

// pending is an answer that waits for its delay.
type pending struct {
	link    int
	at      time.Time
	recs    set
	to      netip.AddrPort // zero for the group
	from    netip.Addr     // of a query whose known answers go on in the next packet
	partial bool
	last    time.Time // when such a query is answered, whatever still comes
	defend  bool      // tells a host that probes for a name that it is taken
}

// responder is the multicast DNS responder without its socket and its clock,
// so that tests can drive it. It is used by one goroutine.
type responder struct {
	send func(link int, to netip.AddrPort, packet []byte)
	// random gives a time below its argument.
	random func(time.Duration) time.Duration
	// renamed is told when another host has the name, and which one is used
	// instead.
	renamed func(instance string)
	// blocked is told when a name could not be claimed for a minute.
	blocked func()

	port    uint16
	label   string // the server's name, whole
	version string
	id      string

	n, hostN  int // above 1, added to the service's and the host's name, since others have the plain ones
	instance  name
	host      name
	keys      [4]name // as compared: the service types, the service, the instance, the host
	txt       []byte
	links     []*linkState
	pending   []pending
	conflicts int
	conflict  time.Time
	tokens    float64
	filled    time.Time
}

func newResponder(label string, port uint16, version, id string) *responder {
	r := &responder{port: port, label: label, version: version, id: id, n: 1, hostN: 1, tokens: unicastBurst}
	r.build()
	return r
}

// build makes the names and the text record.
func (r *responder) build() {
	oldInstance, oldHost := r.instance, r.host
	suffix, hostSuffix := "", ""
	if r.n > 1 {
		suffix = " (" + strconv.Itoa(r.n) + ")"
	}
	if r.hostN > 1 {
		hostSuffix = "-" + strconv.Itoa(r.hostN)
	}
	r.instance = newName(r.service(suffix), "_runnel", "_tcp", "local")
	// A host name of its own, and not the machine's, which another responder
	// on it may hold and probe for.
	id := strings.Map(func(c rune) rune {
		if 'a' <= c && c <= 'z' || '0' <= c && c <= '9' {
			return c
		}
		return -1
	}, strings.ToLower(r.id))
	r.host = newName("runnel-"+id[:min(len(id), 12)]+hostSuffix, "local")
	for _, s := range r.links {
		// What was sent under the old names says nothing of the new ones.
		if r.instance != oldInstance {
			s.sent[recPTR], s.sent[recSRV], s.sent[recTXT], s.sent[recNoInst] = time.Time{}, time.Time{}, time.Time{}, time.Time{}
		}
		if r.host != oldHost {
			s.sent[recSRV], s.sent[recAddr], s.sent[recNoHost] = time.Time{}, time.Time{}, time.Time{}
		}
	}
	r.keys = [4]name{newName("_services", "_dns-sd", "_udp", "local"), newName("_runnel", "_tcp", "local"), r.instance.key(), r.host.key()}
	r.txt = nil
	for _, kv := range []string{"name=" + r.label, "version=" + cut(r.version, 64), "id=" + r.id} {
		kv = cut(kv, 255)
		r.txt = append(append(r.txt, byte(len(kv))), kv...)
	}
}

// service is the instance's label: the server's name, cut to the 63 bytes of
// a label, without the control characters that RFC 6763, section 4.1.1,
// forbids, without U+FEFF, which RFC 6762, section 16, does, and precomposed.
func (r *responder) service(suffix string) string {
	s := strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f || c == 0xfeff {
			return -1
		}
		return c
	}, strings.ToValidUTF8(r.label, ""))
	if s = precomposed(strings.TrimSpace(s)); s == "" {
		s = "Runnel"
	}
	return cut(s, 63-len(suffix)) + suffix
}

// cut shortens s to at most n bytes, and never within a character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ours reports whether a name, in lower case, is one the responder has.
func (r *responder) ours(key []byte) bool {
	for _, k := range r.keys {
		if string(key) == string(k) {
			return true
		}
	}
	return false
}

// setName gives the service another name, which is claimed anew everywhere.
func (r *responder) setName(now time.Time, label string) {
	if label == r.label {
		return
	}
	r.goodbye(ofName, nil)
	r.label, r.n, r.hostN = label, 1, 1
	r.build()
	r.restart(now, 0)
}

// setLinks gives the links to answer on. One that is new, or whose addresses
// changed, claims the names again; the others go on.
func (r *responder) setLinks(now time.Time, links []link) {
	var next []*linkState
	for _, l := range links {
		i := slices.IndexFunc(r.links, func(s *linkState) bool { return s.equal(l) })
		if i >= 0 {
			next = append(next, r.links[i])
			continue
		}
		// Under other addresses the network is the same, and knows the names.
		old := r.link(l.index)
		s := &linkState{link: l, since: now, next: now.Add(r.random(probeGap))}
		if old != nil {
			s.told, s.sent = old.told, old.sent
		}
		next = append(next, s)
	}
	r.links = next
	r.pending = slices.DeleteFunc(r.pending, func(p pending) bool {
		s := r.link(p.link)
		return s == nil || !s.claimed
	})
}

func (r *responder) link(index int) *linkState {
	for _, s := range r.links {
		if s.index == index {
			return s
		}
	}
	return nil
}

// restart claims the names again on every link, after a wait.
func (r *responder) restart(now time.Time, wait time.Duration) {
	r.pending = nil
	for _, s := range r.links {
		since := s.since
		if s.claimed {
			since = now
		}
		*s = linkState{link: s.link, told: s.told, sent: s.sent, since: since, next: now.Add(wait + r.random(probeGap))}
	}
}

// tick does what is due, and returns when something is due next: the zero
// time when nothing is.
func (r *responder) tick(now time.Time) time.Time {
	for _, s := range r.links {
		if s.next.IsZero() || now.Before(s.next) {
			continue
		}
		if !s.claimed && !s.since.IsZero() && now.Sub(s.since) > time.Minute {
			s.since = time.Time{} // said once (section 9)
			if r.blocked != nil {
				r.blocked()
			}
		}
		switch {
		case !s.claimed && s.steps < probeCount:
			r.probe(s)
			s.steps++
			s.next = now.Add(probeGap)
		case !s.claimed:
			// No record goes to a link twice in a second, also when the names
			// are claimed again.
			if at := s.free(all); now.Before(at) {
				s.next = at
				continue
			}
			s.claimed, s.told, s.steps = true, true, 0
			fallthrough
		default:
			r.multicast(now, s, all, 1<<recNoHost, multicastGap)
			if s.steps++; s.steps < announceCount {
				s.next = now.Add(announceGap)
			} else {
				s.next = time.Time{}
			}
		}
	}
	r.flush(now)

	var next time.Time
	sooner := func(t time.Time) {
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	for _, s := range r.links {
		sooner(s.next)
	}
	for _, p := range r.pending {
		sooner(p.at)
	}
	return next
}

// flush sends the answers whose delay is over, those for one link together.
func (r *responder) flush(now time.Time) {
	groups, defends := make(map[int]set), make(map[int]set)
	r.pending = slices.DeleteFunc(r.pending, func(p pending) bool {
		if now.Before(p.at) {
			return false
		}
		switch {
		case p.defend:
			defends[p.link] |= p.recs
		case p.to.IsValid() && r.unicast(now, p.link, p.to, p.recs):
		default: // also what may not go to one host any more now
			groups[p.link] |= p.recs
		}
		return true
	})
	for index, recs := range defends {
		if s := r.link(index); s != nil && s.claimed {
			r.defend(now, s, recs)
		}
	}
	for index, recs := range groups {
		s := r.link(index)
		if s == nil || !s.claimed {
			continue
		}
		// A record goes to a link at most once a second. One that just went
		// waits, since whoever asks now may not have been there.
		var late set
		for rec := range recCount {
			if recs.has(rec) && now.Sub(s.sent[rec]) < multicastGap {
				late |= 1 << rec
			}
		}
		r.wait(pending{link: index, at: s.free(late), recs: late})
		recs &^= late
		r.multicast(now, s, recs, additional(recs), multicastGap)
	}
}

// defend tells a whole link of records, as soon as each was last told a
// quarter of a second ago.
func (r *responder) defend(now time.Time, s *linkState, recs set) {
	var late set
	var at time.Time
	for rec := range recCount {
		if again := s.sent[rec].Add(defendGap); recs.has(rec) && now.Before(again) {
			late |= 1 << rec
			if at.Before(again) {
				at = again
			}
		}
	}
	r.wait(pending{link: s.index, at: at, recs: late, defend: true})
	r.multicast(now, s, recs&^late, 0, defendGap)
}

// wait adds an answer that waits. What goes to a whole link waits together.
func (r *responder) wait(p pending) {
	if p.recs == 0 {
		return
	}
	if p.to.IsValid() || p.partial {
		if len(r.pending) < maxPending {
			r.pending = append(r.pending, p)
			return
		}
		p.to, p.partial = netip.AddrPort{}, false
	}
	for i := range r.pending {
		if o := &r.pending[i]; o.link == p.link && !o.to.IsValid() && !o.partial && o.defend == p.defend {
			o.recs |= p.recs
			if p.at.Before(o.at) {
				o.at = p.at
			}
			return
		}
	}
	r.pending = append(r.pending, p)
}

// receive takes a packet that came in on a link. multicast is whether it was
// sent to the group, and not to this machine alone. The packet is not kept.
func (r *responder) receive(now time.Time, index int, from netip.AddrPort, multicast bool, packet []byte) {
	s := r.link(index)
	if s == nil {
		return
	}
	near := slices.ContainsFunc(s.addrs, func(p netip.Prefix) bool { return p.Contains(from.Addr()) })
	if !multicast && !near {
		return // RFC 6762, sections 5.5 and 11
	}
	m, err := parse(packet, r.ours)
	if err != nil {
		return
	}
	switch {
	case !m.response:
		r.query(now, s, from, near, !multicast, m)
	case from.Port() == port && multicast:
		r.response(now, s, m)
	}
	// The responder asks for no unicast answers, so it takes none (section
	// 6), and a response from another port is not one (section 6 too).
}

// query answers a query, or settles who of two probing hosts goes on. near is
// whether it comes from an address of the link, and direct whether it was sent
// to this machine alone, which is then answered so too (section 5.5).
func (r *responder) query(now time.Time, s *linkState, from netip.AddrPort, near, direct bool, m message) {
	if len(m.proposed) > 0 && !s.claimed {
		if s.steps > 0 && r.loses(s, m.proposed) {
			s.steps, s.next = 0, now.Add(probeLost)
		}
		return
	}
	if !s.claimed {
		return
	}
	known := r.known(s, m.answers)
	if from.Port() != port {
		// A plain DNS resolver, which hears only what is sent to it.
		if near && len(m.questions) > 0 {
			r.legacy(now, s, from, m.id, m.questions[0], known)
		}
		return
	}
	if m.asked == 0 {
		// More known answers, after a query that said so (section 7.2).
		for i := range r.pending {
			if p := &r.pending[i]; p.partial && p.link == s.index && p.from == from.Addr() {
				p.recs &^= known
				if m.truncated {
					p.at = now.Add(400*time.Millisecond + r.random(100*time.Millisecond))
					if p.last.Before(p.at) {
						p.at = p.last
					}
				}
			}
		}
		return
	}
	var multi, uni set
	for _, q := range m.questions {
		recs := r.answers(q) &^ known
		if (q.unicast || direct) && near {
			uni |= recs
		} else {
			multi |= recs
		}
	}
	if len(m.proposed) > 0 {
		// Another host would like one of these names. It is told at once, in
		// a way that it hears however it shares the port (sections 8.1, 15.1).
		if uni != 0 {
			r.unicast(now, s.index, from, uni)
		}
		r.defend(now, s, (uni|multi)&^shared)
		return
	}
	// What was not multicast lately is multicast, so that every cache on the
	// link stays fresh (section 5.4).
	for rec := range recCount {
		if uni.has(rec) && now.Sub(s.sent[rec]) > time.Duration(r.ttl(rec))*time.Second/4 {
			uni &^= 1 << rec
			multi |= 1 << rec
		}
	}
	for _, p := range []pending{{recs: multi}, {recs: uni, to: from}} {
		p.link, p.from, p.partial, p.last = s.index, from.Addr(), m.truncated, now.Add(maxWait)
		switch {
		case m.truncated:
			p.at = now.Add(400*time.Millisecond + r.random(100*time.Millisecond))
		case p.recs&shared != 0 || m.asked > 1:
			p.at = now.Add(20*time.Millisecond + r.random(100*time.Millisecond)) // sections 6 and 6.3
		default:
			p.at = now
		}
		r.wait(p)
	}
}

// response looks for another host that has one of the names, and for one
// that says something else about a record that both have.
func (r *responder) response(now time.Time, s *linkState, m message) {
	var again set
	for _, a := range m.answers {
		rec, same := r.find(s, a)
		switch {
		case a.ttl == 0 && !same:
			// A record that goes is no conflict.
		case same:
			if s.claimed && a.ttl < r.ttl(rec)/2 {
				// Another host ends a record that this one still has, such as
				// the service's type (section 6.6).
				again |= 1 << rec
			} else if rec == recType && a.ttl >= r.ttl(rec) {
				// Another host just said it for both (section 7.4).
				for i := range r.pending {
					if p := &r.pending[i]; p.link == s.index && !p.to.IsValid() {
						p.recs &^= 1 << rec
					}
				}
			}
		case a.name == r.keys[0] || a.name == r.keys[1]:
			// Shared: everyone has their own.
		case !s.claimed:
			if s.steps == 0 {
				return // from before the first probe (section 8.1)
			}
			r.conflicted(now, s, a.name)
			return
		case rec >= 0:
			r.conflicted(now, s, "")
			return
		}
	}
	if again != 0 {
		r.wait(pending{link: s.index, at: now.Add(20*time.Millisecond + r.random(100*time.Millisecond)), recs: again})
	}
}

// find returns which of the responder's records a record is, by its name and
// type, or -1, and whether its data is the same.
func (r *responder) find(s *linkState, a record) (rec int, same bool) {
	rec = -1
	if a.class != classIN {
		return -1, false
	}
	switch {
	case a.name == r.keys[0] && a.typ == typePTR:
		rec = recType
	case a.name == r.keys[1] && a.typ == typePTR:
		rec = recPTR
	case a.name == r.keys[2] && a.typ == typeSRV:
		rec = recSRV
	case a.name == r.keys[2] && a.typ == typeTXT:
		rec = recTXT
	case a.name == r.keys[2] && a.typ == typeNSEC:
		rec = recNoInst
	case a.name == r.keys[3] && a.typ == typeNSEC:
		rec = recNoHost
	case a.name == r.keys[3] && a.typ == typeA:
		// An address of any link is this server's: two links can be one
		// network, where it hears itself.
		addr, ok := netip.AddrFromSlice(a.data)
		return recAddr, ok && slices.ContainsFunc(r.links, func(o *linkState) bool {
			return slices.ContainsFunc(o.addrs, func(p netip.Prefix) bool { return p.Addr() == addr })
		})
	default:
		return -1, false
	}
	return rec, sameData(a.typ, a.data, r.data(s, rec)[0])
}

// conflicted deals with another host that has one of the names. While
// probing, this server takes others. Later it first probes again, since the
// other host may do so too (section 9). taken is the name to give up, or "".
func (r *responder) conflicted(now time.Time, on *linkState, taken name) {
	if now.Sub(r.conflict) > conflictsPast {
		r.conflicts = 0
	}
	r.conflict = now
	r.conflicts++
	switch taken {
	case "":
	case r.keys[3]:
		// The service keeps its name. If the other host has that too, the
		// probing that follows finds it.
		r.hostN++
		r.build()
	default:
		// The networks that knew the old name are told that it goes, but for
		// this one, where it is the other host's.
		r.goodbye(ofName, on)
		r.n++
		r.build()
		if r.renamed != nil {
			r.renamed(r.service(" (" + strconv.Itoa(r.n) + ")"))
		}
	}
	wait := time.Duration(0)
	if r.conflicts >= manyConflicts {
		wait = probeSlow
	}
	r.restart(now, wait)
}

// loses reports whether another host that probes for the same names at the
// same time goes first: the one whose records are later in order (section
// 8.2).
func (r *responder) loses(s *linkState, theirs []record) bool {
	for _, c := range []struct {
		name name
		recs []int
	}{{r.keys[2], []int{recTXT, recSRV}}, {r.keys[3], []int{recAddr}}} {
		var mine, other []record
		own := true
		for _, t := range theirs {
			if t.name != c.name {
				continue
			}
			other = append(other, t)
			if _, same := r.find(s, t); !same {
				own = false
			}
		}
		if own {
			continue // none, or this server's own probe
		}
		for _, rec := range c.recs {
			for _, data := range r.data(s, rec) {
				mine = append(mine, record{typ: recTypes[rec], class: classIN, data: data})
			}
		}
		order := func(a, b record) int {
			return cmp.Or(cmp.Compare(a.class, b.class), cmp.Compare(a.typ, b.typ), bytes.Compare(a.data, b.data))
		}
		slices.SortFunc(mine, order)
		slices.SortFunc(other, order)
		if slices.CompareFunc(mine, other, order) < 0 {
			return true
		}
	}
	return false
}

// known is the set of records that a querier already has, with at least half
// of their time left (section 7.1).
func (r *responder) known(s *linkState, answers []record) set {
	var k set
	var addrs uint // those of the link that it has, each a bit
	for _, a := range answers {
		if rec, same := r.find(s, a); same && a.ttl >= r.ttl(rec)/2 {
			if rec != recAddr {
				k |= 1 << rec
				continue
			}
			for i, p := range s.addrs {
				if bytes.Equal(a.data, p.Addr().AsSlice()) {
					addrs |= 1 << i
				}
			}
		}
	}
	// A link's addresses are one set: some of them are not all.
	if addrs == 1<<len(s.addrs)-1 {
		k |= 1 << recAddr
	}
	return k
}

// answers is the set of records that answers a question.
func (r *responder) answers(q question) set {
	if q.class != classIN && q.class != classANY {
		return 0
	}
	any := q.typ == typeANY
	switch q.name {
	case r.keys[0]:
		if any || q.typ == typePTR {
			return 1 << recType
		}
	case r.keys[1]:
		if any || q.typ == typePTR {
			return 1 << recPTR
		}
	case r.keys[2]:
		switch {
		case any:
			return 1<<recSRV | 1<<recTXT
		case q.typ == typeSRV:
			return 1 << recSRV
		case q.typ == typeTXT:
			return 1 << recTXT
		}
		return 1 << recNoInst
	case r.keys[3]:
		if any || q.typ == typeA {
			return 1 << recAddr
		}
		return 1 << recNoHost
	}
	return 0
}

// additional is what a querier will ask for next (RFC 6763, section 12, and
// RFC 6762, section 6.2).
func additional(recs set) set {
	var add set
	if recs.has(recPTR) {
		add |= 1<<recSRV | 1<<recTXT | 1<<recAddr | 1<<recNoHost
	}
	if recs.has(recSRV) {
		add |= 1<<recAddr | 1<<recNoHost
	}
	if recs.has(recAddr) {
		add |= 1 << recNoHost
	}
	return add &^ recs
}

var recTypes = [recCount]uint16{typePTR, typePTR, typeSRV, typeTXT, typeA, typeNSEC, typeNSEC}

func (r *responder) ttl(rec int) uint32 {
	switch rec {
	case recType, recPTR, recTXT:
		return ttlOther
	}
	return ttlHost
}

func (r *responder) nameOf(rec int) name {
	switch rec {
	case recType:
		return r.keys[0]
	case recPTR:
		return r.keys[1]
	case recAddr, recNoHost:
		return r.host
	}
	return r.instance
}

// data is a record's data: one, or for the addresses as many as the link
// has.
func (r *responder) data(s *linkState, rec int) [][]byte {
	switch rec {
	case recType:
		return [][]byte{[]byte(r.keys[1])}
	case recPTR:
		return [][]byte{[]byte(r.instance)}
	case recSRV:
		return [][]byte{append([]byte{0, 0, 0, 0, byte(r.port >> 8), byte(r.port)}, r.host...)}
	case recTXT:
		return [][]byte{r.txt}
	case recAddr:
		var data [][]byte
		for _, p := range s.addrs {
			data = append(data, p.Addr().AsSlice())
		}
		return data
	case recNoInst:
		return [][]byte{noOther(r.instance, typeTXT, typeSRV)}
	}
	return [][]byte{noOther(r.host, typeA)}
}

// noOther is the data of an NSEC record in multicast DNS's short form: the
// name has these types, all below 256, and no other (section 6.1).
func noOther(n name, types ...int) []byte {
	var bits [32]byte
	last := 0
	for _, t := range types {
		bits[t/8] |= 0x80 >> (t % 8)
		last = max(last, t/8)
	}
	return append(append([]byte(n), 0, byte(last+1)), bits[:last+1]...)
}

// put adds the records of a set to a message.
func (r *responder) put(b *builder, s *linkState, section int, recs set, flush bool, ttl func(rec int) uint32) {
	for rec := range recCount {
		if !recs.has(rec) {
			continue
		}
		class := uint16(classIN)
		if flush && !shared.has(rec) {
			class |= topBit
		}
		for _, data := range r.data(s, rec) {
			b.record(section, r.nameOf(rec), recTypes[rec], class, ttl(rec), data)
		}
	}
}

// probe asks whether any host has the names, and says what this one would
// have (section 8.1). The answer is asked for by multicast, and not by
// unicast as the section advises: where another responder has the port too,
// a unicast answer may reach only that one (section 15.1).
func (r *responder) probe(s *linkState) {
	b := newBuilder(0, 0)
	for _, n := range []name{r.instance, r.host} {
		b.question(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte(n), typeANY), classIN))
	}
	r.put(b, s, 2, 1<<recSRV|1<<recTXT|1<<recAddr, false, r.ttl)
	r.send(s.index, group, b.b)
}

// multicast sends records to a link, but those that went there less than gap
// ago.
func (r *responder) multicast(now time.Time, s *linkState, recs, add set, gap time.Duration) {
	for rec := range recCount {
		if now.Sub(s.sent[rec]) < gap {
			recs &^= 1 << rec
		}
		if now.Sub(s.sent[rec]) < multicastGap {
			add &^= 1 << rec
		}
	}
	if recs == 0 {
		return
	}
	add &^= recs
	for rec := range recCount {
		if (recs | add).has(rec) {
			s.sent[rec] = now
		}
	}
	b := newBuilder(0, flagResponse|flagAuthority)
	r.put(b, s, 1, recs, true, r.ttl)
	r.put(b, s, 3, add, true, r.ttl)
	r.send(s.index, group, b.b)
}

// unicast sends records to one host that asked for them so, and reports
// whether it did.
func (r *responder) unicast(now time.Time, index int, to netip.AddrPort, recs set) bool {
	s := r.link(index)
	if s == nil || recs == 0 || !r.spend(now) {
		return false
	}
	b := newBuilder(0, flagResponse|flagAuthority)
	r.put(b, s, 1, recs, true, r.ttl)
	r.put(b, s, 3, additional(recs), true, r.ttl)
	r.send(index, to, b.b)
	return true
}

// legacy answers a plain DNS resolver (section 6.7): with the query's id and
// question, short times, and nothing that only multicast DNS knows.
func (r *responder) legacy(now time.Time, s *linkState, to netip.AddrPort, id uint16, q question, known set) {
	recs := r.answers(q) &^ known
	if recs == 0 || !r.spend(now) {
		return
	}
	b := newBuilder(id, flagResponse|flagAuthority)
	b.question(q.raw)
	short := func(int) uint32 { return ttlLegacy }
	r.put(b, s, 1, recs, false, short)
	r.put(b, s, 3, additional(recs)&^(1<<recNoHost), false, short)
	r.send(s.index, to, b.b)
}

// spend takes one unicast answer from what is allowed now.
func (r *responder) spend(now time.Time) bool {
	if !r.filled.IsZero() {
		r.tokens = min(unicastBurst, r.tokens+now.Sub(r.filled).Seconds()*unicastRate)
	}
	r.filled = now
	if r.tokens < 1 {
		return false
	}
	r.tokens--
	return true
}

// goodbye says on every link that knows them, but one, that records are gone
// (section 10.1). The service's type stays: another server may be there.
func (r *responder) goodbye(recs set, but *linkState) {
	for _, s := range r.links {
		if !s.told || s == but {
			continue
		}
		b := newBuilder(0, flagResponse|flagAuthority)
		r.put(b, s, 1, recs, true, func(int) uint32 { return 0 })
		r.send(s.index, group, b.b)
	}
}
