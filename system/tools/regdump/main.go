//go:build linux

// regdump reads AT91SAM9G20 peripheral configuration registers through a
// read-only /dev/mem mapping and prints them, so a device tree can be written
// for a new kernel. It only reads status/mode registers; registers whose read
// has side effects (interrupt status, receive holding, watchdog status) are
// deliberately not in the list.
package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

type reg struct {
	name string
	addr uint32
}

func main() {
	regs := []reg{}
	for _, p := range []struct {
		n    string
		base uint32
	}{{"PIOA", 0xFFFFF400}, {"PIOB", 0xFFFFF600}, {"PIOC", 0xFFFFF800}} {
		for _, r := range []struct {
			n   string
			off uint32
		}{{"PSR(gpio)", 0x08}, {"OSR(out)", 0x18}, {"IFSR(glitch)", 0x28}, {"ODSR(outdata)", 0x38},
			{"PDSR(pindata)", 0x3C}, {"IMR(irqmask)", 0x48}, {"MDSR(opendrain)", 0x58},
			{"PUSR(pullup-off)", 0x68}, {"ABSR(periphB)", 0x78}, {"OWSR", 0xA8}} {
			regs = append(regs, reg{p.n + "_" + r.n, p.base + r.off})
		}
	}
	regs = append(regs,
		reg{"MACB_NCR", 0xFFFC4000}, reg{"MACB_NCFGR", 0xFFFC4004}, reg{"MACB_USRIO", 0xFFFC40C0},
		reg{"PMC_SCSR", 0xFFFFFC08}, reg{"PMC_PCSR", 0xFFFFFC18}, reg{"CKGR_PLLAR", 0xFFFFFC28},
		reg{"CKGR_PLLBR", 0xFFFFFC2C}, reg{"PMC_MCKR", 0xFFFFFC30}, reg{"PMC_PCK0", 0xFFFFFC40}, reg{"PMC_PCK1", 0xFFFFFC44},
		reg{"RSTC_SR", 0xFFFFFD04}, reg{"RSTC_MR", 0xFFFFFD08},
		reg{"WDT_MR", 0xFFFFFD44},
		reg{"RTT_MR", 0xFFFFFD20}, reg{"RTT_AR", 0xFFFFFD24},
		reg{"GPBR0", 0xFFFFFD50}, reg{"GPBR1", 0xFFFFFD54}, reg{"GPBR2", 0xFFFFFD58}, reg{"GPBR3", 0xFFFFFD5C},
		reg{"SMC_SETUP3", 0xFFFFEC30}, reg{"SMC_PULSE3", 0xFFFFEC34}, reg{"SMC_CYCLE3", 0xFFFFEC38}, reg{"SMC_MODE3", 0xFFFFEC3C},
		reg{"MATRIX_EBI_CSA", 0xFFFFEF1C},
		reg{"SDRAMC_TR", 0xFFFFEA04}, reg{"SDRAMC_CR", 0xFFFFEA08}, reg{"SDRAMC_LPR", 0xFFFFEA10}, reg{"SDRAMC_MDR", 0xFFFFEA24},
		reg{"ECC_MR", 0xFFFFE804},
		reg{"SPI0_MR", 0xFFFC8004}, reg{"SPI0_CSR0", 0xFFFC8030}, reg{"SPI0_CSR1", 0xFFFC8034},
		reg{"MCI_MR", 0xFFFA8004}, reg{"MCI_SDCR", 0xFFFA800C},
		reg{"USART0_MR", 0xFFFB0004}, reg{"USART0_BRGR", 0xFFFB0020},
		reg{"USART1_MR", 0xFFFB4004}, reg{"USART1_BRGR", 0xFFFB4020},
		reg{"USART3_MR", 0xFFFD0004}, reg{"USART3_BRGR", 0xFFFD0020},
		reg{"USART4_MR", 0xFFFD4004}, reg{"USART4_BRGR", 0xFFFD4020},
		reg{"DBGU_MR", 0xFFFFF204}, reg{"DBGU_BRGR", 0xFFFFF220}, reg{"DBGU_CIDR", 0xFFFFF240}, reg{"DBGU_EXID", 0xFFFFF244},
		reg{"SHDW_MR", 0xFFFFFD14},
	)

	f, err := os.OpenFile("/dev/mem", os.O_RDONLY|syscall.O_SYNC, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	pages := map[uint32][]byte{}
	for _, r := range regs {
		pg := r.addr &^ 0xFFF
		m, ok := pages[pg]
		if !ok {
			m, err = syscall.Mmap(int(f.Fd()), int64(pg), 0x1000, syscall.PROT_READ, syscall.MAP_SHARED)
			if err != nil {
				fmt.Printf("%-22s %08X  mmap error: %v\n", r.name, r.addr, err)
				continue
			}
			pages[pg] = m
		}
		o := r.addr - pg
		// One aligned 32-bit load (LDR): AT91 peripheral registers want word access.
		v := *(*uint32)(unsafe.Pointer(&m[o]))
		fmt.Printf("%-22s %08X = %08X\n", r.name, r.addr, v)
	}
}
