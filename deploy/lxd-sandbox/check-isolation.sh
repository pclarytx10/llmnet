#!/usr/bin/env bash
# Runs inside the sandbox. Passes only if the internet is reachable and
# the host and local network are not.
#
# Usage: check-isolation.sh [address:port:label]...
#
# The bridge gateway (the host) is always probed. Pass more targets that
# must be blocked, such as the host's LAN and Tailscale addresses, the LAN
# router and other machines; setup-host.sh works these out on the host and
# adds any listed in isolation-targets.local. No addresses live in the repo.
set -u
fail=0
gw=$(ip route | awk '/default/ {print $3; exit}')

reach() { timeout 4 bash -c "exec 3<>/dev/tcp/$1/$2" 2>/dev/null; }

expect_open()   { if reach "$1" "$2"; then echo "ok    reachable   $1:$2 ($3)"; else echo "FAIL  unreachable $1:$2 ($3)"; fail=1; fi; }
expect_closed() { if reach "$1" "$2"; then echo "FAIL  reachable   $1:$2 ($3)"; fail=1; else echo "ok    blocked     $1:$2 ($3)"; fi; }

expect_open   1.1.1.1 443 "internet"
expect_open   github.com 443 "internet by name"
expect_closed "$gw" 22 "host via bridge gateway, SSH"
expect_closed "$gw" 8443 "host via bridge gateway, LXD"

for t in "$@"; do
  IFS=: read -r addr port label <<<"$t"
  if [ -z "$addr" ] || [ -z "$port" ]; then
    echo "FAIL  bad target '$t' (want address:port:label)"; fail=1; continue
  fi
  expect_closed "$addr" "$port" "${label:-extra target}"
done
[ $# -eq 0 ] && echo "note  only the bridge gateway was probed; pass LAN and Tailscale targets to test more"

getent hosts github.com >/dev/null && echo "ok    DNS works" || { echo "FAIL  DNS"; fail=1; }

exit $fail
