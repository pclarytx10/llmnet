#!/usr/bin/env bash
# Runs inside the sandbox. Passes only if the internet is reachable and
# the LAN, Tailscale range and host are not.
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
expect_closed 192.0.2.1 80 "LAN router"
expect_closed 192.0.2.210 22 "host LAN address"
expect_closed 192.0.2.158 22 "LAN service"
expect_closed 192.0.2.87 22 "LAN service"
expect_closed 198.51.100.102 443 "Tailscale address"
getent hosts github.com >/dev/null && echo "ok    DNS works" || { echo "FAIL  DNS"; fail=1; }

exit $fail
