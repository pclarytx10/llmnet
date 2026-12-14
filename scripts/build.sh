#!/bin/sh
# Builds release binaries: build.sh <version> <out-dir>
#
# Linux binaries are pure Go and build on any host. The macOS ones need cgo,
# for the authentication dialog, so they are built only on macOS. The same
# commit, version and Go release give the same bytes, wherever the source is.
set -eu
[ $# = 2 ] || { echo "usage: build.sh <version> <out-dir>" >&2; exit 2; }
version=$1
mkdir -p "$2"
out=$(cd "$2" && pwd)
cd "$(dirname "$0")/.."

targets="linux/amd64 linux/arm64"
[ "$(uname -s)" = Darwin ] && targets="$targets darwin/amd64 darwin/arm64"

for target in $targets; do
	os=${target%/*} arch=${target#*/}
	cgo=0 cc=
	if [ "$os" = darwin ]; then
		cgo=1
		cc="clang -arch $([ "$arch" = amd64 ] && echo x86_64 || echo arm64)"
	fi
	CGO_ENABLED=$cgo CC="${cc:-cc}" GOOS=$os GOARCH=$arch GOFLAGS= \
		go build -trimpath -buildvcs=false -ldflags "-s -w -buildid= -X main.version=$version" \
		-o "$out/llmnet-$os-$arch" ./cmd/llmnet
	echo "built llmnet-$os-$arch"
done
