#!/bin/sh
# install-wpa-supplicant.sh — install the firmware's wpa_supplicant 2.11 (static
# musl, wext BSSID-first patch; see docs/wpa_supplicant/) next to ihcd. Idempotent.
# RUNS ON THE BOX (busybox sh).
#
#   sh install-wpa-supplicant.sh [STAGING]   install (expects STAGING/wpa_supplicant and
#                                            STAGING/wpa_cli; default /tmp/ihc-install)
#   sh install-wpa-supplicant.sh --remove    delete it again (ihcd falls back to the stock
#                                            /usr/sbin/wpa_supplicant v0.6.9)
#   sh install-wpa-supplicant.sh --status    show installed vs running supplicant
#
# Why: the stock v0.6.9 (2009) predates the KRACK fixes (2017) and every later
# security fix, has no `bssid any`, and its wext associate order lets the
# rtl8188eu driver pick a different AP than the supplicant chose. ihcd uses
# $DEST/wpa_supplicant whenever it is present and executable, and the stock one
# otherwise (also when this one fails to start). WPA3/SAE is NOT possible on
# this kernel (2.6.38 cfg80211 predates SAE; the driver is wext-only).
#
# The rootfs has ~1 MB free, so the binaries live on the user partition. Nothing
# on the rootfs is changed; the stock supplicant stays as the fallback.
# Takes effect at the next WiFi (re)connect by ihcd (Network page "Save", a roam,
# or a reboot) — the running supplicant is not touched.
set -u
export PATH=/sbin:/usr/sbin:/bin:/usr/bin:$PATH

DEST=/mnt/fsuser-1/ihc/bin
SUP_MD5=73871b0388843c48c9cf5d54a4a72f85 # wpa_supplicant v2.11 + ihc patch (see docs/wpa_supplicant/README.md)
CLI_MD5=cfb765a34305e7e01a3d0589a707b66f # wpa_cli v2.11

say() { echo "[wpa_supplicant] $*"; }
die() { echo "[wpa_supplicant] ERROR: $*" >&2; exit 1; }
md5of() { md5sum "$1" 2>/dev/null | cut -d' ' -f1; }

status() {
	for f in wpa_supplicant wpa_cli; do
		if [ -f "$DEST/$f" ]; then
			say "installed : $DEST/$f md5 $(md5of "$DEST/$f")"
		else
			say "installed : $DEST/$f — none"
		fi
	done
	[ -x "$DEST/wpa_supplicant" ] && say "version   : $("$DEST/wpa_supplicant" -v 2>/dev/null | head -n 1)"
	say "stock     : /usr/sbin/wpa_supplicant ($(/usr/sbin/wpa_supplicant -v 2>/dev/null | head -n 1))"
	run=""
	for p in /proc/[0-9]*; do
		c=$(tr '\000' ' ' <"$p/cmdline" 2>/dev/null)
		case "$c" in *wpa_supplicant\ *) run="$c" ;; esac
	done
	say "running   : ${run:-none}"
}

# install_one SRC DST WANT_MD5 — copy via DST.tmp, verify, chmod, rename.
install_one() {
	rm -f "$2.tmp"
	if cp "$1" "$2.tmp" && sync && [ "$(md5of "$2.tmp")" = "$3" ] && chmod 755 "$2.tmp" && mv "$2.tmp" "$2"; then
		sync
		return 0
	fi
	rm -f "$2.tmp"
	return 1
}

case "${1:-}" in
--status)
	status
	exit 0
	;;
--remove)
	rm -f "$DEST/wpa_supplicant" "$DEST/wpa_cli" && sync
	say "removed; ihcd uses the stock /usr/sbin/wpa_supplicant from its next WiFi (re)connect"
	status
	exit 0
	;;
esac

STAGING="${1:-/tmp/ihc-install}"
for f in wpa_supplicant wpa_cli; do
	[ -f "$STAGING/$f" ] || die "not staged: $STAGING/$f"
	[ "$(head -c 4 "$STAGING/$f")" = "$(printf '\177ELF')" ] || die "$STAGING/$f is not an ELF (corrupt or BOM'd transfer)"
done
[ "$(md5of "$STAGING/wpa_supplicant")" = "$SUP_MD5" ] || die "staged wpa_supplicant md5 $(md5of "$STAGING/wpa_supplicant") is not the reference $SUP_MD5"
[ "$(md5of "$STAGING/wpa_cli")" = "$CLI_MD5" ] || die "staged wpa_cli md5 $(md5of "$STAGING/wpa_cli") is not the reference $CLI_MD5"
"$STAGING/wpa_supplicant" -v 2>/dev/null | grep -q 'v2.11' || {
	chmod 755 "$STAGING/wpa_supplicant"
	"$STAGING/wpa_supplicant" -v 2>/dev/null | grep -q 'v2.11' || die "staged wpa_supplicant does not run on this box"
}
say "staged binaries verified (md5 + runs: v2.11)"

if [ "$(md5of "$DEST/wpa_supplicant")" = "$SUP_MD5" ] && [ "$(md5of "$DEST/wpa_cli")" = "$CLI_MD5" ]; then
	say "already installed"
	status
	exit 0
fi
mkdir -p "$DEST" || die "can't create $DEST"
install_one "$STAGING/wpa_cli" "$DEST/wpa_cli" "$CLI_MD5" || die "installing wpa_cli failed"
install_one "$STAGING/wpa_supplicant" "$DEST/wpa_supplicant" "$SUP_MD5" || die "installing wpa_supplicant failed"
say "installed to $DEST"
status
say "active from ihcd's next WiFi (re)connect or reboot. Undo: sh install-wpa-supplicant.sh --remove"
exit 0
