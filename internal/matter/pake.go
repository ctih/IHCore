package matter

import (
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
)

// Pairing with the setup code: SPAKE2+ on P-256 as in draft-bar-cfrg-spake2plus-02,
// which Matter uses. Both sides prove that they know the code without sending
// anything that would help an eavesdropper to guess it.

// The package elliptic is deprecated for signatures and key agreement, for which there
// are better ones. This needs to add points, which only it offers.
var (
	p256 = elliptic.P256()
	pM   = mustPoint("04886e2f97ace46e55ba9dd7242579f2993b64e16ef3dcab95afd497333d8fa12f" +
		"5ff355163e43ce224e0b0e65ff02ac8e5c7be09419c785e0ca547d55a12e2d20")
	pN = mustPoint("04d8bbd6c639c62937b04d997f38c3770719c629d7014d49a24b4f98baa1292b49" +
		"07d60aa6bfade45008a636337f5168c64d9bd36034808cd564490b1e656edbe7")
)

type point struct{ x, y *big.Int }

var errPake = errors.New("matter: wrong setup code")

func mustPoint(s string) point {
	b, _ := hex.DecodeString(s)
	p, ok := parsePoint(b)
	if !ok {
		panic("matter: bad point")
	}
	return p
}

// parsePoint reads an uncompressed point and checks that it is on the curve.
func parsePoint(b []byte) (point, bool) {
	x, y := elliptic.Unmarshal(p256, b)
	return point{x, y}, x != nil
}

func (p point) bytes() []byte { return elliptic.Marshal(p256, p.x, p.y) }

func (p point) times(k []byte) point {
	x, y := p256.ScalarMult(p.x, p.y, k)
	return point{x, y}
}

func (p point) plus(q point) point {
	x, y := p256.Add(p.x, p.y, q.x, q.y)
	return point{x, y}
}

func (p point) minus(q point) point {
	return p.plus(point{q.x, new(big.Int).Sub(p256.Params().P, q.y)})
}

func base(k []byte) point {
	x, y := p256.ScalarBaseMult(k)
	return point{x, y}
}

// scalar returns b modulo the order of the curve, in 32 bytes.
func scalar(b []byte) []byte {
	v := new(big.Int).SetBytes(b)
	return v.Mod(v, p256.Params().N).FillBytes(make([]byte, 32))
}

// pakeVerifier is what the controller keeps instead of the setup code. The code cannot
// be read from it, only guessed.
type pakeVerifier struct {
	w0 []byte
	l  point
}

func pakeSecrets(passcode uint32, salt []byte, rounds int) (w0, w1 []byte, err error) {
	var pin [4]byte
	binary.LittleEndian.PutUint32(pin[:], passcode)
	k, err := pbkdf2.Key(sha256.New, string(pin[:]), salt, rounds, 80)
	if err != nil {
		return nil, nil, err
	}
	return scalar(k[:40]), scalar(k[40:]), nil
}

func newVerifier(passcode uint32, salt []byte, rounds int) (pakeVerifier, error) {
	w0, w1, err := pakeSecrets(passcode, salt, rounds)
	if err != nil {
		return pakeVerifier{}, err
	}
	return pakeVerifier{w0: w0, l: base(w1)}, nil
}

// pakeKeys is the result of the exchange.
type pakeKeys struct {
	session  []byte // Ke: the session keys are made from it
	toProver []byte // what the controller proves with (cB)
	toDevice []byte // what the phone must prove with (cA)
}

// answer handles the point of the phone. It returns our point and the keys.
func (v pakeVerifier) answer(context, x []byte) (y []byte, k pakeKeys, err error) {
	secret := make([]byte, 40)
	if _, err := rand.Read(secret); err != nil {
		return nil, k, err
	}
	return v.answerWith(context, nil, nil, x, scalar(secret))
}

func (v pakeVerifier) answerWith(context, idProver, idVerifier, xb, secret []byte) (yb []byte, k pakeKeys, err error) {
	x, ok := parsePoint(xb)
	if !ok {
		return nil, k, errPake
	}
	yb = base(secret).plus(pN.times(v.w0)).bytes()
	bare := x.minus(pM.times(v.w0))
	if bare.x.Sign() == 0 && bare.y.Sign() == 0 {
		return nil, k, errPake
	}
	return yb, pakeFinish(context, idProver, idVerifier, xb, yb, bare.times(secret), v.l.times(secret), v.w0), nil
}

// pakeFinish makes the keys from everything both sides have seen.
func pakeFinish(context, idProver, idVerifier, x, y []byte, z, v point, w0 []byte) (k pakeKeys) {
	h := sha256.New()
	for _, part := range [][]byte{context, idProver, idVerifier, pM.bytes(), pN.bytes(), x, y, z.bytes(), v.bytes(), w0} {
		var n [8]byte
		binary.LittleEndian.PutUint64(n[:], uint64(len(part)))
		h.Write(n[:])
		h.Write(part)
	}
	sum := h.Sum(nil)
	ka, ke := sum[:16], sum[16:]
	kc, err := hkdf.Key(sha256.New, ka, nil, "ConfirmationKeys", 32)
	if err != nil {
		panic(err) // only for impossible lengths
	}
	return pakeKeys{session: ke, toDevice: mac(kc[:16], y), toProver: mac(kc[16:], x)}
}

func mac(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}
