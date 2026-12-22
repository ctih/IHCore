#!/bin/sh
# install-wifi-driver.sh — replace the stock RTL8188EU WiFi driver with the fixed
# build (lwfinger rtl8188eu + ihc patch). Idempotent. RUNS ON THE BOX (busybox sh).
#
#   sh install-wifi-driver.sh [STAGING]          install   (expects STAGING/8188eu.ko; default /tmp/ihc-install)
#   sh install-wifi-driver.sh --force [STAGING]  install a rebuild whose md5 differs from the reference
#                                                (vermagic + srcversion are still enforced), or replace
#                                                an unknown installed build (it is kept as a version)
#   sh install-wifi-driver.sh --revert           switch back to the stock driver
#   sh install-wifi-driver.sh --status           show installed vs running driver and stored versions
#
# Why: the stock driver (Realtek vendor v4.1.4_6773.20130222) wedges on any WiFi
# re-association — wpa_supplicant hangs in "D" state inside the driver and only a
# reboot recovers. The fixed build is the same chip driver from lwfinger/rtl8188eu,
# compiled against this exact kernel, plus docs/kernel-abi/rtl8188eu-ihc.patch
# (live per-AP signal in scans so wpa_supplicant joins the nearest access point,
# and its own version string). See docs/kernel-abi/at91-kernel-build.md.
#
# Changes take effect at the NEXT REBOOT. The running driver is never swapped live:
# unloading the stock driver is exactly the re-init path that wedges it.
#
# Replaced drivers are not deleted: they go to the firmware's driver VERSION STORE,
# the same one the Drivers page uses ("Older versions" — switch back or delete
# there), so this script and the web UI can be mixed freely:
#   <root>/8188eu/<srcversion>.ko   one file per version
#   <root>/8188eu/STOCK             srcversion of the original (stock) driver
# <root> = /mnt/mmcblk0p1/ihc-drivers/versions when the SD card is mounted, else
#          /mnt/fsuser-1/utcs/controller/storage/drivers/archive/versions.
# The rootfs (/) is ~90% full, so no copy is ever kept next to the active driver.
# See deploy/MANIFEST.md.
set -u
export PATH=/sbin:/usr/sbin:/bin:/usr/bin:$PATH

KREL=2.6.38.8
MOD=8188eu
TDIR=/lib/modules/$KREL/kernel/drivers/net/wireless/rtl8188eu # (busybox here has no dirname)
TARGET=$TDIR/$MOD.ko
SD=/mnt/mmcblk0p1
SD_STORE=$SD/ihc-drivers/versions/$MOD
INT_STORE=/mnt/fsuser-1/utcs/controller/storage/drivers/archive/versions/$MOD
LEGACY="/mnt/fsuser-1/ihc/$MOD.ko.stock /mnt/fsuser-1/ihc/$MOD.ko.orig" # pre-store backups

# Pinned identities (md5 of the file, srcversion = hash of the driver source).
FIXED_MD5=065240941eebc782c883e37307322bea # v4.1.4_6773.20130222-lwf.f5d1c8d.ihc2
FIXED_SRC=417B9464A5FA4537C905632
PREV_MD5=732d336497707b0183de1ee627ac958c # earlier fix: plain lwfinger, no ihc patch
PREV_SRC=09776CF399953E4B18320DE
STOCK_MD5=312556f0254c0e5ef456a950a32b3bad
STOCK_SRC=87F4E8B081AA3EFF4D9441E
VERMAGIC="vermagic=$KREL preempt mod_unload modversions ARMv5"

say() { echo "[wifi-driver] $*"; }
die() { echo "[wifi-driver] ERROR: $*" >&2; exit 1; }

md5of() { md5sum "$1" 2>/dev/null | cut -d' ' -f1; }
srcof() { grep -a -o 'srcversion=[0-9A-F]*' "$1" 2>/dev/null | head -n 1 | cut -d= -f2; }
kind_md5() {
	case "$1" in
	"$FIXED_MD5") echo "fixed (lwfinger rtl8188eu + ihc patch)" ;;
	"$PREV_MD5") echo "previous fix (plain lwfinger, frozen scan signal)" ;;
	"$STOCK_MD5") echo "stock (Realtek v4.1.4, wedges on re-association)" ;;
	"") echo "MISSING" ;;
	*) echo "unknown build" ;;
	esac
}
kind_src() {
	case "$1" in
	"$FIXED_SRC") echo "fixed" ;;
	"$PREV_SRC") echo "previous fix" ;;
	"$STOCK_SRC") echo "stock" ;;
	"") echo "not loaded" ;;
	*) echo "unknown" ;;
	esac
}

# Store new versions on the SD card when it is mounted, else internal flash.
if grep -q " $SD " /proc/mounts 2>/dev/null; then STORE=$SD_STORE; else STORE=$INT_STORE; fi

# vid FILE — version id, as the firmware computes it: srcversion, else md5 prefix.
vid() {
	s=$(srcof "$1")
	if [ -n "$s" ]; then echo "$s"; else echo "md5-$(md5of "$1" | cut -c1-12)"; fi
}
# find_ver ID MD5 — path of a stored version with that id and content, or "".
find_ver() {
	for d in "$SD_STORE" "$INT_STORE"; do
		if [ -f "$d/$1.ko" ] && [ "$(md5of "$d/$1.ko")" = "$2" ]; then
			echo "$d/$1.ko"
			return
		fi
	done
}
has_stock_marker() { [ -f "$SD_STORE/STOCK" ] || [ -f "$INT_STORE/STOCK" ]; }
mark_stock() { has_stock_marker || { printf '%s\n' "$STOCK_SRC" >"$STORE/STOCK" && sync; }; }

# copy_verified SRC DST — copy via DST.tmp, verify md5, rename. Returns non-zero on failure.
copy_verified() {
	rm -f "$2.tmp"
	if cp "$1" "$2.tmp" && sync && [ "$(md5of "$2.tmp")" = "$(md5of "$1")" ] && mv "$2.tmp" "$2"; then
		sync
		return 0
	fi
	rm -f "$2.tmp"
	return 1
}

# migrate — move pre-store backups (8188eu.ko.stock / .orig) into the store.
migrate() {
	for f in $LEGACY; do
		[ -f "$f" ] || continue
		if [ "$(md5of "$f")" != "$STOCK_MD5" ]; then
			say "WARN: $f is not the known stock driver — left alone"
			continue
		fi
		mkdir -p "$STORE" || die "can't create $STORE"
		if [ -z "$(find_ver "$STOCK_SRC" "$STOCK_MD5")" ]; then
			copy_verified "$f" "$STORE/$STOCK_SRC.ko" || die "moving $f into the version store failed — nothing changed"
		fi
		mark_stock
		rm -f "$f" && sync
		say "moved stock backup $f -> version store $STORE"
	done
}

# stash — move the active driver (TARGET) into the store. Sets STASHED.
stash() {
	mkdir -p "$STORE" || die "can't create $STORE"
	cur_md5=$(md5of "$TARGET")
	id=$(vid "$TARGET")
	STASHED=$(find_ver "$id" "$cur_md5")
	if [ -n "$STASHED" ]; then
		rm -f "$TARGET" # this exact version is already stored
	else
		STASHED=$STORE/$id.ko
		[ -f "$STASHED" ] && STASHED=$STORE/$id-$(date +%s).ko # same source, different build
		copy_verified "$TARGET" "$STASHED" || die "keeping the current driver in $STORE failed — nothing changed"
		rm -f "$TARGET"
	fi
	sync
	[ "$cur_md5" = "$STOCK_MD5" ] && mark_stock
	say "kept current driver ($(kind_md5 "$cur_md5")) as a version: $STASHED"
}

# activate SRC WANT_MD5 — put SRC at TARGET (after stash freed the space). On
# failure the stashed driver is put back.
activate() {
	if copy_verified "$1" "$TARGET" && [ "$(md5of "$TARGET")" = "$2" ]; then
		chmod 644 "$TARGET"
		return 0
	fi
	rm -f "$TARGET"
	copy_verified "$STASHED" "$TARGET" && chmod 644 "$TARGET"
	die "installing $1 failed — the previous driver was put back (md5 $(md5of "$TARGET"))"
}

status() {
	cur=$(md5of "$TARGET")
	run=$(cat /sys/module/$MOD/srcversion 2>/dev/null)
	say "installed : $TARGET"
	say "            md5 ${cur:-—} -> $(kind_md5 "$cur")"
	say "running   : srcversion ${run:-—} -> $(kind_src "$run")"
	n=0
	for d in "$SD_STORE" "$INT_STORE"; do
		for f in "$d"/*.ko; do
			[ -f "$f" ] || continue
			n=$((n + 1))
			say "version   : $f (md5 $(md5of "$f") -> $(kind_md5 "$(md5of "$f")"))"
		done
	done
	[ "$n" = 0 ] && say "version   : none stored"
	for f in $LEGACY; do [ -f "$f" ] && say "legacy    : $f (moved into the store on the next install/revert)"; done
	if [ -n "$cur" ] && [ -n "$run" ] && [ "$(srcof "$TARGET")" != "$run" ]; then
		say "NOTE: installed and running drivers differ — reboot to activate the installed one."
	fi
}

[ "$(uname -r)" = "$KREL" ] || die "kernel is $(uname -r), this driver is built for $KREL only"
[ -d "$TDIR" ] || die "driver dir missing: $TDIR (is this the controller?)"

case "${1:-}" in
--status)
	status
	exit 0
	;;
--revert)
	migrate
	CUR_MD5=$(md5of "$TARGET")
	[ -n "$CUR_MD5" ] || die "$TARGET not found — was the driver removed or turned off on the Drivers page? Restore it there first."
	if [ "$CUR_MD5" = "$STOCK_MD5" ]; then
		say "stock driver already installed"
	else
		S=$(find_ver "$STOCK_SRC" "$STOCK_MD5")
		[ -n "$S" ] || die "no stock driver in the version store ($SD_STORE or $INT_STORE)"
		stash
		activate "$S" "$STOCK_MD5"
		rm -f "$S" && sync # it is the active driver now, not an older version
		say "stock driver restored to $TARGET"
	fi
	status
	say "reboot to activate."
	exit 0
	;;
esac

FORCE=0
if [ "${1:-}" = "--force" ]; then
	FORCE=1
	shift
fi
STAGING="${1:-/tmp/ihc-install}"
NEW="$STAGING/$MOD.ko"

# ---- 1. verify the staged driver before touching anything ------------------
[ -f "$NEW" ] || die "driver not staged: $NEW"
[ "$(head -c 4 "$NEW")" = "$(printf '\177ELF')" ] || die "$NEW is not an ELF (corrupt or BOM'd transfer)"
grep -a -q "$VERMAGIC" "$NEW" || die "$NEW was not built for this kernel (vermagic mismatch)"
[ "$(srcof "$NEW")" = "$FIXED_SRC" ] || die "$NEW srcversion $(srcof "$NEW") is not the fixed driver ($FIXED_SRC)"
NEW_MD5=$(md5of "$NEW")
if [ "$NEW_MD5" != "$FIXED_MD5" ]; then
	[ "$FORCE" = "1" ] || die "$NEW md5 $NEW_MD5 differs from the reference $FIXED_MD5 (use --force for a deliberate rebuild)"
	say "WARN: md5 $NEW_MD5 differs from the reference build (--force)"
fi
say "staged driver verified: vermagic $KREL, srcversion $FIXED_SRC, md5 $NEW_MD5"

# ---- 2. current state -------------------------------------------------------
migrate
CUR_MD5=$(md5of "$TARGET")
[ -n "$CUR_MD5" ] || die "$TARGET not found — was the driver removed or turned off on the Drivers page? Restore it there first."
if [ "$CUR_MD5" = "$NEW_MD5" ]; then
	say "fixed driver already installed"
	status
	exit 0
fi
if [ "$CUR_MD5" != "$STOCK_MD5" ] && [ "$CUR_MD5" != "$PREV_MD5" ] && [ "$FORCE" != "1" ]; then
	die "installed driver is an unknown build (md5 $CUR_MD5) — investigate, or --force to keep it as a version and continue"
fi

# ---- 3. keep the current driver as a version, install the new one ----------
stash
activate "$NEW" "$NEW_MD5"
D=$(find_ver "$FIXED_SRC" "$NEW_MD5")
[ -n "$D" ] && rm -f "$D" && sync # a stored copy of what is now the active driver
say "fixed driver installed to $TARGET"
status
say "reboot to activate. Revert: sh install-wifi-driver.sh --revert (or \"Use this version\" on the Drivers page)"
exit 0
