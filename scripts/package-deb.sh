#!/bin/sh
# Packs a Linux binary as a .deb: package-deb.sh <version> <amd64|arm64> <binary> <out-dir>
set -eu
[ $# = 4 ] || { echo "usage: package-deb.sh <version> <arch> <binary> <out-dir>" >&2; exit 2; }
version=$1 arch=$2 binary=$3
mkdir -p "$4"
out=$(cd "$4" && pwd)
repo=$(cd "$(dirname "$0")/.." && pwd)
# The commit's time, so that the same commit packs to the same bytes.
: "${SOURCE_DATE_EPOCH:=$(git -C "$repo" log -1 --format=%ct)}"
export SOURCE_DATE_EPOCH

root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
umask 022
chmod 755 "$root"
install -D -m 755 "$binary" "$root/usr/bin/llmnet"
install -D -m 644 "$repo/LICENSE" "$root/usr/share/doc/llmnet/copyright"
install -D -m 644 "$repo/THIRD_PARTY_NOTICES.md" "$root/usr/share/doc/llmnet/THIRD_PARTY_NOTICES.md"
install -D -m 644 "$repo/THIRD_PARTY_LICENSES.txt" "$root/usr/share/doc/llmnet/THIRD_PARTY_LICENSES.txt"
mkdir "$root/DEBIAN"
cat > "$root/DEBIAN/control" <<CONTROL
Package: llmnet
Version: $version
Architecture: $arch
Maintainer: llmnet <https://github.com/pclarytx10/llmnet/issues>
Section: utils
Priority: optional
Homepage: https://github.com/pclarytx10/llmnet
Description: signed model delivery that agents request and people approve
 Installs open-weight models that are signed or witnessed, after a person
 approves each one. Run "llmnet setup" to start the daemon at login.
CONTROL
dpkg-deb --root-owner-group --build "$root" "$out/llmnet_${version}_$arch.deb"
