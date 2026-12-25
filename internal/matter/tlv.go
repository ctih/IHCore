package matter

import (
	"encoding/binary"
	"errors"
	"math"
)

// The data format of Matter: numbers, texts and lists, each with a tag in front.

// Tag names a value in a structure: 0..255, or Anon for the values of an array.
type Tag int

const Anon Tag = -1

// Element types on the wire. Numbers and texts take the next 1 to 3 values too, for
// larger sizes.
const (
	tlvInt    = 0x00
	tlvUint   = 0x04
	tlvFalse  = 0x08
	tlvTrue   = 0x09
	tlvFloat  = 0x0A
	tlvDouble = 0x0B
	tlvText   = 0x0C
	tlvBytes  = 0x10
	tlvNull   = 0x14
	tlvStruct = 0x15
	tlvArray  = 0x16
	tlvList   = 0x17
	tlvEnd    = 0x18
)

// Writer builds an encoded value.
type Writer struct{ b []byte }

func (w *Writer) Bytes() []byte { return w.b }

func (w *Writer) head(t Tag, kind byte) {
	if t == Anon {
		w.b = append(w.b, kind)
		return
	}
	w.b = append(w.b, 0x20|kind, byte(t))
}

// size returns how many bytes a number needs, as a power of 2.
func size(v uint64) byte {
	switch {
	case v <= math.MaxUint8:
		return 0
	case v <= math.MaxUint16:
		return 1
	case v <= math.MaxUint32:
		return 2
	}
	return 3
}

func (w *Writer) number(v uint64, size byte) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	w.b = append(w.b, b[:1<<size]...)
}

func (w *Writer) Uint(t Tag, v uint64) {
	w.head(t, tlvUint+size(v))
	w.number(v, size(v))
}

func (w *Writer) Int(t Tag, v int64) {
	s := byte(3)
	switch {
	case v == int64(int8(v)):
		s = 0
	case v == int64(int16(v)):
		s = 1
	case v == int64(int32(v)):
		s = 2
	}
	w.head(t, tlvInt+s)
	w.number(uint64(v), s)
}

func (w *Writer) Bool(t Tag, v bool) {
	if v {
		w.head(t, tlvTrue)
	} else {
		w.head(t, tlvFalse)
	}
}

func (w *Writer) Null(t Tag) { w.head(t, tlvNull) }

func (w *Writer) Text(t Tag, s string) {
	n := uint64(len(s))
	w.head(t, tlvText+size(n))
	w.number(n, size(n))
	w.b = append(w.b, s...)
}

func (w *Writer) Data(t Tag, p []byte) {
	n := uint64(len(p))
	w.head(t, tlvBytes+size(n))
	w.number(n, size(n))
	w.b = append(w.b, p...)
}

// Struct, Array and List open a container, which End closes.
func (w *Writer) Struct(t Tag) { w.head(t, tlvStruct) }
func (w *Writer) Array(t Tag)  { w.head(t, tlvArray) }
func (w *Writer) List(t Tag)   { w.head(t, tlvList) }
func (w *Writer) End()         { w.b = append(w.b, tlvEnd) }

// Value is a decoded value.
type Value struct {
	Tag  Tag
	kind byte    // first of its kind: tlvInt, tlvUint, ...
	num  uint64  // numbers and true
	data []byte  // texts and bytes; part of the message
	kids []Value // containers
}

var errTLV = errors.New("matter: damaged data")

// tlvDepth is how deep containers may be nested. Real messages stay below 10.
const tlvDepth = 16

// Decode reads one value that fills p.
func Decode(p []byte) (Value, error) {
	d := decoder{p: p}
	v, end := d.value(0)
	if d.bad || end || len(d.p) > 0 {
		return Value{}, errTLV
	}
	return v, nil
}

type decoder struct {
	p   []byte
	bad bool
}

func (d *decoder) take(n uint64) []byte {
	if d.bad || n > uint64(len(d.p)) {
		d.bad = true
		return nil
	}
	b := d.p[:n]
	d.p = d.p[n:]
	return b
}

func (d *decoder) number(size byte) uint64 {
	var b [8]byte
	copy(b[:], d.take(1<<size))
	return binary.LittleEndian.Uint64(b[:])
}

func (d *decoder) value(depth int) (v Value, end bool) {
	c := d.take(1)
	if d.bad || depth > tlvDepth {
		d.bad = true
		return
	}
	kind := c[0] & 0x1F
	switch c[0] >> 5 {
	case 0:
		v.Tag = Anon
	case 1:
		if t := d.take(1); !d.bad {
			v.Tag = Tag(t[0])
		}
	default: // tags of a vendor or profile: nothing we use has them
		d.bad = true
	}
	switch {
	case kind < tlvUint:
		v.kind = tlvInt
		s := kind - tlvInt
		shift := 64 - 8<<s
		v.num = uint64(int64(d.number(s)<<shift) >> shift)
	case kind < tlvFalse:
		v.kind, v.num = tlvUint, d.number(kind-tlvUint)
	case kind <= tlvTrue:
		v.kind, v.num = tlvFalse, uint64(kind-tlvFalse)
	case kind == tlvFloat, kind == tlvDouble:
		v.kind, v.num = kind, d.number(kind-tlvFloat+2)
	case kind < tlvBytes:
		v.kind, v.data = tlvText, d.take(d.number(kind-tlvText))
	case kind < tlvNull:
		v.kind, v.data = tlvBytes, d.take(d.number(kind-tlvBytes))
	case kind == tlvNull:
		v.kind = kind
	case kind <= tlvList:
		v.kind = kind
		for !d.bad {
			k, end := d.value(depth + 1)
			if end {
				break
			}
			v.kids = append(v.kids, k)
		}
	case kind == tlvEnd && depth > 0 && c[0] == tlvEnd:
		return v, true
	default:
		d.bad = true
	}
	return v, false
}

// Get returns the member with this tag. Without one it returns a value that is
// nothing: every ok below is false.
func (v Value) Get(t Tag) Value {
	if v.kind == tlvStruct || v.kind == tlvList {
		for _, k := range v.kids {
			if k.Tag == t {
				return k
			}
		}
	}
	return Value{kind: tlvEnd}
}

func (v Value) Exists() bool { return v.kind != tlvEnd }
func (v Value) IsNull() bool { return v.kind == tlvNull }

// Items returns the values in a container, in order.
func (v Value) Items() []Value { return v.kids }

func (v Value) Uint() (uint64, bool) { return v.num, v.kind == tlvUint }

func (v Value) Int() (int64, bool) {
	return int64(v.num), v.kind == tlvInt || v.kind == tlvUint && v.num <= math.MaxInt64
}

func (v Value) Bool() (on, ok bool) { return v.num == 1, v.kind == tlvFalse }

func (v Value) Text() (string, bool) { return string(v.data), v.kind == tlvText }

func (v Value) Data() ([]byte, bool) { return v.data, v.kind == tlvBytes }
