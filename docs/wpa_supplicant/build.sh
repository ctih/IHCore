#!/bin/bash
# build.sh — reproducible build of the firmware's wpa_supplicant 2.11 for the
# LK IHC controller (AT91SAM9G20 ARMv5, kernel 2.6.38.8, glibc 2.8 userland).
# RUNS ON THE WSL2 BUILD HOST (see docs/kernel-abi/at91-kernel-build.md for the
# toolchain and kernel tree). Produces static, stripped wpa_supplicant + wpa_cli.
#
# Static musl instead of the box's glibc 2.8: no dependency on the rootfs libc,
# and the binaries can live on /mnt/fsuser-1 (the rootfs has ~1 MB free).
#
# Inputs (sha256-pinned):
#   musl-1.2.5.tar.gz           https://musl.libc.org/releases/
#   wpa_supplicant-2.11.tar.gz  https://w1.fi/releases/
set -euo pipefail

KB=${KB:-/root/ihc-kbuild}
DL=$KB/dl
SRC=$KB/src
MUSL=$KB/musl-arm
KTREE=${KTREE:-$KB/k-vanilla} # 2.6.38.8 tree (for linux/wireless.h etc.)
HERE=$(cd "$(dirname "$0")" && pwd)
OUT=${OUT:-$HERE}

export PATH=/opt/xtool/gcc-4.6.3-nolibc/arm-unknown-linux-gnueabi/bin:$PATH
export REALGCC=arm-unknown-linux-gnueabi-gcc
ARCHFLAGS="-march=armv5te -mtune=arm926ej-s -mfloat-abi=soft"

echo "a9a118bbe84d8764da0ea0d28b3ab3fae8477fc7e4085d90102b8596fc7c75e4  $DL/musl-1.2.5.tar.gz" | sha256sum -c -
echo "912ea06f74e30a8e36fbb68064d6cdff218d8d591db0fc5d75dee6c81ac7fc0a  $DL/wpa_supplicant-2.11.tar.gz" | sha256sum -c -
mkdir -p "$SRC"

# 1. musl (static only) + the 2.6.38 kernel UAPI headers in its include dir.
if [ ! -x "$MUSL/bin/musl-gcc" ]; then
	rm -rf "$SRC/musl-1.2.5" && tar -C "$SRC" -xzf "$DL/musl-1.2.5.tar.gz"
	(cd "$SRC/musl-1.2.5" &&
		./configure --prefix="$MUSL" --target=arm-unknown-linux-gnueabi \
			CROSS_COMPILE=arm-unknown-linux-gnueabi- \
			--disable-shared --enable-wrapper=gcc CFLAGS="$ARCHFLAGS -Os" &&
		make -j"$(nproc)" && make install)
	# -std=gnu89: the 2.6.38 unifdef.c uses `constexpr` as an identifier (a C23 keyword).
	rm -rf /tmp/khdr
	make -C "$KTREE" ARCH=arm HOSTCFLAGS='-std=gnu89 -O2' INSTALL_HDR_PATH=/tmp/khdr headers_install
	cp -a /tmp/khdr/include/* "$MUSL/include/"
fi

# 2. wpa_supplicant 2.11 + the ihc patch (BSSID before SSID on wext).
rm -rf "$SRC/wpa_supplicant-2.11" && tar -C "$SRC" -xzf "$DL/wpa_supplicant-2.11.tar.gz"
cd "$SRC/wpa_supplicant-2.11"
[ -s "$HERE/wpa_supplicant-2.11-ihc.patch" ] || { echo "ihc patch missing/empty" >&2; exit 1; }
patch -p1 <"$HERE/wpa_supplicant-2.11-ihc.patch"
grep -q 'IW_AUTH_MFP_REQUIRED))' src/drivers/driver_wext.c &&
	grep -q 'ihc-fw: always set the BSSID before the SSID' src/drivers/driver_wext.c &&
	grep -q 'ihc-fw: ignore' src/drivers/driver_wext.c &&
	grep -q 'assoc_req_time' src/drivers/driver_wext.h ||
	{ echo "ihc patch did not apply" >&2; exit 1; }
cd wpa_supplicant
cp "$HERE/wpa_supplicant.config" .config
make -j"$(nproc)" CC="$MUSL/bin/musl-gcc" EXTRA_CFLAGS="-Os $ARCHFLAGS" LDFLAGS="-static" \
	wpa_supplicant wpa_cli
arm-unknown-linux-gnueabi-strip wpa_supplicant wpa_cli
cp wpa_supplicant wpa_cli "$OUT/"
md5sum "$OUT/wpa_supplicant" "$OUT/wpa_cli"
