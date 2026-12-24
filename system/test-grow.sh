#!/bin/bash
# Grow the data partition on simulated sticks (needs root; run after system/image.sh):
#
#   system/test-grow.sh <ihcore.img> [size of the stick, default 1G 30G 200G]
#
# Each stick is a sparse file with the image on it, attached as a disk and in use while
# it grows. The files on it must be the same afterwards and the file system without faults.
set -euo pipefail
[ $# -ge 1 ] && [ "$(id -u)" = 0 ] || { sed -n '2,7s/^# \?//p' "$0"; exit 2; }
[ -n "${IN:-}" ] || exec env IN=1 unshare -m --propagation private bash "$0" "$@"
cd "$(dirname "$0")/.."
img=$1; shift
[ $# -gt 0 ] || set -- 1G 30G 200G
export PATH="$PATH:/usr/sbin:/sbin"
w=$(mktemp -d); dev=
clean() { umount "$w/mnt" 2>/dev/null || true; [ -z "$dev" ] || losetup -d "$dev"; dev=; }
trap 'clean; rm -rf "$w"' EXIT
mkdir "$w/mnt"
go test -c -o "$w/grow" ./internal/stick

attach() { dev=$(losetup -fP --show "$w/stick"); for _ in 1 2 3 4 5 6 7 8 9; do [ -b "${dev}p2" ] && return; sleep 0.2; done; exit 1; }
sums() { (cd "$w/mnt" && find . -type f -exec sha256sum {} + | sort); }

for size in "$@"; do
	for cut in no yes; do # yes: the power went away after the partition, before the file system
		cp --sparse=always "$img" "$w/stick"; truncate -s "$size" "$w/stick"
		if [ $cut = yes ]; then echo ", +" | sfdisk -q -N2 --no-reread "$w/stick"; fi
		attach
		mount "${dev}p2" "$w/mnt"
		head -c 3M /dev/urandom > "$w/mnt/utcs/controller/storage/test"
		sums > "$w/before"
		boot=$(sha256sum < "${dev}p1")
		# somebody writes meanwhile
		(while :; do date >> "$w/mnt/log"; sleep 0.02; done) & writer=$!
		t=$(date +%s%N)
		IHC_DISK="$w/mnt" "$w/grow" -test.v -test.run GrowDisk > "$w/out" || { cat "$w/out"; kill $writer; exit 1; }
		ms=$(( ($(date +%s%N) - t) / 1000000 ))
		kill $writer; wait $writer 2>/dev/null || true
		sums | grep -v ' ./log$' | diff "$w/before" - || { echo "files changed"; exit 1; }
		df -h "$w/mnt" | tail -n1 | awk '{printf "%s of data area, ", $2}'
		clean; attach # as after a restart: the partition table on the disk counts
		e2fsck -fn "${dev}p2" > "$w/fsck" 2>&1 || { cat "$w/fsck"; exit 1; }
		[ "$boot" = "$(sha256sum < "${dev}p1")" ] || { echo "the first partition changed"; exit 1; }
		mount "${dev}p2" "$w/mnt"; sums | grep -v ' ./log$' | diff "$w/before" - >/dev/null || { echo "files changed after a restart"; exit 1; }
		clean
		echo "stick of $size, interrupted before: $cut: ok in $ms ms, $(du -h "$w/stick" | cut -f1) written in all"
	done
done
