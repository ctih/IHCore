#!/bin/bash
# Make the file for the USB stick from a finished build of the Linux system:
#
#   system/image.sh [work folder]        default: ~/ihcore-build
#
# Builds ihcd (needs Go) and writes ihcore.img.xz with its checksum to
# <work folder>/out/images. Takes about a minute; the Linux system is not built again.
#
# IHC_VERSION=1.2.3 (or 1.2.3-beta.1) makes that version, with the files of its update (not signed, see
# cmd/mkupdate) in images/update. IHC_TEST_KEY=<public key> makes an ihcd that also
# accepts updates signed with your own key: for tests, not for others.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(dirname "$here")
out="${1:-$HOME/ihcore-build}"
[ -d "$out/out" ] && out="$out/out"
out=$(cd "$out" && pwd)
img="$out/images"
[ -f "$img/stick-chain/ihc/uImage" ] && [ -f "$img/Drivers/ihc-build-id" ] &&
	[ -f "$out/legal-info/manifest.csv" ] ||
	{ echo "no finished build in $out: run system/build.sh first" >&2; exit 1; }
command -v go >/dev/null || { echo "Go is needed to build ihcd: https://go.dev/dl" >&2; exit 1; }
name=$(sed -n 's/^const Name = "\(.*\)"$/\1/p' "$repo/internal/brand/brand.go")
version=${IHC_VERSION:-$(sed -n 's/^var version = "\(.*\)"$/\1/p' "$repo/cmd/ihcd/main.go")}
[ -n "$version" ] || { echo "no version in cmd/ihcd/main.go" >&2; exit 1; }
file=$(echo "$name" | tr '[:upper:]' '[:lower:]').img
export PATH="$out/host/bin:$out/host/sbin:$PATH:/usr/sbin:/sbin"

w=$(mktemp -d "$out/image.XXXXXX")
trap 'rm -rf "$w"' EXIT
mkdir -p "$w/root/boot" "$w/root/data/ihc" "$w/root/data/utcs/controller/storage"

cp -r "$img/stick-chain/." "$img/Drivers" "$w/root/boot/"
sed -e "s/@NAME@/$name/; s/@VERSION@/$version/" -e 's/$/\r/' "$here/board/ihc/stick-readme.txt" > "$w/root/boot/README.txt"
# Links to the source code of all programs, and their licences: on the stick, in the update
# and next to the download.
python3 "$here/board/ihc/sources.py" "$out/legal-info" "$name" "$version" "$(go env GOROOT)" "$w/root/boot/ihc/SOURCES.txt"
cp "$w/root/boot/ihc/SOURCES.txt" "$img/${file%.img}-sources.txt"
# The stock recovery system flashes any image that has a matching *.md5 next to it.
if find "$w/root/boot" | grep -iE '\.md5$|produsb\.sh$'; then echo "forbidden file on the stick" >&2; exit 1; fi

(cd "$repo" && GOOS=linux GOARCH=arm GOARM=5 CGO_ENABLED=0 go build -trimpath \
	-ldflags "-s -w -X main.version=$version -X ihc-fw/internal/update.extraKey=${IHC_TEST_KEY:-}" -o "$w/root/data/ihc/ihcd" ./cmd/ihcd)
chmod -R u=rwX,go=rX "$w/root"

# fakeroot: everything on the stick belongs to root
fakeroot sh -c 'chown -R 0:0 "$1/root" && genimage --rootpath "$1/root" --inputpath "$1" --outputpath "$1/out" \
	--tmppath "$1/tmp" --config "$2" 2>"$1/log" || { cat "$1/log" >&2; exit 1; }' sh "$w" "$here/board/ihc/genimage.cfg"

# Read the finished image back and compare every file.
mkdir "$w/back"
mcopy -sb -i "$w/out/stick.img@@1M" ::/ "$w/back/boot"
dd if="$w/out/stick.img" of="$w/data" bs=1M skip=257 status=none conv=sparse
e2fsck -fn "$w/data" >/dev/null 2>&1 || { echo "the data partition is damaged" >&2; exit 1; }
mkdir "$w/back/data"; debugfs -R "rdump / $w/back/data" "$w/data" 2>/dev/null
rmdir "$w/back/data/lost+found"
diff -r "$w/root" "$w/back" || { echo "the image differs from what was put in" >&2; exit 1; }
echo "image.sh: $(find "$w/back" -type f | wc -l) files read back and compared"
[ ! -s "$out/target/root/.ssh/authorized_keys" ] || echo "image.sh: your SSH key is in this image: do not give it to others"

# The update has the same files. Development versions have none.
rm -rf "$img/update"
if [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-beta\.[0-9]+)?$ ]]; then
	mkdir "$img/update"
	uboot=$(sed -n 's/^ihc_ver=//p' "$here/board/ihc/uboot/board/lk/ihc-firefox/ihc_firefox.env")
	(cd "$repo" && go run ./cmd/mkupdate make -version "$version" -boot "$w/root/boot" -ihcd "$w/root/data/ihc/ihcd" \
		-uboot "$uboot" -changelog CHANGELOG.md -out "$img/update")
fi
[ -z "${IHC_TEST_KEY:-}" ] || echo "image.sh: this image accepts updates signed with your test key: do not give it to others"

mv "$w/out/stick.img" "$img/$file"
xz -T0 -6 -kf "$img/$file"
(cd "$img" && sha256sum "$file.xz" > "$file.xz.sha256" && ls -ls "$file" "$file.xz" && cat "$file.xz.sha256")