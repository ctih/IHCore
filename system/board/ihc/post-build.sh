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

# Optional drivers live on the internal SD card, not in the RAM initramfs.
# The whole module tree (+ index files) goes to images/sd/ihc-modules/<ver>;
# the initramfs keeps only the USB gadget modules (the usb0 SSH lifeline).
# /init bind-mounts the SD copy on /lib/modules/<ver> only if its build stamp
# equals `uname -v`, so modules of another build are never loaded.
# (On an incremental build without a kernel re-install the target is already
# stripped: then the existing SD tree is left as it is.)
KDIR=$(ls -d "$BUILD_DIR"/linux-[0-9]* 2>/dev/null | grep -v headers | head -n1)
for d in "$T"/lib/modules/*; do
	[ -d "$d/kernel" ] || continue
	v=$(basename "$d")
	if find "$d/kernel" -name '*.ko*' ! -path '*/drivers/usb/gadget/*' | grep -q .; then
		stamp=$(sed -n 's/^#define UTS_VERSION "\(.*\)"$/\1/p' "$KDIR/include/generated/utsversion.h")
		[ -n "$stamp" ] || { echo "post-build: no UTS_VERSION in $KDIR" >&2; exit 1; }
		echo "$stamp" > "$d/ihc-build-id"
		dst="$BINARIES_DIR/sd/ihc-modules/$v"
		rm -rf "$dst"; mkdir -p "$(dirname "$dst")"
		cp -a "$d" "$dst"
		rm -f "$dst/build" "$dst/source"   # symlinks: vfat has none
		find "$d/kernel" -name '*.ko*' ! -path '*/drivers/usb/gadget/*' -delete
		find "$d/kernel" -type d -empty -delete
		echo "post-build: $(find "$dst" -name '*.ko*' | wc -l) modules -> $dst ($(du -sh "$dst" | cut -f1)), stamp '$stamp'"
	fi
done

# Firmware for the SD drivers: exactly the files the modules (and the built-in
# drivers, e.g. rtl8xxxu for other Realtek chips) declare with MODULE_FIRMWARE,
# taken from linux-firmware (downloaded + sha256-checked once into
# ../fw-src, see README.md). Goes to images/sd/ihc-firmware/; /init points
# the kernel's firmware_class.path at it. Symlinks are resolved (vfat).
FWSRC=$(ls -d "$BASE_DIR"/../fw-src/linux-firmware-* 2>/dev/null | tail -n1)
SDM=$(ls -d "$BINARIES_DIR"/sd/ihc-modules/* 2>/dev/null | tail -n1)
if [ -n "$FWSRC" ] && [ -n "$SDM" ]; then
	FWDST="$BINARIES_DIR/sd/ihc-firmware"
	rm -rf "$FWDST"; mkdir -p "$FWDST"
	list=$( { find "$SDM" -name '*.ko' -exec strings -a {} \; | sed -n 's/^firmware=//p'
		tr '\0' '\n' < "$SDM/modules.builtin.modinfo" | sed -n 's/^[^.]*\.firmware=//p'; } | sort -u)
	n=0; miss=""
	for f in $list; do
		src="$FWSRC/$f"
		if [ ! -e "$src" ]; then
			# linux-firmware creates some names as links at install time
			# (WHENCE "Link: name -> target", target relative to name's dir)
			t=$(sed -n "s|^Link: $f -> ||p" "$FWSRC/WHENCE" | head -n1)
			[ -n "$t" ] && src="$FWSRC/$(dirname "$f")/$t"
		fi
		if [ -e "$src" ]; then
			mkdir -p "$FWDST/$(dirname "$f")"
			cp -L "$src" "$FWDST/$f"; n=$((n+1))
		else
			miss="$miss $f"
		fi
	done
	echo "post-build: $n firmware files -> $FWDST ($(du -sh "$FWDST" | cut -f1)) from $(basename "$FWSRC")"
	[ -z "$miss" ] || echo "post-build: firmware not in linux-firmware:$miss"
fi
