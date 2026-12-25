// Package mqtt is a minimal, dependency-free MQTT 3.1.1 client — enough for the
// IHC-HA bridge's northbound: CONNECT (with auth), PUBLISH (QoS 0, optional
// retain), SUBSCRIBE (QoS 0), keepalive PINGREQ, and dispatch of inbound
// PUBLISH (HA commands). No external modules, so the bridge stays a single
// static binary.
package mqtt

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Packet types (MQTT 3.1.1, high nibble of the fixed header).
const (
	pktCONNECT    = 1
	pktCONNACK    = 2
	pktPUBLISH    = 3
	pktSUBSCRIBE  = 8
	pktSUBACK     = 9
	pktPINGREQ    = 12
	pktPINGRESP   = 13
	pktDISCONNECT = 14
)

// Options configures a Client.
type Options struct {
	Host      string
	Port      int
	Username  string
	Password  string
	ClientID  string
	TLS       bool
	KeepAlive time.Duration // default 30s

	// What the broker publishes, retained, when the connection breaks; no topic = nothing.
	WillTopic, WillPayload string
}

// Client is a single-connection MQTT client.
type Client struct {
	opt  Options
	conn net.Conn
	wmu  sync.Mutex // serializes writes
	bw   *bufio.Writer

	nextID uint16
	idmu   sync.Mutex

	// OnMessage is called for each inbound PUBLISH (HA commands). Set before Connect.
	OnMessage func(topic string, payload []byte)

	done     chan struct{}
	doneOnce sync.Once    // Close and the read loop may both end the connection
	lastRx   atomic.Int64 // unix nanos of the last packet from the broker
}

func (c *Client) finish() { c.doneOnce.Do(func() { close(c.done) }) }

// Connect dials the broker and performs the MQTT CONNECT handshake. On success
// it starts a read loop (dispatching PUBLISH to OnMessage) and a keepalive.
func Connect(opt Options) (*Client, error) {
	if opt.KeepAlive == 0 {
		opt.KeepAlive = 30 * time.Second
	}
	if opt.Port == 0 {
		if opt.TLS {
			opt.Port = 8883
		} else {
			opt.Port = 1883
		}
	}
	addr := net.JoinHostPort(opt.Host, strconv.Itoa(opt.Port))

	var conn net.Conn
	var err error
	d := &net.Dialer{Timeout: 10 * time.Second}
	if opt.TLS {
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}

	c := &Client{opt: opt, conn: conn, bw: bufio.NewWriter(conn), done: make(chan struct{})}
	if err := c.sendConnect(); err != nil {
		conn.Close()
		return nil, err
	}
	if err := c.readConnack(); err != nil {
		conn.Close()
		return nil, err
	}
	c.lastRx.Store(time.Now().UnixNano())
	go c.readLoop()
	go c.keepaliveLoop()
	return c, nil
}

func (c *Client) sendConnect() error {
	var vh []byte
	vh = appendString(vh, "MQTT") // protocol name
	vh = append(vh, 4)            // protocol level 3.1.1
	flags := byte(0x02)           // clean session
	if c.opt.Username != "" {
		flags |= 0x80
	}
	if c.opt.Password != "" {
		flags |= 0x40
	}
	if c.opt.WillTopic != "" {
		flags |= 0x24 // will, retained, QoS 0
	}
	vh = append(vh, flags)
	ka := uint16(c.opt.KeepAlive / time.Second)
	vh = appendU16(vh, ka)

	var pl []byte
	pl = appendString(pl, c.opt.ClientID)
	if c.opt.WillTopic != "" {
		pl = appendString(pl, c.opt.WillTopic)
		pl = appendString(pl, c.opt.WillPayload)
	}
	if c.opt.Username != "" {
		pl = appendString(pl, c.opt.Username)
	}
	if c.opt.Password != "" {
		pl = appendString(pl, c.opt.Password)
	}
	return c.writePacket(pktCONNECT, 0, append(vh, pl...))
}

func (c *Client) readConnack() error {
	typ, _, payload, err := readPacket(c.conn)
	if err != nil {
		return err
	}
	if typ != pktCONNACK {
		return fmt.Errorf("expected CONNACK, got packet type %d", typ)
	}
	if len(payload) < 2 {
		return fmt.Errorf("short CONNACK")
	}
	if rc := payload[1]; rc != 0 {
		return fmt.Errorf("CONNACK refused, return code %d (%s)", rc, connackReason(rc))
	}
	return nil
}

func connackReason(rc byte) string {
	switch rc {
	case 1:
		return "unacceptable protocol version"
	case 2:
		return "identifier rejected"
	case 3:
		return "server unavailable"
	case 4:
		return "bad username or password"
	case 5:
		return "not authorized"
	}
	return "unknown"
}

// Publish sends an application message at QoS 0.
func (c *Client) Publish(topic string, payload []byte, retain bool) error {
	var b []byte
	b = appendString(b, topic)
	b = append(b, payload...)
	flags := byte(0)
	if retain {
		flags |= 0x01
	}
	return c.writePacket(pktPUBLISH, flags, b)
}

// Subscribe subscribes to one topic filter at QoS 0.
func (c *Client) Subscribe(filter string) error {
	id := c.id()
	var b []byte
	b = appendU16(b, id)
	b = appendString(b, filter)
	b = append(b, 0)                            // requested QoS 0
	return c.writePacket(pktSUBSCRIBE, 0x02, b) // SUBSCRIBE requires flags 0010
}

// Done is closed when the connection ends (read error, broker gone, or Close).
// The client does not reconnect by itself; the owner watches Done and dials anew.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close sends DISCONNECT and closes the connection.
func (c *Client) Close() error {
	c.finish()
	_ = c.writePacket(pktDISCONNECT, 0, nil)
	return c.conn.Close()
}

func (c *Client) readLoop() {
	for {
		typ, flags, payload, err := readPacket(c.conn)
		if err == nil {
			c.lastRx.Store(time.Now().UnixNano())
		}
		if err != nil {
			c.finish()
			return
		}
		switch typ {
		case pktPUBLISH:
			topic, rest := takeString(payload)
			// QoS>0 would carry a packet id here; we only subscribe at QoS 0.
			if flags&0x06 != 0 && len(rest) >= 2 {
				rest = rest[2:]
			}
			if c.OnMessage != nil {
				c.OnMessage(topic, rest)
			}
		case pktPINGRESP, pktSUBACK:
			// nothing to do
		}
	}
}

func (c *Client) keepaliveLoop() {
	t := time.NewTicker(c.opt.KeepAlive / 2)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			// The broker answers every PINGREQ; silence for two keepalive periods
			// means a half-open connection (e.g. the WiFi dropped). Closing the
			// socket ends the read loop, which closes Done for the owner to redial.
			silent := time.Since(time.Unix(0, c.lastRx.Load())) > 2*c.opt.KeepAlive
			if silent || c.writePacket(pktPINGREQ, 0, nil) != nil {
				_ = c.conn.Close()
				return
			}
		}
	}
}

func (c *Client) writePacket(typ, flags byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	hdr := []byte{typ<<4 | flags}
	hdr = append(hdr, encodeRemLen(len(payload))...)
	if _, err := c.conn.Write(hdr); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := c.conn.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) id() uint16 {
	c.idmu.Lock()
	defer c.idmu.Unlock()
	c.nextID++
	if c.nextID == 0 {
		c.nextID = 1
	}
	return c.nextID
}

// --- wire helpers ---

func appendString(b []byte, s string) []byte {
	b = appendU16(b, uint16(len(s)))
	return append(b, s...)
}

func appendU16(b []byte, v uint16) []byte {
	return append(b, byte(v>>8), byte(v))
}

func takeString(b []byte) (string, []byte) {
	if len(b) < 2 {
		return "", nil
	}
	n := int(binary.BigEndian.Uint16(b))
	if len(b) < 2+n {
		return "", nil
	}
	return string(b[2 : 2+n]), b[2+n:]
}

func encodeRemLen(n int) []byte {
	var b []byte
	for {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 0x80
		}
		b = append(b, d)
		if n == 0 {
			break
		}
	}
	return b
}

// readPacket reads one whole MQTT packet: type, flags, and payload.
func readPacket(conn net.Conn) (typ, flags byte, payload []byte, err error) {
	var first [1]byte
	if _, err = readFull(conn, first[:]); err != nil {
		return
	}
	typ = first[0] >> 4
	flags = first[0] & 0x0f
	n, err := readRemLen(conn)
	if err != nil {
		return
	}
	payload = make([]byte, n)
	if n > 0 {
		_, err = readFull(conn, payload)
	}
	return
}

func readRemLen(conn net.Conn) (int, error) {
	value := 0
	multiplier := 1
	var b [1]byte
	for i := 0; i < 4; i++ {
		if _, err := readFull(conn, b[:]); err != nil {
			return 0, err
		}
		value += int(b[0]&0x7f) * multiplier
		if b[0]&0x80 == 0 {
			return value, nil
		}
		multiplier *= 128
	}
	return 0, fmt.Errorf("malformed remaining length")
}

func readFull(conn net.Conn, b []byte) (int, error) {
	got := 0
	for got < len(b) {
		n, err := conn.Read(b[got:])
		if n > 0 {
			got += n
		}
		if err != nil {
			return got, err
		}
	}
	return got, nil
}
