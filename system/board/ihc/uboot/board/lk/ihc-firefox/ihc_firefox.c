// SPDX-License-Identifier: GPL-2.0+
/*
 * LK IHC Visual Controller V3 (Kerlink "Firefox", AT91SAM9G20).
 *
 * Based on board/atmel/at91sam9260ek. Clocks (12 MHz crystal, 396/132 MHz)
 * and SDRAM are already set up by AT91Bootstrap and the stock U-Boot, which
 * chain-loads this one (CONFIG_SKIP_LOWLEVEL_INIT). See system/BOARD.md.
 */

#include <config.h>
#include <command.h>
#include <debug_uart.h>
#include <env.h>
#include <mapmem.h>
#include <membuf.h>
#include <vsprintf.h>
#include <init.h>
#include <asm/global_data.h>
#include <asm/io.h>
#include <asm/arch/at91sam9260_matrix.h>
#include <asm/arch/at91sam9_smc.h>
#include <asm/arch/at91_common.h>
#include <asm/arch/clk.h>
#include <asm/arch/gpio.h>

DECLARE_GLOBAL_DATA_PTR;

/* drivers/usb/host/ohci-at91.c: PLLB (48 MHz USB clock) + UHP clocks */
int usb_cpu_init(void);

/*
 * NAND on EBI CS3: Micron MT29F1G08ABADAWP, 8-bit, CE = PC14, R/B = PC13.
 * SMC timings exactly as the stock bootloader leaves them (register dump).
 */
static void ihc_nand_hw_init(void)
{
	struct at91_smc *smc = (struct at91_smc *)ATMEL_BASE_SMC;
	struct at91_matrix *matrix = (struct at91_matrix *)ATMEL_BASE_MATRIX;

	writel(readl(&matrix->ebicsa) | AT91_MATRIX_CS3A_SMC_SMARTMEDIA,
	       &matrix->ebicsa);

	writel(0x00020002, &smc->cs[3].setup);
	writel(0x04040404, &smc->cs[3].pulse);
	writel(0x00070007, &smc->cs[3].cycle);
	writel(0x00030003, &smc->cs[3].mode);	/* 8-bit, TDF 3 */

	at91_set_gpio_input(CFG_SYS_NAND_READY_PIN, 1);
	at91_set_gpio_output(CFG_SYS_NAND_ENABLE_PIN, 1);
}

/*
 * External watchdog: kick = one toggle of PC4, like the stock firmware (stock
 * U-Boot "watchdog update", stock 2.6.38 "Firefox watchdog" driver). The
 * level to invert is taken from ODSR (what we drive), with the PIOC clock on.
 * After this first kick, U-Boot's watchdog-gpio driver (DT, PC4) takes over.
 */
#define IHC_PIOC	0xfffff800
#define IHC_PIO_PER	0x00
#define IHC_PIO_OER	0x10
#define IHC_PIO_SODR	0x30
#define IHC_PIO_CODR	0x34
#define IHC_PIO_ODSR	0x38
#define IHC_WDT_KICK	(1 << 4)	/* PC4: external watchdog input */
#define IHC_PMC_PCER	0xfffffc10
#define IHC_ID_PIOC	4

static void ihc_kick(void)
{
	writel(1 << IHC_ID_PIOC, IHC_PMC_PCER);
	writel(IHC_WDT_KICK, IHC_PIOC + IHC_PIO_PER);
	writel(IHC_WDT_KICK, IHC_PIOC + IHC_PIO_OER);
	if (readl(IHC_PIOC + IHC_PIO_ODSR) & IHC_WDT_KICK)
		writel(IHC_WDT_KICK, IHC_PIOC + IHC_PIO_CODR);
	else
		writel(IHC_WDT_KICK, IHC_PIOC + IHC_PIO_SODR);
}

static int do_ihckick(struct cmd_tbl *cmdtp, int flag, int argc,
		      char *const argv[])
{
	ihc_kick();
	return 0;
}

U_BOOT_CMD(ihckick, 1, 0, do_ihckick,
	   "toggle the external watchdog input PC4 once", "");

/*
 * ihcconlog <addr>: copy the console output recorded so far
 * (CONFIG_CONSOLE_RECORD) to <addr> and set filesize, so the boot script can
 * save it to a file: there is no serial console on this box.
 */
static int do_ihcconlog(struct cmd_tbl *cmdtp, int flag, int argc,
			char *const argv[])
{
	ulong addr;
	int n;

	if (argc < 2)
		return CMD_RET_USAGE;
	addr = hextoul(argv[1], NULL);
	n = membuf_get((struct membuf *)&gd->console_out,
		       map_sysmem(addr, 0), CONFIG_CONSOLE_RECORD_OUT_SIZE);
	env_set_hex("filesize", n);
	return n > 0 ? 0 : 1;
}

U_BOOT_CMD(ihcconlog, 2, 0, do_ihcconlog,
	   "copy the recorded console output to memory, set filesize", "<addr>");

#ifdef CONFIG_DEBUG_UART_BOARD_INIT
void board_debug_uart_init(void)
{
	/*
	 * The stock U-Boot kicks the watchdog only at the start of its boot
	 * script and then spends many seconds in USB: kick at once.
	 */
	ihc_kick();
	at91_seriald_hw_init();
}
#endif

#ifdef CONFIG_BOARD_EARLY_INIT_F
int board_early_init_f(void)
{
	return 0;
}
#endif
int board_init(void)
{
	/* ATAGs for the kernel (it boots with an appended DTB, ATAG cmdline) */
	gd->bd->bi_boot_params = CFG_SYS_SDRAM_BASE + 0x100;

	ihc_nand_hw_init();

	/*
	 * The stock U-Boot switched the USB clocks off before it jumped here
	 * (usb_stop in bootm); the generic OHCI driver does not know them.
	 */
	if (usb_cpu_init())
		printf("ihc: USB clock init failed\n");
	return 0;
}

int dram_init(void)
{
	gd->ram_size = get_ram_size((void *)CFG_SYS_SDRAM_BASE,
				    CFG_SYS_SDRAM_SIZE);
	return 0;
}
