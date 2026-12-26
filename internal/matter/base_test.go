package matter

import (
	"bytes"
	"crypto/aes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		panic(err)
	}
	return b
}

func TestCCM(t *testing.T) {
	// RFC 3610, packet vectors 1 and 2
	block, _ := aes.NewCipher(unhex("c0c1c2c3c4c5c6c7c8c9cacbcccdcecf"))
	c := ccm{block, 8}
	for _, v := range []struct{ nonce, extra, plain, want string }{
		{"00000003020100a0a1a2a3a4a5", "0001020304050607", "08090a0b0c0d0e0f101112131415161718191a1b1c1d1e",
			"588c979a61c663d2f066d0c2c0f989806d5f6b61dac38417e8d12cfdf926e0"},
		{"00000004030201a0a1a2a3a4a5", "0001020304050607", "08090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
			"72c91a36e135f8cf291ca894085c87e3cc15c439c9e43a3ba091d56e10400916"},
	} {
		if got := c.Seal(nil, unhex(v.nonce), unhex(v.plain), unhex(v.extra)); !bytes.Equal(got, unhex(v.want)) {
			t.Errorf("%x", got)
		}
	}
	c.tag = tagSize
	nonce, extra := make([]byte, nonceSize), []byte("head")
	// made with OpenSSL
	block, _ = aes.NewCipher(unhex("000102030405060708090a0b0c0d0e0f"))
	c.b = block
	if got := c.Seal(nil, nonce, bytes.Repeat([]byte{7}, 33), extra); !bytes.Equal(got, unhex(`78e1e0fd6c00f81e0aa673c0d0cef4654bbade029ab195691fa33fdc72edd1
		8d873d74fb0600c73a9ceda9f7fb1cf3b1e8`)) {
		t.Errorf("%x", got)
	}
	for _, n := range []int{0, 1, 15, 16, 17, 1200} {
		plain := bytes.Repeat([]byte{7}, n)
		sealed := c.Seal([]byte("x"), nonce, plain, extra)[1:]
		if got, err := c.Open(nil, nonce, sealed, extra); err != nil || !bytes.Equal(got, plain) {
			t.Errorf("%d bytes: %v", n, err)
		}
		for i := range sealed {
			sealed[i] ^= 1
			if _, err := c.Open(nil, nonce, sealed, extra); err == nil {
				t.Fatalf("%d bytes, byte %d changed: not noticed", n, i)
			}
			sealed[i] ^= 1
		}
		if _, err := c.Open(nil, nonce, sealed, []byte("Head")); err == nil {
			t.Error("changed header not noticed")
		}
	}
	if _, err := c.Open(nil, nonce, make([]byte, 15), nil); err == nil {
		t.Error("too short")
	}
}

func TestTLV(t *testing.T) {
	// the examples of the Matter specification
	for want, f := range map[string]func(w *Writer){
		"08":                    func(w *Writer) { w.Bool(Anon, false) },
		"002a":                  func(w *Writer) { w.Int(Anon, 42) },
		"00ef":                  func(w *Writer) { w.Int(Anon, -17) },
		"042a":                  func(w *Writer) { w.Uint(Anon, 42) },
		"02f06755ff":            func(w *Writer) { w.Int(Anon, -11180048) },
		"03 00902f5009000000":   func(w *Writer) { w.Int(Anon, 40000000000) },
		"0c0648656c6c6f21":      func(w *Writer) { w.Text(Anon, "Hello!") },
		"10050001020304":        func(w *Writer) { w.Data(Anon, []byte{0, 1, 2, 3, 4}) },
		"14":                    func(w *Writer) { w.Null(Anon) },
		"1518":                  func(w *Writer) { w.Struct(Anon); w.End() },
		"15 2000 2a 2001 ef 18": func(w *Writer) { w.Struct(Anon); w.Int(0, 42); w.Int(1, -17); w.End() },
		"16 0000 0001 0002 18":  func(w *Writer) { w.Array(Anon); w.Int(Anon, 0); w.Int(Anon, 1); w.Int(Anon, 2); w.End() },
		"17 0001 2000 2a 18":    func(w *Writer) { w.List(Anon); w.Int(Anon, 1); w.Int(0, 42); w.End() },
		"2501 2c01":             func(w *Writer) { w.Uint(1, 300) },
		"15 3602 2901 18 18":    func(w *Writer) { w.Struct(Anon); w.Array(2); w.Bool(1, true); w.End(); w.End() },
	} {
		var w Writer
		f(&w)
		if !bytes.Equal(w.Bytes(), unhex(want)) {
			t.Errorf("%x, want %s", w.Bytes(), want)
		}
		if _, err := Decode(w.Bytes()); err != nil {
			t.Errorf("%s: %v", want, err)
		}
		// a message that ends too early or too late is refused, never a crash
		for i := range w.Bytes() {
			if _, err := Decode(w.Bytes()[:i]); err == nil {
				t.Errorf("%s: cut off at %d", want, i)
			}
		}
		if _, err := Decode(append(bytes.Clone(w.Bytes()), 0x14)); err == nil {
			t.Errorf("%s: more behind it", want)
		}
	}
	var w Writer
	w.Struct(Anon)
	w.Int(1, -40000)
	w.Uint(2, 1<<40)
	w.Text(3, "K\u00f8kken")
	w.Data(4, bytes.Repeat([]byte{1}, 300))
	w.Bool(5, true)
	w.Null(6)
	w.Array(7)
	w.Uint(Anon, 5)
	w.End()
	w.End()
	v, err := Decode(w.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	i, _ := v.Get(1).Int()
	u, _ := v.Get(2).Uint()
	s, _ := v.Get(3).Text()
	d, _ := v.Get(4).Data()
	b, _ := v.Get(5).Bool()
	if i != -40000 || u != 1<<40 || s != "K\u00f8kken" || len(d) != 300 || !b || !v.Get(6).IsNull() || len(v.Get(7).Items()) != 1 {
		t.Error(i, u, s, len(d), b, v.Get(6), v.Get(7))
	}
	if _, ok := v.Get(9).Uint(); ok || v.Get(9).Exists() || v.Get(9).Get(1).Exists() {
		t.Error("a missing member")
	}
	if _, ok := v.Get(3).Uint(); ok {
		t.Error("a text is no number")
	}
	for name, bad := range map[string]string{
		"length beyond the end": "0fffffffffffffffff41", "only an end": "18", "nested without end": strings.Repeat("15", 200),
		"unknown type": "1f", "tag of a profile": "4001002a", "end with a tag": "15 3801",
	} {
		if _, err := Decode(unhex(bad)); err == nil {
			t.Error(name)
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x15, 0x24, 1, 5, 0x36, 2, 0x18, 0x18})
	f.Fuzz(func(t *testing.T, p []byte) { Decode(p) })
}

// The first example of draft-bar-cfrg-spake2plus-02.
func TestPakeVector(t *testing.T) {
	w0 := unhex("e6887cf9bdfb7579c69bf47928a84514b5e355ac034863f7ffaf4390e67d798c")
	w1 := unhex("24b5ae4abda868ec9336ffc3b78ee31c5755bef1759227ef5372ca139b94e512")
	x := unhex(`04af09987a593d3bac8694b123839422c3cc87e37d6b41c1d630f000dd64980e53
		7ae704bcede04ea3bec9b7475b32fa2ca3b684be14d11645e38ea6609eb39e7e`)
	y := unhex(`04417592620aebf9fd203616bbb9f121b730c258b286f890c5f19fea833a9c900c
		be9057bc549a3e19975be9927f0e7614f08d1f0a108eede5fd7eb5624584a4f4`)
	l := unhex(`0495645cfb74df6e58f9748bb83a86620bab7c82e107f57d6870da8cbcb2ff9f70
		63a14b6402c62f99afcb9706a4d1a143273259fe76f1c605a3639745a92154b9`)
	v := pakeVerifier{w0: w0, l: base(w1)}
	if !bytes.Equal(v.l.bytes(), l) {
		t.Fatalf("L %x", v.l.bytes())
	}
	got, k, err := v.answerWith([]byte("SPAKE2+-P256-SHA256-HKDF draft-01"), []byte("client"), []byte("server"), x,
		unhex("2e0895b0e763d6d5a9564433e64ac3cac74ff897f6c3445247ba1bab40082a91"))
	if err != nil || !bytes.Equal(got, y) {
		t.Fatalf("Y %x %v", got, err)
	}
	want := pakeKeys{
		session:  unhex("801db297654816eb4f02868129b9dc89"),
		toDevice: unhex("d4376f2da9c72226dd151b77c2919071155fc22a2068d90b5faa6c78c11e77dd"),
		toProver: unhex("0660a680663e8c5695956fb22dff298b1d07a526cf3cc591adfecd1f6ef6e02e"),
	}
	if !reflect.DeepEqual(k, want) {
		t.Errorf("%x", k)
	}
}

// prove is the side of the phone.
func prove(passcode uint32, salt []byte, rounds int, context, secret []byte) (x []byte, finish func(y []byte) pakeKeys) {
	w0, w1, _ := pakeSecrets(passcode, salt, rounds)
	x = base(secret).plus(pM.times(w0)).bytes()
	return x, func(yb []byte) pakeKeys {
		y, _ := parsePoint(yb)
		bare := y.minus(pN.times(w0))
		return pakeFinish(context, nil, nil, x, yb, bare.times(secret), bare.times(w1), w0)
	}
}

func TestPake(t *testing.T) {
	salt, secret := []byte("0123456789abcdef"), scalar(bytes.Repeat([]byte{9}, 40))
	v, err := newVerifier(20202021, salt, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for code, same := range map[uint32]bool{20202021: true, 20202022: false} {
		x, finish := prove(code, salt, 1000, []byte("ctx"), secret)
		y, k, err := v.answer([]byte("ctx"), x)
		if err != nil {
			t.Fatal(err)
		}
		if reflect.DeepEqual(finish(y), k) != same {
			t.Errorf("code %d", code)
		}
	}
	bad := base(secret).bytes()
	bad[64] ^= 1
	for _, x := range [][]byte{nil, {0}, bad, pM.times(v.w0).bytes()} {
		if _, _, err := v.answer(nil, x); err == nil {
			t.Errorf("point %x accepted", x)
		}
	}
}

func TestSetupCode(t *testing.T) {
	c := SetupCode{Vendor: 0xFFF1, Product: 0x8000, Discriminator: 3840, Passcode: 20202021}
	if got := c.Digits(); got != "3497-011-2332" {
		t.Error(got)
	}
	// a code printed by the examples of the official Matter software
	b, err := unbase38("Y.K9042C00KA0648G00")
	if err != nil {
		t.Fatal(err)
	}
	bits := func(b []byte, at, n int) (v int) {
		for i := range n {
			v |= int(b[(at+i)/8]>>((at+i)%8)&1) << i
		}
		return v
	}
	if d, p := bits(b, 45, 12), bits(b, 57, 27); d != 3840 || p != 20202021 {
		t.Errorf("discriminator %d, passcode %d", d, p)
	}
	if base38(b) != "Y.K9042C00KA0648G00" {
		t.Error(base38(b))
	}
	q, err := unbase38(strings.TrimPrefix(c.QR(), "MT:"))
	if err != nil || len(q) != 11 || bits(q, 3, 16) != 0xFFF1 || bits(q, 19, 16) != 0x8000 || bits(q, 37, 8) != onNetwork ||
		bits(q, 45, 12) != 3840 || bits(q, 57, 27) != 20202021 {
		t.Errorf("%s %x %v", c.QR(), q, err)
	}
	for p, ok := range map[uint32]bool{0: false, 11111111: false, 99999999: false, 12345678: false, 87654321: false, 1: true, 99999998: true, 100000000: false} {
		if ValidPasscode(p) != ok {
			t.Error(p)
		}
	}
}

// The squares were compared with the ones of another program (qrcode-terminal), for all
// eight masks. Here only a sum of them.
func TestQRSquares(t *testing.T) {
	h := sha256.New()
	for _, s := range []string{"MT:Y.K904QI14O18U62V00", "MT:Y.K90AFN00KA0648G00", "ABC", "A"} {
		b, err := qrBytes(s)
		if err != nil {
			t.Fatal(err)
		}
		for m := range 8 {
			q := layQR(b, m)
			fmt.Fprintln(h, q)
		}
	}
	if got := hexID(h.Sum(nil))[:16]; got != "FF9228E25793B6E3" {
		t.Error(got)
	}
	if _, err := drawQR(strings.Repeat("A", 30)); err == nil {
		t.Error("too long, but no error")
	}
	if _, err := drawQR("abc"); err == nil {
		t.Error("small letters cannot be in it")
	}
}
