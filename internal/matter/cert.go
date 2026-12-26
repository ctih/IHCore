package matter

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"time"
)

// Certificates of Matter. An app gives the controller one, signed by the app's own root,
// and all of its phones and hubs have one too. They are sent in a short form (TLV) but
// signed as ordinary X.509, so that has to be put together again to check a signature.

type certificate struct {
	raw      []byte
	node     uint64
	fabric   uint64
	tags     []uint32
	key      []byte // public key, 65 bytes
	ca       bool
	subject  []byte // names, as X.509
	issuer   []byte
	id, from []byte // key identifiers: its own and that of the issuer
	signed   []byte // what the signature is about
	sign     []byte
}

var errCert = errors.New("matter: certificate not accepted")

// DER, the format of X.509.
func der(tag byte, parts ...[]byte) []byte {
	b := bytes.Join(parts, nil)
	n := len(b)
	switch {
	case n < 0x80:
		return append([]byte{tag, byte(n)}, b...)
	case n < 0x100:
		return append([]byte{tag, 0x81, byte(n)}, b...)
	}
	return append([]byte{tag, 0x82, byte(n >> 8), byte(n)}, b...)
}

const (
	derBool      = 0x01
	derInt       = 0x02
	derBits      = 0x03
	derOctets    = 0x04
	derOID       = 0x06
	derUTF8      = 0x0C
	derPrintable = 0x13
	derIA5       = 0x16
	derUTC       = 0x17
	derTime      = 0x18
	derSeq       = 0x30
	derSet       = 0x31
	derContext   = 0xA0
)

var (
	oidMatter    = []byte{0x2B, 0x06, 0x01, 0x04, 0x01, 0x82, 0xA2, 0x7C}
	ecdsaSHA256  = der(derSeq, der(derOID, []byte{0x2A, 0x86, 0x48, 0xCE, 0x3D, 0x04, 0x03, 0x02}))
	p256Key      = der(derSeq, der(derOID, []byte{0x2A, 0x86, 0x48, 0xCE, 0x3D, 0x02, 0x01}), der(derOID, []byte{0x2A, 0x86, 0x48, 0xCE, 0x3D, 0x03, 0x01, 0x07}))
	certNameOIDs = [...]byte{1: 3, 2: 4, 3: 5, 4: 6, 5: 7, 6: 8, 7: 10, 8: 11, 9: 12, 10: 41, 11: 42, 12: 43, 13: 44, 14: 46, 15: 65} // 2.5.4.x
)

func derName(oid []byte, kind byte, value string) []byte {
	return der(derSet, der(derSeq, der(derOID, oid), der(kind, []byte(value))))
}

// names converts a list of names, and takes the numbers of Matter from it.
func (c *certificate) names(v Value, own bool) ([]byte, bool) {
	var all [][]byte
	for _, k := range v.Items() {
		if s, ok := k.Text(); ok {
			t, kind := k.Tag, byte(derUTF8)
			if t >= 128 {
				t, kind = t-128, derPrintable
			}
			switch {
			case t == 16:
				all = append(all, derName([]byte{0x09, 0x92, 0x26, 0x89, 0x93, 0xF2, 0x2C, 0x64, 0x01, 0x19}, derIA5, s))
			case t >= 1 && int(t) < len(certNameOIDs):
				all = append(all, derName([]byte{0x55, 0x04, certNameOIDs[t]}, kind, s))
			default:
				return nil, false
			}
			continue
		}
		num, ok := k.Uint()
		if !ok || k.Tag < 17 || k.Tag > 23 {
			return nil, false
		}
		text := fmt.Sprintf("%016X", num)
		if k.Tag == 22 {
			text = fmt.Sprintf("%08X", num)
		}
		all = append(all, derName(append(bytes.Clone(oidMatter), 1, byte(k.Tag-16)), derUTF8, text))
		if own {
			switch k.Tag {
			case 17:
				c.node = num
			case 21:
				c.fabric = num
			case 22:
				c.tags = append(c.tags, uint32(num))
			}
		}
	}
	return der(derSeq, all...), len(all) > 0
}

func derDate(sec uint64) []byte {
	if sec == 0 {
		return der(derTime, []byte("99991231235959Z"))
	}
	t := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(sec) * time.Second)
	if t.Year() < 2050 {
		return der(derUTC, []byte(t.Format("060102150405Z")))
	}
	return der(derTime, []byte(t.Format("20060102150405Z")))
}

func parseCert(raw []byte) (*certificate, error) {
	c := &certificate{raw: bytes.Clone(raw)}
	v, err := Decode(c.raw)
	if err != nil || len(raw) > 400 {
		return nil, errCert
	}
	serial, ok1 := v.Get(1).Data()
	algo, _ := v.Get(2).Uint()
	from, ok2 := v.Get(4).Uint()
	until, ok3 := v.Get(5).Uint()
	keyAlgo, _ := v.Get(7).Uint()
	curve, _ := v.Get(8).Uint()
	var ok4, ok5, ok6, ok7 bool
	c.key, ok4 = v.Get(9).Data()
	c.sign, ok5 = v.Get(11).Data()
	c.issuer, ok6 = c.names(v.Get(3), false)
	c.subject, ok7 = c.names(v.Get(6), true)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) || algo != 1 || keyAlgo != 1 || curve != 1 ||
		len(c.key) != 65 || len(c.sign) != 64 || from > 1<<32 || until > 1<<32 {
		return nil, errCert
	}
	ext, ok := c.extensions(v.Get(10))
	if !ok {
		return nil, errCert
	}
	c.signed = der(derSeq, der(derContext, der(derInt, []byte{2})), der(derInt, serial), ecdsaSHA256, c.issuer,
		der(derSeq, derDate(from), derDate(until)), c.subject,
		der(derSeq, p256Key, der(derBits, []byte{0}, c.key)), der(derContext|3, der(derSeq, ext)))
	return c, nil
}

func (c *certificate) extensions(v Value) ([]byte, bool) {
	var all []byte
	add := func(id byte, critical bool, value []byte) {
		crit := []byte{}
		if critical {
			crit = der(derBool, []byte{0xFF})
		}
		all = append(all, der(derSeq, der(derOID, []byte{0x55, 0x1D, id}), crit, der(derOctets, value))...)
	}
	for _, e := range v.Items() {
		data, _ := e.Data()
		switch e.Tag {
		case 1:
			var in [][]byte
			if c.ca, _ = e.Get(1).Bool(); c.ca {
				in = append(in, der(derBool, []byte{0xFF}))
			}
			if n, ok := e.Get(2).Uint(); ok {
				in = append(in, der(derInt, []byte{byte(n)}))
			}
			add(19, true, der(derSeq, in...))
		case 2:
			u, _ := e.Uint()
			add(15, true, derFlags(uint16(u)))
		case 3:
			var in [][]byte
			for _, k := range e.Items() {
				u, _ := k.Uint()
				id := map[uint64]byte{1: 1, 2: 2, 3: 3, 4: 4, 5: 8, 6: 9}[u]
				if id == 0 {
					return nil, false
				}
				in = append(in, der(derOID, []byte{0x2B, 6, 1, 5, 5, 7, 3, id}))
			}
			add(37, true, der(derSeq, in...))
		case 4:
			c.id = data
			add(14, false, der(derOctets, data))
		case 5:
			c.from = data
			add(35, false, der(derSeq, der(0x80, data)))
		case 6:
			all = append(all, data...)
		default:
			return nil, false
		}
	}
	return all, len(c.id) == 20 && len(c.from) == 20
}

// derFlags writes bits, the first one first, without the zeros at the end.
func derFlags(u uint16) []byte {
	var b [2]byte
	last := -1
	for i := range 16 {
		if u>>i&1 != 0 {
			b[i/8] |= 0x80 >> (i % 8)
			last = i
		}
	}
	n := last/8 + 1
	if last < 0 {
		return der(derBits, []byte{0})
	}
	return der(derBits, []byte{byte(7 - last%8)}, b[:n])
}

// check verifies the signature of c with the certificate of its issuer.
func (c *certificate) check(by *certificate) error {
	if !by.ca || !bytes.Equal(c.from, by.id) || !bytes.Equal(c.issuer, by.subject) || !verify(by.key, c.signed, c.sign) {
		return errCert
	}
	return nil
}

// chain checks the certificate of a node up to the root. The dates are not checked:
// the controller has no clock that runs without power, and must work before it knows
// the time.
func chain(noc, icac []byte, root *certificate) (*certificate, error) {
	c, err := parseCert(noc)
	if err != nil {
		return nil, err
	}
	issuer := root
	if len(icac) > 0 {
		if issuer, err = parseCert(icac); err != nil {
			return nil, err
		}
		if err := issuer.check(root); err != nil {
			return nil, err
		}
		if issuer.fabric != 0 && issuer.fabric != c.fabric {
			return nil, errCert
		}
	}
	if c.ca || c.node == 0 || c.fabric == 0 || root.fabric != 0 && root.fabric != c.fabric {
		return nil, errCert
	}
	return c, c.check(issuer)
}

// sign and verify use signatures as Matter sends them: two numbers of 32 bytes.
func sign(key *ecdsa.PrivateKey, parts ...[]byte) []byte {
	h := sha256.Sum256(bytes.Join(parts, nil))
	r, s, err := ecdsa.Sign(random2{}, key, h[:])
	if err != nil {
		panic(err)
	}
	b := make([]byte, 64)
	r.FillBytes(b[:32])
	s.FillBytes(b[32:])
	return b
}

type random2 struct{}

func (random2) Read(p []byte) (int, error) { return copy(p, random(len(p))), nil }

func verify(public, data, signature []byte) bool {
	p, ok := parsePoint(public)
	if !ok || len(signature) != 64 {
		return false
	}
	h := sha256.Sum256(data)
	return ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: p.x, Y: p.y}, h[:],
		new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:]))
}

func newKey() *ecdsa.PrivateKey {
	k, err := ecdsa.GenerateKey(p256, random2{})
	if err != nil {
		panic(err)
	}
	return k
}

func keyFrom(secret []byte) *ecdsa.PrivateKey {
	k := &ecdsa.PrivateKey{D: new(big.Int).SetBytes(secret)}
	k.Curve = p256
	k.X, k.Y = p256.ScalarBaseMult(secret)
	return k
}

func secretOf(k *ecdsa.PrivateKey) []byte { return k.D.FillBytes(make([]byte, 32)) }

func publicOf(k *ecdsa.PrivateKey) []byte { return elliptic.Marshal(p256, k.X, k.Y) }

// fabric is an app with all its phones and hubs.
type fabric struct {
	Index  byte
	ID     uint64
	Node   uint64 // our number in it
	Vendor uint16
	Label  string
	Root   []byte
	NOC    []byte
	ICAC   []byte `json:",omitempty"`
	Secret []byte // our own key
	IPK    []byte
	ACL    []access

	key        *ecdsa.PrivateKey
	root       *certificate
	compressed []byte // name of the fabric on the network
	ipk        []byte
}

// ready works out what is not stored.
func (f *fabric) ready() (err error) {
	if f.root, err = parseCert(f.Root); err != nil {
		return err
	}
	f.key = keyFrom(f.Secret)
	f.compressed = derive(f.root.key[1:], binary.BigEndian.AppendUint64(nil, f.ID), "CompressedFabric", 8)
	f.ipk = derive(f.IPK, f.compressed, "GroupKey v1.0", 16)
	return nil
}
