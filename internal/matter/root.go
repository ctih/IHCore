package matter

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/binary"
	"log"
	"net"
	"slices"
	"time"
	"unicode/utf8"
)

// The clusters of endpoint 0: what the controller is, and what an app needs to add it
// and to say who may do what.

const (
	clDescriptor  = 0x1D
	clAccess      = 0x1F
	clBasic       = 0x28
	clGeneral     = 0x30
	clNetwork     = 0x31
	clDiagnostics = 0x33
	clAdmin       = 0x3C
	clCredentials = 0x3E
	clGroupKeys   = 0x3F

	maxFabrics = 8
	maxAccess  = 4 // entries for an app
)

// revisions of the device types.
var typeRevision = map[uint32]uint64{typeRoot: 3, typeAggregator: 2, typeBridged: 3, typePower: 1,
	0x0100: 3, 0x0101: 3, 0x010A: 3, 0x0015: 2, 0x0107: 4, 0x0302: 2, 0x0307: 2, 0x0106: 3, 0x0043: 1, 0x0076: 1}

var descriptor = &cluster{id: clDescriptor, revision: 2, attrs: []attribute{
	{id: 0, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for _, d := range c.e.types {
			w.Struct(Anon)
			w.Uint(0, uint64(d))
			w.Uint(1, typeRevision[d])
			w.End()
		}
		w.End()
	}},
	{id: 1, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for _, k := range c.e.clusters {
			w.Uint(Anon, uint64(k.id))
		}
		w.End()
	}},
	{id: 2, read: func(_ *ctx, w *Writer, t Tag) { w.Array(t); w.End() }},
	{id: 3, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for _, e := range c.n.model.endpoints {
			if e.id > c.e.id && c.e.id < firstDevice {
				w.Uint(Anon, uint64(e.id))
			}
		}
		w.End()
	}},
}}

func short(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) { // do not cut a letter in half
		limit--
	}
	return s[:limit]
}

func versionNumber(s string) (v uint64) {
	part, parts := uint64(0), 0
	for i := 0; i <= len(s) && parts < 3; i++ {
		if i < len(s) && s[i] >= '0' && s[i] <= '9' {
			part = min(part*10+uint64(s[i]-'0'), 255)
			continue
		}
		v, part = v<<8|part, 0
		parts++
		if i < len(s) && s[i] != '.' {
			break
		}
	}
	for ; parts < 3; parts++ {
		v <<= 8
	}
	return v
}

var basic = &cluster{id: clBasic, revision: 4, attrs: []attribute{
	fixed(0, dataModelRevision),
	text(1, func(c *ctx) string { return short(c.n.cfg.Name, 32) }),
	number(2, func(c *ctx) uint64 { return uint64(c.n.cfg.Vendor) }),
	text(3, func(c *ctx) string { return short(c.n.cfg.Name, 32) }),
	number(4, func(c *ctx) uint64 { return uint64(c.n.cfg.Product) }),
	{id: 5, writes: manage, read: func(c *ctx, w *Writer, t Tag) { w.Text(t, c.n.st.Label) },
		write: func(c *ctx, v Value, add bool) status {
			s, isText := v.Text()
			if !isText || len(s) > 32 {
				return constraintError
			}
			c.n.st.Label = s
			c.n.save()
			return ok
		}},
	{id: 6, writes: administer, read: func(c *ctx, w *Writer, t Tag) { w.Text(t, c.n.model.country()) },
		write: func(c *ctx, v Value, add bool) status {
			if s, isText := v.Text(); !isText || len(s) != 2 {
				return constraintError
			}
			return ok
		}},
	fixed(7, 3), text(8, func(*ctx) string { return "V3" }),
	number(9, func(c *ctx) uint64 { return versionNumber(c.n.cfg.Version) }),
	text(10, func(c *ctx) string { return short(c.n.cfg.Version, 64) }),
	text(15, func(c *ctx) string { return short(c.n.cfg.Serial, 32) }),
	text(18, func(c *ctx) string { return c.n.st.Unique }),
	{id: 19, read: func(_ *ctx, w *Writer, t Tag) {
		w.Struct(t)
		w.Uint(0, 3)
		w.Uint(1, 3)
		w.End()
	}},
	fixed(21, specVersion), fixed(22, 1),
}}

// country: the controller does not send by radio, so it does not matter where it is.
func (model) country() string { return "XX" }

// failSafe undoes what an app began to set up, if it does not finish.
type failSafe struct {
	owner  *session
	timer  *timer
	crumb  uint64
	root   []byte
	key    *ecdsa.PrivateKey
	update bool    // the key is for a new certificate of an app we know
	fabric *fabric // being added
	old    *fabric // as it was before an update
}

func (f *failSafe) armed() bool { return f.owner != nil }

func (f *failSafe) arm(n *Node, s *session, d time.Duration) {
	f.owner = s
	f.timer.stop()
	f.timer = n.after(d, n.expire)
}

// mine: a connection of the same app may go on where the pairing one ended.
func (f *failSafe) mine(s *session) bool {
	return f.owner == s || f.owner != nil && f.fabric != nil && s.fabric == f.fabric
}

// expire takes everything back that was not completed.
func (n *Node) expire() {
	f := n.safe
	if !f.armed() {
		return
	}
	n.safe = failSafe{}
	f.timer.stop()
	if f.fabric != nil {
		log.Printf("matter: an app did not finish adding the controller")
		n.dropFabricSessions(f.fabric)
	}
	if f.old != nil {
		for i, x := range n.st.Fabrics {
			if x.Index == f.old.Index {
				n.dropFabricSessions(x)
				n.st.Fabrics[i] = f.old
			}
		}
	}
	if f.owner.peerNode == 0 {
		n.closeSession(f.owner, true)
	}
	n.changed(0, clCredentials)
	n.changed(0, clGeneral)
	n.announce()
}

func (n *Node) dropFabricSessions(f *fabric) {
	for _, s := range n.sessions {
		if s.fabric == f && s != n.safe.owner {
			n.closeSession(s, false)
		}
	}
}

func generalAnswer(w *Writer, code uint64) {
	w.Uint(0, code)
	w.Text(1, "")
}

var general = &cluster{id: clGeneral, revision: 2, attrs: []attribute{
	{id: 0, writes: administer, read: func(c *ctx, w *Writer, t Tag) { w.Uint(t, c.n.safe.crumb) },
		write: func(c *ctx, v Value, add bool) status {
			u, isNum := v.Uint()
			if !isNum {
				return constraintError
			}
			c.n.safe.crumb = u
			return ok
		}},
	{id: 1, read: func(_ *ctx, w *Writer, t Tag) {
		w.Struct(t)
		w.Uint(0, 60)
		w.Uint(1, 900)
		w.End()
	}},
	fixed(2, 0), fixed(3, 0), fixedBool(4, true),
}, commands: []command{
	{id: 0, answer: 1, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // ArmFailSafe
		n := c.n
		sec, good := v.Get(0).Uint()
		crumb, _ := v.Get(1).Uint()
		switch {
		case !good:
			return invalidCommand
		case n.safe.armed() && !n.safe.mine(c.s), c.s.peerNode != 0 && !n.safe.armed() && n.setup.open:
			generalAnswer(w, 4) // busy with another app
			return ok
		case sec == 0:
			owner := n.safe.owner
			n.expire()
			if owner == c.s {
				c.s.closed = false // it still gets its answer
			}
		default:
			n.safe.arm(n, c.s, time.Duration(min(sec, 900))*time.Second)
			n.safe.crumb = crumb
			n.changed(0, clGeneral, 0)
		}
		generalAnswer(w, 0)
		return ok
	}},
	{id: 2, answer: 3, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // SetRegulatoryConfig
		if crumb, good := v.Get(2).Uint(); good {
			c.n.safe.crumb = crumb
		}
		generalAnswer(w, 0)
		return ok
	}},
	{id: 4, answer: 5, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // CommissioningComplete
		n := c.n
		switch {
		case !n.safe.armed():
			generalAnswer(w, 3)
			return ok
		case c.s.peerNode == 0 || !n.safe.mine(c.s):
			generalAnswer(w, 2)
			return ok
		}
		f := n.safe
		n.safe = failSafe{}
		f.timer.stop()
		if f.fabric != nil {
			n.st.Fabrics = append(n.st.Fabrics, f.fabric)
			log.Printf("matter: added to an app")
		}
		n.save()
		n.changed(0, clGeneral, 0)
		n.changed(0, clCredentials)
		n.closeWindow()
		generalAnswer(w, 0)
		return ok
	}},
}}

// The controller sets up its network itself. To Matter it is on a cable.
var network = &cluster{id: clNetwork, revision: 2, features: 4, attrs: []attribute{
	fixed(0, 1),
	{id: 1, reads: administer, read: func(_ *ctx, w *Writer, t Tag) {
		w.Array(t)
		w.Struct(Anon)
		w.Data(0, []byte("lan"))
		w.Bool(1, true)
		w.End()
		w.End()
	}},
	{id: 4, writes: administer, read: func(_ *ctx, w *Writer, t Tag) { w.Bool(t, true) },
		write: func(c *ctx, v Value, add bool) status {
			if on, good := v.Bool(); !good || !on {
				return constraintError
			}
			return ok
		}},
	fixedNull(5), fixedNull(6), fixedNull(7),
}}

var diagnostics = &cluster{id: clDiagnostics, revision: 2, attrs: []attribute{
	{id: 0, read: func(_ *ctx, w *Writer, t Tag) {
		w.Array(t)
		defer w.End()
		ifs, _ := net.Interfaces()
		for _, i := range ifs {
			if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 || len(i.HardwareAddr) != 6 {
				continue
			}
			w.Struct(Anon)
			w.Text(0, short(i.Name, 32))
			w.Bool(1, i.Flags&net.FlagRunning != 0)
			w.Null(2)
			w.Null(3)
			w.Data(4, i.HardwareAddr)
			v4, v6 := addresses(i)
			w.Array(5)
			for _, a := range v4 {
				w.Data(Anon, a.AsSlice())
			}
			w.End()
			w.Array(6)
			for _, a := range v6[:min(len(v6), 8)] {
				w.Data(Anon, a.AsSlice())
			}
			w.End()
			w.Uint(7, 2) // a cable
			w.End()
		}
	}},
	number(1, func(c *ctx) uint64 { return uint64(c.n.st.Boots & 0xFFFF) }),
	number(2, func(c *ctx) uint64 { return uint64(time.Since(c.n.booted) / time.Second) }),
	fixedBool(8, false),
}, commands: []command{
	{id: 0, answer: none, needs: manage, run: func(*ctx, Value, *Writer) status { return constraintError }}, // no test events
	{id: 1, answer: 2, run: func(c *ctx, _ Value, w *Writer) status {
		w.Uint(0, uint64(time.Since(c.n.booted)/time.Millisecond))
		w.Null(1)
		return ok
	}},
}}

const (
	adminBusy    = 2<<8 | failure
	adminBadCode = 3<<8 | failure
	adminClosed  = 4<<8 | failure
)

// Opening the controller for one more app, from an app that has it already.
var admin = &cluster{id: clAdmin, revision: 1, attrs: []attribute{
	{id: 0, read: func(c *ctx, w *Writer, t Tag) {
		if c.n.setup.open && !c.n.setup.own {
			w.Uint(t, 1)
		} else {
			w.Uint(t, 0)
		}
	}},
	{id: 1, read: func(c *ctx, w *Writer, t Tag) {
		if c.n.setup.byFabric == 0 {
			w.Null(t)
			return
		}
		w.Uint(t, uint64(c.n.setup.byFabric))
	}},
	{id: 2, read: func(c *ctx, w *Writer, t Tag) {
		if c.n.setup.byFabric == 0 {
			w.Null(t)
			return
		}
		w.Uint(t, uint64(c.n.setup.byVendor))
	}},
}, commands: []command{
	{id: 0, answer: none, needs: administer, timed: true, run: func(c *ctx, v Value, _ *Writer) status {
		sec, ok1 := v.Get(0).Uint()
		b, ok2 := v.Get(1).Data()
		discr, ok3 := v.Get(2).Uint()
		rounds, ok4 := v.Get(3).Uint()
		salt, ok5 := v.Get(4).Data()
		if !(ok1 && ok2 && ok3 && ok4 && ok5) || discr > 0xFFF || rounds < 1000 || rounds > 100000 || len(salt) < 16 || len(salt) > 32 || c.s.fabric == nil {
			return adminBadCode
		}
		if c.n.setup.open || c.n.safe.armed() {
			return adminBusy
		}
		p, good := parseVerifier(b)
		if !good {
			return adminBadCode
		}
		c.n.openWindow(pairing{verifier: p, salt: bytes.Clone(salt), rounds: int(rounds), discr: uint16(discr),
			byFabric: c.s.fabric.Index, byVendor: c.s.fabric.Vendor}, time.Duration(min(sec, 900))*time.Second)
		return ok
	}},
	{id: 2, answer: none, needs: administer, timed: true, run: func(c *ctx, _ Value, _ *Writer) status {
		if !c.n.setup.open {
			return adminClosed
		}
		c.n.closeWindow()
		return ok
	}},
}}

// signProof signs with the key of the controller, for this connection only.
func (c *ctx) signProof(data []byte, w *Writer) {
	w.Data(0, data)
	w.Data(1, sign(c.n.proof.key, data, c.s.challenge))
}

func nocAnswer(w *Writer, code uint64, index byte) status {
	w.Uint(0, code)
	if index != 0 {
		w.Uint(1, uint64(index))
	}
	return ok
}

const (
	nocBadKey      = 1
	nocBad         = 3
	nocNoRequest   = 4
	nocFull        = 5
	nocBadSubject  = 6
	nocConflict    = 9
	nocSameLabel   = 10
	nocWrongFabric = 11
)

var credentials = &cluster{id: clCredentials, revision: 1, attrs: []attribute{
	{id: 0, reads: administer, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for _, f := range c.n.fabrics() {
			if c.filtered && f != c.s.fabric {
				continue
			}
			w.Struct(Anon)
			if f == c.s.fabric { // nobody else's business
				w.Data(1, f.NOC)
				if len(f.ICAC) > 0 {
					w.Data(2, f.ICAC)
				} else {
					w.Null(2)
				}
			}
			w.Uint(0xFE, uint64(f.Index))
			w.End()
		}
		w.End()
	}},
	{id: 1, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for _, f := range c.n.fabrics() {
			if c.filtered && f != c.s.fabric {
				continue
			}
			w.Struct(Anon)
			w.Data(1, f.root.key)
			w.Uint(2, uint64(f.Vendor))
			w.Uint(3, f.ID)
			w.Uint(4, f.Node)
			w.Text(5, f.Label)
			w.Uint(0xFE, uint64(f.Index))
			w.End()
		}
		w.End()
	}},
	fixed(2, maxFabrics),
	number(3, func(c *ctx) uint64 { return uint64(len(c.n.fabrics())) }),
	{id: 4, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for _, f := range c.n.fabrics() {
			w.Data(Anon, f.Root)
		}
		w.End()
	}},
	number(5, func(c *ctx) uint64 {
		if c.s.fabric == nil {
			return 0
		}
		return uint64(c.s.fabric.Index)
	}),
}, commands: []command{
	{id: 0, answer: 1, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // AttestationRequest
		nonce, good := v.Get(0).Data()
		if !good || len(nonce) != 32 {
			return invalidCommand
		}
		var e Writer
		e.Struct(Anon)
		e.Data(1, c.n.proof.Declaration)
		e.Data(2, nonce)
		e.Uint(3, 0)
		e.End()
		c.signProof(e.Bytes(), w)
		return ok
	}},
	{id: 2, answer: 3, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // CertificateChainRequest
		switch u, _ := v.Get(0).Uint(); u {
		case 1:
			w.Data(0, c.n.proof.Cert)
		case 2:
			w.Data(0, c.n.proof.Maker)
		default:
			return invalidCommand
		}
		return ok
	}},
	{id: 4, answer: 5, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // CSRRequest
		nonce, good := v.Get(0).Data()
		update, _ := v.Get(1).Bool()
		switch {
		case !good || len(nonce) != 32:
			return invalidCommand
		case !c.n.safe.mine(c.s):
			return failsafeRequired
		case update && c.s.peerNode == 0:
			return invalidCommand
		}
		key := newKey()
		csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{RawSubject: der(derSeq,
			der(derSet, der(derSeq, der(derOID, []byte{0x55, 4, 10}), der(derUTF8, []byte("CSR")))))}, key)
		if err != nil {
			return failure
		}
		c.n.safe.key, c.n.safe.update = key, update
		var e Writer
		e.Struct(Anon)
		e.Data(1, csr)
		e.Data(2, nonce)
		e.End()
		c.signProof(e.Bytes(), w)
		return ok
	}},
	{id: 6, answer: 8, needs: administer, run: func(c *ctx, v Value, w *Writer) status { return c.n.addFabric(c, v, w) }},
	{id: 7, answer: 8, needs: administer, run: func(c *ctx, v Value, w *Writer) status { return c.n.updateFabric(c, v, w) }},
	{id: 9, answer: 8, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // UpdateFabricLabel
		label, good := v.Get(0).Text()
		if !good || len(label) > 32 {
			return constraintError
		}
		if c.s.fabric == nil {
			return invalidCommand
		}
		for _, f := range c.n.fabrics() {
			if f != c.s.fabric && label != "" && f.Label == label {
				return nocAnswer(w, nocSameLabel, c.s.fabric.Index)
			}
		}
		c.s.fabric.Label = label
		c.n.save()
		c.n.tell()
		c.n.changed(0, clCredentials, 1)
		return nocAnswer(w, 0, c.s.fabric.Index)
	}},
	{id: 10, answer: 8, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // RemoveFabric
		u, good := v.Get(0).Uint()
		if !good || u == 0 || u > 254 {
			return constraintError
		}
		if !slices.ContainsFunc(c.n.st.Fabrics, func(f *fabric) bool { return f.Index == byte(u) }) {
			return nocAnswer(w, nocWrongFabric, 0)
		}
		// after the answer, which may go to the app that is removed
		c.n.after(300*time.Millisecond, func() { c.n.removeFabric(byte(u), nil) })
		return nocAnswer(w, 0, byte(u))
	}},
	{id: 11, answer: none, needs: administer, run: func(c *ctx, v Value, _ *Writer) status { // AddTrustedRootCertificate
		b, good := v.Get(0).Data()
		if !good {
			return invalidCommand
		}
		if !c.n.safe.mine(c.s) {
			return failsafeRequired
		}
		root, err := parseCert(b)
		if err != nil || root.check(root) != nil {
			return invalidCommand
		}
		c.n.safe.root = root.raw
		return ok
	}},
}}

// addFabric makes the controller part of an app: AddNOC.
func (n *Node) addFabric(c *ctx, v Value, w *Writer) status {
	noc, ok1 := v.Get(0).Data()
	icac, _ := v.Get(1).Data()
	ipk, ok2 := v.Get(2).Data()
	subject, ok3 := v.Get(3).Uint()
	vendor, ok4 := v.Get(4).Uint()
	switch {
	case !(ok1 && ok2 && ok3 && ok4) || len(ipk) != 16 || vendor > 0xFFFF:
		return invalidCommand
	case !n.safe.mine(c.s):
		return failsafeRequired
	case n.safe.fabric != nil || n.safe.update:
		return constraintError
	case n.safe.key == nil:
		return nocAnswer(w, nocNoRequest, 0)
	case n.safe.root == nil:
		return nocAnswer(w, nocBad, 0)
	case len(n.st.Fabrics) >= maxFabrics:
		return nocAnswer(w, nocFull, 0)
	case subject == 0 || subject >= 0xFFFFFFF000000000 && subject>>32 != 0xFFFFFFFD:
		return nocAnswer(w, nocBadSubject, 0)
	}
	f := &fabric{Vendor: uint16(vendor), Root: n.safe.root, NOC: bytes.Clone(noc), ICAC: bytes.Clone(icac), Secret: secretOf(n.safe.key),
		IPK: bytes.Clone(ipk), ACL: []access{{Privilege: administer, Mode: byCertificate, Subjects: []uint64{subject}}}}
	root, err := parseCert(f.Root)
	if err != nil {
		return nocAnswer(w, nocBad, 0)
	}
	cert, err := chain(noc, icac, root)
	if err != nil {
		return nocAnswer(w, nocBad, 0)
	}
	if !bytes.Equal(cert.key, publicOf(n.safe.key)) {
		return nocAnswer(w, nocBadKey, 0)
	}
	f.ID, f.Node = cert.fabric, cert.node
	if err := f.ready(); err != nil {
		return nocAnswer(w, nocBad, 0)
	}
	for _, o := range n.st.Fabrics {
		if o.ID == f.ID && bytes.Equal(o.root.key, root.key) {
			return nocAnswer(w, nocConflict, 0)
		}
	}
	for {
		n.st.LastFabric = n.st.LastFabric%254 + 1
		if !slices.ContainsFunc(n.st.Fabrics, func(o *fabric) bool { return o.Index == n.st.LastFabric }) {
			break
		}
	}
	f.Index = n.st.LastFabric
	n.safe.fabric, n.safe.key = f, nil
	if c.s.peerNode == 0 {
		c.s.fabric = f
	}
	n.changed(0, clCredentials)
	n.changed(0, clAccess)
	n.announce()
	return nocAnswer(w, 0, f.Index)
}

// updateFabric gives the controller a new certificate in an app: UpdateNOC.
func (n *Node) updateFabric(c *ctx, v Value, w *Writer) status {
	noc, good := v.Get(0).Data()
	icac, _ := v.Get(1).Data()
	old := c.s.fabric
	switch {
	case !good || old == nil || c.s.peerNode == 0:
		return invalidCommand
	case !n.safe.mine(c.s):
		return failsafeRequired
	case n.safe.key == nil || !n.safe.update:
		return nocAnswer(w, nocNoRequest, 0)
	}
	cert, err := chain(noc, icac, old.root)
	if err != nil || cert.fabric != old.ID {
		return nocAnswer(w, nocBad, 0)
	}
	if !bytes.Equal(cert.key, publicOf(n.safe.key)) {
		return nocAnswer(w, nocBadKey, 0)
	}
	f := *old
	f.NOC, f.ICAC, f.Secret, f.Node = bytes.Clone(noc), bytes.Clone(icac), secretOf(n.safe.key), cert.node
	if err := f.ready(); err != nil {
		return nocAnswer(w, nocBad, 0)
	}
	for i, o := range n.st.Fabrics {
		if o == old {
			n.st.Fabrics[i] = &f
			n.safe.old, n.safe.key = old, nil
			for _, s := range n.sessions {
				if s.fabric == old {
					s.fabric = &f
				}
			}
			n.changed(0, clCredentials)
			n.announce()
			return nocAnswer(w, 0, f.Index)
		}
	}
	return nocAnswer(w, nocWrongFabric, 0)
}

func (n *Node) removeFabric(index byte, _ *session) bool {
	i := slices.IndexFunc(n.st.Fabrics, func(f *fabric) bool { return f.Index == index })
	if i < 0 {
		return false
	}
	f := n.st.Fabrics[i]
	n.st.Fabrics = slices.Delete(n.st.Fabrics, i, i+1)
	n.save()
	for _, s := range n.sessions {
		if s.fabric == f {
			n.closeSession(s, true)
		}
	}
	log.Printf("matter: removed from an app")
	n.changed(0, clCredentials)
	n.announce()
	n.tell()
	return true
}

func (a access) write(w *Writer, index byte) {
	w.Struct(Anon)
	w.Uint(1, uint64(a.Privilege))
	w.Uint(2, uint64(a.Mode))
	if len(a.Subjects) == 0 {
		w.Null(3)
	} else {
		w.Array(3)
		for _, s := range a.Subjects {
			w.Uint(Anon, s)
		}
		w.End()
	}
	if len(a.Targets) == 0 {
		w.Null(4)
	} else {
		w.Array(4)
		for _, t := range a.Targets {
			w.Struct(Anon)
			part := func(tag Tag, set bool, v func() uint64) {
				if set {
					w.Uint(tag, v())
				} else {
					w.Null(tag)
				}
			}
			part(0, t.Cluster != nil, func() uint64 { return uint64(*t.Cluster) })
			part(1, t.Endpoint != nil, func() uint64 { return uint64(*t.Endpoint) })
			part(2, t.Type != nil, func() uint64 { return uint64(*t.Type) })
			w.End()
		}
		w.End()
	}
	w.Uint(0xFE, uint64(index))
	w.End()
}

func parseAccess(v Value) (a access, good bool) {
	p, ok1 := v.Get(1).Uint()
	m, ok2 := v.Get(2).Uint()
	if !ok1 || !ok2 || p < uint64(view) || p > uint64(administer) || m != byCertificate && m != 3 || m == 3 && p == uint64(administer) {
		return a, false
	}
	a.Privilege, a.Mode = privilege(p), uint8(m)
	for _, s := range v.Get(3).Items() {
		u, isNum := s.Uint()
		if !isNum || u == 0 {
			return a, false
		}
		a.Subjects = append(a.Subjects, u)
	}
	for _, t := range v.Get(4).Items() {
		var to target
		if u, set := t.Get(0).Uint(); set {
			c := uint32(u)
			to.Cluster = &c
		}
		if u, set := t.Get(1).Uint(); set {
			e := uint16(u)
			to.Endpoint = &e
		}
		if u, set := t.Get(2).Uint(); set {
			d := uint32(u)
			to.Type = &d
		}
		if to == (target{}) || to.Endpoint != nil && to.Type != nil {
			return a, false
		}
		a.Targets = append(a.Targets, to)
	}
	return a, len(a.Subjects) <= 4 && len(a.Targets) <= 3
}

var accessControl = &cluster{id: clAccess, revision: 2, attrs: []attribute{
	{id: 0, reads: administer, writes: administer, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for _, f := range c.n.fabrics() {
			if f == c.s.fabric { // an app sees only its own
				for _, a := range f.ACL {
					a.write(w, f.Index)
				}
			}
		}
		w.End()
	}, write: func(c *ctx, v Value, add bool) status {
		f := c.s.fabric
		if f == nil {
			return unsupportedAccess
		}
		items := v.Items()
		var list []access
		if add {
			items, list = []Value{v}, slices.Clone(f.ACL)
		} else if v.kind != tlvArray {
			return constraintError
		}
		for _, item := range items {
			a, good := parseAccess(item)
			if !good {
				return constraintError
			}
			list = append(list, a)
		}
		if len(list) > maxAccess {
			return resourceExhausted
		}
		f.ACL = list
		if f != c.n.safe.fabric {
			c.n.save()
		}
		return ok
	}},
	fixed(2, 4), fixed(3, 3), fixed(4, maxAccess),
}}

// Keys for messages to groups. The controller does not take part in groups: it has the
// one key that every app needs, and says so.
var groupKeys = &cluster{id: clGroupKeys, revision: 2, attrs: []attribute{
	{id: 0, writes: manage, read: func(_ *ctx, w *Writer, t Tag) { w.Array(t); w.End() },
		write: func(_ *ctx, v Value, add bool) status {
			if !add && len(v.Items()) == 0 {
				return ok
			}
			return resourceExhausted
		}},
	{id: 1, read: func(_ *ctx, w *Writer, t Tag) { w.Array(t); w.End() }},
	fixed(2, 0), fixed(3, 1),
}, commands: []command{
	{id: 0, answer: none, needs: administer, run: func(c *ctx, v Value, _ *Writer) status { // KeySetWrite
		set := v.Get(0)
		id, ok1 := set.Get(0).Uint()
		key, ok2 := set.Get(2).Data()
		if !ok1 || !ok2 || len(key) != 16 || c.s.fabric == nil {
			return invalidCommand
		}
		if id != 0 {
			return resourceExhausted
		}
		c.s.fabric.IPK = bytes.Clone(key)
		if err := c.s.fabric.ready(); err != nil {
			return failure
		}
		c.n.save()
		return ok
	}},
	{id: 1, answer: 2, needs: administer, run: func(c *ctx, v Value, w *Writer) status { // KeySetRead
		if id, good := v.Get(0).Uint(); !good || id != 0 {
			return notFound
		}
		w.Struct(0)
		w.Uint(0, 0)
		w.Uint(1, 0)
		for t := Tag(2); t < 8; t++ {
			w.Null(t)
		}
		w.End()
		return ok
	}},
	{id: 3, answer: none, needs: administer, run: func(_ *ctx, v Value, _ *Writer) status {
		if id, good := v.Get(0).Uint(); !good || id == 0 {
			return invalidCommand
		}
		return notFound
	}},
	{id: 4, answer: 5, needs: administer, run: func(_ *ctx, _ Value, w *Writer) status {
		w.Array(0)
		w.Uint(Anon, 0)
		w.End()
		return ok
	}},
}}

// announce tells the network where to find the controller: for apps that have it, and
// for new ones while it is open.
func (n *Node) announce() {
	if n.news == nil {
		return
	}
	var all []service
	for _, f := range n.fabrics() {
		id := hexID(f.compressed)
		all = append(all, service{kind: "_matter._tcp", name: id + "-" + hexID(binary.BigEndian.AppendUint64(nil, f.Node)),
			under: []string{"_I" + id}, text: ownTimingText()})
	}
	if n.setup.open {
		all = append(all, n.setup.service(n))
	}
	n.news.set(n.st.Unique[:16], all)
}
