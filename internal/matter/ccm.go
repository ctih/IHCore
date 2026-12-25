package matter

import (
	"crypto/cipher"
	"crypto/subtle"
	"errors"
)

// AES in CCM mode (NIST SP 800-38C), which Go's standard library does not have. All
// messages use it, with a nonce of 13 bytes and a tag of 16.

const (
	nonceSize = 13
	tagSize   = 16
)

var errSeal = errors.New("matter: message is damaged or not for this key")

// ccm implements cipher.AEAD.
type ccm struct {
	b   cipher.Block
	tag int
}

func (c ccm) NonceSize() int { return nonceSize }
func (c ccm) Overhead() int  { return c.tag }

// mac returns the tag of the message before it is encrypted.
func (c ccm) mac(nonce, plain, extra []byte) (t [16]byte) {
	t[0] = byte((c.tag-2)/2<<3 | 1) // the length has 2 bytes
	if len(extra) > 0 {
		t[0] |= 0x40
	}
	copy(t[1:], nonce)
	t[14], t[15] = byte(len(plain)>>8), byte(len(plain))
	c.b.Encrypt(t[:], t[:])
	n := 0
	add := func(p []byte) {
		for _, x := range p {
			t[n] ^= x
			if n++; n == 16 {
				c.b.Encrypt(t[:], t[:])
				n = 0
			}
		}
	}
	end := func() {
		if n > 0 {
			c.b.Encrypt(t[:], t[:])
			n = 0
		}
	}
	if len(extra) > 0 {
		add([]byte{byte(len(extra) >> 8), byte(len(extra))})
		add(extra)
		end()
	}
	add(plain)
	end()
	return t
}

// stream encrypts or decrypts, and returns what the tag is encrypted with.
func (c ccm) stream(nonce, dst, src []byte) (first [16]byte) {
	var iv [16]byte
	iv[0] = 1
	copy(iv[1:], nonce)
	s := cipher.NewCTR(c.b, iv[:])
	s.XORKeyStream(first[:], first[:])
	s.XORKeyStream(dst, src)
	return first
}

func (c ccm) check(nonce, text, extra []byte) {
	if len(nonce) != nonceSize || len(text) > 0xFFFF || len(extra) >= 0xFF00 {
		panic("matter: wrong length for AES-CCM")
	}
}

func (c ccm) Seal(dst, nonce, plain, extra []byte) []byte {
	c.check(nonce, plain, extra)
	t := c.mac(nonce, plain, extra)
	out := make([]byte, len(plain)+c.tag)
	first := c.stream(nonce, out[:len(plain)], plain)
	subtle.XORBytes(out[len(plain):], t[:c.tag], first[:])
	return append(dst, out...)
}

func (c ccm) Open(dst, nonce, sealed, extra []byte) ([]byte, error) {
	if len(sealed) < c.tag {
		return nil, errSeal
	}
	n := len(sealed) - c.tag
	c.check(nonce, sealed[:n], extra)
	out := make([]byte, n)
	first := c.stream(nonce, out, sealed[:n])
	t := c.mac(nonce, out, extra)
	subtle.XORBytes(t[:], t[:], first[:])
	if subtle.ConstantTimeCompare(t[:c.tag], sealed[n:]) != 1 {
		return nil, errSeal
	}
	return append(dst, out...), nil
}
