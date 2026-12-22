// koinfo parses a Linux kernel module (.ko) and dumps the build metadata that
// matters for reproducing the build environment: section sizes, .modinfo
// (vermagic/srcversion/depends), .comment (compiler), and the __versions
// modversions table (imported kernel symbols + their CRCs) — a partial
// Module.symvers. Pass the .ko path as the sole argument.
package main

import (
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"strings"
)

func cstr(b []byte) string {
	if i := indexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}
func splitNUL(d []byte) []string {
	var out []string
	for _, p := range strings.Split(string(d), "\x00") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: koinfo <module.ko> [symvers-out]")
		os.Exit(2)
	}
	f, err := elf.Open(os.Args[1])
	if err != nil {
		fmt.Println("open:", err)
		os.Exit(1)
	}
	defer f.Close()

	fmt.Printf("== %s ==\n", os.Args[1])
	fmt.Printf("class=%s machine=%s type=%s byteorder=%s\n\n", f.Class, f.Machine, f.Type, f.ByteOrder)

	fmt.Println("-- sections (size) --")
	for _, s := range f.Sections {
		if s.Size > 0 {
			fmt.Printf("  %-28s %8d\n", s.Name, s.Size)
		}
	}

	dump := func(name string) {
		if sec := f.Section(name); sec != nil {
			d, _ := sec.Data()
			fmt.Printf("\n-- %s --\n", name)
			for _, kv := range splitNUL(d) {
				fmt.Printf("  %s\n", kv)
			}
		}
	}
	dump(".modinfo")
	dump(".comment")

	// __versions: struct modversion_info { unsigned long crc; char name[64-sizeof(long)]; }
	// On 32-bit ARM, unsigned long = 4, so each record is 64 bytes (4 crc + 60 name).
	if sec := f.Section("__versions"); sec != nil {
		d, _ := sec.Data()
		const rec = 64
		n := len(d) / rec
		fmt.Printf("\n-- __versions: %d imported symbols (crc) --\n", n)
		type ent struct {
			crc  uint32
			name string
		}
		ents := make([]ent, 0, n)
		for i := 0; i < n; i++ {
			r := d[i*rec : (i+1)*rec]
			ents = append(ents, ent{binary.LittleEndian.Uint32(r[:4]), cstr(r[4:])})
		}
		sort.Slice(ents, func(i, j int) bool { return ents[i].name < ents[j].name })
		for i, e := range ents {
			if i < 50 {
				fmt.Printf("  0x%08x  %s\n", e.crc, e.name)
			}
		}
		if n > 50 {
			fmt.Printf("  ... (%d more)\n", n-50)
		}
		// Write a partial Module.symvers (module source unknown -> vmlinux/EXPORT_SYMBOL).
		if len(os.Args) > 2 {
			var b strings.Builder
			for _, e := range ents {
				fmt.Fprintf(&b, "0x%08x\t%s\tvmlinux\tEXPORT_SYMBOL\n", e.crc, e.name)
			}
			if err := os.WriteFile(os.Args[2], []byte(b.String()), 0o644); err == nil {
				fmt.Printf("\nwrote partial Module.symvers (%d symbols) -> %s\n", n, os.Args[2])
			}
		}
	}

	// Count undefined (imported) symbols overall.
	if syms, err := f.Symbols(); err == nil {
		und := 0
		for _, s := range syms {
			if s.Section == elf.SHN_UNDEF && s.Name != "" {
				und++
			}
		}
		fmt.Printf("\nundefined (imported) symbols in symtab: %d\n", und)
	}
}
