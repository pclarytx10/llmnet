#!/bin/sh
# Builds the checked-out commit twice, from two different directories, and
# fails unless the binaries are identical.
set -eu
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for n in first second-and-longer; do
	mkdir -p "$tmp/$n"
	git archive HEAD | tar -x -C "$tmp/$n"
	sh "$tmp/$n/scripts/build.sh" 0.0.0-check "$tmp/out-$n" >/dev/null
done
for f in "$tmp/out-first"/*; do
	cmp "$f" "$tmp/out-second-and-longer/${f##*/}" || { echo "${f##*/} is not reproducible" >&2; exit 1; }
	echo "${f##*/} is reproducible"
done
