#!/bin/sh
# ihcbridge supervisor wrapper, launched by an /etc/inittab respawn entry.
# The stock app is supervised the same way (inittab respawn). When the bridge
# exits (crash/OOM), this script returns and init respawns it; the trailing
# sleep keeps a crash-loop from spinning init.
/mnt/fsuser-1/ihcbridge/ihcbridge >> /tmp/ihcbridge.log 2>&1
sleep 10
