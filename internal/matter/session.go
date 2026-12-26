package matter

import (
	"crypto/aes"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	mrand "math/rand/v2"
	"net/netip"
	"time"
)

const (
	maxSessions = 24 // the one not used for longest is dropped
	maxTries    = 5  // how often a message is sent before giving up
	ackDelay    = 200 * time.Millisecond

	// how long the other side should wait before it repeats a message
	idleInterval   = 500 * time.Millisecond
	activeInterval = 300 * time.Millisecond
)

// session is a connection to an app or hub. Before there are keys, id is 0.
type session struct {
	id, peerID    uint16
	send, receive ccm
	challenge     []byte // signed along when the controller proves what it is
	counter       uint32
	got           window
	addr          netip.AddrPort
	used          time.Time
	idle, active  time.Duration // how quickly the other side answers

	fabric   *fabric // nil while pairing with the code
	node     uint64  // our number and theirs; 0 while pairing with the code
	peerNode uint64
	tags     []uint32 // groups the other side belongs to, for access
	ephem    uint64   // stands for the other side while there are no keys
	closed   bool
}

func (s *session) secure() bool { return s.id != 0 }

func random(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func newCounter() uint32 { return binary.LittleEndian.Uint32(random(4))>>4 + 1 }

func derive(secret, salt []byte, info string, n int) []byte {
	k, err := hkdf.Key(sha256.New, secret, salt, info, n)
	if err != nil {
		panic(err) // only for impossible lengths
	}
	return k
}

func sealer(key []byte) ccm {
	b, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	return ccm{b, tagSize}
}

// newSession makes the keys of a connection that the other side began.
func (n *Node) newSession(id, peerID uint16, secret, salt []byte, from *session, params Value) *session {
	k := derive(secret, salt, "SessionKeys", 48)
	s := &session{id: id, peerID: peerID, receive: sealer(k[:16]), send: sealer(k[16:32]), challenge: k[32:],
		counter: newCounter(), addr: from.addr, used: n.now()}
	s.timing(params)
	n.sessions[id] = s
	n.dropOldest()
	return s
}

// timing takes over what the other side says about itself.
func (s *session) timing(params Value) {
	s.idle, s.active = 500*time.Millisecond, 300*time.Millisecond
	if v, ok := params.Get(1).Uint(); ok && v <= 3600000 {
		s.idle = time.Duration(v) * time.Millisecond
	}
	if v, ok := params.Get(2).Uint(); ok && v <= 3600000 {
		s.active = time.Duration(v) * time.Millisecond
	}
}

// ownTiming tells the other side about us.
func ownTiming(w *Writer, t Tag) {
	w.Struct(t)
	w.Uint(1, uint64(idleInterval/time.Millisecond))
	w.Uint(2, uint64(activeInterval/time.Millisecond))
	w.Uint(3, 4000)
	w.Uint(4, dataModelRevision)
	w.Uint(5, interactionRevision)
	w.Uint(6, specVersion)
	w.Uint(7, 1)
	w.End()
}

func (n *Node) freeSessionID() uint16 {
	for {
		id := binary.LittleEndian.Uint16(random(2))
		if id != 0 && n.sessions[id] == nil && !n.reserved[id] {
			return id
		}
	}
}

func (n *Node) dropOldest() {
	if len(n.sessions) <= maxSessions {
		return
	}
	var old *session
	for _, s := range n.sessions {
		if old == nil || s.used.Before(old.used) {
			old = s
		}
	}
	n.closeSession(old, true)
}

// closeSession forgets a connection and everything that runs over it.
func (n *Node) closeSession(s *session, tell bool) {
	if s.closed {
		return
	}
	if tell && s.secure() {
		n.newExchange(s, nil).sendOnce(protoSecure, opStatus, statusReport(statusOK, secureClose))
	}
	s.closed = true
	for k, x := range n.exchanges {
		if k.s == s {
			x.close()
		}
	}
	n.dropSubscriptions(func(sub *subscription) bool { return sub.s == s })
	delete(n.sessions, s.id)
	delete(n.plain, s.ephem)
}

type exchangeKey struct {
	s    *session
	id   uint16
	mine bool // we began it
}

// exchange is one conversation: a question with its answers.
type exchange struct {
	n      *Node
	key    exchangeKey
	handle func(m payload) // the next message; nil = none expected
	failed func()          // the other side does not answer any more

	ack     *uint32 // a message to acknowledge
	ackWait *timer

	waiting  []byte // the packet that is not acknowledged yet
	counter  uint32
	tries    int
	again    *timer
	sent     func() // after the acknowledgement
	closing  bool
	finished bool
	limit    *timer
}

// exchangeLimit ends an exchange in which nothing happens any more.
const exchangeLimit = 30 * time.Second

func (n *Node) newExchange(s *session, m *payload) *exchange {
	k := exchangeKey{s: s, mine: true}
	if m != nil {
		k.id, k.mine = m.exchange, false
	} else {
		n.exchangeID++
		k.id = n.exchangeID
	}
	x := &exchange{n: n, key: k}
	n.exchanges[k] = x
	x.alive()
	return x
}

func (x *exchange) alive() {
	x.limit.stop()
	x.limit = x.n.after(exchangeLimit, func() {
		failed := x.failed
		x.close()
		if failed != nil {
			failed()
		}
	})
}

// send sends a message until it is acknowledged.
func (x *exchange) send(proto uint32, op byte, body []byte) { x.transmit(proto, op, body, true) }

// sendOnce sends a message that may get lost.
func (x *exchange) sendOnce(proto uint32, op byte, body []byte) { x.transmit(proto, op, body, false) }

// last sends the last message of the exchange.
func (x *exchange) last(proto uint32, op byte, body []byte) {
	x.handle, x.closing = nil, true
	x.send(proto, op, body)
}

func (x *exchange) transmit(proto uint32, op byte, body []byte, reliable bool) {
	if x.finished || x.key.s.closed {
		return
	}
	x.alive()
	m := payload{initiator: x.key.mine, reliable: reliable, opcode: op, exchange: x.key.id, protocol: proto, ack: x.ack, body: body}
	x.ack = nil
	x.ackWait.stop()
	p, counter := x.n.seal(x.key.s, m)
	if reliable {
		x.waiting, x.counter, x.tries = p, counter, 0
		x.repeat()
		return
	}
	x.n.write(p, x.key.s.addr)
}

// repeat sends the waiting packet, and again later.
func (x *exchange) repeat() {
	s := x.key.s
	if x.tries == maxTries {
		failed := x.failed
		x.close()
		if failed != nil {
			failed()
		}
		return
	}
	x.n.write(x.waiting, s.addr)
	wait := float64(s.idle)
	if x.n.now().Sub(s.used) < 4*time.Second {
		wait = float64(s.active)
	}
	wait *= 1.1
	for i := 1; i < x.tries; i++ {
		wait *= 1.6
	}
	x.tries++
	x.again.stop()
	x.again = x.n.after(time.Duration(wait*(1+mrand.Float64()/4)), x.repeat)
}

// ackNow acknowledges before something that takes time, so that the other side does not
// send its message again.
func (x *exchange) ackNow() {
	if x.ack != nil {
		c := *x.ack
		x.ack = nil
		x.ackWait.stop()
		x.n.sendAck(x.key, c)
	}
}

func (n *Node) sendAck(k exchangeKey, counter uint32) {
	p, _ := n.seal(k.s, payload{initiator: k.mine, opcode: opAck, exchange: k.id, protocol: protoSecure, ack: &counter})
	n.write(p, k.s.addr)
}

// done ends the exchange, after what is still on the way.
func (x *exchange) done() {
	x.handle, x.closing = nil, true
	if x.waiting == nil {
		x.ackNow()
		x.close()
	}
}

func (x *exchange) close() {
	x.finished = true
	x.again.stop()
	x.ackWait.stop()
	x.limit.stop()
	delete(x.n.exchanges, x.key)
}

// receive handles a message of this exchange.
func (x *exchange) receive(m payload, counter uint32) {
	x.alive()
	if m.reliable {
		x.ack = &counter
		x.ackWait.stop()
		x.ackWait = x.n.after(ackDelay, x.ackNow)
	}
	if m.ack != nil && x.waiting != nil && *m.ack == x.counter {
		x.waiting = nil
		x.again.stop()
		if f := x.sent; f != nil {
			x.sent = nil
			f()
		}
		if x.closing && !x.finished {
			x.ackNow()
			x.close()
			return
		}
	}
	if m.protocol == protoSecure && m.opcode == opAck {
		return
	}
	if x.handle != nil && !x.finished {
		x.handle(m)
	}
}

// seal makes the packet of a message.
func (n *Node) seal(s *session, m payload) (p []byte, counter uint32) {
	if !s.secure() {
		n.counter++
		h := header{counter: n.counter, dest: &s.ephem}
		return append(h.bytes(), m.bytes()...), h.counter
	}
	s.counter++
	h := header{session: s.peerID, counter: s.counter}
	b := h.bytes()
	return s.send.Seal(b, nonce(h, s.node), m.bytes(), b), h.counter
}

// packet handles what came in over the network.
func (n *Node) packet(p []byte, from netip.AddrPort) {
	h, raw, rest, err := parseHeader(p)
	if err != nil || h.group || h.flags&(secPrivate|secControl) != 0 {
		return
	}
	var s *session
	if h.session == 0 {
		if h.source == nil {
			return
		}
		if s = n.plain[*h.source]; s == nil {
			if len(n.plain) >= 16 {
				return
			}
			s = &session{ephem: *h.source, addr: from}
			s.timing(Value{})
			n.plain[s.ephem] = s
			n.after(time.Minute, func() { n.closeSession(s, false) })
		}
	} else {
		if s = n.sessions[h.session]; s == nil {
			return
		}
		if rest, err = s.receive.Open(nil, nonce(h, s.peerNode), rest, raw); err != nil {
			return
		}
	}
	m, err := parsePayload(rest)
	if err != nil {
		return
	}
	k := exchangeKey{s: s, id: m.exchange, mine: !m.initiator}
	if !s.got.fresh(h.counter) {
		if m.reliable { // our acknowledgement got lost
			n.sendAck(k, h.counter)
		}
		return
	}
	s.addr, s.used = from, n.now()
	x := n.exchanges[k]
	if x == nil {
		if !m.initiator || m.protocol == protoSecure && (m.opcode == opAck || m.opcode == opStatus) {
			if m.reliable {
				n.sendAck(k, h.counter)
			}
			if m.initiator && m.opcode == opStatus && s.secure() { // it says goodbye
				n.closeSession(s, false)
			}
			return
		}
		x = n.newExchange(s, &m)
		x.handle = func(m payload) { n.begin(x, m) }
	}
	x.receive(m, h.counter)
}

// begin handles the first message of an exchange.
func (n *Node) begin(x *exchange, m payload) {
	s := x.key.s
	switch {
	case m.protocol == protoSecure && m.opcode == opPbkdfRequest && !s.secure():
		n.pair(x, m)
	case m.protocol == protoSecure && m.opcode == opSigma1 && !s.secure():
		n.connect(x, m)
	case m.protocol == protoIM && s.secure():
		n.interact(x, m)
	default:
		x.done()
	}
}
