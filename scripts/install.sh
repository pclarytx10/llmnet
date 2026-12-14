#!/bin/sh
# Installs a released llmnet into ~/.local/bin (or $PREFIX/bin), after
# checking that this repository's release workflow signed its checksum.
#
#   sh install.sh v0.1.0
#
# It needs curl and cosign (https://docs.sigstore.dev/cosign/system_config/installation/).
# It installs nothing it couldn't check, and there is no option to skip that.
set -eu
[ $# = 1 ] || { echo "usage: sh install.sh <version tag, such as v0.1.0>" >&2; exit 2; }
tag=$1
case $tag in
v[0-9]*) ;;
*) echo "the version is a tag such as v0.1.0" >&2; exit 2 ;;
esac
case $tag in *[!A-Za-z0-9.-]*) echo "bad version tag" >&2; exit 2 ;; esac

repo=pclarytx10/llmnet
base=${LLMNET_RELEASE_BASE:-https://github.com/$repo/releases/download}
prefix=${PREFIX:-$HOME/.local}

case $(uname -s) in Linux) os=linux ;; Darwin) os=darwin ;; *) echo "no build for this system" >&2; exit 1 ;; esac
case $(uname -m) in x86_64 | amd64) arch=amd64 ;; arm64 | aarch64) arch=arm64 ;; *) echo "no build for this processor" >&2; exit 1 ;; esac
name=llmnet-$os-$arch

command -v cosign >/dev/null 2>&1 || { echo "cosign is needed to check the release's signature; install it first" >&2; exit 1; }
if command -v sha256sum >/dev/null 2>&1; then check="sha256sum"; else check="shasum -a 256"; fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for f in "$name" SHA256SUMS SHA256SUMS.sigstore.json; do
	curl -fsSL -o "$tmp/$f" "$base/$tag/$f"
done
cosign verify-blob \
	--bundle "$tmp/SHA256SUMS.sigstore.json" \
	--certificate-identity "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag" \
	--certificate-oidc-issuer https://token.actions.githubusercontent.com \
	"$tmp/SHA256SUMS" >/dev/null || { echo "the release's signature did not check out; nothing was installed" >&2; exit 1; }
(cd "$tmp" && awk -v n="$name" '$2 == n' SHA256SUMS >want && [ -s want ] && $check -c want >/dev/null) ||
	{ echo "$name does not match its signed checksum; nothing was installed" >&2; exit 1; }

mkdir -p "$prefix/bin"
chmod 755 "$tmp/$name"
mv "$tmp/$name" "$prefix/bin/llmnet"
echo "installed $("$prefix/bin/llmnet" version) to $prefix/bin/llmnet"
