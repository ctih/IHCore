package matter

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// phone is the other side: an app, as far as the tests need one.
type phone struct {
	t      *testing.T
	conn   *net.UDPConn
	s      *session // nil = no keys yet
	x      uint16
	count  uint32
	id     uint64
	root   *ecdsa.PrivateKey
	rootC  []byte
	key    *ecdsa.PrivateKey
	noc    []byte
	ipk    []byte
	fabric uint64
}

func newPhone(t *testing.T, n *Node) *phone {
	c, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv6loopback, Port: n.conn.LocalAddr().(*net.UDPAddr).Port})
	if err != nil {
		t.Skip("no IPv6: ", err)
	}
	t.Cleanup(func() { c.Close() })
	p := &phone{t: t, conn: c, id: binary.LittleEndian.Uint64(random(8)), count: 100, root: newKey(), key: newKey(), ipk: random(16), fabric: 77}
	p.rootC = p.cert(p.root, nil, true, map[Tag]uint64{20: 1})
	p.noc = p.cert(p.key, p.rootC, false, map[Tag]uint64{17: 0x1122, 21: 77})
	return p
}

// cert makes a certificate signed by the phone's root.
func (p *phone) cert(key *ecdsa.PrivateKey, issuer []byte, ca bool, names map[Tag]uint64) []byte {
	from, by := names, keyID(p.root)
	if issuer != nil {
		from = map[Tag]uint64{20: 1}
	}
	write := func(sig []byte) []byte {
		var w Writer
		list := func(t Tag, names map[Tag]uint64) {
			w.List(t)
			for _, k := range []Tag{17, 20, 21, 22} {
				if v, ok := names[k]; ok {
					w.Uint(k, v)
				}
			}
			w.End()
		}
		w.Struct(Anon)
		w.Data(1, []byte{1, 2})
		w.Uint(2, 1)
		list(3, from)
		w.Uint(4, 700000000)
		w.Uint(5, 0)
		list(6, names)
		w.Uint(7, 1)
		w.Uint(8, 1)
		w.Data(9, publicOf(key))
		w.List(10)
		w.Struct(1)
		w.Bool(1, ca)
		w.End()
		w.Uint(2, map[bool]uint64{true: 0x60, false: 1}[ca])
		w.Data(4, keyID(key))
		w.Data(5, by)
		w.End()
		w.Data(11, sig)
		w.End()
		return w.Bytes()
	}
	c, err := parseCert(write(make([]byte, 64)))
	if err != nil {
		p.t.Fatal(err)
	}
	// Go's own reader must agree on what we put together
	full := der(derSeq, c.signed, ecdsaSHA256, der(derBits, []byte{0}, der(derSeq, der(derInt, []byte{1}), der(derInt, []byte{1}))))
	if _, err := x509.ParseCertificate(full); err != nil {
		p.t.Fatal(err)
	}
	return write(sign(p.root, c.signed))
}

func (p *phone) write(m payload) {
	p.count++
	h := header{counter: p.count}
	if p.s == nil {
		h.source = &p.id
		p.conn.Write(append(h.bytes(), m.bytes()...))
		return
	}
	h.session = p.s.peerID
	b := h.bytes()
	p.conn.Write(p.s.send.Seal(b, nonce(h, p.s.node), m.bytes(), b))
}

// hear returns the next message that is not only an acknowledgement, and acknowledges it.
func (p *phone) hear(wait time.Duration) (payload, bool) {
	buf := make([]byte, 2048)
	p.conn.SetReadDeadline(time.Now().Add(wait))
	for {
		c, err := p.conn.Read(buf)
		if err != nil {
			return payload{}, false
		}
		if c > maxMessage {
			p.t.Errorf("a packet of %d bytes", c)
		}
		h, raw, rest, err := parseHeader(bytes.Clone(buf[:c]))
		if err != nil {
			p.t.Fatal(err)
		}
		if (h.session == 0) != (p.s == nil) {
			continue
		}
		if p.s != nil {
			if rest, err = p.s.receive.Open(nil, nonce(h, p.s.peerNode), rest, raw); err != nil {
				p.t.Fatal(err)
			}
			if !p.s.got.fresh(h.counter) {
				continue
			}
		}
		m, err := parsePayload(rest)
		if err != nil {
			p.t.Fatal(err)
		}
		if m.reliable {
			p.write(payload{initiator: !m.initiator, opcode: opAck, exchange: m.exchange, ack: &h.counter})
		}
		if m.protocol != protoSecure || m.opcode != opAck {
			return m, true
		}
	}
}

func (p *phone) ask(proto uint32, op byte, body []byte) payload {
	p.t.Helper()
	p.write(payload{initiator: true, reliable: true, opcode: op, exchange: p.x, protocol: proto, body: body})
	m, ok := p.hear(5 * time.Second)
	if !ok || m.exchange != p.x {
		p.t.Fatalf("no answer to message %#x of protocol %d", op, proto)
	}
	return m
}

func object(f func(w *Writer)) []byte {
	var w Writer
	w.Struct(Anon)
	f(&w)
	w.End()
	return w.Bytes()
}

func (p *phone) decode(b []byte) Value {
	p.t.Helper()
	v, err := Decode(b)
	if err != nil {
		p.t.Fatal(err)
	}
	return v
}

func (p *phone) data(v Value, t Tag) []byte { b, _ := v.Get(t).Data(); return b }

func keysFor(secret, salt []byte, id, peer uint16) *session {
	k := derive(secret, salt, "SessionKeys", 48)
	return &session{id: id, peerID: peer, send: sealer(k[:16]), receive: sealer(k[16:32]), challenge: k[32:]}
}

// pair connects with the setup code. It returns the final status.
func (p *phone) pair(code uint32) uint16 {
	p.s, p.x = nil, p.x+1
	p.id++
	req := object(func(w *Writer) { w.Data(1, random(32)); w.Uint(2, 9); w.Uint(3, 0); w.Bool(4, false) })
	m := p.ask(protoSecure, opPbkdfRequest, req)
	if m.opcode == opStatus {
		return binary.LittleEndian.Uint16(m.body[6:])
	}
	v := p.decode(m.body)
	id, _ := v.Get(3).Uint()
	rounds, _ := v.Get(4).Get(1).Uint()
	h := sha256.Sum256(bytes.Join([][]byte{[]byte("CHIP PAKE V1 Commissioning"), req, m.body}, nil))
	x, finish := prove(code, p.data(v.Get(4), 2), int(rounds), h[:], scalar(random(40)))
	m = p.ask(protoSecure, opPake1, object(func(w *Writer) { w.Data(1, x) }))
	v = p.decode(m.body)
	k := finish(p.data(v, 1))
	m = p.ask(protoSecure, opPake3, object(func(w *Writer) { w.Data(1, k.toDevice) }))
	if r := binary.LittleEndian.Uint16(m.body[6:]); r != 0 {
		return r
	}
	if !bytes.Equal(k.toProver, p.data(v, 2)) {
		p.t.Error("the controller does not know the code")
	}
	p.s = keysFor(k.session, nil, 9, uint16(id))
	return 0
}

// connect connects with certificates.
func (p *phone) connect(node uint64) uint16 {
	p.s, p.x = nil, p.x+1
	p.id++
	f := &fabric{ID: p.fabric, Root: p.rootC, IPK: p.ipk, Secret: secretOf(p.key)}
	if err := f.ready(); err != nil {
		p.t.Fatal(err)
	}
	own, _ := ecdh.P256().GenerateKey(rand.Reader)
	rnd, pub := random(32), own.PublicKey().Bytes()
	dest := mac(f.ipk, bytes.Join([][]byte{rnd, f.root.key, binary.LittleEndian.AppendUint64(nil, f.ID), binary.LittleEndian.AppendUint64(nil, node)}, nil))
	first := object(func(w *Writer) { w.Data(1, rnd); w.Uint(2, 10); w.Data(3, dest); w.Data(4, pub) })
	second := p.ask(protoSecure, opSigma1, first)
	if second.opcode == opStatus {
		return binary.LittleEndian.Uint16(second.body[6:])
	}
	v := p.decode(second.body)
	id, _ := v.Get(2).Uint()
	theirs, err := ecdh.P256().NewPublicKey(p.data(v, 3))
	if err != nil {
		p.t.Fatal(err)
	}
	secret, _ := own.ECDH(theirs)
	h1 := sha256.Sum256(first)
	key := derive(secret, bytes.Join([][]byte{f.ipk, p.data(v, 1), p.data(v, 3), h1[:]}, nil), "Sigma2", 16)
	plain, err := sealer(key).Open(nil, []byte("NCASE_Sigma2N"), p.data(v, 4), nil)
	if err != nil {
		p.t.Fatal(err)
	}
	in := p.decode(plain)
	c, err := chain(p.data(in, 1), p.data(in, 2), f.root)
	if err != nil || c.node != node || !verify(c.key, signedPart(p.data(in, 1), p.data(in, 2), p.data(v, 3), pub), p.data(in, 3)) {
		p.t.Fatal("the controller does not prove who it is", err)
	}
	h2 := sha256.Sum256(append(bytes.Clone(first), second.body...))
	key = derive(secret, append(bytes.Clone(f.ipk), h2[:]...), "Sigma3", 16)
	enc := sealer(key).Seal(nil, []byte("NCASE_Sigma3N"), object(func(w *Writer) {
		w.Data(1, p.noc)
		w.Data(3, sign(p.key, signedPart(p.noc, nil, pub, p.data(v, 3))))
	}), nil)
	third := object(func(w *Writer) { w.Data(1, enc) })
	m := p.ask(protoSecure, opSigma3, third)
	if r := binary.LittleEndian.Uint16(m.body[6:]); r != 0 {
		return r
	}
	h3 := sha256.Sum256(bytes.Join([][]byte{first, second.body, third}, nil))
	p.s = keysFor(secret, append(bytes.Clone(f.ipk), h3[:]...), 10, uint16(id))
	p.s.node, p.s.peerNode = 0x1122, node
	return 0
}

// command runs a command. It returns the fields of the answer and the status.
func (p *phone) command(endpoint, cluster, id uint64, timed bool, fields func(w *Writer)) (Value, status) {
	p.t.Helper()
	p.x++
	if timed {
		p.ask(protoIM, imTimed, object(func(w *Writer) { w.Uint(0, 5000) }))
	}
	m := p.ask(protoIM, imInvoke, object(func(w *Writer) {
		w.Bool(0, false)
		w.Bool(1, timed)
		w.Array(2)
		w.Struct(Anon)
		w.List(0)
		w.Uint(0, endpoint)
		w.Uint(1, cluster)
		w.Uint(2, id)
		w.End()
		w.Struct(1)
		if fields != nil {
			fields(w)
		}
		w.End()
		w.End()
		w.End()
	}))
	v := p.decode(m.body)
	if m.opcode == imStatus {
		s, _ := v.Get(0).Uint()
		return Value{}, status(s)
	}
	a := v.Get(1).Items()[0]
	if a.Get(0).Exists() {
		return a.Get(0).Get(1), ok
	}
	s, _ := a.Get(1).Get(1).Get(0).Uint()
	c, _ := a.Get(1).Get(1).Get(1).Uint()
	return Value{}, status(s | c<<8)
}

// got is what reports said: the value of each attribute, or the status.
type got map[path]Value

// reports takes reports until the last message.
func (p *phone) reports(m payload) got {
	p.t.Helper()
	all := got{}
	for {
		if m.opcode != imReport {
			p.t.Fatalf("message %#x instead of a report", m.opcode)
		}
		v := p.decode(m.body)
		for _, r := range v.Get(1).Items() {
			d := r.Get(1)
			at, val := d.Get(1), d.Get(2)
			if !d.Exists() {
				at, val = r.Get(0).Get(0), r.Get(0).Get(1)
			}
			w, _ := parseWanted(at)
			k := path{w.endpoint, w.cluster, w.attribute}
			if at.Get(5).Exists() { // one more entry of a list
				val = Value{kind: tlvArray, kids: append(all[k].kids, val)}
			}
			all[k] = val
		}
		quiet, _ := v.Get(4).Bool()
		more, _ := v.Get(3).Bool()
		if quiet {
			return all
		}
		p.write(payload{initiator: !m.initiator, reliable: true, opcode: imStatus, exchange: m.exchange, protocol: protoIM, body: imStatusBody(ok)})
		if !more {
			return all
		}
		var good bool
		if m, good = p.hear(5 * time.Second); !good {
			p.t.Fatal("the rest of the report is missing")
		}
	}
}

func paths(w *Writer, t Tag, all ...wanted) {
	w.Array(t)
	for _, a := range all {
		w.List(Anon)
		if !a.anyEndpoint {
			w.Uint(2, uint64(a.endpoint))
		}
		if !a.anyCluster {
			w.Uint(3, uint64(a.cluster))
		}
		if !a.anyAtt {
			w.Uint(4, uint64(a.attribute))
		}
		w.End()
	}
	w.End()
}

func (p *phone) read(all ...wanted) got {
	p.t.Helper()
	p.x++
	return p.reports(p.ask(protoIM, imRead, object(func(w *Writer) { paths(w, 0, all...); w.Bool(3, true) })))
}

func (p *phone) subscribe(low, high uint64, all ...wanted) got {
	p.t.Helper()
	p.x++
	g := p.reports(p.ask(protoIM, imSubscribe, object(func(w *Writer) {
		w.Bool(0, false)
		w.Uint(1, low)
		w.Uint(2, high)
		paths(w, 3, all...)
		w.Bool(7, true)
	})))
	if m, good := p.hear(5 * time.Second); !good || m.opcode != imSubscribed {
		p.t.Fatal("not subscribed")
	}
	return g
}

func (p *phone) set(at wanted, data func(w *Writer)) status {
	p.t.Helper()
	p.x++
	m := p.ask(protoIM, imWrite, object(func(w *Writer) {
		w.Bool(1, false)
		w.Array(2)
		w.Struct(Anon)
		w.List(1)
		w.Uint(2, uint64(at.endpoint))
		w.Uint(3, uint64(at.cluster))
		w.Uint(4, uint64(at.attribute))
		w.End()
		data(w)
		w.End()
		w.End()
	}))
	s, _ := p.decode(m.body).Get(0).Items()[0].Get(1).Get(0).Uint()
	return status(s)
}

// add does what an app does to add the controller, after pairing.
func (p *phone) add(node uint64) {
	p.t.Helper()
	if v, s := p.command(0, clGeneral, 0, false, func(w *Writer) { w.Uint(0, 60); w.Uint(1, 1) }); s != ok || v.Get(0).num != 0 {
		p.t.Fatal("ArmFailSafe", s)
	}
	n32 := random(32)
	a, _ := p.command(0, clCredentials, 0, false, func(w *Writer) { w.Data(0, n32) })
	c, _ := p.command(0, clCredentials, 2, false, func(w *Writer) { w.Uint(0, 1) })
	maker, _ := p.command(0, clCredentials, 2, false, func(w *Writer) { w.Uint(0, 2) })
	cert, err := x509.ParseCertificate(p.data(c, 0))
	if err != nil {
		p.t.Fatal(err)
	}
	by, err := x509.ParseCertificate(p.data(maker, 0))
	if err != nil {
		p.t.Fatal(err)
	}
	if err := cert.CheckSignatureFrom(by); err != nil {
		p.t.Error(err)
	}
	if err := by.CheckSignatureFrom(&x509.Certificate{PublicKey: &keyFrom(mustHex(testRootKey)).PublicKey, PublicKeyAlgorithm: x509.ECDSA}); err != nil {
		p.t.Error(err)
	}
	if !verify(publicOf(&ecdsa.PrivateKey{PublicKey: *cert.PublicKey.(*ecdsa.PublicKey)}), append(bytes.Clone(p.data(a, 0)), p.s.challenge...), p.data(a, 1)) {
		p.t.Error("the proof is not signed by the controller")
	}
	r, s := p.command(0, clCredentials, 4, false, func(w *Writer) { w.Data(0, n32) })
	if s != ok {
		p.t.Fatal("CSRRequest", s)
	}
	csr, err := x509.ParseCertificateRequest(p.data(p.decode(p.data(r, 0)), 1))
	if err != nil || csr.CheckSignature() != nil {
		p.t.Fatal("certificate request", err)
	}
	if _, s := p.command(0, clCredentials, 11, false, func(w *Writer) { w.Data(0, p.rootC) }); s != ok {
		p.t.Fatal("AddTrustedRootCertificate", s)
	}
	noc := p.cert(&ecdsa.PrivateKey{PublicKey: *csr.PublicKey.(*ecdsa.PublicKey)}, p.rootC, false, map[Tag]uint64{17: node, 21: p.fabric})
	r, _ = p.command(0, clCredentials, 6, false, func(w *Writer) {
		w.Data(0, noc)
		w.Data(2, p.ipk)
		w.Uint(3, 0x1122)
		w.Uint(4, 0xFFF1)
	})
	if code, _ := r.Get(0).Uint(); code != 0 || !r.Get(1).Exists() {
		p.t.Fatal("AddNOC", code)
	}
}

func (p *phone) finish(node uint64) {
	p.t.Helper()
	if r := p.connect(node); r != 0 {
		p.t.Fatal("connect", r)
	}
	if v, s := p.command(0, clGeneral, 4, false, nil); s != ok || v.Get(0).num != 0 {
		p.t.Fatal("CommissioningComplete", s, v.Get(0).num)
	}
}

// house is a node with a few devices.
type house struct {
	*Node
	mu    sync.Mutex
	sets  []string
	saved []byte
}

func (h *house) did() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := strings.Join(h.sets, " ")
	h.sets = nil
	return s
}

func start(t *testing.T, from *house, more int) *house {
	h := &house{}
	if from != nil {
		h.saved = from.saved
	}
	dev := func(id int, k Kind, room, name string) Device {
		return Device{ID: id, Kind: k, Room: room, Name: room + " " + name, Product: "Lampeudtag", Set: func(l int) {
			h.mu.Lock()
			h.sets = append(h.sets, fmt.Sprintf("%d=%d", id, l))
			h.mu.Unlock()
			go h.Update(id, int64(l))
		}}
	}
	ds := []Device{dev(11, Light, "Kitchen", "ceiling"), dev(12, Dimmer, "Living room", "table"), dev(13, Contact, "Hall", "door"),
		dev(14, Temperature, "Bath", "temperature"), dev(15, Plug, "Kitchen", "fan")}
	for i := range more {
		ds = append(ds, dev(100+i, Light, fmt.Sprintf("Room %d", i%20), fmt.Sprintf("lamp %d", i)))
	}
	n, err := Start(Config{Name: "IHCore", Version: "1.2.3-dev", Vendor: TestVendor, Product: TestProduct, Port: -1, NoNotice: true,
		Load: func() ([]byte, error) {
			if h.saved == nil {
				return nil, os.ErrNotExist
			}
			return h.saved, nil
		}, Save: func(b []byte) error { h.mu.Lock(); h.saved = b; h.mu.Unlock(); return nil }}, ds)
	if err != nil {
		t.Fatal(err)
	}
	h.Node = n
	t.Cleanup(n.Close)
	return h
}

func one(e uint16, c, a uint32) wanted { return wanted{endpoint: e, cluster: c, attribute: a} }

var everything = wanted{anyEndpoint: true, anyCluster: true, anyAtt: true}

func TestWholeWay(t *testing.T) {
	h := start(t, nil, 0)
	p := newPhone(t, h.Node)
	if r := p.pair(h.st.Passcode); r != secureInvalid {
		t.Error("paired although closed:", r)
	}
	if err := h.OpenWindow(); err != nil {
		t.Fatal(err)
	}
	if r := p.pair(h.st.Passcode%1000 + 1000); r != secureInvalid {
		t.Error("wrong code:", r)
	}
	if r := p.pair(h.st.Passcode); r != 0 {
		t.Fatal("right code:", r)
	}
	if v := p.read(one(0, clBasic, 3))[path{0, clBasic, 3}]; string(v.data) != "IHCore" {
		t.Error(v)
	}
	if _, s := p.command(0, clGeneral, 4, false, nil); s != ok {
		t.Error(s)
	}
	if len(h.Status().Apps) != 0 {
		t.Error("complete without a certificate")
	}
	p.add(0x99)
	if len(h.Status().Apps) != 0 {
		t.Error("stored before it was complete")
	}
	p.finish(0x99)
	if st := h.Status(); len(st.Apps) != 1 || st.Open {
		t.Errorf("%+v", st)
	}

	// everything there is
	h.Update(13, 1)
	h.Update(14, -1234)
	g := p.read(everything)
	for k, want := range map[path]string{
		{2, clBridged, 5}: "Kitchen ceiling", {0, clBasic, 10}: "1.2.3-dev", {3, clBridged, 3}: "Lampeudtag",
	} {
		if s, _ := g[k].Text(); s != want {
			t.Errorf("%+v: %q", k, s)
		}
	}
	if v, _ := g[path{5, clTemperature, 0}].Int(); v != -1234 {
		t.Error(v)
	}
	if on, known := g[path{4, clBoolean, 0}].Bool(); on || !known {
		t.Error("an open door is no contact")
	}
	if v := g[path{0, clBasic, 9}].num; v != 0x010203 {
		t.Errorf("version %x", v)
	}
	if r := g[path{1, clActions, 1}].Items(); len(r) != 4 || string(r[2].Get(1).data) != "Kitchen" || len(r[2].Get(3).Items()) != 2 {
		t.Errorf("%+v", r)
	}
	if n := len(g[path{1, clDescriptor, 3}].Items()); n != 5 {
		t.Error("devices of the bridge:", n)
	}
	for at, want := range map[wanted]status{one(9, 6, 0): unsupportedEndpoint, one(2, 8, 0): unsupportedCluster, one(2, 6, 99): unsupportedAttribute} {
		if v := p.read(at)[path{at.endpoint, at.cluster, at.attribute}]; status(v.Get(0).num) != want {
			t.Errorf("%+v: %+v", at, v)
		}
	}

	// switching
	for _, c := range []struct {
		e, cl, id uint64
		f         func(w *Writer)
		want      string
	}{
		{2, 6, 1, nil, "11=100"}, {3, 6, 1, nil, "12=100"}, {3, 6, 0, nil, "12=0"},
		{3, 8, 0, func(w *Writer) { w.Uint(0, 127); w.Uint(3, 0); w.Uint(4, 0) }, ""}, // off, and not told to switch on
		{3, 8, 4, func(w *Writer) { w.Uint(0, 127) }, "12=50"}, {3, 8, 6, func(w *Writer) { w.Uint(0, 1); w.Uint(1, 25) }, "12=40"},
		{3, 6, 2, nil, "12=0"}, {3, 6, 1, nil, "12=40"}, // as bright as before
	} {
		if _, s := p.command(c.e, c.cl, c.id, false, c.f); s != ok {
			t.Error(c, s)
		}
		if got := h.did(); got != c.want {
			t.Errorf("command %d of cluster %d: %q, want %q", c.id, c.cl, got, c.want)
		}
		time.Sleep(10 * time.Millisecond) // the house reports back
	}
	if _, s := p.command(4, 6, 1, false, nil); s != unsupportedCluster {
		t.Error("switched a door:", s)
	}

	// telling about changes
	g = p.subscribe(0, 30, wanted{anyEndpoint: true, cluster: clOnOff}, wanted{anyEndpoint: true, cluster: clBoolean})
	if len(g) != 4 {
		t.Errorf("%+v", g)
	}
	if !h.Status().Apps[0].Active {
		t.Error("the app listens, but does not count as connected")
	}
	h.Update(13, 0)
	h.Update(14, 2000) // not asked for
	m, good := p.hear(2 * time.Second)
	if !good {
		t.Fatal("no news")
	}
	if g := p.reports(m); len(g) != 1 || g[path{4, clBoolean, 0}].num != 1 {
		t.Errorf("%+v", g)
	}

	// a second app may only look
	view1 := func(w *Writer) {
		w.Array(2)
		for _, a := range []access{{Privilege: administer, Mode: 2, Subjects: []uint64{0x7777}}, {Privilege: view, Mode: 2}} {
			a.write(w, 1)
		}
		w.End()
	}
	if s := p.set(one(0, clAccess, 0), view1); s != ok {
		t.Error(s)
	}
	if _, s := p.command(2, 6, 1, false, nil); s != unsupportedAccess || h.did() != "" {
		t.Error("switched without permission:", s)
	}
	if v := p.read(one(2, 6, 0)); len(v) != 1 {
		t.Error("may look")
	}

	// after a restart
	h.Close()
	h2 := start(t, h, 0)
	p2 := newPhone(t, h2.Node)
	p2.root, p2.rootC, p2.key, p2.noc, p2.ipk = p.root, p.rootC, p.key, p.noc, p.ipk
	if r := p2.connect(0x99); r != 0 {
		t.Fatal(r)
	}
	if !h2.Remove(1) || h2.Remove(1) {
		t.Error("remove")
	}
	if r := p2.connect(0x99); r != secureNoSharedRoot {
		t.Error("connected after it was removed:", r)
	}
	if strings.Contains(string(h2.saved), `"IPK"`) {
		t.Error("keys of a removed app are kept")
	}
}

func TestSecondAppAndUndo(t *testing.T) {
	h := start(t, nil, 0)
	h.OpenWindow()
	p := newPhone(t, h.Node)
	p.pair(h.st.Passcode)
	p.add(5)
	p.finish(5)
	// the first app opens the controller with a code that it made up
	salt := random(16)
	v, _ := newVerifier(1234567, salt, 1000)
	open := func(w *Writer) {
		w.Uint(0, 180)
		w.Data(1, append(bytes.Clone(v.w0), v.l.bytes()...))
		w.Uint(2, 77)
		w.Uint(3, 1000)
		w.Data(4, salt)
	}
	if _, s := p.command(0, clAdmin, 0, false, open); s != needsTimed {
		t.Error(s)
	}
	if _, s := p.command(0, clAdmin, 2, true, nil); s != adminClosed {
		t.Errorf("%x", s)
	}
	if _, s := p.command(0, clAdmin, 0, true, open); s != ok {
		t.Fatal(s)
	}
	if h.Status().Open {
		t.Error("the code on the web page is not the right one now")
	}
	q := newPhone(t, h.Node)
	if r := q.pair(h.st.Passcode); r == 0 {
		t.Error("own code works while an app opened it")
	}
	if r := q.pair(1234567); r != 0 {
		t.Fatal(r)
	}
	q.add(6)
	h.call(h.expire) // the time is over before it was complete
	if r := q.connect(6); r != secureNoSharedRoot {
		t.Error("half added:", r)
	}
	if n := len(h.Status().Apps); n != 1 {
		t.Error(n)
	}
	if r := q.pair(1234567); r != 0 {
		t.Fatal("not again:", r)
	}
	q.add(6)
	q.finish(6)
	if n := len(h.Status().Apps); n != 2 {
		t.Error(n)
	}
	// each app sees only its own entries of who may do what
	if a := q.read(one(0, clAccess, 0))[path{0, clAccess, 0}].Items(); len(a) != 1 || a[0].Get(0xFE).num != 3 { // 2 was the half added one
		t.Errorf("%+v", a)
	}
	if _, s := q.command(0, clCredentials, 10, false, func(w *Writer) { w.Uint(0, 3) }); s != ok {
		t.Error(s)
	}
	for i := 0; len(h.Status().Apps) != 1; i++ {
		if time.Sleep(50 * time.Millisecond); i > 40 {
			t.Fatal("not removed")
		}
	}
}

func TestChangeWhatIsOffered(t *testing.T) {
	h := start(t, nil, 0)
	h.OpenWindow()
	p := newPhone(t, h.Node)
	p.pair(h.st.Passcode)
	p.add(5)
	p.finish(5)
	h.Update(13, 1)
	p.subscribe(0, 30, everything)
	var ds []Device
	h.call(func() {
		for _, d := range h.model.devices {
			if d.ID != 12 {
				ds = append(ds, d.Device)
			}
		}
	})
	h.SetDevices(append(ds, Device{ID: 77, Kind: Light, Name: "Garage lamp", Room: "Garage"}))
	m, good := p.hear(2 * time.Second)
	if !good {
		t.Fatal("no news")
	}
	g := p.reports(m)
	if v := g[path{1, clDescriptor, 3}].Items(); len(v) != 5 || v[4].num != 7 {
		t.Errorf("%+v", v)
	}
	if s, _ := g[path{7, clBridged, 5}].Text(); s != "Garage lamp" || !g[path{7, clOnOff, 0xFFFD}].Exists() {
		t.Error("the new one is not told completely")
	}
	if on, _ := p.read(one(4, clBoolean, 0))[path{4, clBoolean, 0}].Bool(); on {
		t.Error("the door forgot that it is open")
	}
	if v := p.read(one(3, clOnOff, 0))[path{3, clOnOff, 0}]; status(v.Get(0).num) != unsupportedEndpoint {
		t.Errorf("%+v", v)
	}
}

// The battery of a wireless product is told when it is known, and when it changes.
func TestBattery(t *testing.T) {
	h := start(t, nil, 0)
	var ds []Device
	h.call(func() {
		for _, d := range h.model.devices {
			ds = append(ds, d.Device)
		}
	})
	slices.SortFunc(ds, func(a, b Device) int { return a.ID - b.ID })
	ds = append(ds, Device{ID: 16, Kind: Smoke, Name: "Hall smoke", Battery: BatteryOK})
	h.SetDevices(ds)
	h.Update(13, 1)
	h.OpenWindow()
	p := newPhone(t, h.Node)
	p.pair(h.st.Passcode)
	p.add(5)
	p.finish(5)
	num := func(g got, e uint16, c, a uint32) uint64 {
		t.Helper()
		v, there := g[path{e, c, a}]
		if !there {
			t.Fatalf("nothing about %d/%#x/%d in %+v", e, c, a, g)
		}
		if b, yes := v.Bool(); yes && b {
			return 1
		}
		return v.num
	}
	news := func() got {
		t.Helper()
		m, good := p.hear(2 * time.Second)
		if !good {
			t.Fatal("no news")
		}
		return p.reports(m)
	}
	g := p.subscribe(0, 30, everything)
	if _, there := g[path{4, clPower, 0}]; there {
		t.Error("the door has a battery that nobody has heard of")
	}
	if num(g, 7, clPower, batLevel) != 0 || num(g, 7, clPower, batReplace) != 0 || num(g, 7, clSmoke, 3) != 0 || num(g, 7, clPower, 0xFFFC) != 2 ||
		len(g[path{7, clDescriptor, 0}].Items()) != 3 {
		t.Errorf("%+v", g)
	}
	if l := g[path{7, clPower, 31}].Items(); len(l) != 1 || l[0].num != 7 {
		t.Errorf("%+v", l)
	}

	// the door is heard for the first time, and the smoke alarm gets low
	ds[2].Battery, ds[5].Battery = BatteryOK, BatteryLow
	h.SetDevices(ds)
	g = news()
	if num(g, 4, clPower, batLevel) != 0 || num(g, 4, clPower, 0) != 1 || len(g[path{4, clDescriptor, 0}].Items()) != 3 ||
		!slices.ContainsFunc(g[path{4, clDescriptor, 1}].Items(), func(v Value) bool { return v.num == clPower }) {
		t.Errorf("%+v", g)
	}
	if num(g, 7, clPower, batLevel) != 1 || num(g, 7, clPower, batReplace) != 1 || num(g, 7, clSmoke, 3) != 1 || num(g, 7, clSmoke, 0) != 3 {
		t.Errorf("%+v", g)
	}
	if _, told := g[path{1, clDescriptor, 3}]; told {
		t.Error("the list of devices is the same as before")
	}
	if on, _ := p.read(one(4, clBoolean, 0))[path{4, clBoolean, 0}].Bool(); on {
		t.Error("the door forgot that it is open")
	}
	h.Update(16, 1)
	if g = news(); num(g, 7, clSmoke, 0) != 1 || num(g, 7, clSmoke, 1) != 2 {
		t.Errorf("smoke matters more than the battery: %+v", g)
	}

	// the same again is no news; taken out of the list of products it is
	h.SetDevices(ds)
	ds[2].Battery = NoBattery
	h.SetDevices(ds)
	if g = news(); len(g) != 2 || len(g[path{4, clDescriptor, 0}].Items()) != 2 {
		t.Errorf("%+v", g)
	}
	if v := p.read(one(4, clPower, 0))[path{4, clPower, 0}]; status(v.Get(0).num) != unsupportedCluster {
		t.Errorf("%+v", v)
	}
}

func TestLargeHouse(t *testing.T) {
	h := start(t, nil, 400)
	h.OpenWindow()
	p := newPhone(t, h.Node)
	p.pair(h.st.Passcode)
	p.add(5)
	p.finish(5)
	g := p.read(everything)
	if n := len(g[path{1, clDescriptor, 3}].Items()); n != 405 { // too long for one message
		t.Error(n)
	}
	if n := len(g[path{1, clActions, 1}].Items()); n != 24 {
		t.Error(n)
	}
	if s, _ := g[path{406, clBridged, 5}].Text(); s != "Room 19 lamp 399" {
		t.Error(s)
	}
}

// Devices keep their numbers when the project changes.
func TestEndpointsStay(t *testing.T) {
	var saved []byte
	node := func(ids ...int) *Node {
		var ds []Device
		for _, id := range ids {
			ds = append(ds, Device{ID: id, Kind: Light})
		}
		n, err := newNode(Config{Load: func() ([]byte, error) {
			if saved == nil {
				return nil, errors.New("none")
			}
			return saved, nil
		}, Save: func(b []byte) error { saved = b; return nil }}, ds)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	a := node(1, 2, 3)
	b := node(5, 3, 1)
	if a.model.devices[3].endpoint != b.model.devices[3].endpoint || b.model.devices[5].endpoint != 5 || b.endpoint(3) != nil {
		t.Errorf("%+v", b.st.Endpoints)
	}
	if c := node(2); c.model.devices[2].endpoint != a.model.devices[2].endpoint {
		t.Error("came back as another one")
	}
	if a.st.Passcode != b.st.Passcode || a.st.Unique != b.st.Unique {
		t.Error("another code after a restart")
	}
}

func TestLostMessages(t *testing.T) {
	h := start(t, nil, 0)
	h.OpenWindow()
	var mu sync.Mutex
	i := 0
	h.call(func() {
		write := h.write
		h.write = func(b []byte, to netip.AddrPort) { // every third packet gets lost
			mu.Lock()
			i++
			lost := i%3 == 0
			mu.Unlock()
			if !lost {
				write(b, to)
			}
		}
	})
	p := newPhone(t, h.Node)
	if r := p.pair(h.st.Passcode); r != 0 {
		t.Fatal(r)
	}
	p.add(5)
	p.finish(5)
	if len(p.read(everything)) < 100 {
		t.Error("incomplete")
	}
}

func TestWindowOfCounters(t *testing.T) {
	var w window
	for _, c := range []struct {
		n    uint32
		want bool
	}{{100, true}, {100, false}, {102, true}, {101, true}, {101, false}, {200, true}, {136, false}, {137, true}, {137, false}, {5, false}} {
		if w.fresh(c.n) != c.want {
			t.Error(c)
		}
	}
}

func TestShort(t *testing.T) {
	for in, want := range map[string]string{"abc": "abc", "abcdef": "abcde", "abcd\u00f8": "abcd", "abc\u00f8x": "abc\u00f8"} {
		if got := short(in, 5); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for in, want := range map[string]uint64{"0.6.0": 0x000600, "0.6.0-dev": 0x000600, "1.2": 0x010200, "": 0, "2.300.1": 0x02FF01} {
		if got := versionNumber(in); got != want {
			t.Errorf("%q: %x", in, got)
		}
	}
}

func TestDNS(t *testing.T) {
	m := &mdns{port: 5540, host: "HOST"}
	s := pairing{discr: 3840, own: true, id: "0123456789ABCDEF"}.service(&Node{cfg: Config{Name: "IHCore", Vendor: TestVendor, Product: TestProduct}})
	rs := append(s.records("HOST", 5540), m.hostRecords(&link{v6: []netip.Addr{netip.MustParseAddr("fe80::1")}, v4: []netip.Addr{netip.MustParseAddr("192.0.2.1")}})...)
	all := packets(0, rs, nil, dnsTTL)
	if len(all) != 1 {
		t.Fatal(len(all), "packets")
	}
	var names []string
	p, at := all[0], 12
	for range binary.BigEndian.Uint16(p[6:]) {
		name, next, ok := parseName(p, at)
		if !ok {
			t.Fatal("bad name")
		}
		names = append(names, name)
		at = next + 10 + int(binary.BigEndian.Uint16(p[next+8:]))
	}
	if at != len(p) || len(names) != 10 || !slices.Contains(names, "_L3840._sub._matterc._udp.local") || names[8] != "HOST.local" {
		t.Error(at, len(p), names)
	}
	for _, p := range packets(0, slices.Repeat(rs, 20), nil, dnsTTL) {
		if len(p) > dnsLimit {
			t.Error(len(p))
		}
	}
	// two questions, the second with a name that points into the first
	q := append([]byte{0, 7, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 8}, "_matterc\x04_udp\x05local\x00\x00\x0c\x80\x01\x03_CM\x04_sub\xc0\x0c\x00\x0c\x00\x01"...)
	qs, id, ok := parseQuestions(q)
	if !ok || id != 7 || len(qs) != 2 || qs[0].name != "_matterc._udp.local" || !qs[0].direct || qs[1].name != "_CM._sub._matterc._udp.local" || qs[1].direct {
		t.Error(qs, id, ok)
	}
	if _, _, ok := parseQuestions([]byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0xC0, 0x0C, 0, 1, 0, 1}); ok {
		t.Error("a name that points to itself")
	}
}

func FuzzPackets(f *testing.F) {
	f.Add([]byte{4, 0, 0, 0, 1, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 5, 0x20, 1, 0, 0, 0, 0x15, 0x18})
	f.Add([]byte{0, 7, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 1, 'a', 0, 0, 1, 0, 1})
	n, err := newNode(Config{Load: func() ([]byte, error) { return nil, errors.New("none") }, Save: func([]byte) error { return nil }}, []Device{{ID: 1, Kind: Dimmer}})
	if err != nil {
		f.Fatal(err)
	}
	s := &session{id: 1, addr: netip.MustParseAddrPort("[::1]:1"), send: sealer(make([]byte, 16)), challenge: make([]byte, 16)}
	f.Fuzz(func(t *testing.T, p []byte) {
		n.packet(p, s.addr)
		parseQuestions(p)
		parseCert(p)
		for _, op := range []byte{imRead, imSubscribe, imWrite, imInvoke, imTimed} {
			n.interact(n.newExchange(s, nil), payload{protocol: protoIM, opcode: op, body: p})
		}
		clear(n.exchanges)
		clear(n.subs)
		n.safe = failSafe{}
		for len(n.jobs) > 0 {
			<-n.jobs
		}
	})
}
