#!/usr/bin/env bash
# Create an isolated LXD sandbox for testing the llmnet client.
#
# Run on the LXD host as a member of the lxd group. Safe to re-run.
#
# Isolation:
#   - Own NAT bridge, never the LAN bridge.
#   - An ACL rejects all private, CGNAT (Tailscale) and link-local
#     destinations, including the host's own addresses, so the client can
#     reach internet swarms and nothing on the local network.
#   - Unprivileged container with an isolated ID map, no nesting, no GPU,
#     capped CPU, memory, processes and disk.
set -euo pipefail

NAME=${NAME:-llmnet-sandbox}
NET=${NET:-llmnetbr0}
SUBNET=${SUBNET:-10.250.97.1/24}
ACL=${ACL:-llmnet-internet-only}
PROFILE=${PROFILE:-llmnet-sandbox}
IMAGE=${IMAGE:-ubuntu:24.04}
CPUS=${CPUS:-16}
MEMORY=${MEMORY:-32GiB}
DISK=${DISK:-300GiB}
HERE=$(cd "$(dirname "$0")" && pwd)

exists() { lxc "$1" show "$2" >/dev/null 2>&1; }

if ! exists network "$NET"; then
  lxc network create "$NET" \
    ipv4.address="$SUBNET" ipv4.nat=true \
    ipv6.address=none \
    dns.mode=managed
  lxc network set "$NET" --property description="llmnet sandbox: NAT to the internet only"
fi

lxc network acl show "$ACL" >/dev/null 2>&1 || lxc network acl create "$ACL" </dev/null
# Rewrite the rules on every run so they stay exact.
cat <<YAML | lxc network acl edit "$ACL"
description: "Internet only: no LAN, Tailscale or host"
egress:
- {action: reject, destination: 10.0.0.0/8, state: enabled, description: RFC1918}
- {action: reject, destination: 172.16.0.0/12, state: enabled, description: RFC1918}
- {action: reject, destination: 192.168.0.0/16, state: enabled, description: RFC1918}
- {action: reject, destination: 100.64.0.0/10, state: enabled, description: CGNAT / Tailscale}
- {action: reject, destination: 169.254.0.0/16, state: enabled, description: link-local}
- {action: reject, destination: 224.0.0.0/4, state: enabled, description: multicast}
- {action: allow, state: enabled, description: everything else (internet)}
ingress: []
YAML
lxc network set "$NET" security.acls="$ACL"
lxc network set "$NET" security.acls.default.egress.action=reject
lxc network set "$NET" security.acls.default.ingress.action=reject

if ! exists profile "$PROFILE"; then
  lxc profile create "$PROFILE" </dev/null
fi
cat <<YAML | lxc profile edit "$PROFILE"
description: llmnet client sandbox
config:
  limits.cpu: "$CPUS"
  limits.memory: $MEMORY
  limits.memory.enforce: hard
  limits.processes: "4096"
  security.privileged: "false"
  security.nesting: "false"
  security.idmap.isolated: "true"
  security.syscalls.intercept.mknod: "false"
  boot.autostart: "false"
devices:
  eth0:
    type: nic
    network: $NET
    name: eth0
  root:
    type: disk
    path: /
    pool: default
    size: $DISK
YAML

if ! lxc info "$NAME" >/dev/null 2>&1; then
  lxc launch "$IMAGE" "$NAME" --profile "$PROFILE" </dev/null
fi
[ "$(lxc list "$NAME" -c s -f csv)" = RUNNING ] || lxc start "$NAME"

echo "waiting for network..."
for _ in $(seq 60); do
  lxc exec "$NAME" -- getent hosts go.dev >/dev/null 2>&1 && break
  sleep 2
done

if [ -f "$HERE/llmnet.bundle" ]; then
  lxc file push "$HERE/llmnet.bundle" "$NAME/root/llmnet.bundle"
fi
lxc file push "$HERE/provision.sh" "$NAME/root/provision.sh" --mode 0755
lxc exec "$NAME" -- /root/provision.sh
# Targets the sandbox must not reach, worked out on this host so no
# addresses are kept in the repo.
targets=()
lan_ip=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") {print $(i + 1); exit}}')
router=$(ip -4 route show default 2>/dev/null | awk '{print $3; exit}')
[ -n "$lan_ip" ] && targets+=("$lan_ip:22:host LAN address")
[ -n "$router" ] && targets+=("$router:80:LAN router")
if command -v tailscale >/dev/null; then
  ts_ip=$(tailscale ip -4 2>/dev/null | head -1)
  [ -n "$ts_ip" ] && targets+=("$ts_ip:22:host Tailscale address")
fi
if [ -f "$HERE/isolation-targets.local" ]; then
  while IFS= read -r line; do
    line=${line%%#*}
    line=${line#"${line%%[![:space:]]*}"}; line=${line%"${line##*[![:space:]]}"}
    [ -n "$line" ] && targets+=("$line")
  done < "$HERE/isolation-targets.local"
fi

lxc file push "$HERE/check-isolation.sh" "$NAME/root/check-isolation.sh" --mode 0755
lxc exec "$NAME" -- /root/check-isolation.sh "${targets[@]}"
