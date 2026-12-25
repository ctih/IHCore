#!/bin/bash
# Build the whole Linux system. Used by GitHub (.github/workflows/image.yml) and by hand:
#
#   system/build.sh [work folder]        default: ~/ihcore-build
#
# The work folder gets Buildroot, the downloads, the firmware files and the output (about
# 15 GB). It must be on a Linux file system: on WSL2 not below /mnt/c.
# Every download is checked against a SHA-256 checksum.
#
#   IHC_CCACHE=<folder>   keep compiled files there, so the next clean build is faster
set -euo pipefail

BR=2026.02.3
BR_SHA=5a59e7501b0b4ec52c41f4bfa79412320e0b37eae5f719605a258e8d0c6fc7fb
FW=20251011
FW_SHA=b6c9a9c112b88417d985b87d6521b677fa2fa0d5d7ee5219c76dc8ca66945ad3

here=$(cd "$(dirname "$0")" && pwd)
work=$(mkdir -p "${1:-$HOME/ihcore-build}" && cd "${1:-$HOME/ihcore-build}" && pwd)
export BR2_DL_DIR="$work/dl"
mkdir -p "$BR2_DL_DIR"

fetch() { # url sha256 file
	if ! echo "$2  $3" | sha256sum -c --status 2>/dev/null; then
		echo "download $1"
		curl -fL --retry 5 --retry-delay 10 -sS -o "$3.part" "$1"
		echo "$2  $3.part" | sha256sum -c --status || { echo "wrong checksum: $1" >&2; exit 1; }
		mv "$3.part" "$3"
	fi
}

if [ ! -f "$work/buildroot-$BR/Makefile" ]; then
	fetch "https://buildroot.org/downloads/buildroot-$BR.tar.xz" $BR_SHA "$work/dl/buildroot-$BR.tar.xz"
	tar -C "$work" -xf "$work/dl/buildroot-$BR.tar.xz"
fi

# Firmware for extra WiFi and network adapters: post-build.sh picks the files the drivers
# ask for from here. (Buildroot's own package can't do that.)
if [ ! -f "$work/fw-src/linux-firmware-$FW/WHENCE" ]; then
	fetch "https://cdn.kernel.org/pub/linux/kernel/firmware/linux-firmware-$FW.tar.xz" $FW_SHA \
		"$work/dl/linux-firmware-$FW.tar.xz"
	mkdir -p "$work/fw-src"
	tar -C "$work/fw-src" -xf "$work/dl/linux-firmware-$FW.tar.xz"
fi

mk() { make -C "$work/buildroot-$BR" O="$work/out" BR2_EXTERNAL="$here" "$@"; }
mk ihc_defconfig
if [ -n "${IHC_CCACHE:-}" ]; then
	printf 'BR2_CCACHE=y\nBR2_CCACHE_DIR="%s"\nBR2_CCACHE_INITIAL_SETUP="--max-size=3G"\n' "$IHC_CCACHE" >> "$work/out/.config"
	mk olddefconfig
fi
mk all
# what is in the system, its licences and where the source code is: for sources.py
mk legal-info
if command -v go >/dev/null; then "$here/image.sh" "$work"
else echo "no Go here, so no image of the USB stick: install it and run system/image.sh"; fi
echo "result: $work/out/images"
