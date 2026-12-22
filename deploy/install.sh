#!/bin/sh
# install.sh — install/upgrade the IHC firmware (ihcd) on a controller.
#
# RUNS ON THE BOX (busybox sh). It is idempotent and safe to re-run:
#   * fresh install  -> pauses the stock Java app (reversibly) and starts ihcd
#   * upgrade         -> watchdog-safe swap of a running ihcd
#
# It NEVER overwrites an existing on-box ihc.conf (your real secrets live there).
#
# Staging layout expected (default /tmp/ihc-install, override as $1):
#     <staging>/ihcd            the ARMv5 binary (required)
#     <staging>/ihcd.md5        optional: expected md5, verified before launch
#     <staging>/ihc.conf        optional: seed config, copied ONLY if none on box
#     <staging>/drivers/*.ko    optional: kernel modules to keep
#     <staging>/drivers.json    optional: driver manifest to keep
#
# Transfer the staging files from a workstation with deploy/push.ps1 (byte-clean;
# see the BOM warning there) or any byte-exact copy — a corrupt binary makes the
# watchdog reboot the unit.
#
# Exit codes: 0 ok, 2 bad args/env, 3 binary missing/invalid, 4 start failed.

set -u
export PATH=/sbin:/usr/sbin:/bin:/usr/bin:$PATH

STAGING="${1:-/tmp/ihc-install}"
STORAGE="${IHC_STORAGE:-/mnt/fsuser-1/utcs/controller/storage}"
BIN="$STAGING/ihcd"
LIVE=/tmp/ihcd
LOG=/tmp/ihcd.log
STOCKPIDS=/tmp/ihcd.stockpids

say() { echo "[install] $*"; }
die() { echo "[install] ERROR: $*" >&2; exit "${2:-1}"; }

# ---- 1. sanity ------------------------------------------------------------
[ -d "$STORAGE" ] || die "storage dir not found: $STORAGE (is this the controller?)" 2
[ -f "$BIN" ]     || die "binary not staged: $BIN" 3

# ELF magic: 7f 45 4c 46. A BOM-corrupted push starts with ef bb bf. busybox here
# has no `od`, so compare the leading bytes directly (printf renders the magic).
m4=$(head -c 4 "$BIN" 2>/dev/null)
if [ "$m4" = "$(printf '\177ELF')" ]; then
  :
elif [ "$(head -c 3 "$BIN" 2>/dev/null)" = "$(printf '\357\273\277')" ]; then
  die "binary has a UTF-8 BOM (corrupt transfer) — re-push byte-clean" 3
else
  die "binary is not an ELF (corrupt transfer)" 3
fi

# Optional md5 gate.
if [ -f "$STAGING/ihcd.md5" ]; then
  want=$(tr -cd '0-9a-fA-F' < "$STAGING/ihcd.md5" | cut -c1-32)
  got=$(md5sum "$BIN" | cut -d' ' -f1)
  [ "$want" = "$got" ] || die "md5 mismatch: want $want got $got" 3
  say "md5 verified: $got"
fi

# ---- 2. seed config + kept drivers (never clobber existing) ---------------
if [ ! -f "$STORAGE/ihc.conf" ] && [ -f "$STAGING/ihc.conf" ]; then
  cp "$STAGING/ihc.conf" "$STORAGE/ihc.conf"
  chmod 600 "$STORAGE/ihc.conf"
  say "seeded $STORAGE/ihc.conf (fill in real secrets here)"
else
  say "keeping existing $STORAGE/ihc.conf (not overwritten)"
fi
if [ -d "$STAGING/drivers" ]; then
  mkdir -p "$STORAGE/drivers"
  cp "$STAGING"/drivers/*.ko "$STORAGE/drivers/" 2>/dev/null && say "staged kernel modules"
  [ -f "$STAGING/drivers.json" ] && cp "$STAGING/drivers.json" "$STORAGE/drivers.json"
fi

# ---- 3a. UPGRADE path: ihcd already running -> watchdog-safe swap ----------
OLD=$(pidof ihcd 2>/dev/null || true)
if [ -n "$OLD" ]; then
  say "ihcd running (pid $OLD) — performing watchdog-safe upgrade"
  cp "$BIN" "$LIVE.new" || die "copy to $LIVE.new failed" 4
  kill -TERM "$OLD" 2>/dev/null
  i=0; while [ $i -lt 5 ] && [ -d "/proc/$OLD" ]; do sleep 1; i=$((i+1)); done
  [ -d "/proc/$OLD" ] && { say "TERM ignored, sending KILL"; kill -KILL "$OLD" 2>/dev/null; sleep 1; }
  mv "$LIVE.new" "$LIVE"
  chmod 755 "$LIVE"
  setsid "$LIVE" -storage "$STORAGE" </dev/null >"$LOG" 2>&1 &
# ---- 3b. FRESH install: pause stock Java (reversible), then start ----------
else
  JPID=$(pidof java 2>/dev/null || true)
  if [ -n "$JPID" ]; then
    CPID=$(cut -d' ' -f4 "/proc/$JPID/stat" 2>/dev/null)      # controller.sh
    SPID=$(cut -d' ' -f4 "/proc/$CPID/stat" 2>/dev/null)      # start-application.sh (inittab respawns this)
    echo "java=$JPID controller.sh=$CPID start-application.sh=$SPID" > "$STOCKPIDS"
    case "$(tr '\0' ' ' < /proc/$SPID/cmdline 2>/dev/null)" in
      *start-application*) kill -STOP "$SPID" "$CPID" 2>/dev/null; say "froze stock respawner ($SPID,$CPID)";;
      *) say "WARN: could not confirm start-application.sh ($SPID); not freezing — java may respawn";;
    esac
    kill "$JPID" 2>/dev/null; sleep 2
    [ -d "/proc/$JPID" ] && kill -KILL "$JPID" 2>/dev/null
    say "stopped stock Java (pids saved to $STOCKPIDS for rollback)"
  else
    say "no stock Java running — assuming already converted"
  fi
  cp "$BIN" "$LIVE"; chmod 755 "$LIVE"
  setsid "$LIVE" -storage "$STORAGE" </dev/null >"$LOG" 2>&1 &
fi

# ---- 4. verify ------------------------------------------------------------
sleep 14
NEW=$(pidof ihcd 2>/dev/null || true)
[ -n "$NEW" ] || { say "ihcd did not stay up — last log:"; tail -n 20 "$LOG" 2>/dev/null; die "start failed" 4; }
say "ihcd running (pid $NEW); watchdog held"
if wget -q -T 5 -O - "http://127.0.0.1:80/healthz" >/dev/null 2>&1; then
  say "web control plane healthy on :80"
else
  say "note: /healthz not up yet (project load can take ~10-14s); check $LOG"
fi
say "done. Rollback: deploy/rollback — kill ihcd + kill -CONT the stock pids in $STOCKPIDS, or reboot."
exit 0
