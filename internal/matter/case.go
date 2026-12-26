package matter

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"log"
)

// Connecting again: phones and hubs that belong to an app the controller knows. Both
// sides show their certificates and agree on new keys.

// connect answers the first message of a phone or hub.
func (n *Node) connect(x *exchange, m payload) {
	refuse := func(code uint16, why string) {
		log.Printf("matter: connection refused: %s", why)
		x.last(protoSecure, opStatus, statusReport(statusFailure, code))
	}
	req, err := Decode(m.body)
	theirRandom, ok1 := req.Get(1).Data()
	peerID, ok2 := req.Get(2).Uint()
	dest, ok3 := req.Get(3).Data()
	theirKey, ok4 := req.Get(4).Data()
	if err != nil || !(ok1 && ok2 && ok3 && ok4) || len(theirRandom) != 32 || peerID > 0xFFFF {
		refuse(secureInvalid, "damaged request")
		return
	}
	var f *fabric
	for _, c := range n.fabrics() {
		if hmac.Equal(mac(c.ipk, bytes.Join([][]byte{theirRandom, c.root.key,
			binary.LittleEndian.AppendUint64(nil, c.ID), binary.LittleEndian.AppendUint64(nil, c.Node)}, nil)), dest) {
			f = c
		}
	}
	if f == nil {
		refuse(secureNoSharedRoot, "from an app that was removed or is not known")
		return
	}
	peer, err := ecdh.P256().NewPublicKey(theirKey)
	if err != nil {
		refuse(secureInvalid, "bad key")
		return
	}
	x.ackNow()
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		refuse(secureInvalid, err.Error())
		return
	}
	secret, err := own.ECDH(peer)
	if err != nil {
		refuse(secureInvalid, "bad key")
		return
	}
	ownKey, ownRandom := own.PublicKey().Bytes(), random(32)
	first := sha256.Sum256(m.body)

	var w Writer
	w.Struct(Anon)
	w.Data(1, f.NOC)
	if len(f.ICAC) > 0 {
		w.Data(2, f.ICAC)
	}
	w.Data(3, sign(f.key, signedPart(f.NOC, f.ICAC, ownKey, theirKey)))
	w.Data(4, random(16)) // for a shortcut next time, which we do not offer
	w.End()
	key := derive(secret, bytes.Join([][]byte{f.ipk, ownRandom, ownKey, first[:]}, nil), "Sigma2", 16)
	sealed := sealer(key).Seal(nil, []byte("NCASE_Sigma2N"), w.Bytes(), nil)

	id := n.freeSessionID()
	n.reserved[id] = true
	n.after(exchangeLimit, func() { delete(n.reserved, id) })
	var out Writer
	out.Struct(Anon)
	out.Data(1, ownRandom)
	out.Uint(2, uint64(id))
	out.Data(3, ownKey)
	out.Data(4, sealed)
	ownTiming(&out, 5)
	out.End()
	x.send(protoSecure, opSigma2, out.Bytes())

	x.handle = func(third payload) {
		if third.protocol == protoSecure && third.opcode == opStatus {
			log.Printf("matter: the other side broke off connecting")
			x.done()
			return
		}
		x.ackNow()
		v, err := Decode(third.body)
		enc, ok := v.Get(1).Data()
		if third.opcode != opSigma3 || err != nil || !ok {
			refuse(secureInvalid, "unexpected answer")
			return
		}
		h := sha256.New()
		h.Write(m.body)
		h.Write(out.Bytes())
		key := derive(secret, append(bytes.Clone(f.ipk), h.Sum(nil)...), "Sigma3", 16)
		plain, err := sealer(key).Open(nil, []byte("NCASE_Sigma3N"), enc, nil)
		if err != nil {
			refuse(secureInvalid, err.Error())
			return
		}
		v, err = Decode(plain)
		noc, ok1 := v.Get(1).Data()
		icac, _ := v.Get(2).Data()
		signature, ok2 := v.Get(3).Data()
		if err != nil || !ok1 || !ok2 {
			refuse(secureInvalid, "damaged answer")
			return
		}
		cert, err := chain(noc, icac, f.root)
		if err != nil || cert.fabric != f.ID || !verify(cert.key, signedPart(noc, icac, theirKey, ownKey), signature) {
			refuse(secureInvalid, "certificate not accepted")
			return
		}
		h.Write(third.body)
		s := n.newSession(id, uint16(peerID), secret, append(bytes.Clone(f.ipk), h.Sum(nil)...), x.key.s, req.Get(5))
		s.fabric, s.node, s.peerNode, s.tags = f, f.Node, cert.node, cert.tags
		x.last(protoSecure, opStatus, statusReport(statusOK, secureDone))
	}
}

// signedPart is what each side signs: its certificate and both keys.
func signedPart(noc, icac, own, other []byte) []byte {
	var w Writer
	w.Struct(Anon)
	w.Data(1, noc)
	if len(icac) > 0 {
		w.Data(2, icac)
	}
	w.Data(3, own)
	w.Data(4, other)
	w.End()
	return w.Bytes()
}
