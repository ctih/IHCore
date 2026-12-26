package matter

import (
	"encoding/binary"
	"errors"
)

// Protocols inside a message, and their message types.
const (
	protoSecure = 0 // pairing and connecting
	protoIM     = 1 // reading, writing, commands

	opAck           = 0x10
	opPbkdfRequest  = 0x20
	opPbkdfResponse = 0x21
	opPake1         = 0x22
	opPake2         = 0x23
	opPake3         = 0x24
	opSigma1        = 0x30
	opSigma2        = 0x31
	opSigma3        = 0x32
	opStatus        = 0x40
)

// maxMessage is what fits into a packet that every IPv6 network carries.
const maxMessage = 1280 - 40 - 8

// header is the part of a message that is not encrypted.
type header struct {
	session uint16 // of the receiver; 0 = not encrypted
	group   bool
	flags   byte // of the encryption; part of the nonce
	counter uint32
	source  *uint64
	dest    *uint64
}

// payload is the encrypted part.
type payload struct {
	initiator bool // sent by the side that began the exchange
	reliable  bool // wants an acknowledgement
	ack       *uint32
	opcode    byte
	exchange  uint16
	protocol  uint32
	body      []byte
}

const (
	hasSource = 0x04
	toNode    = 0x01
	toGroup   = 0x02

	secPrivate   = 0x80
	secControl   = 0x40
	secExtension = 0x20

	exInitiator = 0x01
	exAck       = 0x02
	exReliable  = 0x04
	exExtension = 0x08
	exVendor    = 0x10
)

var errMessage = errors.New("matter: damaged message")

func (h header) bytes() []byte {
	b := []byte{0, 0, 0, h.flags, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(b[1:], h.session)
	binary.LittleEndian.PutUint32(b[4:], h.counter)
	if h.source != nil {
		b[0] |= hasSource
		b = binary.LittleEndian.AppendUint64(b, *h.source)
	}
	if h.dest != nil {
		b[0] |= toNode
		b = binary.LittleEndian.AppendUint64(b, *h.dest)
	}
	return b
}

// parseHeader splits a packet into the header, its bytes and the rest.
func parseHeader(p []byte) (h header, raw, rest []byte, err error) {
	c := cut{p: p}
	flags := c.byte()
	h.session = c.uint16()
	h.flags = c.byte()
	h.counter = c.uint32()
	h.group = h.flags&3 != 0
	if flags&hasSource != 0 {
		v := c.uint64()
		h.source = &v
	}
	switch flags & 3 {
	case 0:
	case toNode:
		v := c.uint64()
		h.dest = &v
	case toGroup:
		c.uint16()
		h.group = true
	default:
		c.bad = true
	}
	if h.flags&secExtension != 0 {
		c.take(int(c.uint16()))
	}
	if c.bad || flags>>4 != 0 { // another version of the format
		return h, nil, nil, errMessage
	}
	return h, p[:len(p)-len(c.p)], c.p, nil
}

func (m payload) bytes() []byte {
	b := []byte{0, m.opcode, 0, 0, 0, 0}
	if m.initiator {
		b[0] |= exInitiator
	}
	if m.reliable {
		b[0] |= exReliable
	}
	binary.LittleEndian.PutUint16(b[2:], m.exchange)
	binary.LittleEndian.PutUint16(b[4:], uint16(m.protocol))
	if m.ack != nil {
		b[0] |= exAck
		b = binary.LittleEndian.AppendUint32(b, *m.ack)
	}
	return append(b, m.body...)
}

func parsePayload(p []byte) (m payload, err error) {
	c := cut{p: p}
	flags := c.byte()
	m.initiator, m.reliable = flags&exInitiator != 0, flags&exReliable != 0
	m.opcode = c.byte()
	m.exchange = c.uint16()
	m.protocol = uint32(c.uint16())
	if flags&exVendor != 0 {
		m.protocol |= uint32(c.uint16()) << 16
	}
	if flags&exAck != 0 {
		v := c.uint32()
		m.ack = &v
	}
	if flags&exExtension != 0 {
		c.take(int(c.uint16()))
	}
	if c.bad {
		return m, errMessage
	}
	m.body = c.p
	return m, nil
}

// nonce for one message: it must never repeat for a key.
func nonce(h header, source uint64) []byte {
	b := []byte{h.flags}
	b = binary.LittleEndian.AppendUint32(b, h.counter)
	return binary.LittleEndian.AppendUint64(b, source)
}

// cut takes values from the front of p. bad is set when it is too short.
type cut struct {
	p   []byte
	bad bool
}

func (c *cut) take(n int) []byte {
	if c.bad || n > len(c.p) {
		c.bad = true
		return make([]byte, 8)
	}
	b := c.p[:n]
	c.p = c.p[n:]
	return b
}

func (c *cut) byte() byte     { return c.take(1)[0] }
func (c *cut) uint16() uint16 { return binary.LittleEndian.Uint16(c.take(2)) }
func (c *cut) uint32() uint32 { return binary.LittleEndian.Uint32(c.take(4)) }
func (c *cut) uint64() uint64 { return binary.LittleEndian.Uint64(c.take(8)) }

// Status reports end pairing and connecting.
const (
	statusOK      = 0
	statusFailure = 1
	statusBusy    = 4

	secureDone         = 0
	secureNoSharedRoot = 1
	secureInvalid      = 2
	secureClose        = 3
	secureBusy         = 4
)

func statusReport(general uint16, code uint16) []byte {
	b := binary.LittleEndian.AppendUint16(nil, general)
	b = binary.LittleEndian.AppendUint32(b, protoSecure)
	return binary.LittleEndian.AppendUint16(b, code)
}

// window remembers which message counters were received, to drop repeated messages.
type window struct {
	top  uint32
	seen uint64 // bit i: top-i was received
	any  bool
}

// fresh notes a counter. It returns false for one that was there before, or is too old
// to tell.
func (w *window) fresh(c uint32) bool {
	switch {
	case !w.any:
		w.any, w.top, w.seen = true, c, 1
	case c > w.top:
		if d := c - w.top; d < 64 {
			w.seen = w.seen<<d | 1
		} else {
			w.seen = 1
		}
		w.top = c
	case w.top-c >= 64 || w.seen>>(w.top-c)&1 != 0:
		return false
	default:
		w.seen |= 1 << (w.top - c)
	}
	return true
}
