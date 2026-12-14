#!/bin/sh
# Tests install.sh against a made-up release, with a stand-in for cosign.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
case $(uname -s) in Linux) os=linux ;; *) os=darwin ;; esac
case $(uname -m) in x86_64 | amd64) arch=amd64 ;; *) arch=arm64 ;; esac
name=llmnet-$os-$arch
release=$tmp/releases/v0.0.1
mkdir -p "$release" "$tmp/bin"
printf '#!/bin/sh\necho 0.0.1\n' >"$release/$name"
if command -v sha256sum >/dev/null 2>&1; then sum="sha256sum"; else sum="shasum -a 256"; fi
(cd "$release" && $sum "$name" >SHA256SUMS)
echo '{}' >"$release/SHA256SUMS.sigstore.json"

run() { # <cosign's exit status>
	printf '#!/bin/sh\nexit %s\n' "$1" >"$tmp/bin/cosign"
	chmod 755 "$tmp/bin/cosign"
	rm -rf "$tmp/prefix"
	PATH="$tmp/bin:$PATH" PREFIX="$tmp/prefix" LLMNET_RELEASE_BASE="file://$tmp/releases" sh "$here/install.sh" v0.0.1 >"$tmp/log" 2>&1
}
fail() { echo "FAIL: $1"; cat "$tmp/log"; exit 1; }

run 0 || fail "a good release was refused"
[ -x "$tmp/prefix/bin/llmnet" ] || fail "nothing was installed"
run 1 && fail "a bad signature was accepted"
[ ! -e "$tmp/prefix/bin/llmnet" ] || fail "installed despite a bad signature"
echo '# changed' >>"$release/$name"
run 0 && fail "a changed binary was accepted"
[ ! -e "$tmp/prefix/bin/llmnet" ] || fail "installed a changed binary"
echo "install.sh: ok"
