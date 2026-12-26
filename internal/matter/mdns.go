package matter

import (
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Being found: the controller answers questions on the local network about who offers
// Matter (multicast DNS, RFC 6762 and 6763).

const (
	dnsA    = 1
	dnsPTR  = 12
	dnsTXT  = 16
	dnsAAAA = 28
	dnsSRV  = 33
	dnsAny  = 255

	dnsTTL   = 120
	dnsLong  = 4500
	dnsLimit = 1200 // of a packet
	dnsPort  = 5353
	dnsFresh = 0x8000 // of the class: forget what you knew; in a question: answer only me
)

// service is one thing to announce.
type service struct {
	kind  string // "_matter._tcp"
	name  string
	under []string // names under which it is found too
	text  []string
}

func ownTimingText() []string {
	return []string{fmt.Sprintf("SII=%d", idleInterval/time.Millisecond), fmt.Sprintf("SAI=%d", activeInterval/time.Millisecond), "T=0"}
}

// service announces that the controller waits for a new app.
func (p pairing) service(n *Node) service {
	mode := 1
	if !p.own {
		mode = 2
	}
	return service{kind: "_matterc._udp", name: p.id,
		under: []string{fmt.Sprintf("_S%d", p.discr>>8), fmt.Sprintf("_L%d", p.discr), fmt.Sprintf("_V%d", n.cfg.Vendor),
			fmt.Sprintf("_T%d", typeAggregator), "_CM"},
		text: append(ownTimingText(), fmt.Sprintf("VP=%d+%d", n.cfg.Vendor, n.cfg.Product), fmt.Sprintf("CM=%d", mode),
			fmt.Sprintf("DT=%d", typeAggregator), "DN="+short(n.cfg.Name, 32), fmt.Sprintf("D=%d", p.discr), "PH=33", "PI=")}
}

type record struct {
	name  string
	kind  uint16
	fresh bool // only we have this record
	data  []byte
	names []string // names inside the data of a PTR or SRV record
}

const local = ".local"

func (s service) records(host string, port int) (rs []record) {
	kind, full := s.kind+local, s.name+"."+s.kind+local
	rs = append(rs, record{name: kind, kind: dnsPTR, names: []string{full}})
	for _, u := range s.under {
		rs = append(rs, record{name: u + "._sub." + kind, kind: dnsPTR, names: []string{full}})
	}
	srv := binary.BigEndian.AppendUint16([]byte{0, 0, 0, 0}, uint16(port))
	var txt []byte
	for _, t := range s.text {
		txt = append(append(txt, byte(len(t))), t...)
	}
	return append(rs, record{name: full, kind: dnsSRV, fresh: true, data: srv, names: []string{host + local}},
		record{name: full, kind: dnsTXT, fresh: true, data: txt})
}

// mdns answers on every interface.
type mdns struct {
	port int

	mu       sync.Mutex
	host     string
	services []service
	links    map[string]*link
	quit     chan struct{}
	done     sync.WaitGroup
}

// link is one interface, with a socket for IPv4 and one for IPv6.
type link struct {
	ifc    net.Interface
	v4, v6 []netip.Addr
	conns  []*net.UDPConn
	groups []*net.UDPAddr
}

func startMDNS(port int) (*mdns, error) {
	m := &mdns{port: port, links: map[string]*link{}, quit: make(chan struct{})}
	m.look()
	if len(m.links) == 0 {
		log.Printf("matter: no network yet")
	}
	m.done.Add(1)
	go func() { // networks come and go
		defer m.done.Done()
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				m.look()
			case <-m.quit:
				return
			}
		}
	}()
	return m, nil
}

func addresses(i net.Interface) (v4, v6 []netip.Addr) {
	all, _ := i.Addrs()
	for _, a := range all {
		p, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		if ip := p.Addr().Unmap(); ip.Is4() {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
	}
	return v4, v6
}

// look opens and closes sockets as interfaces and addresses change.
func (m *mdns) look() {
	ifs, err := net.Interfaces()
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		v4, v6 := addresses(i)
		if len(v4)+len(v6) == 0 {
			continue
		}
		seen[i.Name] = true
		if old := m.links[i.Name]; old != nil {
			if old.ifc.Index == i.Index && slices.Equal(old.v4, v4) && slices.Equal(old.v6, v6) {
				continue
			}
			old.close()
		}
		l := &link{ifc: i, v4: v4, v6: v6}
		if len(v4) > 0 {
			l.open("udp4", &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: dnsPort})
		}
		if len(v6) > 0 {
			l.open("udp6", &net.UDPAddr{IP: net.ParseIP("ff02::fb"), Port: dnsPort, Zone: i.Name})
		}
		m.links[i.Name] = l
		for j := range l.conns {
			m.done.Add(1)
			go m.listen(l, l.conns[j])
		}
		m.shout(l, m.services, dnsTTL)
	}
	for name, l := range m.links {
		if !seen[name] {
			l.close()
			delete(m.links, name)
		}
	}
}

func (l *link) open(network string, group *net.UDPAddr) {
	c, err := net.ListenMulticastUDP(network, &l.ifc, group)
	if err != nil {
		return
	}
	multicastOptions(c, network == "udp6")
	l.conns, l.groups = append(l.conns, c), append(l.groups, group)
}

func (l *link) close() {
	for _, c := range l.conns {
		c.Close()
	}
}

// set replaces what is announced.
func (m *mdns) set(host string, all []service) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var gone []service
	for _, s := range m.services {
		if !slices.ContainsFunc(all, func(o service) bool { return o.kind == s.kind && o.name == s.name }) {
			gone = append(gone, s)
		}
	}
	m.host, m.services = host, all
	for _, l := range m.links {
		if len(gone) > 0 {
			m.shout(l, gone, 0)
		}
		m.shout(l, all, dnsTTL)
	}
	if len(all) > 0 {
		time.AfterFunc(time.Second, func() { // once more, it may have got lost
			m.mu.Lock()
			defer m.mu.Unlock()
			for _, l := range m.links {
				m.shout(l, m.services, dnsTTL)
			}
		})
	}
}

func (m *mdns) close() {
	m.set(m.host, nil)
	close(m.quit)
	m.mu.Lock()
	for _, l := range m.links {
		l.close()
	}
	m.links = nil
	m.mu.Unlock()
	m.done.Wait()
}

func (m *mdns) hostRecords(l *link) (rs []record) {
	for _, a := range l.v6 {
		rs = append(rs, record{name: m.host + local, kind: dnsAAAA, fresh: true, data: a.AsSlice()})
	}
	for _, a := range l.v4 {
		rs = append(rs, record{name: m.host + local, kind: dnsA, fresh: true, data: a.AsSlice()})
	}
	return rs
}

// shout sends records without being asked.
func (m *mdns) shout(l *link, all []service, ttl uint32) {
	if len(all) == 0 {
		return
	}
	var rs []record
	for _, s := range all {
		rs = append(rs, s.records(m.host, m.port)...)
	}
	if ttl > 0 {
		rs = append(rs, m.hostRecords(l)...)
	}
	for _, p := range packets(0, rs, nil, ttl) {
		for i, c := range l.conns {
			c.WriteToUDP(p, l.groups[i])
		}
	}
}

func (m *mdns) listen(l *link, c *net.UDPConn) {
	defer m.done.Done()
	buf := make([]byte, 9000)
	for {
		n, from, err := c.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		q, id, good := parseQuestions(buf[:n])
		if !good {
			continue
		}
		m.mu.Lock()
		if m.links != nil {
			m.answer(l, c, from, q, id)
		}
		m.mu.Unlock()
	}
}

type question struct {
	name   string
	kind   uint16
	direct bool
}

func (m *mdns) answer(l *link, c *net.UDPConn, from netip.AddrPort, qs []question, id uint16) {
	var all, found, more []record
	for _, s := range m.services {
		all = append(all, s.records(m.host, m.port)...)
	}
	if len(all) == 0 {
		return
	}
	hosts := m.hostRecords(l)
	all = append(all, hosts...)
	has := func(rs []record, r record) bool {
		return slices.ContainsFunc(rs, func(o record) bool {
			return o.kind == r.kind && o.name == r.name && slices.Equal(o.data, r.data) && slices.Equal(o.names, r.names)
		})
	}
	direct := len(qs) > 0
	for _, q := range qs {
		direct = direct && q.direct
		for _, r := range all {
			if strings.EqualFold(r.name, q.name) && (q.kind == r.kind || q.kind == dnsAny) && !has(found, r) {
				found = append(found, r)
			}
		}
	}
	if len(found) == 0 {
		return
	}
	// what will be asked next
	for i := 0; i < len(found)+len(more); i++ {
		r := append(found[:len(found):len(found)], more...)[i]
		for _, name := range r.names {
			for _, o := range all {
				if o.name == name && o.kind != dnsPTR && !has(found, o) && !has(more, o) {
					more = append(more, o)
				}
			}
		}
	}
	old := from.Port() != dnsPort // not a multicast resolver: it wants its number back
	if !old {
		id = 0
	}
	for _, p := range packets(id, found, more, dnsTTL) {
		if direct || old {
			c.WriteToUDPAddrPort(p, from)
		}
		if !direct && !old {
			for i, o := range l.conns {
				if o == c {
					c.WriteToUDP(p, l.groups[i])
				}
			}
		}
	}
}

// packets writes answers, in as many packets as it takes.
func packets(id uint16, answers, more []record, ttl uint32) (all [][]byte) {
	var b []byte
	var known map[string]int
	var counts [2]uint16
	start := func() {
		b = binary.BigEndian.AppendUint16(nil, id)
		b = append(b, 0x84, 0, 0, 0, 0, 0, 0, 0, 0, 0)
		known, counts = map[string]int{}, [2]uint16{}
	}
	finish := func() {
		if counts[0]+counts[1] > 0 {
			binary.BigEndian.PutUint16(b[6:], counts[0])
			binary.BigEndian.PutUint16(b[10:], counts[1])
			all = append(all, b)
		}
	}
	name := func(s string) {
		for s != "" {
			if at, ok := known[s]; ok {
				b = binary.BigEndian.AppendUint16(b, 0xC000|uint16(at))
				return
			}
			if len(b) < 0x4000 {
				known[s] = len(b)
			}
			label, rest, _ := strings.Cut(s, ".")
			b = append(append(b, byte(len(label))), label...)
			s = rest
		}
		b = append(b, 0)
	}
	put := func(r record) {
		name(r.name)
		b = binary.BigEndian.AppendUint16(b, r.kind)
		class := uint16(1)
		if r.fresh && ttl > 0 {
			class |= dnsFresh
		}
		b = binary.BigEndian.AppendUint16(b, class)
		t := ttl
		if t > 0 && (r.kind == dnsPTR || r.kind == dnsTXT) {
			t = dnsLong
		}
		b = binary.BigEndian.AppendUint32(b, t)
		at := len(b)
		b = append(append(b, 0, 0), r.data...)
		for _, n := range r.names {
			name(n)
		}
		binary.BigEndian.PutUint16(b[at:], uint16(len(b)-at-2))
	}
	start()
	for part, rs := range [][]record{answers, more} {
		for _, r := range rs {
			size, was := len(b), known
			known = make(map[string]int, len(was))
			for k, v := range was {
				known[k] = v
			}
			put(r)
			if len(b) > dnsLimit && counts[0]+counts[1] > 0 {
				b, known = b[:size], was
				finish()
				start()
				put(r)
			}
			counts[part]++
		}
	}
	finish()
	return all
}

// parseQuestions reads a query. Answers of others are not interesting.
func parseQuestions(p []byte) (qs []question, id uint16, good bool) {
	if len(p) < 12 || p[2]&0xF8 != 0 {
		return nil, 0, false
	}
	at := 12
	for range binary.BigEndian.Uint16(p[4:]) {
		name, next, ok := parseName(p, at)
		if !ok || next+4 > len(p) || len(qs) >= 64 {
			return nil, 0, false
		}
		class := binary.BigEndian.Uint16(p[next+2:])
		qs = append(qs, question{name, binary.BigEndian.Uint16(p[next:]), class&dnsFresh != 0})
		at = next + 4
	}
	return qs, binary.BigEndian.Uint16(p), true
}

func parseName(p []byte, at int) (name string, next int, ok bool) {
	var parts []string
	for jumps := 0; ; {
		if at >= len(p) || len(parts) > 32 {
			return "", 0, false
		}
		n := int(p[at])
		switch {
		case n == 0:
			if next == 0 {
				next = at + 1
			}
			return strings.Join(parts, "."), next, true
		case n >= 0xC0:
			if at+2 > len(p) || jumps > 8 {
				return "", 0, false
			}
			if next == 0 {
				next = at + 2
			}
			jumps++
			at = int(binary.BigEndian.Uint16(p[at:]) & 0x3FFF)
		case n > 63 || at+1+n > len(p):
			return "", 0, false
		default:
			parts = append(parts, string(p[at+1:at+1+n]))
			at += 1 + n
		}
	}
}
