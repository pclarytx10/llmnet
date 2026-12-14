#!/bin/sh
# Writes THIRD_PARTY_LICENSES.txt: the license and notice files of everything
# linked into a released binary, on any platform. Run it after changing
# dependencies; CI fails if the file is out of date.
#
#   sh scripts/licenses.sh [output-file]
set -eu
cd "$(dirname "$0")/.."
export LC_ALL=C
out=${1:-THIRD_PARTY_LICENSES.txt}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

go mod download
for target in linux/amd64/0 linux/arm64/0 darwin/amd64/1 darwin/arm64/1; do
	os=${target%%/*}
	rest=${target#*/}
	GOOS=$os GOARCH=${rest%/*} CGO_ENABLED=${rest#*/} go list -deps \
		-f '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}|{{$.Dir}}{{end}}{{end}}' ./cmd/llmnet >>"$tmp/packages"
done

# For each linked package, the license files from its folder up to the
# module's: some modules carry other people's code under their own terms.
sort -u "$tmp/packages" | while IFS='|' read -r path version root dir; do
	echo "$path|$version|$root|." >>"$tmp/dirs"
	while [ "$dir" != "$root" ]; do
		echo "$path|$version|$root|.${dir#"$root"}" >>"$tmp/dirs"
		dir=$(dirname "$dir")
	done
done

{
	echo "Licenses of the software built into llmnet. Made by scripts/licenses.sh."
	echo
	echo "Source code for each module, including those under the Mozilla Public"
	echo "License, is at https://proxy.golang.org/<module>/@v/<version>.zip, with"
	echo "capital letters in <module> written as ! and the lower-case letter."
	printf '\n================================================================\n'
	echo "Go standard library and runtime"
	echo
	cat "$(go env GOROOT)/LICENSE"
	sort -u "$tmp/dirs" | while IFS='|' read -r path version root sub; do
		found=
		for f in "$root/$sub"/*; do
			[ -f "$f" ] || continue
			case $(basename "$f" | tr '[:upper:]' '[:lower:]') in
			*.go) continue ;;
			license* | licence* | copying* | notice* | unlicense*) ;;
			*) continue ;;
			esac
			found=1
			printf '\n================================================================\n'
			echo "$path $version: ${f#"$root"/}" | sed 's#: \./#: #'
			echo
			cat "$f"
		done
		if [ "$sub" = . ] && [ -z "$found" ]; then
			printf '\n================================================================\n'
			echo "$path $version: the module has no license file"
		fi
	done
} >"$out"
echo "$out: $(grep -c '^=\{64\}$' "$out") entries"
