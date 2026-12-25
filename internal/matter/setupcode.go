package matter

import (
	"errors"
	"fmt"
	"strings"
)

// SetupCode is what a phone needs to add the controller, as a QR code or as digits.
type SetupCode struct {
	Vendor, Product uint16
	Discriminator   uint16 // 12 bits: which device this is, when several wait
	Passcode        uint32 // 27 bits: the secret
}

// onNetwork: the device is found over the network. It has no Bluetooth.
const onNetwork = 1 << 2

// ValidPasscode reports whether Matter allows a passcode: 8 digits that are not all the
// same or in a row.
func ValidPasscode(p uint32) bool {
	return p > 0 && p < 99999999 && p%11111111 != 0 && p != 12345678 && p != 87654321
}

// Digits returns the code to type in: 11 digits, written 1234-567-8901.
func (c SetupCode) Digits() string {
	short := uint32(c.Discriminator >> 8)
	s := fmt.Sprintf("%d%05d%04d", short>>2, short&3<<14|c.Passcode&0x3FFF, c.Passcode>>14)
	s += string(rune('0' + verhoeff(s)))
	return s[:4] + "-" + s[4:7] + "-" + s[7:]
}

// QR returns the text of the QR code.
func (c SetupCode) QR() string {
	var b [11]byte
	n := 0
	put := func(v uint32, bits int) {
		for i := range bits {
			b[n/8] |= byte(v>>i&1) << (n % 8)
			n++
		}
	}
	put(0, 3) // version
	put(uint32(c.Vendor), 16)
	put(uint32(c.Product), 16)
	put(0, 2) // it waits for a phone by itself
	put(onNetwork, 8)
	put(uint32(c.Discriminator), 12)
	put(c.Passcode, 27)
	return "MT:" + base38(b[:])
}

const alphabet38 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ-."

func base38(p []byte) string {
	var s strings.Builder
	for len(p) > 0 {
		n := min(3, len(p))
		v := uint32(0)
		for i := range n {
			v |= uint32(p[i]) << (8 * i)
		}
		for range []int{2, 4, 5}[n-1] {
			s.WriteByte(alphabet38[v%38])
			v /= 38
		}
		p = p[n:]
	}
	return s.String()
}

// unbase38 is the opposite, for the tests and the test phone.
func unbase38(s string) ([]byte, error) {
	var out []byte
	for len(s) > 0 {
		chars, n := 5, 3
		switch {
		case len(s) >= 5:
		case len(s) == 4:
			chars, n = 4, 2
		case len(s) == 2:
			chars, n = 2, 1
		default:
			return nil, errors.New("matter: wrong length of the QR code")
		}
		v := 0
		for i := chars - 1; i >= 0; i-- {
			d := strings.IndexByte(alphabet38, s[i])
			if d < 0 {
				return nil, errors.New("matter: wrong character in the QR code")
			}
			v = v*38 + d
		}
		if v>>(8*n) != 0 {
			return nil, errors.New("matter: wrong QR code")
		}
		for range n {
			out = append(out, byte(v))
			v >>= 8
		}
		s = s[chars:]
	}
	return out, nil
}

// verhoeff returns the check digit of the digits in s.
func verhoeff(s string) int {
	perm := [10]int{1, 5, 7, 6, 2, 8, 3, 0, 9, 4}
	inv := [10]int{0, 4, 3, 2, 1, 5, 6, 7, 8, 9}
	c := 0
	for i := 1; i <= len(s); i++ {
		d := int(s[len(s)-i] - '0')
		for range i % 8 {
			d = perm[d]
		}
		c = dihedral(c, d)
	}
	return inv[c]
}

// dihedral multiplies in the group of the symmetries of a pentagon.
func dihedral(a, b int) int {
	switch {
	case a < 5 && b < 5:
		return (a + b) % 5
	case a < 5:
		return (a+b-5)%5 + 5
	case b < 5:
		return (a-5-b+5)%5 + 5
	}
	return (a - b + 5) % 5
}
