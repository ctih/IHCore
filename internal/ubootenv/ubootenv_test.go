package ubootenv

import (
	"encoding/binary"
	"hash/crc32"
	"testing"
)

func mk(t *testing.T, flag byte, kv ...string) []byte {
	t.Helper()
	vars := map[string]string{}
	var order []string
	for i := 0; i+1 < len(kv); i += 2 {
		vars[kv[i]] = kv[i+1]
		order = append(order, kv[i])
	}
	b, err := Encode(flag, vars, order)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEncodeDecode(t *testing.T) {
	b := mk(t, 117, "bootcmd", "run load_script; autoscr 0x22000000", "bootfail", "3")
	if got := binary.LittleEndian.Uint32(b); got != crc32.ChecksumIEEE(b[5:]) {
		t.Fatal("bad CRC")
	}
	c, err := Decode(b)
	if err != nil || !c.Valid || c.Flag != 117 || c.Vars["bootfail"] != "3" || c.Order[0] != "bootcmd" {
		t.Fatalf("decode: %+v %v", c, err)
	}
	b[100] ^= 1
	if c, _ := Decode(b); c.Valid {
		t.Fatal("corrupt copy decoded as valid")
	}
}

func TestCurrent(t *testing.T) {
	v := func(f byte) Copy { return Copy{Flag: f, Valid: true} }
	bad := Copy{Flag: 200}
	cases := []struct {
		a, b Copy
		want int
	}{
		{v(117), v(118), 1}, // the box today
		{v(119), v(118), 0},
		{v(255), v(0), 1}, // wrap-around
		{v(0), v(255), 0},
		{bad, v(3), 1},
		{v(3), bad, 0},
		{bad, bad, -1},
	}
	for _, c := range cases {
		if got := Current(c.a, c.b); got != c.want {
			t.Errorf("Current(%d,%d) = %d, want %d", c.a.Flag, c.b.Flag, got, c.want)
		}
	}
}

func TestUpdateWritesOtherCopy(t *testing.T) {
	r0 := mk(t, 117, "bootfail", "1", "x", "old")
	r1 := mk(t, 118, "bootcmd", "run load_script", "bootfail", "3", "produsb", "1")
	idx, img, err := Update(r0, r1, map[string]string{"bootfail": "0"})
	if err != nil || idx != 0 {
		t.Fatalf("Update: idx %d err %v", idx, err)
	}
	c, _ := Decode(img)
	if !c.Valid || c.Flag != 119 || c.Vars["bootfail"] != "0" || c.Vars["produsb"] != "1" || c.Vars["x"] != "" {
		t.Fatalf("new copy: %+v", c)
	}
	if c.Order[0] != "bootcmd" {
		t.Fatalf("order not kept: %v", c.Order)
	}
	// Now copy 0 is current; the next change goes to copy 1.
	if idx, _, _ := Update(img, r1, map[string]string{"bootfail": "2"}); idx != 1 {
		t.Fatalf("second update wrote copy %d", idx)
	}
	// No change, no write.
	if idx, _, err := Update(r0, r1, map[string]string{"bootfail": "3"}); idx != -1 || err != nil {
		t.Fatalf("no-op update: %d %v", idx, err)
	}
	// Delete.
	_, img, _ = Update(r0, r1, map[string]string{"produsb": ""})
	if c, _ := Decode(img); c.Vars["produsb"] != "" || len(c.Vars) != 2 {
		t.Fatalf("delete: %+v", c.Vars)
	}
}

func TestUpdateRefusesWithoutValidCopy(t *testing.T) {
	r := mk(t, 1, "a", "b")
	r[10] ^= 1
	if _, _, err := Update(r, r, map[string]string{"bootfail": "0"}); err == nil {
		t.Fatal("wrote with no valid copy")
	}
}
