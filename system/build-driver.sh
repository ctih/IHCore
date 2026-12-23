#!/bin/bash
# Build a driver that is not part of Linux against the controller's kernel.
#
#   system/build-driver.sh <folder with the driver's source> [work folder]
#
# The work folder is the one of system/build.sh, which must have run before: a driver
# only fits the kernel it was built with. The .ko files are listed at the end; choose
# one on the controller's Drivers page. See docs/drivers.md.
set -euo pipefail
[ $# -ge 1 ] || { sed -n '2,8s/^# \?//p' "$0"; exit 2; }
src=$(cd "$1" && pwd)
out="${2:-$HOME/ihcore-build}"
[ -d "$out/out" ] && out="$out/out"
kernel=$(ls -d "$out"/build/linux-[0-9]*/ 2>/dev/null | head -n1)
[ -f "${kernel:-/none}/Module.symvers" ] || { echo "no finished build in $out: run system/build.sh first" >&2; exit 1; }
modinfo=$(find "$out"/host/bin "$out"/host/sbin -name modinfo | head -n1)
cross=$(ls "$out"/host/bin/arm-*-linux-*-gcc | head -n1)

# Drivers use different names for the kernel's folder in their Makefile; without one
# of their own the kernel's build system does it all.
make -C "$kernel" M="$src" ARCH=arm CROSS_COMPILE="${cross%gcc}" \
	KSRC="$kernel" KDIR="$kernel" KERNELDIR="$kernel" KERNEL_SRC="$kernel" modules

echo
find "$src" -name '*.ko' | while read -r ko; do
	"${cross%gcc}strip" --strip-debug "$ko"
	echo "$ko: $("$modinfo" -F vermagic "$ko")"
done
