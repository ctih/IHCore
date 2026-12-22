#!/bin/sh
# ihc-fw boot switcher.
#
# Installed AS /usr/bin/start-application.sh (the script inittab respawns), with
# the stock original saved alongside as /usr/bin/start-application.sh.stock.
# To fully revert to stock: restore that .stock file (deploy/install.sh --revert
# does this), or use the recovery page / "boot stock once".
#
# Decides each boot whether to run the custom firmware (ihcd) or the stock LK IHC
# Java app, and ALWAYS starts the recovery helper so there is a way back in any
# mode. Fail-safe: on any doubt it boots stock (the known-good path).
export PATH=/sbin:/usr/sbin:/bin:/usr/bin:$PATH

IHC=/mnt/fsuser-1/ihc
STORAGE=/mnt/fsuser-1/utcs/controller/storage
STOCK=/usr/bin/start-application.sh.stock
LOG=/tmp/ihc-switch.log

log() { echo "$(date '+%Y-%m-%d %H:%M:%S') switch: $*" >> "$LOG" 2>/dev/null; }

# --- recovery helper: run in EVERY mode so custom is always reachable ----------
if [ -x "$IHC/ihcrecovery" ] && ! pidof ihcrecovery >/dev/null 2>&1; then
	"$IHC/ihcrecovery" -storage "$STORAGE" >> /tmp/ihcrecovery.log 2>&1 &
	log "recovery helper started"
fi

# --- boot stock (with an inline fallback if the backup is missing) -------------
run_stock() {
	log "booting stock firmware"
	if [ -f "$STOCK" ]; then
		exec sh "$STOCK"
	fi
	log "WARN: $STOCK missing — starting controller directly"
	cd /mnt/fsuser-1/utcs/controller/ 2>/dev/null && exec ./controller.sh
	log "ERROR: could not start stock controller"
	sleep 30
	exit 1
}

# --- one-shot: boot stock this once, auto-return to custom next reboot ---------
if [ -f "$STORAGE/boot-stock-once" ]; then
	rm -f "$STORAGE/boot-stock-once"; sync
	log "boot-stock-once consumed"
	run_stock
fi

# --- autostart custom firmware, guarded against a crash loop ------------------
if [ -f "$STORAGE/autostart.enabled" ] && [ -x "$IHC/ihcd" ]; then
	n=$(cat "$STORAGE/.bootcount" 2>/dev/null)
	[ -z "$n" ] && n=0
	n=$((n + 1)); echo "$n" > "$STORAGE/.bootcount"; sync
	if [ "$n" -ge 3 ]; then
		log "crash-loop guard tripped (attempt $n) — disabling autostart, reverting to stock"
		rm -f "$STORAGE/autostart.enabled"; sync
		run_stock
	fi
	log "starting ihcd (attempt $n)"
	exec "$IHC/ihcd" -storage "$STORAGE"
fi

# --- default: stock -----------------------------------------------------------
run_stock
