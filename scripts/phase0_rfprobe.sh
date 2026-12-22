#!/bin/sh
# Phase 0 RF-gateway probe runner. Stops the stock app just long enough to get
# exclusive access to /dev/ttyS2, runs the probe, then lets init respawn the app.
# No 'set -e': the restore step must run even if the probe fails.

echo "== derive live pids =="
JPID=`fuser /dev/ttyS2 2>/dev/null | tr -cd '0-9'`
echo "ttyS2 held by (java) pid: [$JPID]"
if [ -z "$JPID" ]; then
  echo "ERROR: /dev/ttyS2 not held by any process; aborting (app not running?)."
  exit 9
fi
CPID=`cut -d' ' -f4 /proc/$JPID/stat 2>/dev/null`
SPID=`cut -d' ' -f4 /proc/$CPID/stat 2>/dev/null`
echo "controller.sh pid: [$CPID]   start-application.sh pid: [$SPID]"
printf "SPID cmdline: "; cat /proc/$SPID/cmdline 2>/dev/null | tr '\0' ' '; echo

case "`cat /proc/$SPID/cmdline 2>/dev/null`" in
  *start-application*) : ;;
  *) echo "ERROR: SPID $SPID is not start-application.sh; aborting to be safe."; exit 8 ;;
esac

echo "== freeze respawner (STOP $SPID) =="
kill -STOP $SPID

echo "== stop java ($JPID) to release ttyS2 =="
kill $JPID
sleep 3
HOLD=`fuser /dev/ttyS2 2>/dev/null | tr -cd '0-9'`
if [ -n "$HOLD" ]; then
  echo "still held by [$HOLD]; sending KILL"
  kill -KILL $JPID 2>/dev/null
  sleep 2
fi
echo "ttyS2 holder now: [`fuser /dev/ttyS2 2>/dev/null`]"

echo "== RUN PROBE =="
/tmp/rfprobe
RC=$?
echo "probe exit code: $RC"

echo "== restore app (CONT $SPID; init respawns) =="
kill -CONT $SPID
# give init a moment to respawn the chain and java to grab the port back
i=0
while [ $i -lt 15 ]; do
  sleep 1
  NEW=`fuser /dev/ttyS2 2>/dev/null | tr -cd '0-9'`
  if [ -n "$NEW" ]; then break; fi
  i=$((i + 1))
done
echo "after restore: java pids=[`pidof java 2>/dev/null`]  ttyS2 holder=[`fuser /dev/ttyS2 2>/dev/null`]"
echo "== done (probe rc=$RC) =="
