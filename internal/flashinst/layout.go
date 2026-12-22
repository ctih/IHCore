// Package flashinst installs this firmware to the controller's internal flash,
// backs the flash up first and can put the backup back.
//
// The flash keeps the stock boot loader, boot script, kernel and initramfs. The
// stock rescue copies, RescueFS, rootFS and userFS make room for:
//
//	script    0x100000  our boot script, run by the stock U-Boot before its own
//	uboot     0x3A0000  the new U-Boot
//	system    0xAC0000  kernel (7 MB) + initramfs (9 MB)
//	data      0x1AC0000 UBI volume "data": project, settings, ihcd, stock Java
//
// The order of the steps makes a power cut at any moment harmless: the stock
// boot loader and script stay as they are, so the USB stick always starts the
// box, and the boot settings change last.
package flashinst

import "ihc-fw/internal/ubootenv"

// Stock partition names (/proc/mtd), in flash order.
var stockParts = []string{"Bootstrap", "Bootloader", "Boot-Env", "Kernel-initramfs", "RescueFS", "rootFS", "userFS"}

// restoreOrder: everything but the boot loader; the boot settings last, they
// decide what starts.
var restoreOrder = []string{"userFS", "rootFS", "RescueFS", "Kernel-initramfs", "Boot-Env"}

const (
	partBoot   = "Kernel-initramfs"
	partSystem = "system"
	partData   = "data"

	bootBase = 0xC0000 // flash address of partBoot

	scriptAt, scriptMax = 0x100000 - bootBase, 0x40000
	ubootAt, ubootMax   = 0x3A0000 - bootBase, 0x260000

	kernelAt, kernelMax = 0, 0x700000
	initrdAt, initrdMax = 0x700000, 0x900000
)

// image is one raw image: a file on the USB stick and its place in flash.
type image struct {
	what      string
	file      string
	part      string
	at, limit int64
	load      uint32 // expected uImage load address (0 = any)
	kind      byte   // uImage type
}

// uImage types.
const (
	typeKernel  = 2
	typeRamdisk = 3
	typeScript  = 6
)

var (
	imgKernel = image{"kernel", "uImage", partSystem, kernelAt, kernelMax, 0, typeKernel}
	imgInitrd = image{"startup system", "initramfs.cpio.gz.uboot", partSystem, initrdAt, initrdMax, 0, typeRamdisk}
	imgScript = image{"boot script", "flash-script.img", partBoot, scriptAt, scriptMax, 0, typeScript}
	imgUBoot  = image{"boot loader (second stage)", "flash-uboot.img", partBoot, ubootAt, ubootMax, 0x21f00000, typeKernel}
)

// Boot settings. The stock rescue mode must never start again once its files
// are gone, so that is switched off before anything is overwritten.
var (
	envNoRescue = map[string]string{"max_bootfail": "999999", "produsb": "0", "bootfail": "0"}
	envInstall  = map[string]string{
		"max_bootfail": "999999", "produsb": "0", "bootfail": "0",
		"ihc_flash": "1",
		"bootcmd":   "nand read 0x22000000 0x100000 0x20000; autoscr 0x22000000; run load_script; autoscr 0x22000000",
	}
)

// Installed reports whether the box is set up to start from the internal flash.
func Installed() bool {
	env, err := ubootenv.Get()
	return err == nil && env["ihc_flash"] == "1"
}
