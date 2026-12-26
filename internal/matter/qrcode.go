package matter

import (
	"errors"
	"fmt"
	"strings"
)

// The picture of the setup code: always a QR code of 25 x 25 squares (version 2) with
// the correction level Q, which still reads when a quarter of it is dirty.

const (
	qrSize  = 25
	qrData  = 22 // bytes of text
	qrFix   = 22 // bytes to correct errors with
	qrChars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"
)

var errQR = errors.New("matter: this does not fit in the QR code")

// Square is a QR code; true = dark.
type Square [qrSize][qrSize]bool

// Square draws the setup code.
func (c SetupCode) Square() Square {
	q, _ := drawQR(c.QR()) // it always fits
	return q
}

// Path returns the dark squares for the d of a path in an SVG of 25 x 25.
func (q *Square) Path() string {
	var s strings.Builder
	for y := range q {
		for x := 0; x < qrSize; x++ {
			from := x
			for x < qrSize && q[y][x] {
				x++
			}
			if x > from {
				fmt.Fprintf(&s, "M%d %dh%dv1h-%dz", from, y, x-from, x-from)
			}
		}
	}
	return s.String()
}

func drawQR(text string) (best Square, err error) {
	data, err := qrBytes(text)
	if err != nil {
		return best, err
	}
	lowest := 0
	for mask := range 8 {
		q := layQR(data, mask)
		if p := q.penalty(); mask == 0 || p < lowest {
			best, lowest = q, p
		}
	}
	return best, nil
}

// qrBytes packs the text and adds the bytes to correct errors with.
func qrBytes(text string) ([]byte, error) {
	var out []byte
	n := 0
	put := func(v, bits int) {
		for i := bits - 1; i >= 0; i-- {
			if n%8 == 0 {
				out = append(out, 0)
			}
			out[n/8] |= byte(v>>i&1) << (7 - n%8)
			n++
		}
	}
	put(2, 4) // letters and digits, two in 11 bits
	put(len(text), 9)
	for i := 0; i < len(text); i += 2 {
		a := strings.IndexByte(qrChars, text[i])
		if i+1 == len(text) {
			put(a, 6)
			break
		}
		b := strings.IndexByte(qrChars, text[i+1])
		if a < 0 || b < 0 {
			return nil, errQR
		}
		put(a*45+b, 11)
	}
	if n > qrData*8 {
		return nil, errQR
	}
	put(0, min(4, qrData*8-n))
	for fill := byte(0xEC); len(out) < qrData; fill ^= 0xEC ^ 0x11 {
		out = append(out, fill)
	}

	// Reed-Solomon: the rest of the division by (x-1)(x-2)(x-4)...
	divisor := make([]byte, qrFix)
	divisor[qrFix-1] = 1
	root := byte(1)
	for range qrFix {
		for i := range divisor {
			divisor[i] = times(divisor[i], root)
			if i+1 < qrFix {
				divisor[i] ^= divisor[i+1]
			}
		}
		root = times(root, 2)
	}
	rest := make([]byte, qrFix)
	for _, b := range out {
		f := b ^ rest[0]
		copy(rest, rest[1:])
		rest[qrFix-1] = 0
		for i := range rest {
			rest[i] ^= times(divisor[i], f)
		}
	}
	return append(out, rest...), nil
}

// times multiplies in the field of 256 numbers that QR codes use.
func times(a, b byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ z>>7*0x11D
		z ^= int(b>>i&1) * int(a)
	}
	return byte(z)
}

func layQR(data []byte, mask int) (q Square) {
	var taken Square
	set := func(x, y int, dark bool) {
		if x >= 0 && y >= 0 && x < qrSize && y < qrSize {
			q[y][x], taken[y][x] = dark, true
		}
	}
	for i := range qrSize { // the dotted lines
		set(6, i, i%2 == 0)
		set(i, 6, i%2 == 0)
	}
	around := func(cx, cy, size int, light ...int) { // squares inside each other
		for y := -size; y <= size; y++ {
			for x := -size; x <= size; x++ {
				ring := max(x, -x, y, -y)
				set(cx+x, cy+y, ring != light[0] && ring != light[len(light)-1])
			}
		}
	}
	around(3, 3, 4, 2, 4)
	around(qrSize-4, 3, 4, 2, 4)
	around(3, qrSize-4, 4, 2, 4)
	around(18, 18, 2, 1)

	// which correction level and mask it is, twice
	format := 3<<3 | mask
	rest := format
	for range 10 {
		rest = rest<<1 ^ rest>>9*0x537
	}
	bits := (format<<10 | rest) ^ 0x5412
	for i := range 15 {
		dark := bits>>i&1 == 1
		switch {
		case i < 6:
			set(8, i, dark)
		case i < 8:
			set(8, i+1, dark)
		case i == 8:
			set(7, 8, dark)
		default:
			set(14-i, 8, dark)
		}
		if i < 8 {
			set(qrSize-1-i, 8, dark)
		} else {
			set(8, qrSize-15+i, dark)
		}
	}
	set(8, qrSize-8, true)

	// the data, up and down in columns of two
	n := 0
	for right := qrSize - 1; right > 0; right -= 2 {
		if right == 6 {
			right--
		}
		for i := range qrSize {
			y := i
			if (right+1)&2 == 0 {
				y = qrSize - 1 - i
			}
			for x := right; x > right-2; x-- {
				if taken[y][x] {
					continue
				}
				dark := n < len(data)*8 && data[n/8]>>(7-n%8)&1 == 1
				n++
				q[y][x] = dark != masked(mask, x, y)
			}
		}
	}
	return q
}

func masked(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	}
	return ((x+y)%2+x*y%3)%2 == 0
}

// penalty says how hard it is to read.
func (q *Square) penalty() (p int) {
	dark := 0
	for a := range qrSize {
		for _, at := range []func(i int) bool{
			func(i int) bool { return i >= 0 && i < qrSize && q[a][i] },
			func(i int) bool { return i >= 0 && i < qrSize && q[i][a] },
		} {
			run := 0
			for i := range qrSize {
				if i > 0 && at(i) == at(i-1) {
					run++
				} else {
					run = 1
				}
				if run == 5 {
					p += 3
				} else if run > 5 {
					p++
				}
			}
			for i := -4; i < qrSize; i++ { // like a corner: 1 dark, 1 light, 3, 1, 1, and 4 light
				seen := 0
				for j := range 11 {
					seen <<= 1
					if at(i + j) {
						seen |= 1
					}
				}
				if seen == 0b10111010000 || seen == 0b00001011101 {
					p += 40
				}
			}
		}
		for i := range qrSize {
			if q[a][i] {
				dark++
			}
			if a > 0 && i > 0 && q[a][i] == q[a-1][i] && q[a][i] == q[a][i-1] && q[a][i] == q[a-1][i-1] {
				p += 3
			}
		}
	}
	all := qrSize * qrSize
	return p + 10*(max(dark*20-all*10, all*10-dark*20)/all)
}
