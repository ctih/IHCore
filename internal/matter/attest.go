package matter

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"math/big"
	"time"
)

// Proof of what kind of device this is. A certified product has a certificate from its
// maker and one from the Connectivity Standards Alliance. IHCore is not certified: it
// uses the test keys that the Matter specification and its official software publish
// for development. They are no secrets, and they prove nothing about IHCore; apps say
// that the accessory is not certified.

const (
	TestVendor  = 0xFFF1
	TestProduct = 0x8000

	testRootKey  = "e1f073c934853baffb38bf7e8bdad7a0a674107c7769892a0ff2e06c1a2ef7a7"
	testRootID   = "785ce705b86b8f4e6fc793aa60cb43ea696882d5"
	testRootName = "Matter Test PAA"
	testSignKey  = "aef3484116e9481ec57be0472df41bf499064e5024ad869eca5e889802d48075" // appendix F of the specification
	testSignID   = "62fa823359acfaa9963e1cfa140addf504f37160"
)

// attestation is what an app asks for to see what it is adding.
type attestation struct {
	Secret      []byte // key that belongs to Cert
	Cert        []byte // of this controller, X.509
	Maker       []byte // of who issued Cert
	Declaration []byte

	key *ecdsa.PrivateKey
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func keyID(k *ecdsa.PrivateKey) []byte {
	h := sha1.Sum(publicOf(k))
	return h[:]
}

func newAttestation(vendor, product uint16) (*attestation, error) {
	name := func(cn string, ids ...uint16) []byte {
		all := [][]byte{derName([]byte{0x55, 4, 3}, derUTF8, cn)}
		for i, id := range ids {
			all = append(all, derName(append(append([]byte(nil), oidMatter...), 2, byte(i+1)), derUTF8, fmt.Sprintf("%04X", id)))
		}
		return der(derSeq, all...)
	}
	maker, own := newKey(), newKey()
	root := &x509.Certificate{RawSubject: name(testRootName), SubjectKeyId: mustHex(testRootID)}
	makerCert := &x509.Certificate{SerialNumber: serial(), RawSubject: name("IHCore Test PAI", vendor), SubjectKeyId: keyID(maker),
		NotBefore: time.Date(2021, 6, 28, 14, 23, 43, 0, time.UTC), NotAfter: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true}
	ownCert := &x509.Certificate{SerialNumber: serial(), RawSubject: name("IHCore Test DAC", vendor, product), SubjectKeyId: keyID(own),
		NotBefore: makerCert.NotBefore, NotAfter: makerCert.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, BasicConstraintsValid: true}
	a := &attestation{Secret: secretOf(own), Declaration: declaration(vendor, product), key: own}
	var err error
	if a.Maker, err = x509.CreateCertificate(rand.Reader, makerCert, root, &maker.PublicKey, keyFrom(mustHex(testRootKey))); err != nil {
		return nil, err
	}
	a.Cert, err = x509.CreateCertificate(rand.Reader, ownCert, makerCert, &own.PublicKey, maker)
	return a, err
}

func serial() *big.Int { return new(big.Int).SetBytes(append([]byte{1}, random(7)...)) }

// declaration says which product this is, signed with the test key (CMS, RFC 5652).
func declaration(vendor, product uint16) []byte {
	var w Writer
	w.Struct(Anon)
	w.Uint(0, 1)
	w.Uint(1, uint64(vendor))
	w.Array(2)
	w.Uint(Anon, uint64(product))
	w.End()
	w.Uint(3, typeAggregator)
	w.Text(4, "CSA00000SWC00000-00")
	w.Uint(5, 0)
	w.Uint(6, 0)
	w.Uint(7, 1)
	w.Uint(8, 0) // for tests
	w.End()
	h := sha256.Sum256(w.Bytes())
	sig, err := ecdsa.SignASN1(rand.Reader, keyFrom(mustHex(testSignKey)), h[:])
	if err != nil {
		panic(err)
	}
	sha := der(derSeq, der(derOID, []byte{0x60, 0x86, 0x48, 0x01, 0x65, 0x03, 0x04, 0x02, 0x01}))
	pkcs7 := func(n byte) []byte {
		return der(derOID, []byte{0x2A, 0x86, 0x48, 0x86, 0xF7, 0x0D, 0x01, 0x07, n})
	}
	version := der(derInt, []byte{3})
	return der(derSeq, pkcs7(2), der(derContext, der(derSeq, version, der(derSet, sha),
		der(derSeq, pkcs7(1), der(derContext, der(derOctets, w.Bytes()))),
		der(derSet, der(derSeq, version, der(0x80, mustHex(testSignID)), sha, ecdsaSHA256, der(derOctets, sig))))))
}
