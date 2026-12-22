#!/bin/sh
# install-switch.sh — install the ihc-fw boot switcher + recovery helper on a
# controller, persistently (survives reboot), and add a "Skift firmware" link to
# the stock LK IHC landing page. Idempotent. RUNS ON THE BOX (busybox sh).
#
#   sh install-switch.sh [STAGING]        install/upgrade (default STAGING=/tmp/ihc-install)
#   sh install-switch.sh --enable [STG]   install AND set custom firmware to boot
#   sh install-switch.sh --revert         restore stock (hook + landing page) and disable
#
# Staging must contain byte-clean ihcd, ihcrecovery, switch.sh (use deploy/push.ps1).
#
# This replaces the /tmp-only deploy: binaries live on flash at /mnt/fsuser-1/ihc,
# and the boot switcher (installed AS /usr/bin/start-application.sh, original saved
# to .stock) decides custom-vs-stock each boot. See deploy/MANIFEST.md.
set -u
export PATH=/sbin:/usr/sbin:/bin:/usr/bin:$PATH

IHC=/mnt/fsuser-1/ihc
STORAGE=/mnt/fsuser-1/utcs/controller/storage
HOOK=/usr/bin/start-application.sh
STOCKBK=/usr/bin/start-application.sh.stock
WEBROOT=/mnt/fsuser-1/utcs/controller/webroot
INDEX=$WEBROOT/index.html
INDEXBK=$WEBROOT/index.html.stock
PRODUCT="IHCore" # as in internal/brand
SWITCH_MARK="ihc-fw boot switcher"
LINK_MARK="ihc-fw-switch-link"

say() { echo "[install-switch] $*"; }
die() { echo "[install-switch] ERROR: $*" >&2; exit 1; }

# ---- revert ---------------------------------------------------------------
if [ "${1:-}" = "--revert" ]; then
	[ -f "$STOCKBK" ] && { cp "$STOCKBK" "$HOOK"; chmod 755 "$HOOK"; say "restored stock $HOOK"; }
	[ -f "$INDEXBK" ] && { cp "$INDEXBK" "$INDEX"; say "restored stock landing page"; }
	rm -f "$STORAGE/autostart.enabled" "$STORAGE/boot-stock-once" "$STORAGE/.bootcount"; sync
	say "autostart disabled. Reboot (or kill ihcd) to return to stock. ihc binaries left in $IHC."
	exit 0
fi

ENABLE=0
if [ "${1:-}" = "--enable" ]; then ENABLE=1; shift; fi
STAGING="${1:-/tmp/ihc-install}"

[ -d "$STORAGE" ] || die "storage dir not found: $STORAGE (is this the controller?)"

# ---- 1. stage binaries to flash ------------------------------------------
mkdir -p "$IHC"
for f in ihcd ihcrecovery switch.sh; do
	[ -f "$STAGING/$f" ] || die "missing staged file: $STAGING/$f"
done
# ELF sanity on the two binaries (a BOM'd transfer would brick the box). busybox
# here has no `od`, so compare the first 4 bytes directly against the ELF magic.
elfmagic=$(printf '\177ELF')
for b in ihcd ihcrecovery; do
	m=$(head -c 4 "$STAGING/$b" 2>/dev/null)
	[ "$m" = "$elfmagic" ] || die "$b is not an ELF (corrupt transfer)"
done
cp "$STAGING/ihcd" "$IHC/ihcd.new" && mv "$IHC/ihcd.new" "$IHC/ihcd"
cp "$STAGING/ihcrecovery" "$IHC/ihcrecovery.new" && mv "$IHC/ihcrecovery.new" "$IHC/ihcrecovery"
cp "$STAGING/switch.sh" "$IHC/switch.sh"
chmod 755 "$IHC/ihcd" "$IHC/ihcrecovery" "$IHC/switch.sh"
sync
say "staged ihcd + ihcrecovery + switch.sh to $IHC"

# ---- 2. install the boot hook (back up the real stock original ONCE) -------
if ! grep -q "$SWITCH_MARK" "$HOOK" 2>/dev/null; then
	# current hook is the stock one -> preserve it before replacing
	[ -f "$STOCKBK" ] || { cp "$HOOK" "$STOCKBK"; say "backed up stock hook -> $STOCKBK"; }
fi
cp "$IHC/switch.sh" "$HOOK"; chmod 755 "$HOOK"; sync
say "installed boot switcher as $HOOK"

# ---- 3. add the "Skift firmware" link to the stock landing page ------------
# Regenerate index.html from the clean backup each run (idempotent, no double add).
if [ -f "$INDEX" ]; then
	[ -f "$INDEXBK" ] || { cp "$INDEX" "$INDEXBK"; say "backed up stock landing page"; }
	cat > /tmp/ihc_link.html <<LINKEOF
                  <p><font face="Arial, Helvetica, sans-serif" size="2"><b><!--ihc-fw-switch-link--><a href="http://127.0.0.1:8099/" onclick="location.href='http://'+location.hostname+':8099/';return false;">Skift firmware ($PRODUCT)</a></b></font></p>
LINKEOF
	if awk '
		NR==FNR { ins = ins $0 "\n"; next }
		{ print }
		/administrator\.jnlp/ { printf "%s", ins }
	' /tmp/ihc_link.html "$INDEXBK" > "$INDEX.new" && grep -q "$LINK_MARK" "$INDEX.new"; then
		mv "$INDEX.new" "$INDEX"; sync
		say "added firmware-switch link to stock landing page"
	else
		rm -f "$INDEX.new"
		say "WARN: could not insert landing-page link (anchor not found); recovery page still at :8099"
	fi
	rm -f /tmp/ihc_link.html
fi

# ---- 4. optional: enable custom firmware at boot --------------------------
if [ "$ENABLE" = "1" ]; then
	rm -f "$STORAGE/.bootcount" "$STORAGE/boot-stock-once"
	: > "$STORAGE/autostart.enabled"; sync
	say "autostart ENABLED — next boot runs custom firmware (ihcd)"
else
	say "autostart left OFF — reboot stays on stock until you switch (recovery page :8099)"
fi

say "done. Recovery/switch page: http://<box>:8099/   Revert: sh install-switch.sh --revert"
exit 0
