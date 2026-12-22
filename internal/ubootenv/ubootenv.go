// Package ubootenv reads and changes the environment of the controller's
// stock boot loader (U-Boot 2009.03). It lives in NAND as two redundant
// copies of 128 KiB in the Boot-Env partition (stock name "U-Boot_Env"):
//
//	[0:4]  CRC32 (IEEE, little endian) of bytes [5:Size]
//	[4]    flag: a counter, the copy with the higher one is current
//	[5:]   "name=value\0" ... "\0"
//
// U-Boot's saveenv writes the other copy with flag+1, so a copy that is
// half-written (power loss) fails its CRC and U-Boot falls back to the old
// copy. Set does exactly the same, so the current copy is never touched.
//
// The boot script increments "bootfail" on every boot and switches to rescue
// mode at "max_bootfail"; a healthy system has to reset it (stock does that
// with fw_setenv in /etc/rc.d/rc.local).
package ubootenv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"sort"
	"strings"
)

// Size is one environment copy (CONFIG_ENV_SIZE): one NAND erase block.
const Size = 0x20000

// Copy is one decoded environment copy.
type Copy struct {
	Flag  byte
	Valid bool // CRC matches
	Vars  map[string]string
	Order []string // variable order as stored
}

// Decode parses one raw copy (Size bytes).
func Decode(b []byte) (Copy, error) {
	if len(b) != Size {
		return Copy{}, fmt.Errorf("environment copy is %d bytes, want %d", len(b), Size)
	}
	c := Copy{Flag: b[4], Vars: map[string]string{}}
	c.Valid = crc32.ChecksumIEEE(b[5:]) == binary.LittleEndian.Uint32(b[0:4])
	data := b[5:]
	for len(data) > 0 && data[0] != 0 {
		end := bytes.IndexByte(data, 0)
		if end < 0 {
			return c, errors.New("environment not terminated")
		}
		kv := string(data[:end])
		data = data[end+1:]
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if _, dup := c.Vars[k]; !dup {
			c.Order = append(c.Order, k)
		}
		c.Vars[k] = v
	}
	return c, nil
}

// Encode builds a raw copy from vars (in order, then any extra keys sorted).
func Encode(flag byte, vars map[string]string, order []string) ([]byte, error) {
	b := make([]byte, Size)
	b[4] = flag
	keys := append([]string(nil), order...)
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k] = true
	}
	var extra []string
	for k := range vars {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	keys = append(keys, extra...)
	p := 5
	for _, k := range keys {
		v, ok := vars[k]
		if !ok {
			continue // deleted
		}
		if strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("invalid variable %q", k)
		}
		s := k + "=" + v
		if p+len(s)+2 > Size {
			return nil, errors.New("environment too large")
		}
		p += copy(b[p:], s)
		p++ // NUL; the final extra NUL is already zero
	}
	binary.LittleEndian.PutUint32(b[0:4], crc32.ChecksumIEEE(b[5:]))
	return b, nil
}

// Current picks the copy U-Boot 2009 uses (env_nand.c env_relocate_spec):
// the only valid one, else the higher flag with 255→0 wrap-around. It
// returns the index (0 or 1), or -1 when neither is valid (U-Boot would then
// use its built-in default environment).
func Current(c0, c1 Copy) int {
	switch {
	case !c0.Valid && !c1.Valid:
		return -1
	case c0.Valid && !c1.Valid:
		return 0
	case !c0.Valid && c1.Valid:
		return 1
	case c0.Flag == 255 && c1.Flag == 0:
		return 1
	case c1.Flag == 255 && c0.Flag == 0:
		return 0
	case c1.Flag > c0.Flag:
		return 1
	}
	return 0
}

// Update computes the new contents of the non-current copy after applying
// changes (an empty value deletes the variable, like fw_setenv). It returns
// the copy index to write and its bytes, or write = -1 when nothing changes.
func Update(raw0, raw1 []byte, changes map[string]string) (write int, img []byte, err error) {
	c0, err0 := Decode(raw0)
	c1, err1 := Decode(raw1)
	if err0 != nil && err1 != nil {
		return -1, nil, fmt.Errorf("both environment copies unreadable: %v; %v", err0, err1)
	}
	cur := Current(c0, c1)
	if cur < 0 {
		return -1, nil, errors.New("no valid environment copy (U-Boot uses its default): refusing to write")
	}
	src := []Copy{c0, c1}[cur]
	vars := make(map[string]string, len(src.Vars))
	for k, v := range src.Vars {
		vars[k] = v
	}
	changed := false
	for k, v := range changes {
		old, had := vars[k]
		switch {
		case v == "" && had:
			delete(vars, k)
			changed = true
		case v != "" && (!had || old != v):
			vars[k] = v
			changed = true
		}
	}
	if !changed {
		return -1, nil, nil
	}
	img, err = Encode(src.Flag+1, vars, src.Order)
	if err != nil {
		return -1, nil, err
	}
	return 1 - cur, img, nil
}
