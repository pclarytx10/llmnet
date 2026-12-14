# LXD sandbox for the llmnet client

An isolated container for running the client against real swarms. The
client is untrusted test software that talks to strangers on the internet,
so the sandbox can reach the internet but nothing on the local network.

| Layer | Setting |
| --- | --- |
| Network | Own NAT bridge (`llmnetbr0`), never the LAN bridge |
| Egress ACL | Rejects 10/8, 172.16/12, 192.168/16, 100.64/10 (Tailscale), link-local and multicast, which also covers the host |
| Ingress | Rejected, except replies to the container's own connections. No inbound peers, so the client can download but seeds poorly |
| Container | Unprivileged, isolated ID map, no nesting, no GPU, no autostart |
| Limits | 16 CPUs, 32 GiB memory, 4096 processes, 300 GiB disk (override with `CPUS`, `MEMORY`, `DISK`) |
| Inside | Go (latest, checksum-verified), uv, git, and a `tester` user that builds llmnet from GitHub |

## Create or update

Replace `<lxd-host>` with the SSH name of your LXD host.

```bash
git bundle create deploy/lxd-sandbox/llmnet.bundle HEAD
ssh <lxd-host> 'mkdir -p ~/llmnet-sandbox'
scp deploy/lxd-sandbox/* <lxd-host>:llmnet-sandbox/
ssh <lxd-host> '~/llmnet-sandbox/setup-host.sh </dev/null'
```

The bundle carries the code in, so the sandbox needs no GitHub
credentials. Without it, `provision.sh` clones from GitHub, which works only
while the repo is public.

The script is safe to re-run. It ends by running `check-isolation.sh`
inside the container, which fails if the LAN, Tailscale or host is reachable.

The check always probes the host through the bridge. `setup-host.sh` also
works out the host's LAN address, LAN router and Tailscale address on the
host and probes those. To probe other machines, copy
`isolation-targets.example` to `isolation-targets.local` next to the
scripts and list them as `address:port:label`. That file is git-ignored,
so your addresses stay out of the repo. To rerun the check by hand:

```bash
lxc exec llmnet-sandbox -- /root/check-isolation.sh 192.168.1.20:22:NAS
```

## Use

```bash
ssh -t <lxd-host> lxc exec llmnet-sandbox -- su - tester
cd llmnet && go build -o ~/bin/llmnet ./cmd/llmnet
~/bin/llmnet fetch --quarantine ~/quarantine 'magnet:?xt=...'
```

Snapshot before risky tests and roll back afterwards:

```bash
lxc snapshot llmnet-sandbox clean
lxc restore llmnet-sandbox clean
```

## Remove

```bash
lxc delete --force llmnet-sandbox
lxc profile delete llmnet-sandbox
lxc network delete llmnetbr0
lxc network acl delete llmnet-internet-only
```
