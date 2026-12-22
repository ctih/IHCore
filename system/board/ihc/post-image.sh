#!/bin/sh
# Lay out the files the stock U-Boot USB path looks for on FAT partition 1.
set -e
IMG="$BINARIES_DIR"
mkdir -p "$IMG/stick"
cp "$IMG/uImage.at91-ihc-firefox" "$IMG/stick/uImage"
cp "$IMG/rootfs.cpio.uboot" "$IMG/stick/initramfs.cpio.gz.uboot"
# Checksums stay OUTSIDE stick/: the stock recovery initramfs flashes any image
# that has a matching *.md5 next to it on a USB stick.
( cd "$IMG/stick" && md5sum uImage initramfs.cpio.gz.uboot > "$IMG/stick.md5sums" && ls -l )
if ls "$IMG/stick" | grep -qiE '\.md5$|^produsb\.sh$'; then echo "forbidden file in stick/"; exit 1; fi

# Stage 1 of the new U-Boot: the stock U-Boot chain-loads it from the stick.
# Stock's USB path needs uImage + initramfs.cpio.gz.uboot in the root of p1:
# uImage = mainline U-Boot wrapped as a "kernel" (bootm copies it to its
# TEXT_BASE and jumps there), the initramfs = a tiny dummy (stock only checks
# that it loads). The new U-Boot then boots the 6.18 images from ihc/.
if [ -f "$IMG/u-boot.bin" ]; then
	MKIMAGE="$HOST_DIR/bin/mkimage"
	TB=$(sed -n 's/^CONFIG_TEXT_BASE=//p' "$BUILD_DIR"/uboot-*/.config | head -n1)
	C="$IMG/stick-chain"
	rm -rf "$C"; mkdir -p "$C/ihc"
	"$MKIMAGE" -A arm -O linux -T kernel -C none -a "$TB" -e "$TB" \
		-n "ihc U-Boot 2026.01 (chain)" -d "$IMG/u-boot.bin" "$C/uImage" >/dev/null
	head -c 16 /dev/zero > "$IMG/chain-dummy.bin"
	"$MKIMAGE" -A arm -O linux -T ramdisk -C none -a 0 -e 0 \
		-n "ihc chain dummy" -d "$IMG/chain-dummy.bin" "$C/initramfs.cpio.gz.uboot" >/dev/null
	cp "$IMG/stick/uImage" "$IMG/stick/initramfs.cpio.gz.uboot" "$C/ihc/"
	# For the installer (internal flash): the boot script the stock U-Boot runs
	# first, and the new U-Boot itself.
	"$MKIMAGE" -A arm -O linux -T script -C none -a 0 -e 0 -n "ihc boot script" \
		-d "$(dirname "$0")/uboot/flash-script.txt" "$C/ihc/flash-script.img" >/dev/null
	cp "$C/uImage" "$C/ihc/flash-uboot.img"
	( cd "$C" && md5sum uImage initramfs.cpio.gz.uboot ihc/uImage ihc/initramfs.cpio.gz.uboot ihc/flash-script.img ihc/flash-uboot.img > "$IMG/stick-chain.md5sums" )
	echo "post-image: U-Boot $(stat -c %s "$IMG/u-boot.bin") bytes, TEXT_BASE $TB -> $C"
	if find "$C" | grep -qiE '\.md5$|produsb\.sh$'; then echo "forbidden file in stick-chain/"; exit 1; fi
fi
