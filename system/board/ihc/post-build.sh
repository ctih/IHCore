#!/bin/sh
# Buildroot post-build: $1 = target dir.
set -e
T="$1"

# Your SSH public key (not in git): the only way to log in with SSH.
KEY="$(dirname "$0")/authorized_keys"
rm -f "$T/root/.ssh/authorized_keys"
if [ -f "$KEY" ]; then
	mkdir -p "$T/root/.ssh"
	cp "$KEY" "$T/root/.ssh/authorized_keys"
else
	echo "post-build: no $KEY: this image will not allow SSH login"
fi

# ihcd (cmd/ihcd) calls the wireless tools by the stock paths /sbin/iwconfig and
# /sbin/iwlist; Buildroot's wireless_tools installs them in /usr/sbin.
for t in iwconfig iwlist iwpriv; do
	if [ -e "$T/usr/sbin/$t" ] && [ ! -e "$T/sbin/$t" ]; then
		ln -sf ../usr/sbin/$t "$T/sbin/$t"
	fi
done

# Optional drivers are not in the RAM initramfs: the whole module tree moves to
# images/modules/<release>, and drivers.py makes images/Drivers from it, for the USB
# stick and the SD card. The initramfs keeps only the USB gadget modules (usb0, the
# way in over the USB cable). ihc-drivers mounts a Drivers folder on
# /lib/modules/<release> only if its build stamp equals `uname -v`, so drivers of
# another build are never loaded.
# (On an incremental build without a kernel re-install the target is already
# stripped: then images/modules is left as it is.)
KDIR=$(ls -d "$BUILD_DIR"/linux-[0-9]* 2>/dev/null | grep -v headers | head -n1)
for d in "$T"/lib/modules/*; do
	[ -d "$d/kernel" ] || continue
	v=$(basename "$d")
	if find "$d/kernel" -name '*.ko*' ! -path '*/drivers/usb/gadget/*' | grep -q .; then
		stamp=$(sed -n 's/^#define UTS_VERSION "\(.*\)"$/\1/p' "$KDIR/include/generated/utsversion.h")
		[ -n "$stamp" ] || { echo "post-build: no UTS_VERSION in $KDIR" >&2; exit 1; }
		echo "$stamp" > "$d/ihc-build-id"
		dst="$BINARIES_DIR/modules/$v"
		rm -rf "$dst"; mkdir -p "$(dirname "$dst")"
		cp -a "$d" "$dst"
		rm -f "$dst/build" "$dst/source"
		find "$d/kernel" -name '*.ko*' ! -path '*/drivers/usb/gadget/*' -delete
		find "$d/kernel" -type d -empty -delete
		echo "post-build: $(find "$dst" -name '*.ko*' | wc -l) modules -> $dst ($(du -sh "$dst" | cut -f1)), stamp '$stamp'"
	fi
done

# IPv6 for Matter: packed inside the system, because Matter must not depend on the folder
# Drivers. ihcd loads it when Matter is turned on; until then it takes only its 200 KB.
mkdir -p "$T/usr/lib/ihc"
TREE=$(ls -d "$BINARIES_DIR"/modules/* | tail -n1)
gzip -9nc "$TREE/kernel/net/ipv6/ipv6.ko" > "$T/usr/lib/ihc/ipv6.ko.gz"

# Firmware: exactly the files the drivers ask for, from linux-firmware (fetched by
# build.sh into ../fw-src).
FWSRC=$(ls -d "$BASE_DIR"/../fw-src/linux-firmware-* 2>/dev/null | tail -n1)
HERE=$(dirname "$0")
NAME=$(sed -n 's/^const Name = "\(.*\)"$/\1/p' "$HERE/../../../internal/brand/brand.go")
python3 "$HERE/drivers.py" "$TREE" "$FWSRC" "$HOST_DIR/sbin/depmod" "$NAME" "$BINARIES_DIR/Drivers"
