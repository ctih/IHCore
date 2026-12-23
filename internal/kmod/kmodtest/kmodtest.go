// Package kmodtest makes Drivers folders for tests.
package kmodtest

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// koFile makes a driver file: an ELF file with only a .modinfo section.
func koFile(info ...string) string {
	names := "\x00.modinfo\x00.shstrtab\x00"
	data := strings.Join(info, "\x00") + "\x00"
	le := binary.LittleEndian
	h := make([]byte, 52)
	copy(h, "\x7fELF\x01\x01\x01")
	le.PutUint16(h[16:], 1)                          // relocatable
	le.PutUint16(h[18:], 40)                         // ARM
	le.PutUint32(h[20:], 1)                          // version
	le.PutUint32(h[32:], uint32(52+len(data+names))) // section headers
	le.PutUint16(h[40:], 52)
	le.PutUint16(h[46:], 40)
	le.PutUint16(h[48:], 3)
	le.PutUint16(h[50:], 2)
	sec := func(name, typ, off, size int) []byte {
		s := make([]byte, 40)
		le.PutUint32(s, uint32(name))
		le.PutUint32(s[4:], uint32(typ))
		le.PutUint32(s[16:], uint32(off))
		le.PutUint32(s[20:], uint32(size))
		return s
	}
	return string(bytes.Join([][]byte{h, []byte(data + names), sec(0, 0, 0, 0), sec(1, 1, 52, len(data)), sec(10, 3, 52+len(data), len(names))}, nil))
}

// Folder is what drivers.py makes: two WiFi drivers that share a library, and another.
func Folder(t testing.TB, build string) string {
	t.Helper()
	dir := t.TempDir()
	for f, c := range map[string]string{
		"wifi/usbwifi.ko": koFile("description=USB WiFi "+build, "firmware=maker/chip.bin", "firmware=maker/other.bin", "firmware=../../etc/passwd"),
		"wifi/lib80.ko":   koFile("description=library", "firmware=lib.bin"),
		"wifi/usb-two.ko": koFile("description=second"),
		"serial/ch341.ko": koFile("description=serial"),
		"modules.dep":     "wifi/usbwifi.ko: wifi/lib80.ko\nwifi/usb-two.ko: wifi/lib80.ko\nwifi/lib80.ko:\nserial/ch341.ko:\n",
		"modules.alias":   "alias usb:v0001p0002d* usbwifi\n",
		"ihc-build-id":    build + "\n", "firmware/maker/chip.bin": "chip " + build, "firmware/lib.bin": "lib",
		"firmware/unused.bin": "unused", "README.txt": "for people",
	} {
		name := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
