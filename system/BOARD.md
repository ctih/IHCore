# Board description: LK IHC Visual Controller V3

What is known about the hardware and the stock boot chain, gathered from a running
stock system (sysfs, debugfs, a read-only register dump with `tools/regdump`), from
disassembly where nothing else answered the question, and confirmed on Linux 6.18.

Board: Kerlink "Firefox" (`MACH_KLK_FIREFOX`, "DomIHCa4", ATAG machine ID 0x97e),
Atmel **AT91SAM9G20** (ARM926EJ-S, ARMv5TE, no FPU), 396 MHz CPU / 132 MHz bus, 12 MHz
crystal, 64 MB SDRAM at 0x20000000, 128 MB NAND, one USB 1.1 host port, one USB device
port. No serial console is accessible from outside.

## Peripherals

| Function | Block | Pins / settings | Linux device |
|---|---|---|---|
| Console | DBGU 0xFFFFF200 | PB14/PB15, 115200 | ttyS0 |
| UART | USART0 0xFFFB0000 | PB4/PB5, RTS0/CTS0 PB26/PB27 | ttyS1 |
| **IHC Wireless gateway** | USART1 0xFFFB4000 | PB6/PB7, 38400 8N1, no flow control | ttyS2 |
| **RS485 (LED dimmer)** | USART3 0xFFFD0000 | PB10/PB11, RTS3 PC8 switches direction, 115200 8N1 | ttyS4 |
| I/O processor programming port | USART4 0xFFFD4000 | PA30/PA31 (periph B) | ttyS5 |
| **Wired inputs/outputs** | SPI0 0xFFFC8000 | PA0/1/2, CS0 = GPIO PA3, mode 3, ~936 kHz | spidev0.0 |
| Ethernet | MACB 0xFFFC4000 | RMII, PA12–PA21, PHY address 1, power-down PA25, IRQ PA26 | eth0 |
| SD card | MCI 0xFFFA8000 | slot A, 4 bit, PA6–PA11, card detect PC9 | mmc0 |
| USB host | OHCI 0x00500000 | full speed only | |
| USB device | UDC 0xFFFA4000 | VBUS sense PC3; the PC sees a network adapter, controller = 10.18.93.2 | usb0 |
| EEPROM 24c01 | bit-banged I2C | SDA PA23, SCL PA24, address 0x50; unit serial + hardware revision | i2c-0 |
| LEDs | GPIO | green PA28, blue PB16, red PB17, active high | power-green, led-blue, led-red |
| RTC | RTT 0xFFFFFD20 | time base in GPBR0 | rtc0 |
| **External watchdog** | GPIO | kick PC4, timeout select PC7 | watchdog0 |
| NAND | EBI CS3 | CE PC14, ready/busy PC13, ALE A21, CLE A22, 8 bit | mtd |

Things that cost time to find out:

- **PA27 must not be pulled up.** It is the program-mode line of the wireless chip. The
  reset default pull-up holds that chip in program mode and it never answers.
- **The external watchdog is always armed** (about 15 s with PC7 high). With PC7 low it did
  not reset a hanging controller in more than 10 minutes, so PC7 must be high again before
  Linux starts. A kick is one
  single toggle of PC4, at least about 1 s apart. The kernel's `gpio-wdt` driver does it.
  The SoC's own watchdog is switched off by the boot loader and cannot be used.
- **PB0 switches the power of the USB host port** (1 = on, also after a reset through its
  pull-up). A reset does not take the power away, so a stick can stay in a state in which
  the stock U-Boot does not find it, and the stock system starts. `ihc-stock` therefore
  switches the power off for 2 seconds before each restart. PB21 has no effect on USB.
- The I/O processor is an STM32: reset PA4 (active low), BOOT0 PB8. It keeps the state of
  its outputs itself, also while the controller restarts.
- PB3 (MCLR), PB28/PB29 (PGC/PGD) and PB12/PB13 are programming lines of other chips.

## NAND

Micron MT29F1G08ABADAWP: 2 KiB pages + 64 B OOB, 128 KiB blocks. Software Hamming ECC
(1 bit per 256 B, ECC in OOB 40..63). No bad-block table on the flash: **never** enable
`nand-on-flash-bbt`, the kernel would write one over the last blocks.

The chip asks for stronger ECC (4 bit per 512 B). The stock boot loader only reads
Hamming, so everything it loads has to stay that way. Aged units do show single
corrected bits. Mitigation: a checksum on every image at start, a spare copy on the SD
card, and UBI moving blocks that needed correction.

| Stock partition | Offset | Size |
|---|---|---|
| Bootstrap (AT91Bootstrap) | 0x0 | 128 KiB |
| Bootloader (U-Boot 2009.03) | 0x20000 | 384 KiB |
| Boot-Env (two copies) | 0x80000 | 256 KiB |
| Kernel-initramfs (raw images) | 0xC0000 | 10 MiB |
| RescueFS (yaffs2) | 0xAC0000 | 10 MiB |
| rootFS (yaffs2) | 0x14C0000 | 13 MiB |
| userFS (yaffs2) | 0x21C0000 | 94.25 MiB |

Raw images: script 0xC0000, rescue script 0x100000, kernel 0x140000, rescue kernel
0x3A0000, initramfs 0x600000, rescue initramfs 0x860000.

## Stock boot chain

1. AT91Bootstrap copies 256 KiB from NAND 0x20000 to 0x23F00000 and starts it.
2. U-Boot 2009.03 (no device tree support) runs `bootcmd=run load_script; autoscr
   0x22000000`: a boot script **stored in NAND** decides everything else.
3. The script raises and saves `bootfail`. With `uImage` and `initramfs.cpio.gz.uboot`
   on the first FAT partition of a USB stick it starts those, otherwise the NAND kernel.
   From `max_bootfail` (5) on it starts rescue.

- Rescue is a **factory reinstaller**: it asks nothing, erases rootFS and unpacks an
  archive into it. It does not contain the IHC application.
- A USB boot sets `produsb=1`. Never put `*.md5` files or a `produsb.sh` next to images
  on a stick: the stock initramfs flashes or runs them.
- There is no fallback when the script itself is damaged.

## New boot chain

Stock U-Boot → mainline U-Boot (started like a kernel, linked at 0x21F00000) → Linux
6.18 with an appended device tree and its root file system in RAM.

- The new U-Boot tries `usb sd flash spare` in that order and never writes to NAND.
- Boot counting: ihcd clears `bootfail` 60 s after a healthy start. From 3 failed starts
  on, U-Boot goes straight to the spare.
- U-Boot must stop USB before `bootm`: a running OHCI controller keeps writing its frame
  counter into RAM and damages the loaded system.
- Needed in the U-Boot configuration, not on by default: `CONFIG_HUSH_PARSER` (the boot
  script uses `if`) and `CONFIG_DM_RESET` (or the USB controller is not found).
- `reboot` alone does nothing on the running system (process 1 is a script): use
  `ihc-stock`.

### Layout after an installation to the internal flash

| Area | Offset / size | Content |
|---|---|---|
| Bootstrap, stock U-Boot | 0x0 / 0x80000 | never written |
| Boot-Env | 0x80000 / 0x40000 | changed settings |
| Kernel-initramfs | 0xC0000 / 10 MiB | stock script, kernel and initramfs stay; our script at 0x100000 and the new U-Boot at 0x3A0000 replace the rescue copies |
| `system` | 0xAC0000 / 16 MiB | kernel 7 MiB, initramfs 9 MiB, raw |
| `data` | 0x1AC0000 / 101 MiB | UBIFS, mounted at `/mnt/fsuser-1` |

Installer: `internal/flashinst`, on the web page under System (only when started from the
stick) or `ihcflash status|backup|java|check|install|restore`. It makes and verifies a
full backup first; the boot settings are written last.

**Tested:** backup, dry run, erase + restore of one partition, start from USB, SD and the
SD spare. **Not tested yet:** a complete installation and a start from the internal flash.

## Stock Java application under Linux 6.18

As a way back, the stock application can run beside the new system: `/mnt/fsuser-1/stock`
holds the libraries, Java runtime and application **fetched from the same controller**
(nothing of it is in this repository). The FAT file systems of the SD card and the stick
can keep it only as an archive, `ihc-java/original-java.tar.gz`; `ihcflash java
<sd|usb|nand> [move]` saves and moves it. `ihc-java` runs it in a chroot, `ihc-switch
java|ihcd` changes over with the same project. It needs the 24 MB of compressed swap in
RAM that `/init` sets up; without it the application is too slow to use.
