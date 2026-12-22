/* SPDX-License-Identifier: GPL-2.0+ */
/*
 * LK IHC Visual Controller V3 (Kerlink "Firefox", AT91SAM9G20).
 * Based on include/configs/at91sam9260ek.h.
 */

#ifndef __CONFIG_H
#define __CONFIG_H

#include <asm/hardware.h>

/* Crystals: 32.768 kHz and 12 MHz (the sam9g20ek has 18.432 MHz) */
#define CFG_SYS_AT91_SLOW_CLOCK		32768
#define CFG_SYS_AT91_MAIN_CLOCK		12000000

/* SDRAM: 64 MB, set up by AT91Bootstrap */
#define CFG_SYS_SDRAM_BASE		ATMEL_BASE_CS1
#define CFG_SYS_SDRAM_SIZE		0x04000000

#define CFG_SYS_INIT_RAM_SIZE		(16 * 1024)
#define CFG_SYS_INIT_RAM_ADDR		ATMEL_BASE_SRAM1

/* NAND: EBI CS3, ALE = A21, CLE = A22, CE = PC14, R/B = PC13 */
#define CFG_SYS_NAND_BASE		ATMEL_BASE_CS3
#define CFG_SYS_NAND_MASK_ALE		(1 << 21)
#define CFG_SYS_NAND_MASK_CLE		(1 << 22)
#define CFG_SYS_NAND_ENABLE_PIN		AT91_PIN_PC14
#define CFG_SYS_NAND_READY_PIN		AT91_PIN_PC13

/* USB host: OHCI */
#define CFG_SYS_USB_OHCI_REGS_BASE	0x00500000

#endif
