//go:build linux

// pinwatch samples one PIO bank's direction (OSR), driven level (ODSR) and
// pin level (PDSR) through a read-only /dev/mem mapping and prints every
// change of the chosen pin with a timestamp. Used to see how the stock kernel
// drives PA5 ("Keep alive"). Read-only; no register with read side effects.
//
// usage: pinwatch [bank-base-hex] [pin] [seconds]   default FFFFF400 5 3
package main

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

func main() {
	base, pin, secs := uint64(0xFFFFF400), uint(5), 3.0
	if len(os.Args) > 1 {
		base, _ = strconv.ParseUint(os.Args[1], 16, 32)
	}
	if len(os.Args) > 2 {
		p, _ := strconv.Atoi(os.Args[2])
		pin = uint(p)
	}
	if len(os.Args) > 3 {
		secs, _ = strconv.ParseFloat(os.Args[3], 64)
	}
	f, err := os.OpenFile("/dev/mem", os.O_RDONLY|syscall.O_SYNC, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	pg := base &^ 0xFFF
	m, err := syscall.Mmap(int(f.Fd()), int64(pg), 0x1000, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	o := base - pg
	rd := func(off uint64) uint32 { return *(*uint32)(unsafe.Pointer(&m[o+off])) }
	bit := func(v uint32) int { return int(v>>pin) & 1 }
	start := time.Now()
	last := [3]int{-1, -1, -1}
	n, changes := 0, 0
	for time.Since(start).Seconds() < secs {
		cur := [3]int{bit(rd(0x18)), bit(rd(0x38)), bit(rd(0x3C))} // OSR, ODSR, PDSR
		if cur != last {
			fmt.Printf("%9.3f ms  out=%d drive=%d level=%d\n", float64(time.Since(start).Microseconds())/1000, cur[0], cur[1], cur[2])
			last = cur
			changes++
		}
		n++ // tight loop: a sleep is >=10 ms at HZ=100 and would miss short pulses
	}
	fmt.Printf("samples=%d changes=%d over %.1fs\n", n, changes, secs)
}
